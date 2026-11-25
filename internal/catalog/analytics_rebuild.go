// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package catalog

import (
	"encoding/json"
	"fmt"
	"io"
	"time"
)

// bobr analytics rebuild marks a window's hours for the rollup job to recompute from the ledger. A rollup is derived
// data, not config, so it is not a Write command; it stores the marks, so it Mutates and its MCP tool is not
// read-only.

func init() {
	register(Command{
		Path:    []string{"analytics", "rebuild"},
		Summary: "Recompute the hourly rollups of a window from the ledger: after an import, or to repair them",
		Args: []Arg{
			{Name: "since", Kind: ArgString, Required: true, Help: "the start of the window: an RFC 3339 time or a duration back from now like 1h or 60d; at most 400 days before --until"},
			{Name: "until", Kind: ArgString, Help: "the end of the window, in the same forms (default: now)"},
		},
		Build:   buildRebuild,
		Print:   printRebuild,
		Mutates: true,
	})
}

// buildRebuild is POST /admin/v1/analytics/rebuild with the window in RFC 3339.
func buildRebuild(v Values) (Request, error) {
	now := time.Now()
	since, err := queryTime("since", v.String("since"), now)
	if err != nil {
		return Request{}, err
	}
	body := map[string]any{"since": since}
	if v.Has("until") {
		until, err := queryTime("until", v.String("until"), now)
		if err != nil {
			return Request{}, err
		}
		body["until"] = until
	}
	return Request{Method: "POST", Path: "/admin/v1/analytics/rebuild", Body: body}, nil
}

// printRebuild prints the hours marked.
func printRebuild(w io.Writer, body []byte) error {
	var res struct {
		Since time.Time `json:"since"`
		Until time.Time `json:"until"`
		Hours int       `json:"hours"`
	}
	if err := json.Unmarshal(body, &res); err != nil {
		return err
	}
	_, err := fmt.Fprintf(w, "marked %d hours from %s to %s; the rollup job recomputes them within a few minutes\n", res.Hours,
		res.Since.UTC().Format(time.RFC3339), res.Until.UTC().Format(time.RFC3339))
	return err
}
