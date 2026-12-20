package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"time"
)

// instance is the subset of an instance record that agents use.
type instance struct {
	ID            int64   `json:"id"`
	ActualStatus  string  `json:"actual_status"`
	CurState      string  `json:"cur_state"`
	IntendedState string  `json:"intended_status"`
	NextState     string  `json:"next_state"`
	Label         string  `json:"label"`
	Image         string  `json:"image_uuid"`
	StatusMsg     string  `json:"status_msg"`
	SSHHost       string  `json:"ssh_host"`
	SSHPort       int     `json:"ssh_port"`
	PublicIP      string  `json:"public_ipaddr"`
	GPUName       string  `json:"gpu_name"`
	NumGPUs       int     `json:"num_gpus"`
	DPHTotal      float64 `json:"dph_total"`
	Geolocation   string  `json:"geolocation"`
	MachineID     int64   `json:"machine_id"`
	StartDate     float64 `json:"start_date"`
	Duration      float64 `json:"duration"`
	GPUUtil       float64 `json:"gpu_util"`
	CPUUtil       float64 `json:"cpu_util"`
	DiskUtil      float64 `json:"disk_util"`
	JupyterToken  string  `json:"jupyter_token"`
	Verification  string  `json:"verification"`
	TemplateName  string  `json:"template_name"`
	ImageRuntype  string  `json:"image_runtype"`
	IsBid         bool    `json:"is_bid"`
	GPUVRAM       float64 `json:"gpu_ram"`
	CPUCores      int     `json:"cpu_cores"`
	Ports         map[string][]struct {
		HostIP   string `json:"HostIp"`
		HostPort string `json:"HostPort"`
	} `json:"ports"`
}

// terminalStates never progress to running on their own.
var terminalStates = map[string]bool{"exited": true, "unknown": true, "offline": true}
var failedCreateStates = map[string]bool{"exited": true, "error": true, "created": true}

func cmdInstances(g *globals, args []string) error {
	if len(args) == 0 {
		return usageErr("usage: vastai-cli instances list|get|create|start|stop|label|reboot|destroy|wait|ssh|exec|logs")
	}
	sub := args[0]
	rest := args[1:]
	switch sub {
	case "list", "ls":
		return instList(g, rest)
	case "get", "show":
		return instGet(g, rest)
	case "create", "rent":
		return instCreate(g, rest)
	case "start":
		return instState(g, rest, "start", "running")
	case "stop":
		return instState(g, rest, "stop", "stopped")
	case "label":
		return instLabel(g, rest)
	case "reboot":
		return instSimple(g, rest, "reboot", func(id string) (string, any) {
			return "PUT", "/api/v0/instances/reboot/" + id
		})
	case "destroy", "rm":
		return instSimple(g, rest, "destroy", func(id string) (string, any) {
			return "DELETE", "/api/v0/instances/" + id
		})
	case "wait":
		return instWait(g, rest)
	case "ssh":
		return instSSH(g, rest)
	case "exec":
		return instExec(g, rest)
	case "logs":
		return instLogs(g, rest)
	default:
		return usageErr("unknown instances subcommand %q", sub)
	}
}

