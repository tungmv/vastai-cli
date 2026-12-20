package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"strings"
)

// GET /api/v0/users/current
type user struct {
	ID      int64   `json:"id"`
	KeyID   int64   `json:"key_id"`
	Email   string  `json:"email"`
	Balance float64 `json:"balance"`
	SSHKey  string  `json:"ssh_key"`
}

func cmdMe(g *globals, args []string) error {
	fs := flag.NewFlagSet("me", flag.ContinueOnError)
	g.register(fs)
	if err := parseAll(fs, args); err != nil {
		return err
	}
	a, err := newApp(g)
	if err != nil {
		return err
	}
	var out map[string]any
	raw, err := a.getJSON("GET", "/api/v0/users/current", nil, &out)
	if err != nil {
		return err
	}
	rows := [][]string{{
		fmt.Sprint(out["id"]),
		fmt.Sprint(out["email"]),
		fnum(toFloat(out["balance"]), 2),
		fmt.Sprint(out["ssh_key"]),
	}}
	return a.emit(raw, []string{"ID", "EMAIL", "BALANCE", "SSH_KEY"}, rows, out)
}

func toFloat(v any) float64 {
	switch t := v.(type) {
	case float64:
		return t
	case json.Number:
		f, _ := t.Float64()
		return f
	case string:
		f, _ := parseFloat(t)
		return f
	}
	return 0
}

func parseFloat(s string) (float64, error) {
	var f float64
	_, err := fmt.Sscan(s, &f)
	return f, err
}

// sshKey is one entry of GET /api/v0/ssh.
type sshKey struct {
	ID        int64   `json:"id"`
	UserID    int64   `json:"user_id"`
	PublicKey string  `json:"public_key"`
	CreatedAt float64 `json:"created_at"`
}

func cmdKeys(g *globals, args []string) error {
	if len(args) == 0 {
		return usageErr("usage: vastai-cli keys list|add|delete")
	}
	fs := flag.NewFlagSet("keys "+args[0], flag.ContinueOnError)
	g.register(fs)
	if err := parseAll(fs, args[1:]); err != nil {
		return err
	}
	a, err := newApp(g)
	if err != nil {
		return err
	}
	switch args[0] {
	case "list", "ls":
		// The endpoint answers a bare array; tolerate an envelope too.
		raw, err := a.do("GET", "/api/v0/ssh", nil)
		if err != nil {
			return err
		}
		if raw == nil {
			return nil
		}
		var arr []sshKey
		var env struct {
			SSHKeys []sshKey `json:"ssh_keys"`
		}
		switch {
		case json.Unmarshal(raw, &arr) == nil:
		case json.Unmarshal(raw, &env) == nil:
			arr = env.SSHKeys
		default:
			return fmt.Errorf("GET /api/v0/ssh: unexpected response shape")
		}
		rows := make([][]string, 0, len(arr))
		for _, k := range arr {
			rows = append(rows, []string{itoa(k.ID), truncate(k.PublicKey, 60), shortPub(k.PublicKey)})
		}
		return a.emit(raw, []string{"ID", "PUBLIC_KEY", "COMMENT"}, rows, arr)

	case "add":
		if fs.NArg() < 1 {
			return usageErr("usage: vastai-cli keys add <pubkey|@file>")
		}
		pub, err := loadKeyArg(fs.Arg(0))
		if err != nil {
			return err
		}
		var out map[string]any
		raw, err := a.getJSON("POST", "/api/v0/ssh", map[string]string{"ssh_key": pub}, &out)
		if err != nil {
			return err
		}
		return a.emit(raw, nil, nil, out)

	case "delete", "rm":
		if fs.NArg() != 1 {
			return usageErr("usage: vastai-cli keys delete <key_id>")
		}
		var out map[string]any
		raw, err := a.getJSON("DELETE", "/api/v0/ssh/"+fs.Arg(0), nil, &out)
		if err != nil {
			return err
		}
		return a.emit(raw, nil, nil, out)

	default:
		return usageErr("usage: vastai-cli keys list|add|delete")
	}
}

// shortPub returns the trailing comment of an SSH public key, which is the
// only human-meaningful part of it.
func shortPub(k string) string {
	if i := strings.LastIndexByte(k, ' '); i >= 0 && i < len(k)-1 {
		return k[i+1:]
	}
	return ""
}

// loadKeyArg accepts a literal public key, "@path", "~/path", or a path.
func loadKeyArg(s string) (string, error) {
	path := strings.TrimPrefix(s, "@")
	if strings.HasPrefix(path, "~") {
		home, _ := os.UserHomeDir()
		path = strings.Replace(path, "~", home, 1)
	}
	if strings.HasPrefix(path, "ssh-") || strings.HasPrefix(path, "ecdsa-") || strings.HasPrefix(path, "sk-") {
		return strings.TrimSpace(s), nil
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return "", fmt.Errorf("read public key %q: %w", path, err)
	}
	return strings.TrimSpace(string(b)), nil
}
