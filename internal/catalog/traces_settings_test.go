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
		{Values{"keep-attribute": []string{"app.step", "app.flags."}, "reason": "r"},
			`{"patch":{"observability":{"traces":{"keep_attributes":["app.step","app.flags."]}}}}`},
		{Values{"no-keep-attributes": true, "reason": "r"}, `{"patch":{"observability":{"traces":{"keep_attributes":null}}}}`},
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
		{Values{"reason": "r"}, "give at least one of --keep-days, --sample, --max-spans, --disable, --enable, --search-text, " +
			"--keep-attribute or --no-keep-attributes"},
		{Values{"keep-attribute": []string{"app.step"}, "no-keep-attributes": true, "reason": "r"},
			"--keep-attribute and --no-keep-attributes cannot both be set"},
		{Values{"disable": false, "reason": "r"}, "give at least one of"},
		{Values{"disable": true, "enable": true, "reason": "r"}, "--disable and --enable cannot both be set"},
		{Values{"sample": 0.5}, "--reason is required"},
	} {
		if _, err := cmd.Prepare(c.v); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%v: %v, want an error holding %q", c.v, err, c.want)
		}
	}
}

// --search-text on writes search_text true, off removes it, any other value is refused; its help says what
// turning it on weakens.
func TestTracesSettingsSearchText(t *testing.T) {
	cmd := mustFind(t, "traces", "settings")
	for v, want := range map[string]string{
		"on":  `{"patch":{"observability":{"traces":{"search_text":true}}}}`,
		"off": `{"patch":{"observability":{"traces":{"search_text":null}}}}`,
	} {
		req, err := cmd.Prepare(Values{"search-text": v, "reason": "r"})
		if err != nil || bodyOf(t, req) != want {
			t.Errorf("--search-text %s: %v %s, want %s", v, err, bodyOf(t, req), want)
		}
	}
	for _, v := range []string{"maybe", "", "ON"} {
		if _, err := cmd.Prepare(Values{"search-text": v, "reason": "r"}); err == nil || err.Error() != "--search-text takes on or off" {
			t.Errorf("--search-text %q: %v", v, err)
		}
	}
	if _, err := cmd.Prepare(Values{"reason": "r"}); err == nil || !strings.Contains(err.Error(), "--enable, --search-text") {
		t.Errorf("no flag: %v", err)
	}
	var help string
	for _, a := range cmd.Args {
		if a.Name == "search-text" {
			help = a.Help
		}
	}
	for _, w := range []string{"unsealed", "backups", "redactor", "Sensitive text is never indexed"} {
		if !strings.Contains(help, w) {
			t.Errorf("--search-text's help %q does not name %q", help, w)
		}
	}
}
