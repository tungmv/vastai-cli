// Command vastai-cli is a thin, agent-friendly CLI over the Vast.ai REST API.
// It wraps only the HTTP endpoints an agent needs to rent and drive GPU
// instances: search offers, create/destroy/start/stop instances, read logs,
// run commands, manage SSH keys, and inspect the account.
package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"text/tabwriter"
	"time"
)

// version is overridable at build time: -X main.version=v1.2.3
var version = "0.1.0"

var usage = `vastai-cli ` + version + ` - agent-friendly Vast.ai API client

Usage:
  vastai-cli <command> [flags]

Account
  me                              Show account, balance and user id
  keys list                       List SSH keys on the account
  keys add <pubkey|@file>         Register an SSH key (must exist before create)
  keys delete <key_id>            Delete an SSH key

Offers
  offers search [flags]           Search rentable GPU offers (POST /api/v0/bundles)
  offers show <offer_id>          Cheapest-available summary for one offer id
  offers gpus                     Aggregate offers by GPU model (count, min $/hr)

Instances
  instances list [flags]          List instances (GET /api/v1/instances, paginated)
  instances get <id>              Show one instance
  instances create --offer N ...  Rent an offer (PUT /api/v0/asks/{n})
  instances start <id>            Start / resume an instance
  instances stop <id>             Stop an instance (keeps disk)
  instances label <id> <text>     Set the instance label
  instances reboot <id>           Reboot in place (keeps GPU priority)
  instances destroy <id>          Destroy the instance (irreversible)
  instances wait <id>             Poll until running (or a terminal state)
  instances ssh <id>              Print the ssh command / connection detail
  instances exec <id> <cmd...>    Run a command on the instance, print output
  instances logs <id> [flags]     Container or daemon logs

Raw
  raw <METHOD> <path> [--data J]  Call any endpoint directly
  auth set <api_key>              Store the API key in the config file

Global flags (accepted after any command):
  --api-key KEY      API key. Default: $VAST_API_KEY, config file, ~/.vast_api_key
  --base-url URL     API base. Default: $VAST_API_BASE or https://console.vast.ai
  -o json|table      Output format (default json, agent-friendly)
  --raw              Print the API response body untouched
  --dry-run          Print the HTTP request instead of sending it
  --timeout DUR      HTTP timeout (default 60s)
  --version          Print version

Output is JSON by default so agents can parse it; use -o table for humans.
Exit codes: 0 ok, 1 API/HTTP error, 2 usage error.
`

// globals holds flags that every subcommand accepts.
type globals struct {
	apiKey  string
	baseURL string
	format  string
	raw     bool
	dryRun  bool
	timeout time.Duration
	version bool
}

func (g *globals) register(fs *flag.FlagSet) {
	// No default here: flag prints defaults, and a default would leak the key
	// into --help and into every usage error.
	fs.StringVar(&g.apiKey, "api-key", "", "API key (default $VAST_API_KEY)")
	fs.StringVar(&g.baseURL, "base-url", defaultBaseURL(), "API base URL")
	fs.StringVar(&g.format, "o", "json", "output format: json|table")
	fs.BoolVar(&g.raw, "raw", false, "print the raw response body")
	fs.BoolVar(&g.dryRun, "dry-run", false, "print request instead of sending")
	fs.DurationVar(&g.timeout, "timeout", 60*time.Second, "HTTP timeout")
	fs.BoolVar(&g.version, "version", false, "print version")
}

func defaultBaseURL() string {
	if v := os.Getenv("VAST_API_BASE"); v != "" {
		return strings.TrimRight(v, "/")
	}
	return "https://console.vast.ai"
}

// App is the resolved client: credential, base URL and output preferences.
type App struct {
	gl     *globals
	key    string
	base   string
	table  bool
	client *http.Client
}

func newApp(g *globals) (*App, error) {
	if g.format != "json" && g.format != "table" {
		return nil, usageErr("bad -o value %q (want json or table)", g.format)
	}
	key := strings.TrimSpace(g.apiKey)
	if key == "" {
		key = strings.TrimSpace(os.Getenv("VAST_API_KEY"))
	}
	if key == "" {
		key = readConfigKey()
	}
	if key == "" {
		key = readLegacyKey()
	}
	return &App{
		gl:     g,
		key:    key,
		base:   strings.TrimRight(g.baseURL, "/"),
		table:  g.format == "table",
		client: &http.Client{Timeout: g.timeout},
	}, nil
}

