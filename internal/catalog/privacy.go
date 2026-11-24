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
		Path: []string{"privacy", "check"},
		Summary: "List the privacy requirements, the vendors that meet each, and every pair no vendor meets; " +
			"exits 7 when a pair is unmet, never 8",
		Args: []Arg{
			{Name: "op", Kind: ArgString, Help: "only this operation and its variants"},
			{Name: "tenant", Kind: ArgString, Help: "only the overrides of this tenant (X-Bobr-Tenant)"},
		},
		Build: func(v Values) (Request, error) {
			q := url.Values{}
			if op := v.String("op"); op != "" {
				q.Set("operation", op)
			}
			if tenant := v.String("tenant"); tenant != "" {
				q.Set("tenant", tenant)
			}
			return Request{Method: "GET", Path: "/admin/v1/privacy/check", Query: q}, nil
		},
		Print: printPrivacyCheck,
		Exit:  privacyCheckExit,
	})
}

// privacyCheckExit is exitCheckFailed when the report has an unmet pair, or does not read as one, else 0. The
// check always decides, so it never answers 8.
func privacyCheckExit(body []byte) int {
	var rep struct {
		Unmet *[]json.RawMessage `json:"unmet"`
	}
	if json.Unmarshal(body, &rep) != nil || rep.Unmet == nil || len(*rep.Unmet) > 0 {
		return exitCheckFailed
	}
	return 0
}

// printPrivacyCheck prints one line per requirement, "<scope>: <need>, met by <vendors>" (or "met by no
// vendor"); one per unmet pair, "<override or operation>: <operation> needs <need>; no vendor meets it:
// <reasons>"; then "<n> requirements, <m> unmet".
func printPrivacyCheck(w io.Writer, body []byte) error {
	var rep core.PrivacyReport
	if err := json.Unmarshal(body, &rep); err != nil {
		return err
	}
	for _, r := range rep.Requirements {
		metBy := "no vendor"
		if len(r.MetBy) > 0 {
			metBy = strings.Join(r.MetBy, ", ")
		}
		if _, err := fmt.Fprintf(w, "%s: %s, met by %s\n", r.Scope, r.Need, metBy); err != nil {
			return err
		}
	}
	for _, p := range rep.Unmet {
		who := p.Override
		if who == "" {
			who = "operation"
		}
		if _, err := fmt.Fprintf(w, "%s: %s needs %s; no vendor meets it: %s\n", who, p.Operation, p.Need, strings.Join(p.Reasons, "; ")); err != nil {
			return err
		}
	}
	_, err := fmt.Fprintf(w, "%d requirements, %d unmet\n", len(rep.Requirements), len(rep.Unmet))
	return err
}