func instList(g *globals, args []string) error {
	fs := flag.NewFlagSet("instances list", flag.ContinueOnError)
	g.register(fs)
	status := fs.String("status", "", "filter by actual_status (e.g. running)")
	label := fs.String("label", "", "filter by label")
	jsonOrder := fs.String("order-by", `[{"col":"id","dir":"desc"}]`, "order_by JSON")
	maxPages := fs.Int("pages", 4, "max pages of 25 to fetch")
	if err := parseAll(fs, args); err != nil {
		return err
	}
	a, err := newApp(g)
	if err != nil {
		return err
	}
	var all []instance
	var rawLast []byte
	token := ""
	seen := map[int64]bool{}
	for page := 0; page < *maxPages; page++ {
		q := fmt.Sprintf("/api/v1/instances?limit=25&order_by=%s", urlEncode(*jsonOrder))
		if token != "" {
			q += "&after_token=" + urlEncode(token)
		}
		filters := map[string]any{}
		if *status != "" {
			filters["actual_status"] = map[string]any{"eq": *status}
		}
		if *label != "" {
			filters["label"] = map[string]any{"eq": *label}
		}
		if len(filters) > 0 {
			b, _ := json.Marshal(filters)
			q += "&select_filters=" + urlEncode(string(b))
		}
		var out struct {
			Instances  []instance `json:"instances"`
			NextToken  *string    `json:"next_token"`
			TotalCount int        `json:"total_instances"`
		}
		raw, err := a.getJSON("GET", q, nil, &out)
		if err != nil {
			return err
		}
		rawLast = raw
		for _, in := range out.Instances {
			if !seen[in.ID] {
				seen[in.ID] = true
				all = append(all, in)
			}
		}
		if out.NextToken == nil || *out.NextToken == "" {
			break
		}
		token = *out.NextToken
	}
	rows := make([][]string, 0, len(all))
	for _, in := range all {
		rows = append(rows, []string{
			itoa(in.ID), in.ActualStatus, in.GPUName, strconv.Itoa(in.NumGPUs),
			fnum(in.DPHTotal, 3), in.Label, in.SSHHost, strconv.Itoa(in.SSHPort),
		})
	}
	headers := []string{"ID", "STATUS", "GPU", "N", "$/HR", "LABEL", "SSH_HOST", "SSH_PORT"}
	if len(all) == 0 {
		return a.emit(rawLast, headers, rows, []instance{})
	}
	return a.emit(rawLast, headers, rows, all)
}

func instGet(g *globals, args []string) error {
	fs := flag.NewFlagSet("instances get", flag.ContinueOnError)
	g.register(fs)
	if err := parseAll(fs, args); err != nil {
		return err
	}
	if fs.NArg() != 1 {
		return usageErr("usage: vastai-cli instances get <id>")
	}
	a, err := newApp(g)
	if err != nil {
		return err
	}
	var out struct {
		Instances instance `json:"instances"`
	}
	raw, err := a.getJSON("GET", "/api/v0/instances/"+fs.Arg(0), nil, &out)
	if err != nil {
		return err
	}
	return a.emit(raw, nil, nil, out.Instances)
}