func main() {
	args := os.Args[1:]
	if len(args) == 0 {
		fmt.Fprint(os.Stderr, usage)
		os.Exit(2)
	}
	if args[0] == "-h" || args[0] == "--help" || args[0] == "help" {
		fmt.Print(usage)
		return
	}
	if args[0] == "--version" || args[0] == "-v" || args[0] == "version" {
		fmt.Printf("vastai-cli %s\n", version)
		return
	}
	if err := run(args); err != nil {
		var ue usageError
		if errors.As(err, &ue) {
			fmt.Fprintf(os.Stderr, "error: %s\n\n%s", ue.msg, usage)
			os.Exit(2)
		}
		fmt.Fprintf(os.Stderr, "error: %s\n", err)
		os.Exit(1)
	}
}

// parseAll parses flags that may appear before or after positional arguments,
// which the stdlib flag package does not allow on its own.
func parseAll(fs *flag.FlagSet, args []string) error {
	var flags, pos []string
	for i := 0; i < len(args); i++ {
		s := args[i]
		if len(s) > 1 && s[0] == '-' && s != "--" {
			flags = append(flags, s)
			name := strings.TrimLeft(s, "-")
			if strings.ContainsRune(name, '=') {
				continue
			}
			f := fs.Lookup(name)
			if f == nil {
				continue // let Parse report the unknown flag
			}
			if bf, ok := f.Value.(interface{ IsBoolFlag() bool }); ok && bf.IsBoolFlag() {
				continue
			}
			if i+1 < len(args) {
				flags = append(flags, args[i+1])
				i++
			}
			continue
		}
		pos = append(pos, s)
	}
	return fs.Parse(append(flags, pos...))
}

type usageError struct{ msg string }

func (e usageError) Error() string { return e.msg }
func usageErr(format string, a ...any) error {
	return usageError{msg: fmt.Sprintf(format, a...)}
}

func run(args []string) error {
	// Accept global flags before or after the command word.
	var leading []string
	for len(args) > 0 && strings.HasPrefix(args[0], "-") && args[0] != "--" {
		name := strings.TrimLeft(args[0], "-")
		leading = append(leading, args[0])
		if !strings.Contains(name, "=") {
			switch name {
			case "raw", "dry-run", "version", "h", "help":
			default:
				if len(args) > 1 {
					leading = append(leading, args[1])
					args = args[1:]
				}
			}
		}
		args = args[1:]
	}
	if len(args) == 0 {
		return usageErr("missing command")
	}
	args = append(args, leading...)
	g := &globals{}
	switch args[0] {
	case "me":
		return cmdMe(g, args[1:])
	case "keys":
		return cmdKeys(g, args[1:])
	case "offers":
		return cmdOffers(g, args[1:])
	case "instances", "instance":
		return cmdInstances(g, args[1:])
	case "raw":
		return cmdRaw(g, args[1:])
	case "auth":
		return cmdAuth(g, args[1:])
	default:
		return usageErr("unknown command %q", args[0])
	}
}

// ---------- HTTP ----------

