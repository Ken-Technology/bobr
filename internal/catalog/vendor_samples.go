// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package catalog

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/url"
)

func init() {
	register(Command{
		Path: []string{"vendor", "test"},
		Summary: "Run a mapped vendor's samples without calling the vendor; exits 0 when every sample passes, " +
			"7 when one fails, 8 on an answer the CLI cannot read",
		Args: []Arg{
			{Name: "name", Kind: ArgString, Positional: true, Required: true, Help: "vendor name"},
			{Name: "type", Kind: ArgString, Required: true, Help: "the operation type whose samples to run, like evaluation"},
		},
		Build: func(v Values) (Request, error) {
			return Request{Method: "POST", Path: "/admin/v1/vendors/" + url.PathEscape(v.String("name")) + "/test",
				Body: map[string]string{"type": v.String("type")}}, nil
		},
		Print: printVendorTest,
		Exit:  vendorTestExit,
	})
}

// vendorTestAnswer is the answer of POST /admin/v1/vendors/{name}/test.
type vendorTestAnswer struct {
	Vendor  string `json:"vendor"`
	Passed  *bool  `json:"passed"`
	Samples []struct {
		Index   int             `json:"index"`
		Type    string          `json:"type"`
		Passed  bool            `json:"passed"`
		Request json.RawMessage `json:"request"`
		Answer  json.RawMessage `json:"answer"`
		Error   string          `json:"error"`
	} `json:"samples"`
}

// vendorTestExit is exitCheckFailed (cli.ExitCheckFailed, 7) when passed is false and 0 when it is true. The
// samples run inside bobr, so each one passes or fails, but an answer with no passed is one this CLI cannot read:
// it is exitUndecided (8), so the test never passes on it.
func vendorTestExit(body []byte) int {
	var ans vendorTestAnswer
	switch {
	case json.Unmarshal(body, &ans) != nil || ans.Passed == nil:
		return exitUndecided
	case !*ans.Passed:
		return exitCheckFailed
	}
	return 0
}

// printVendorTest prints, per sample, "sample <index> (<type>): passed" or "... failed: <error>", then the mapped
// request and the canonical answer as compact JSON when present; then "<n> of <m> samples passed".
func printVendorTest(w io.Writer, body []byte) error {
	var ans vendorTestAnswer
	if err := json.Unmarshal(body, &ans); err != nil {
		return err
	}
	n := 0
	for _, s := range ans.Samples {
		line := fmt.Sprintf("sample %d (%s): passed", s.Index, s.Type)
		if s.Passed {
			n++
		} else {
			line = fmt.Sprintf("sample %d (%s): failed: %s", s.Index, s.Type, s.Error)
		}
		if _, err := fmt.Fprintln(w, line); err != nil {
			return err
		}
		for _, f := range []struct {
			name string
			raw  json.RawMessage
		}{{"request", s.Request}, {"answer", s.Answer}} {
			var c bytes.Buffer
			if len(f.raw) == 0 || json.Compact(&c, f.raw) != nil {
				continue
			}
			if _, err := fmt.Fprintf(w, "  %s: %s\n", f.name, c.String()); err != nil {
				return err
			}
		}
	}
	_, err := fmt.Fprintf(w, "%d of %d samples passed\n", n, len(ans.Samples))
	return err
}