func instCreate(g *globals, args []string) error {
	fs := flag.NewFlagSet("instances create", flag.ContinueOnError)
	g.register(fs)
	offerID := fs.String("offer", "", "offer id from 'offers search' (required unless --offer-file)")
	offerFile := fs.String("offer-file", "", "read the create body from a JSON file")
	image := fs.String("image", "vastai/base-image:@vastai-automatic-tag", "docker image (ignored with --template)")
	template := fs.String("template", "", "template hash id to base the instance on")
	label := fs.String("label", "", "instance label")
	disk := fs.Float64("disk", 20, "disk size in GB")
	runtype := fs.String("runtype", "ssh_direct", "ssh|ssh_proxy|ssh_direct|jupyter|jupyter_direct|args")
	price := fs.Float64("price", 0, "bid price $/hr (interruptible only)")
	onstart := fs.String("onstart", "", "shell commands to run on start (max 4048 chars)")
	env := fs.String("env", "", "docker flags, e.g. '-e HF_TOKEN=xxx -p 8000:8000'")
	targetState := fs.String("target-state", "running", "running|stopped")
	vm := fs.Bool("vm", false, "create a VM instance")
	jupyterLab := fs.Bool("jupyter-lab", false, "use JupyterLab")
	envFile := fs.String("env-file", "", "read env flags from a file")
	wait := fs.Bool("wait", false, "poll until the instance is running")
	waitFor := fs.Duration("wait-timeout", 10*time.Minute, "wait timeout with --wait")
	if err := parseAll(fs, args); err != nil {
		return err
	}
	if *offerID == "" && *offerFile == "" {
		return usageErr("usage: vastai-cli instances create --offer <offer_id> [flags]")
	}
	a, err := newApp(g)
	if err != nil {
		return err
	}
	body := map[string]any{
		"disk":           *disk,
		"runtype":        *runtype,
		"target_state":   *targetState,
		"cancel_unavail": false,
	}
	if *template != "" {
		body["template_hash_id"] = *template
		if *image != "" {
			body["image"] = *image
		}
	} else {
		body["image"] = *image
	}
	if *label != "" {
		body["label"] = *label
	}
	if *price > 0 {
		body["price"] = *price
	}
	if *onstart != "" {
		if len(*onstart) > 4048 {
			return usageErr("--onstart is longer than the 4048 character API limit")
		}
		body["onstart"] = *onstart
	}
	if *env != "" {
		body["env"] = *env
	}
	if *envFile != "" {
		b, err := os.ReadFile(*envFile)
		if err != nil {
			return fmt.Errorf("read env file: %w", err)
		}
		if *env != "" {
			body["env"] = *env + " " + strings.TrimSpace(string(b))
		} else {
			body["env"] = strings.TrimSpace(string(b))
		}
	}
	if *vm {
		body["vm"] = true
	}
	if *jupyterLab {
		body["use_jupyter_lab"] = true
	}
	if *offerFile != "" {
		b, err := os.ReadFile(*offerFile)
		if err != nil {
			return fmt.Errorf("read offer file: %w", err)
		}
		var fromFile map[string]any
		if err := json.Unmarshal(b, &fromFile); err != nil {
			return fmt.Errorf("parse offer file: %w", err)
		}
		for k, v := range fromFile {
			body[k] = v
		}
	}
	if *offerID == "" {
		v, ok := body["offer_id"]
		if !ok {
			return usageErr("--offer is required (or include offer_id in --offer-file)")
		}
		*offerID = fmt.Sprint(v)
		delete(body, "offer_id")
	}
	if _, err := strconv.ParseInt(*offerID, 10, 64); err != nil {
		return usageErr("offer id must be numeric, got %q", *offerID)
	}

	var out map[string]any
	raw, err := a.getJSON("PUT", "/api/v0/asks/"+*offerID, body, &out)
	if err != nil {
		return err
	}
	id := contractID(out)
	result := map[string]any{"instance_id": id, "response": out}
	if a.gl.dryRun {
		return nil
	}
	if !*wait || id == 0 {
		return a.emit(raw, nil, nil, result)
	}
	in, err := a.waitForStart(id, *waitFor, io.Discard)
	if err != nil {
		return err
	}
	result["instance"] = in
	return printJSON(result)
}

func contractID(out map[string]any) int64 {
	// The API returns new_contract, not id.
	for _, k := range []string{"new_contract", "id", "instance_id"} {
		if v, ok := out[k]; ok {
			switch t := v.(type) {
			case float64:
				return int64(t)
			case string:
				n, _ := strconv.ParseInt(t, 10, 64)
				return n
			}
		}
	}
	return 0
}

func instState(g *globals, args []string, _ string, state string) error {
	fs := flag.NewFlagSet("instances state", flag.ContinueOnError)
	g.register(fs)
	if err := parseAll(fs, args); err != nil {
		return err
	}
	if fs.NArg() != 1 {
		return usageErr("usage: vastai-cli instances stop|start <id>")
	}
	a, err := newApp(g)
	if err != nil {
		return err
	}
	var out map[string]any
	raw, err := a.getJSON("PUT", "/api/v0/instances/"+fs.Arg(0), map[string]string{"state": state}, &out)
	if err != nil {
		return err
	}
	return a.emit(raw, nil, nil, out)
}

