// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package catalog

import (
	"strings"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
)

func TestTracesSettingsBuild(t *testing.T) {
	cmd := mustFind(t, "traces", "settings")
	if !cmd.Write || !cmd.NeedsReason {
		t.Fatalf("write %v, needs reason %v", cmd.Write, cmd.NeedsReason)
	}
	for _, c := range []struct {
		v    Values
		body string
	}{
		{Values{"keep-days": 30, "sample": 0.5, "reason": "r"}, `{"patch":{"observability":{"traces":{"keep_days":30,"sample":0.5}}}}`},
		{Values{"max-spans": 500, "reason": "r"}, `{"patch":{"observability":{"traces":{"max_spans_per_trace":500}}}}`},
		{Values{"sample": 0.0, "reason": "r"}, `{"patch":{"observability":{"traces":{"sample":0}}}}`},
		{Values{"disable": true, "reason": "r"}, `{"patch":{"observability":{"traces":{"disabled":true}}}}`},
		{Values{"enable": true, "reason": "r"}, `{"patch":{"observability":{"traces":{"disabled":null}}}}`},
	} {
		req, err := cmd.Prepare(c.v)
		if err != nil {
			t.Errorf("%v: %v", c.v, err)
			continue
		}
		if req.Method != "PATCH" || req.Path != "/admin/v1/objects/settings/project" || bodyOf(t, req) != c.body ||
			req.Header[core.HeaderReason] != "r" {
			t.Errorf("%v: %s %s %s reason %q, want body %s", c.v, req.Method, req.Path, bodyOf(t, req), req.Header[core.HeaderReason], c.body)
		}
	}
	for _, c := range []struct {
		v    Values
		want string
	}{
		{Values{"reason": "r"}, "give at least one of --keep-days, --sample, --max-spans, --disable or --enable"},
		{Values{"disable": false, "reason": "r"}, "give at least one of"},
		{Values{"disable": true, "enable": true, "reason": "r"}, "--disable and --enable cannot both be set"},
		{Values{"sample": 0.5}, "--reason is required"},
	} {
		if _, err := cmd.Prepare(c.v); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%v: %v, want an error holding %q", c.v, err, c.want)
		}
	}
}
