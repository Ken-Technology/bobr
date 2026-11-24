// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"fmt"
	"net/url"
	"slices"

	"github.com/Ken-Technology/bobr/internal/core"
)

// seamFilter holds the filters on the run, source, experiment, lane, job_id and trace_id columns
// of the ledger, and whether a row is tagged. A zero field does not filter.
type seamFilter struct {
	Run, Source, Experiment, Lane, JobID, TraceID string
	Tagged                                        *bool
}

// seamFilters reads the query parameters that filter on the run, source, experiment, lane, job_id
// and trace_id columns, and tagged, and checks them. names is the subset the route takes. On a bad
// value it returns the 400 message.
func seamFilters(q url.Values, names ...string) (seamFilter, string) {
	var f seamFilter
	text := map[string]*string{"run": &f.Run, "experiment": &f.Experiment, "job_id": &f.JobID, "trace_id": &f.TraceID}
	for _, name := range names {
		v := q.Get(name)
		if v == "" {
			continue
		}
		if dst, ok := text[name]; ok {
			if msg := textFilters(q, name); msg != "" {
				return seamFilter{}, msg
			}
			*dst = v
			continue
		}
		switch name {
		case "source":
			if !slices.Contains([]string{core.SourceGateway, core.SourceIngest, core.SourceImport, core.SourcePlayground, core.SourceEval, core.SourceOTel}, v) {
				return seamFilter{}, "source must be gateway, ingest, import, playground, eval or otel"
			}
			f.Source = v
		case "lane":
			if !slices.Contains([]string{core.LaneSync, core.LaneFlex, core.LaneBatch}, v) {
				return seamFilter{}, "lane must be sync, flex or batch"
			}
			f.Lane = v
		case "tagged":
			if v != "true" && v != "false" {
				return seamFilter{}, "tagged must be true or false"
			}
			tagged := v == "true"
			f.Tagged = &tagged
		}
	}
	return f, ""
}

// textFilters checks the free-text query parameters names: each must be at most 256 bytes of
// valid UTF-8 with no control characters. The store cleans every text column on write, so a
// value that is not plain text matches no row, and Postgres refuses one with invalid UTF-8 or a
// NUL. It returns the 400 message for the first bad value, or "".
func textFilters(q url.Values, names ...string) string {
	for _, name := range names {
		if !plainText(q.Get(name), maxCallField) {
			return fmt.Sprintf("%s must be at most %d bytes of plain text", name, maxCallField)
		}
	}
	return ""
}