func instLabel(g *globals, args []string) error {
	fs := flag.NewFlagSet("instances label", flag.ContinueOnError)
	g.register(fs)
	if err := parseAll(fs, args); err != nil {
		return err
	}
	if fs.NArg() < 2 {
		return usageErr("usage: vastai-cli instances label <id> <text>")
	}
	text := strings.Join(fs.Args()[1:], " ")
	if len(text) > 1024 {
		return usageErr("label longer than the 1024 character API limit")
	}
	a, err := newApp(g)
	if err != nil {
		return err
	}
	var out map[string]any
	raw, err := a.getJSON("PUT", "/api/v0/instances/"+fs.Arg(0), map[string]string{"label": text}, &out)
	if err != nil {
		return err
	}
	return a.emit(raw, nil, nil, out)
}

func instSimple(g *globals, args []string, _ string, build func(string) (string, any)) error {
	fs := flag.NewFlagSet("instances action", flag.ContinueOnError)
	g.register(fs)
	if err := parseAll(fs, args); err != nil {
		return err
	}
	if fs.NArg() != 1 {
		return usageErr("usage: vastai-cli instances <action> <id>")
	}
	a, err := newApp(g)
	if err != nil {
		return err
	}
	method, path := build(fs.Arg(0))
	var out map[string]any
	raw, err := a.getJSON(method, path.(string), nil, &out)
	if err != nil {
		return err
	}
	return a.emit(raw, nil, nil, out)
}

func instWait(g *globals, args []string) error {
	fs := flag.NewFlagSet("instances wait", flag.ContinueOnError)
	g.register(fs)
	timeout := fs.Duration("wait-timeout", 10*time.Minute, "give up after this long")
	interval := fs.Duration("interval", 5*time.Second, "poll interval")
	if err := parseAll(fs, args); err != nil {
		return err
	}
	if fs.NArg() != 1 {
		return usageErr("usage: vastai-cli instances wait <id>")
	}
	a, err := newApp(g)
	if err != nil {
		return err
	}
	id, err := strconv.ParseInt(fs.Arg(0), 10, 64)
	if err != nil {
		return usageErr("instance id must be numeric")
	}
	in, err := a.waitForStart(id, *timeout, os.Stderr, *interval)
	if err != nil {
		return err
	}
	return printJSON(in)
}

// waitForStart polls GET /api/v0/instances/{id} until actual_status is
// running, and returns early on states that never recover.
func (a *App) waitForStart(id int64, timeout time.Duration, progress io.Writer, interval ...time.Duration) (instance, error) {
	if len(interval) == 0 {
		interval = []time.Duration{5 * time.Second}
	}
	deadline := time.Now().Add(timeout)
	var last instance
	var hint string
	for {
		var out struct {
			Instances instance `json:"instances"`
		}
		if _, err := a.getJSON("GET", "/api/v0/instances/"+itoa(id), nil, &out); err != nil {
			return last, err
		}
		last = out.Instances
		st := last.ActualStatus
		if progress != nil && progress != io.Discard {
			fmt.Fprintf(progress, "\r[%s] %s %s", itoa(id), orDash(st), strings.TrimSpace(last.StatusMsg))
		}
		switch {
		case st == "running":
			if progress != nil && progress != io.Discard {
				fmt.Fprintln(progress)
			}
			return last, nil
		case terminalStates[st] || st == "error":
			if hint == "" {
				hint = "instance reached a terminal state before running"
			}
			return last, fmt.Errorf("%s: actual_status=%s status_msg=%q - destroy it and retry", hint, st, strings.TrimSpace(last.StatusMsg))
		}
		if time.Now().After(deadline) {
			if progress != nil && progress != io.Discard {
				fmt.Fprintln(progress)
			}
			return last, fmt.Errorf("timeout waiting for instance %d to run (last actual_status=%s)", id, orDash(st))
		}
		time.Sleep(interval[0])
	}
}

func orDash(s string) string {
	if s == "" {
		return "-"
	}
	return s
}

