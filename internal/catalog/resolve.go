// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package catalog

import (
	"encoding/json"
	"fmt"
	"io"
	"net/url"
	"slices"
	"strings"

	"github.com/Ken-Technology/bobr/internal/core"
)

func init() {
	register(Command{
		Path:    []string{"resolve"},
		Summary: "Show the config a call with these inputs would run with",
		Args: []Arg{
			{Name: "op", Kind: ArgString, Help: "the operation the call names (X-Bobr-Operation)"},
			{Name: "model", Kind: ArgString, Help: "the model in the request, used when the registry does not know the operation"},
			{Name: "type", Kind: ArgString, Help: "the call type: chat, embedding, ... (default: the operation's own type, else chat)"},
			{Name: "tenant", Kind: ArgString, Help: "the call's tenant (X-Bobr-Tenant)"},
			{Name: "entity", Kind: ArgString, Help: "the call's entity (X-Bobr-Entity)"},
			{Name: "unit", Kind: ArgString, Help: "the call's unit key, which picks the variant (X-Bobr-Unit)"},
		},
		Build: func(v Values) (Request, error) {
			q := url.Values{}
			if op := v.String("op"); op != "" {
				q.Set("operation", op)
			}
			for _, k := range []string{"model", "type", "tenant", "entity", "unit"} {
				if s := v.String(k); s != "" {
					q.Set(k, s)
				}
			}
			return Request{Method: "GET", Path: "/admin/v1/resolve", Query: q}, nil
		},
		Print: printResolved,
	})
}

// printResolved prints the parts of a resolved config a person reads first, one per line: the operation, group,
// variant, "model <name> (version N)", thinking, max tokens, config hash and the route's vendors in route order.
func printResolved(w io.Writer, body []byte) error {
	var r core.Resolved
	if err := json.Unmarshal(body, &r); err != nil {
		return err
	}
	vendors := make([]string, 0, len(r.Vendors))
	for _, tier := range r.Model.Route {
		for _, rv := range tier.Vendors {
			if !slices.Contains(vendors, rv.Vendor) {
				vendors = append(vendors, rv.Vendor)
			}
		}
	}
	thinking := string(r.Settings.Thinking)
	if thinking == "" {
		thinking = "(not set)"
	}
	maxTokens := "(not set)"
	if r.Settings.MaxTokens > 0 {
		maxTokens = fmt.Sprint(r.Settings.MaxTokens)
	}
	operation := r.Operation
	if operation == "" {
		operation = "(none)"
	}
	_, err := fmt.Fprintf(w, "operation %s\ngroup %s\nvariant %s\nmodel %s (version %d)\nthinking %s\nmax tokens %s\nconfig hash %s\nvendors %s\n",
		operation, r.Group, r.Variant, r.ModelName, r.ModelVersion, thinking, maxTokens, r.ConfigHash, strings.Join(vendors, ", "))
	return err
}
