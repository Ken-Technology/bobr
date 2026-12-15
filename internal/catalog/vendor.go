// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package catalog

import (
	"net/url"

	"github.com/Ken-Technology/bobr/internal/core"
)

func init() {
	register(Command{
		Path:    []string{"vendor", "add"},
		Summary: "Add a vendor: a company that serves models through an adapter",
		Args: []Arg{
			{Name: "name", Kind: ArgString, Positional: true, Required: true, Help: "vendor name, like fake-a"},
			{Name: "preset", Kind: ArgString, Help: "start from this preset (bobr vendor presets); every other flag overrides its field"},
			{Name: "adapter", Kind: ArgString, Help: "the adapter: openai, anthropic, or another registered adapter; required without --preset"},
			{Name: "base-url", Kind: ArgString, Help: "the vendor's API base URL; required without --preset"},
			{Name: "key-header", Kind: ArgString, Help: "the header that carries the vendor key; default: the adapter's own, Authorization: Bearer <key> for openai, x-api-key: <key> for anthropic"},
			{Name: "max-tokens-field", Kind: ArgString, Help: "max_completion_tokens for a vendor that refuses max_tokens"},
			{Name: "header", Kind: ArgList, Help: "an extra header to send, Name=Value; repeat for more; never the vendor key"},
			{Name: "auth", Kind: ArgString, Help: "how requests are signed: header (default), aws_sigv4 or google_service_account"},
			{Name: "platform", Kind: ArgString, Help: "ai_studio or vertex, for the gemini and anthropic adapters"},
			{Name: "region", Kind: ArgString, Help: "the AWS or Google region"},
			{Name: "service", Kind: ArgString, Help: "aws_sigv4 only: the AWS service; default bedrock"},
			{Name: "project", Kind: ArgString, Help: "vertex only: the Google project; default the service account's"},
			{Name: "query", Kind: ArgList, Help: "a query parameter sent on every request, name=value; repeat for more"},
			{Name: "dialect", Kind: ArgList, Help: "how an OpenAI-compatible host differs: thinking=..., stream_usage=..., cost_field=..., image_options=..., image_api=... or image_inputs=...; repeat for more"},
		},
		Write: true,
		Build: func(v Values) (Request, error) {
			// adapters: the preset's fields, then every flag given (presets.go).
			spec, err := presetSpec(v)
			if err != nil {
				return Request{}, err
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
		Print: printSecretPut("key stored"),
	})
}