func instSSH(g *globals, args []string) error {
	fs := flag.NewFlagSet("instances ssh", flag.ContinueOnError)
	g.register(fs)
	user := fs.String("user", "root", "ssh user")
	keyPath := fs.String("identity", "", "identity file for the printed command")
	printOnly := fs.Bool("print", false, "only print the command")
	if err := parseAll(fs, args); err != nil {
		return err
	}
	if fs.NArg() != 1 {
		return usageErr("usage: vastai-cli instances ssh <id>")
	}
	a, err := newApp(g)
	if err != nil {
		return err
	}
	var out struct {
		Instances instance `json:"instances"`
	}
	if _, err := a.getJSON("GET", "/api/v0/instances/"+fs.Arg(0), nil, &out); err != nil {
		return err
	}
	in := out.Instances
	if in.SSHHost == "" || in.SSHPort == 0 {
		return fmt.Errorf("instance %d has no ssh endpoint yet (actual_status=%s)", in.ID, orDash(in.ActualStatus))
	}
	cmd := []string{"ssh", "-p", strconv.Itoa(in.SSHPort)}
	if *keyPath != "" {
		cmd = append(cmd, "-i", *keyPath)
	}
	cmd = append(cmd, fmt.Sprintf("%s@%s", *user, in.SSHHost))
	if *printOnly || a.gl.dryRun || !isTTY() {
		return printJSON(map[string]any{
			"instance_id":   in.ID,
			"actual_status": in.ActualStatus,
			"ssh_host":      in.SSHHost,
			"ssh_port":      in.SSHPort,
			"command":       strings.Join(cmd, " "),
			"jupyter_token": in.JupyterToken,
			"ports":         in.Ports,
		})
	}
	fmt.Fprintln(os.Stderr, "running:", strings.Join(cmd, " "))
	c := exec.Command(cmd[0], cmd[1:]...)
	c.Stdin, c.Stdout, c.Stderr = os.Stdin, os.Stdout, os.Stderr
	return c.Run()
}

func isTTY() bool {
	fi, err := os.Stdout.Stat()
	if err != nil {
		return false
	}
	return fi.Mode()&os.ModeCharDevice != 0
}

func instExec(g *globals, args []string) error {
	fs := flag.NewFlagSet("instances exec", flag.ContinueOnError)
	g.register(fs)
	waitFor := fs.Duration("result-timeout", 90*time.Second, "how long to poll for the result file")
	if err := parseAll(fs, args); err != nil {
		return err
	}
	if fs.NArg() < 2 {
		return usageErr("usage: vastai-cli instances exec <id> <command...>")
	}
	cmdStr := strings.Join(fs.Args()[1:], " ")
	if a, err := newApp(g); err != nil {
		return err
	} else if a.gl.dryRun {
		if _, err := a.getJSON("PUT", "/api/v0/instances/command/"+fs.Arg(0), map[string]string{"command": cmdStr}, nil); err != nil {
			return err
		}
		return nil
	}
	if len(cmdStr) > 512 {
		return usageErr("command is longer than the 512 character API limit")
	}
	a, err := newApp(g)
	if err != nil {
		return err
	}
	var out struct {
		Success       bool   `json:"success"`
		ResultURL     string `json:"result_url"`
		WriteablePath string `json:"writeable_path"`
		Msg           string `json:"msg"`
	}
	raw, err := a.getJSON("PUT", "/api/v0/instances/command/"+fs.Arg(0), map[string]string{"command": cmdStr}, &out)
	if err != nil {
		if strings.Contains(err.Error(), "stopped instance") {
			return fmt.Errorf("instance is running: Vast only allows the exec endpoint on stopped instances, use 'instances ssh <id>' and run the command in the shell (%w)", err)
		}
		return err
	}
	if a.gl.dryRun {
		return nil
	}
	if out.ResultURL == "" {
		return a.emit(raw, nil, nil, out)
	}
	text, err := a.pollResult(out.ResultURL, *waitFor)
	if err != nil {
		return fmt.Errorf("fetch result %s: %w", out.ResultURL, err)
	}
	if a.gl.raw {
		fmt.Print(text)
		return nil
	}
	return printJSON(map[string]any{
		"success":        out.Success,
		"result_url":     out.ResultURL,
		"writeable_path": out.WriteablePath,
		"msg":            out.Msg,
		"output":         text,
	})
}

