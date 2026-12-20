package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"net/url"
	"os"
)

func urlEncode(s string) string { return url.QueryEscape(s) }

// cmdRaw calls any endpoint with an explicit method and path, for API surface
// this CLI does not wrap yet.
func cmdRaw(g *globals, args []string) error {
	fs := flag.NewFlagSet("raw", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	data := fs.String("data", "", "JSON request body (or @file)")
	g.register(fs)
	if err := parseAll(fs, args); err != nil {
		return err
	}
	if fs.NArg() < 2 {
		return usageErr("usage: vastai-cli raw <METHOD> <path> [--data JSON]")
	}
	method := fs.Arg(0)
	path := fs.Arg(1)
	if path[0] != '/' {
		return usageErr("path must start with / (e.g. /api/v0/users/current)")
	}
	var body any
	if *data != "" {
		rawData := *data
		if len(rawData) > 0 && rawData[0] == '@' {
			b, err := os.ReadFile(rawData[1:])
			if err != nil {
				return err
			}
			rawData = string(b)
		}
		if err := json.Unmarshal([]byte(rawData), &body); err != nil {
			return usageErr("--data is not valid JSON: %v", err)
		}
	}
	a, err := newApp(g)
	if err != nil {
		return err
	}
	raw, err := a.do(method, path, body)
	if err != nil {
		return err
	}
	if raw == nil {
		return nil // dry run
	}
	if a.gl.raw {
		fmt.Println(string(raw))
		return nil
	}
	var v any
	if err := json.Unmarshal(raw, &v); err != nil {
		fmt.Println(string(raw))
		return nil
	}
	return printJSON(v)
}
