// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package catalog

import (
	"errors"

	"github.com/Ken-Technology/bobr/internal/core"
)

func init() {
	register(Command{
		Path:        []string{"traces", "settings"},
		Summary:     "Change how the trace store keeps spans: retention, sampling and spans per trace",
		Write:       true,
		NeedsReason: true,
		Args: []Arg{
			{Name: "keep-days", Kind: ArgInt, Help: "days spans, summaries, comments and media are kept, 1 to 3650"},
			{Name: "sample", Kind: ArgFloat, Help: "share of traces whose spans are kept, 0 to 1"},
			{Name: "max-spans", Kind: ArgInt, Help: "spans kept per trace, 1 to 100000"},
			{Name: "disable", Kind: ArgBool, Help: "keep no spans; ingest works as before"},
			{Name: "enable", Kind: ArgBool, Help: "keep spans again"},
			{Name: "search-text", Kind: ArgString, Help: "turn full-text search over span and call text on or off. On keeps the " +
				"words of indexed text unsealed in the database (and in its WAL, replicas and backups), keeps them in backups " +
				"after the text expires, and keeps any secret the redactor missed as a plain word. Sensitive text is never indexed."},
		},
		// One merge patch of observability.traces on the settings object: only the flags given change, and the
		// server checks the ranges. --enable writes a null, which removes disabled (false).
		Build: func(v Values) (Request, error) {
			if v.Bool("disable") && v.Bool("enable") {
				return Request{}, errors.New("--disable and --enable cannot both be set")
			}
			traces := map[string]any{}
			for flag, key := range map[string]string{"keep-days": "keep_days", "max-spans": "max_spans_per_trace"} {
				if v.Has(flag) {
					traces[key] = v.Int(flag)
				}
			}
			if v.Has("sample") {
				traces["sample"] = v.Float("sample")
			}
			if v.Bool("disable") {
				traces["disabled"] = true
			}
			if v.Bool("enable") {
				traces["disabled"] = nil
			}
			if v.Has("search-text") { // task 73: off removes the key
				switch v.String("search-text") {
				case "on":
					traces["search_text"] = true
				case "off":
					traces["search_text"] = nil
				default:
					return Request{}, errors.New("--search-text takes on or off")
				}
			}
			if len(traces) == 0 {
				return Request{}, errors.New("give at least one of --keep-days, --sample, --max-spans, --disable, --enable or --search-text")
			}
			patch := map[string]any{"observability": map[string]any{"traces": traces}}
			return Request{Method: "PATCH", Path: objectPath(core.KindSettings, "project"), Body: map[string]any{"patch": patch}}, nil
		},
		Print: printWrite,
	})
}
