// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package catalog

import (
	"encoding/json"
	"fmt"
	"io"
	"net/url"
	"strings"

	"github.com/Ken-Technology/bobr/internal/core"
)

func init() {
	register(Command{
		Path:    []string{"vendor", "add"},
		Summary: "Add a vendor: a company that serves models through an adapter",
		Args: []Arg{
			{Name: "name", Kind: ArgString, Positional: true, Required: true, Help: "vendor name, like fake-a"},
			{Name: "adapter", Kind: ArgString, Required: true, Help: "openai or anthropic"},
			{Name: "base-url", Kind: ArgString, Required: true, Help: "the vendor's API base URL"},
			{Name: "key-header", Kind: ArgString, Help: "the header that carries the vendor key; default: the adapter's own, Authorization: Bearer <key> for openai, x-api-key: <key> for anthropic"},
			{Name: "max-tokens-field", Kind: ArgString, Help: "max_completion_tokens for a vendor that refuses max_tokens"},
			{Name: "header", Kind: ArgList, Help: "an extra header to send, Name=Value; repeat for more; never the vendor key"},
		},
		Write: true,
		Build: func(v Values) (Request, error) {
			spec := core.VendorSpec{Adapter: v.String("adapter"), BaseURL: v.String("base-url"), KeyRef: v.String("name"),
				KeyHeader: v.String("key-header"), MaxTokensField: v.String("max-tokens-field")}
			for _, h := range v.List("header") {
				k, val, ok := strings.Cut(h, "=")
				if !ok || k == "" {
					return Request{}, fmt.Errorf("--header %q: want Name=Value", h)
				}
				if spec.Headers == nil {
					spec.Headers = map[string]string{}
				}
				spec.Headers[k] = val
			}
			return putObject(core.KindVendor, v.String("name"), spec, true), nil
		},
		Print: printWrite,
	})
	register(Command{
		Path:    []string{"vendor", "key", "set"},
		Summary: "Store a vendor's API key, encrypted; it is never shown again",
		Args: []Arg{
			{Name: "vendor", Kind: ArgString, Positional: true, Required: true, Help: "vendor name"},
			{Name: "value", Kind: ArgString, Required: true, Stdin: true, Help: "the key; prefer - to read it from standard input, so it stays out of shell history and the process list"},
		},
		Write: true, // audited: X-Bobr-Reason defaults to "bobr vendor key set <vendor>"
		// A key typed to an agent over MCP would sit in its transcript and its vendor's logs; the CLI reads it from stdin.
		CLIOnly: true,
		Build: func(v Values) (Request, error) {
			return Request{Method: "PUT", Path: "/admin/v1/secrets/" + url.PathEscape(v.String("vendor")),
				Body: map[string]string{"value": v.String("value")}}, nil
		},
		// The answer is 204 with no body, or on a dry run 200 {"change": ...}.
		Print: func(w io.Writer, body []byte) error {
			if len(body) == 0 {
				_, err := fmt.Fprintln(w, "key stored")
				return err
			}
			var ans struct {
				Change core.Change `json:"change"`
			}
			if err := json.Unmarshal(body, &ans); err != nil {
				return err
			}
			_, err := fmt.Fprintf(w, "dry run: secret %s would be version %d; nothing was written\n", ans.Change.Name, ans.Change.Version)
			return err
		},
	})
}