// do performs a request, retrying rate limits and 5xx with backoff, and
// returns the raw response body of a 2xx.
func (a *App) do(method, path string, body any) ([]byte, error) {
	var payload []byte
	if body != nil {
		var err error
		payload, err = json.Marshal(body)
		if err != nil {
			return nil, fmt.Errorf("encode request: %w", err)
		}
	}
	url := a.base + path
	if a.gl.dryRun {
		fmt.Fprintf(os.Stdout, "%s %s\nAuthorization: Bearer %s\n", method, url, maskKey(a.key))
		if len(payload) > 0 {
			var pretty bytes.Buffer
			_ = json.Indent(&pretty, payload, "", "  ")
			fmt.Fprintf(os.Stdout, "Content-Type: application/json\n\n%s\n", pretty.String())
		} else {
			fmt.Fprint(os.Stdout, "\n")
		}
		return nil, nil
	}
	if a.key == "" {
		return nil, errors.New("no API key: set VAST_API_KEY, pass --api-key, or run 'vastai-cli auth set KEY'")
	}

	var lastErr error
	for attempt := 0; attempt < 5; attempt++ {
		resp, err := a.send(method, url, payload)
		if err != nil {
			return nil, err
		}
		// The API redirects some collection paths to their trailing-slash
		// form. Go would drop the body on a 301, so follow it ourselves and
		// keep the method, body and Authorization header.
		if resp.status >= 300 && resp.status < 400 {
			loc := resp.location
			resp.Body.Close()
			if loc == "" {
				return nil, fmt.Errorf("%s %s -> HTTP %d redirect without a Location", method, path, resp.status)
			}
			switch {
			case strings.HasPrefix(loc, "//"):
				loc = "https:" + loc
			}
			var next string
			if strings.HasPrefix(loc, "http://") || strings.HasPrefix(loc, "https://") {
				if !strings.HasPrefix(loc, a.base) {
					return nil, fmt.Errorf("%s %s -> redirect to %s; refusing to forward the API key off-host", method, path, loc)
				}
				next = loc
			} else if strings.HasPrefix(loc, "/") {
				next = a.base + loc
			} else {
				return nil, fmt.Errorf("%s %s -> unsupported redirect target %q", method, path, loc)
			}
			if next == url {
				return nil, fmt.Errorf("%s %s -> redirect loop", method, path)
			}
			url = next
			continue
		}
		raw, readErr := io.ReadAll(resp.Body)
		resp.Body.Close()
		if readErr != nil {
			return nil, fmt.Errorf("%s %s: read body: %w", method, path, readErr)
		}
		if resp.status >= 200 && resp.status < 300 {
			return raw, nil
		}
		err = apiError(method, path, resp.status, raw)
		if resp.status != http.StatusTooManyRequests && resp.status < 500 {
			return nil, err
		}
		lastErr = err
		wait := time.Duration(1<<attempt) * time.Second
		if ra := resp.retryAfter; ra != "" {
			if n, cErr := strconv.Atoi(strings.TrimSpace(ra)); cErr == nil && n > 0 {
				wait = time.Duration(n) * time.Second
			}
		}
		if wait > 30*time.Second {
			wait = 30 * time.Second
		}
		time.Sleep(wait)
	}
	return nil, lastErr
}

// send issues one request with no redirect following, so do() controls it.
type response struct {
	status     int
	location   string
	retryAfter string
	Body       io.ReadCloser
}

func (a *App) send(method, url string, payload []byte) (*response, error) {
	var rdr io.Reader
	if len(payload) > 0 {
		rdr = bytes.NewReader(payload)
	}
	req, err := http.NewRequest(method, url, rdr)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+a.key)
	req.Header.Set("Accept", "application/json")
	if len(payload) > 0 {
		req.Header.Set("Content-Type", "application/json")
	}
	client := *a.client
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("%s %s: %w", method, url, err)
	}
	return &response{
		status:     resp.StatusCode,
		location:   resp.Header.Get("Location"),
		retryAfter: resp.Header.Get("Retry-After"),
		Body:       resp.Body,
	}, nil
}

func hostOf(base string) string {
	s := strings.TrimPrefix(strings.TrimPrefix(base, "https://"), "http://")
	if i := strings.IndexByte(s, '/'); i >= 0 {
		return s[:i]
	}
	return s
}

var _ = hostOf

func apiError(method, path string, status int, raw []byte) error {
	var e struct {
		Error  any    `json:"error"`
		Msg    string `json:"msg"`
		Detail string `json:"detail"`
	}
	msg := ""
	if json.Unmarshal(raw, &e) == nil {
		switch {
		case e.Msg != "" && e.Error != nil:
			msg = fmt.Sprintf("%v: %s", e.Error, e.Msg)
		case e.Msg != "":
			msg = e.Msg
		case e.Detail != "":
			msg = e.Detail
		case e.Error != nil:
			msg = fmt.Sprintf("%v", e.Error)
		}
	}
	if msg == "" {
		msg = truncate(strings.TrimSpace(string(raw)), 300)
	}
	if msg == "" {
		msg = http.StatusText(status)
	}
	return fmt.Errorf("%s %s -> HTTP %d: %s", method, path, status, msg)
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "..."
}

