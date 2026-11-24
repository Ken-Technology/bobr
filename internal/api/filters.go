// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"fmt"
	"net/url"
	"slices"

	"github.com/Ken-Technology/bobr/internal/core"
)

// seamFilter holds the filters on the ledger columns task 40 added. A zero field does not filter.
type seamFilter struct {
	Run, Source, Experiment, Lane, JobID, TraceID string
	Tagged                                        *bool
}

// seamFilters reads the query parameters that filter on the ledger columns task 40 added, and
// checks them. names is the subset the route takes. On a bad value it returns the 400 message.
func seamFilters(q url.Values, names ...string) (seamFilter, string) {
	var f seamFilter
	text := map[string]*string{"run": &f.Run, "experiment": &f.Experiment, "job_id": &f.JobID, "trace_id": &f.TraceID}
	for _, name := range names {
		v := q.Get(name)
		if v == "" {
			continue
		}
		if dst, ok := text[name]; ok {
			if !plainText(v, maxCallField) {
				return seamFilter{}, fmt.Sprintf("%s must be at most %d bytes of plain text", name, maxCallField)
			}
			*dst = v
			continue
		}
		switch name {
		case "source":
			if !slices.Contains([]string{core.SourceGateway, core.SourceIngest, core.SourceImport, core.SourcePlayground, core.SourceEval}, v) {
				return seamFilter{}, "source must be gateway, ingest, import, playground or eval"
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
