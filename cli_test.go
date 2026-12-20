package main

import (
	"flag"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestNormalizeGPU(t *testing.T) {
	cases := map[string]string{
		"RTX_4090":      "RTX 4090",
		"A100_SXM4":     "A100 SXM4",
		"RTX 4090":      "RTX 4090",
		"H100":          "H100",
		"RTX_4090,A100": "RTX 4090,A100", // commas are split before normalising
	}
	for in, want := range cases {
		if got := normalizeGPU(in); got != want {
			t.Errorf("normalizeGPU(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestContractID(t *testing.T) {
	if got := contractID(map[string]any{"new_contract": float64(42), "id": float64(7)}); got != 42 {
		t.Errorf("contractID prefers new_contract, got %d", got)
	}
	if got := contractID(map[string]any{"new_contract": "43"}); got != 43 {
		t.Errorf("contractID should parse strings, got %d", got)
	}
	if got := contractID(map[string]any{}); got != 0 {
		t.Errorf("contractID of empty map = %d, want 0", got)
	}
}

func TestParseAllFlagsAfterPositionals(t *testing.T) {
	fs := flag.NewFlagSet("t", flag.ContinueOnError)
	wait := fs.Bool("print", false, "")
	n := fs.Int("n", 1, "")
	if err := parseAll(fs, []string{"123", "--print", "--n", "5"}); err != nil {
		t.Fatal(err)
	}
	if fs.NArg() != 1 || fs.Arg(0) != "123" || !*wait || *n != 5 {
		t.Fatalf("args=%v print=%v n=%v", fs.Args(), *wait, *n)
	}
	// A bool flag must not swallow the positional that follows it.
	fs = flag.NewFlagSet("t2", flag.ContinueOnError)
	b := fs.Bool("dry-run", false, "")
	if err := parseAll(fs, []string{"--dry-run", "12"}); err != nil {
		t.Fatal(err)
	}
	if !*b || fs.NArg() != 1 || fs.Arg(0) != "12" {
		t.Fatalf("args=%v dry=%v", fs.Args(), *b)
	}
}

// TestRedirectKeepsMethodAndAuth covers the API's habit of answering
// /api/v0/ssh with a 301 to /api/v0/ssh/.
func TestRedirectKeepsMethodAndAuth(t *testing.T) {
	var gotAuth, gotMethod, gotPath string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v0/ssh" {
			http.Redirect(w, r, "/api/v0/ssh/", http.StatusMovedPermanently)
			return
		}
		gotAuth, gotMethod, gotPath = r.Header.Get("Authorization"), r.Method, r.URL.Path
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(`[{"id":1,"public_key":"ssh-ed25519 AAAA c"}]`))
	}))
	defer srv.Close()

	app := &App{
		gl:     &globals{},
		key:    "secret",
		base:   srv.URL,
		client: srv.Client(),
	}
	raw, err := app.do("DELETE", "/api/v0/ssh", nil)
	if err != nil {
		t.Fatal(err)
	}
	if gotPath != "/api/v0/ssh/" || gotMethod != "DELETE" {
		t.Errorf("redirect replayed as %s %s, want DELETE /api/v0/ssh/", gotMethod, gotPath)
	}
	if gotAuth != "Bearer secret" {
		t.Errorf("auth header lost on redirect: %q", gotAuth)
	}
	if !strings.Contains(string(raw), "ssh-ed25519") {
		t.Errorf("unexpected body %q", raw)
	}
}

func TestAPIOffHostRedirectRefused(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "https://evil.example/steal", http.StatusFound)
	}))
	defer srv.Close()
	app := &App{gl: &globals{}, key: "secret", base: srv.URL, client: srv.Client()}
	if _, err := app.do("GET", "/api/v0/ssh", nil); err == nil || !strings.Contains(err.Error(), "refusing") {
		t.Fatalf("expected off-host redirect to be refused, got %v", err)
	}
}

func TestLastLines(t *testing.T) {
	text := "a\nb\nc\nd\n"
	if got := lastLines(text, "2"); got != "c\nd\n" {
		t.Errorf("lastLines 2 = %q", got)
	}
	if got := lastLines(text, "10"); got != text {
		t.Errorf("lastLines larger than input = %q", got)
	}
	if got := lastLines(text, "0"); got != text {
		t.Errorf("lastLines 0 should not truncate, got %q", got)
	}
	if got := lastLines(text, "nope"); got != text {
		t.Errorf("lastLines non-numeric should not truncate, got %q", got)
	}
	if got := lastLines("", "3"); got != "" {
		t.Errorf("lastLines empty = %q", got)
	}
}