func maskKey(k string) string {
	if len(k) <= 8 {
		return "***"
	}
	return k[:4] + "..." + k[len(k)-4:]
}

// getJSON performs the request and decodes the body into v.
func (a *App) getJSON(method, path string, body any, v any) ([]byte, error) {
	raw, err := a.do(method, path, body)
	if err != nil || raw == nil {
		return raw, err
	}
	if err := json.Unmarshal(raw, v); err != nil {
		return raw, fmt.Errorf("%s %s: decode response: %w", method, path, err)
	}
	return raw, nil
}

// ---------- output ----------

func (a *App) emit(raw []byte, headers []string, rows [][]string, v any) error {
	if a.gl.dryRun {
		return nil
	}
	if a.gl.raw {
		if len(raw) > 0 {
			fmt.Println(string(bytes.TrimSpace(raw)))
		}
		return nil
	}
	if a.table && headers != nil {
		printTable(headers, rows)
		return nil
	}
	return printJSON(v)
}

func printJSON(v any) error {
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	enc.SetEscapeHTML(false)
	return enc.Encode(v)
}

func printTable(headers []string, rows [][]string) {
	w := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
	fmt.Fprintln(w, strings.Join(headers, "\t"))
	for _, r := range rows {
		fmt.Fprintln(w, strings.Join(r, "\t"))
	}
	w.Flush()
}

func fnum(f float64, dec int) string {
	return strconv.FormatFloat(f, 'f', dec, 64)
}

func itoa(i int64) string { return strconv.FormatInt(i, 10) }

// ---------- config file ----------

type config struct {
	APIKey string `json:"api_key"`
}

func configPath() string {
	dir, err := os.UserConfigDir()
	if err != nil {
		home, _ := os.UserHomeDir()
		return filepath.Join(home, ".config", "vastai-cli", "config.json")
	}
	return filepath.Join(dir, "vastai-cli", "config.json")
}

func readConfigKey() string {
	b, err := os.ReadFile(configPath())
	if err != nil {
		return ""
	}
	var c config
	if json.Unmarshal(b, &c) != nil {
		return ""
	}
	return strings.TrimSpace(c.APIKey)
}

// readLegacyKey reads the official vastai CLI key file, so both tools can
// share one credential.
func readLegacyKey() string {
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	b, err := os.ReadFile(filepath.Join(home, ".vast_api_key"))
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(b))
}

func writeConfigKey(key string) error {
	p := configPath()
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		return err
	}
	b, _ := json.MarshalIndent(config{APIKey: key}, "", "  ")
	return os.WriteFile(p, append(b, '\n'), 0o600)
}

func cmdAuth(g *globals, args []string) error {
	if len(args) == 0 {
		return usageErr("usage: vastai-cli auth set <api_key>")
	}
	switch args[0] {
	case "set":
		fs := flag.NewFlagSet("auth set", flag.ContinueOnError)
		g.register(fs)
		if err := parseAll(fs, args[1:]); err != nil {
			return err
		}
		if fs.NArg() != 1 {
			return usageErr("usage: vastai-cli auth set <api_key>")
		}
		key := strings.TrimSpace(fs.Arg(0))
		if key == "" {
			return usageErr("empty api key")
		}
		if err := writeConfigKey(key); err != nil {
			return err
		}
		fmt.Fprintf(os.Stderr, "stored API key in %s\n", configPath())
		return nil
	case "show":
		fs := flag.NewFlagSet("auth show", flag.ContinueOnError)
		g.register(fs)
		if err := parseAll(fs, args[1:]); err != nil {
			return err
		}
		a, err := newApp(g)
		if err != nil {
			return err
		}
		return printJSON(map[string]any{
			"api_key":    maskKey(a.key),
			"configured": a.key != "",
			"config":     configPath(),
			"base_url":   a.base,
		})
	default:
		return usageErr("usage: vastai-cli auth set|show <api_key>")
	}
}
