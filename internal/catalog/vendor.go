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
			{Name: "adapter", Kind: ArgString, Required: true, Help: "the adapter: openai, anthropic, or another registered adapter"},
			{Name: "base-url", Kind: ArgString, Required: true, Help: "the vendor's API base URL"},
			{Name: "key-header", Kind: ArgString, Help: "the header that carries the vendor key; default: the adapter's own, Authorization: Bearer <key> for openai, x-api-key: <key> for anthropic"},
			{Name: "max-tokens-field", Kind: ArgString, Help: "max_completion_tokens for a vendor that refuses max_tokens"},
			{Name: "header", Kind: ArgList, Help: "an extra header to send, Name=Value; repeat for more; never the vendor key"},
			{Name: "auth", Kind: ArgString, Help: "how requests are signed: header (default), aws_sigv4 or google_service_account"},
			{Name: "platform", Kind: ArgString, Help: "ai_studio or vertex, for the gemini and anthropic adapters"},
			{Name: "region", Kind: ArgString, Help: "the AWS or Google region"},
			{Name: "service", Kind: ArgString, Help: "aws_sigv4 only: the AWS service; default bedrock"},
			{Name: "project", Kind: ArgString, Help: "vertex only: the Google project; default the service account's"},
			{Name: "query", Kind: ArgList, Help: "a query parameter sent on every request, name=value; repeat for more"},
			{Name: "dialect", Kind: ArgList, Help: "how an OpenAI-compatible host differs: thinking=..., stream_usage=... or cost_field=...; repeat for more"},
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
			// adapters: auth, where requests go, and the dialect. The server checks the values.
			spec.Auth, spec.Platform, spec.Region = v.String("auth"), v.String("platform"), v.String("region")
			spec.Service, spec.Project = v.String("service"), v.String("project")
			for _, q := range v.List("query") {
				k, val, ok := strings.Cut(q, "=")
				if !ok || k == "" {
					return Request{}, fmt.Errorf("--query %q: want name=value", q)
				}
				if spec.Query == nil {
					spec.Query = map[string]string{}
				}
				spec.Query[k] = val
			}
			for _, d := range v.List("dialect") {
				if spec.Dialect == nil {
					spec.Dialect = &core.Dialect{}
				}
				k, val, ok := strings.Cut(d, "=")
				if !ok {
					k = "" // a key with no = is refused
				}
				switch k {
				case "thinking":
					spec.Dialect.Thinking = val
				case "stream_usage":
					spec.Dialect.StreamUsage = val
				case "cost_field":
					spec.Dialect.CostField = val
				default:
					return Request{}, fmt.Errorf("--dialect %q: want thinking=, stream_usage= or cost_field=", d)
				}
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