// pollResult fetches a result URL until it stops being a pending placeholder.
func (a *App) pollResult(url string, timeout time.Duration) (string, error) {
	deadline := time.Now().Add(timeout)
	for {
		req, err := http.NewRequest("GET", url, nil)
		if err != nil {
			return "", err
		}
		resp, err := a.client.Do(req)
		if err == nil {
			b, readErr := io.ReadAll(resp.Body)
			resp.Body.Close()
			if readErr == nil && resp.StatusCode == http.StatusOK {
				body := string(b)
				if !strings.Contains(body, "<Code>NoSuchKey</Code>") && !strings.Contains(body, "AccessDenied") {
					return body, nil
				}
			}
		}
		if time.Now().After(deadline) {
			return "", errors.New("timed out waiting for the command result to be uploaded")
		}
		time.Sleep(3 * time.Second)
	}
}

func instLogs(g *globals, args []string) error {
	fs := flag.NewFlagSet("instances logs", flag.ContinueOnError)
	g.register(fs)
	tail := fs.String("tail", "1000", "max lines printed, taken from the end of the (filtered) log")
	filter := fs.String("filter", "", "grep filter, applied server-side to the whole log")
	daemon := fs.Bool("daemon", false, "fetch daemon system logs instead of container logs")
	printURL := fs.Bool("url", false, "print the result URL instead of the log body")
	waitFor := fs.Duration("result-timeout", 90*time.Second, "how long to poll for the log file")
	if err := parseAll(fs, args); err != nil {
		return err
	}
	if fs.NArg() != 1 {
		return usageErr("usage: vastai-cli instances logs <id>")
	}
	a, err := newApp(g)
	if err != nil {
		return err
	}
	requestTail := *tail
	if *filter != "" {
		// The API greps the whole log but then truncates to `tail`, so a small
		// tail silently hides matches. Ask for everything and truncate here.
		requestTail = "20000"
	}
	if n, err := strconv.Atoi(requestTail); err != nil || n < 1 || n > 20000 {
		// Out of range values are rejected with a 400 rather than clamped.
		return usageErr("--tail must be 1-20000 (the API's ceiling), got %q", requestTail)
	}
	body := map[string]string{"tail": requestTail}
	if *filter != "" {
		body["filter"] = *filter
	}
	if *daemon {
		body["daemon_logs"] = "true"
	}
	var out map[string]any
	raw, err := a.getJSON("PUT", "/api/v0/instances/request_logs/"+fs.Arg(0), body, &out)
	if err != nil {
		return err
	}
	if a.gl.dryRun {
		return nil
	}
	url, _ := out["result_url"].(string)
	if url == "" || *printURL {
		return a.emit(raw, nil, nil, out)
	}
	text, err := a.pollResult(url, *waitFor)
	if err != nil {
		return fmt.Errorf("fetch logs %s: %w", url, err)
	}
	fmt.Print(lastLines(text, *tail))
	return nil
}

// lastLines keeps the final n lines of text, so --tail means "the last n
// matching lines" even when --filter ran server-side over the whole log.
func lastLines(text string, n string) string {
	count, err := strconv.Atoi(n)
	if err != nil || count <= 0 {
		return text
	}
	lines := strings.Split(strings.TrimRight(text, "\n"), "\n")
	if len(lines) > count {
		lines = lines[len(lines)-count:]
	}
	out := strings.Join(lines, "\n")
	if out == "" {
		return out
	}
	return out + "\n"
}
