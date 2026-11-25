// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package modelcat

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
)

func TestStaleText(t *testing.T) {
	at := time.Date(2026, 11, 24, 16, 35, 0, 0, time.UTC)
	lastOK := time.Date(2026, 11, 23, 14, 5, 0, 0, time.UTC)
	for _, c := range []struct {
		name            string
		source, project string
		st              core.SourceState
		want            string
	}{
		{"three failures", "modelsdev", "", core.SourceState{Failures: 3, LastOKAt: lastOK, LastError: "models.dev answered 503"},
			"Catalog source modelsdev is stale: 3 failed runs in a row, last good run 2026-11-23 14:05 UTC.\n" +
				"Last error: models.dev answered 503\n" +
				"bobr keeps the last good data. See: bobr catalog runs --source modelsdev"},
		{"26 hours", "litellm", "", core.SourceState{Failures: 1, LastOKAt: at.Add(-26*time.Hour - 30*time.Minute), LastError: "timeout"},
			"Catalog source litellm is stale: no good run for 26 hours, last good run 2026-11-23 14:05 UTC.\n" +
				"Last error: timeout\n" +
				"bobr keeps the last good data. See: bobr catalog runs --source litellm"},
		{"no good run yet", "demo", "", core.SourceState{Failures: 4, LastError: "demo.yaml does not exist"},
			"Catalog source demo is stale: 4 failed runs in a row, no good run yet.\n" +
				"Last error: demo.yaml does not exist\n" +
				"bobr keeps the last good data. See: bobr catalog runs --source demo"},
		{"vendors", "vendors", "demo", core.SourceState{Failures: 3, LastOKAt: lastOK, LastError: "fake-a: 401"},
			"Catalog source vendors in project demo is stale: 3 failed runs in a row, last good run 2026-11-23 14:05 UTC.\n" +
				"Last error: fake-a: 401\n" +
				"bobr keeps the last good data. See: bobr catalog runs --source vendors"},
		{"no error", "modelsdev", "", core.SourceState{Failures: 3, LastOKAt: lastOK},
			"Catalog source modelsdev is stale: 3 failed runs in a row, last good run 2026-11-23 14:05 UTC.\n" +
				"bobr keeps the last good data. See: bobr catalog runs --source modelsdev"},
	} {
		to := "admin"
		if c.project != "" {
			to = c.project
		}
		n := staleNotice(c.source, c.project, to, c.st)
		n.CreatedAt = at
		if n.Project != to || n.Type != "catalog.stale" || n.Subject != "source:"+c.source {
			t.Errorf("%s: notice %+v", c.name, n)
		}
		if got := texts["catalog.stale"](n); got != c.want {
			t.Errorf("%s: text\n%s\nwant\n%s", c.name, got, c.want)
		}
	}

	// The data, with last_ok_at in RFC 3339, or "" when there was none.
	n := staleNotice("modelsdev", "", "admin", core.SourceState{Failures: 3, LastOKAt: lastOK, LastError: "models.dev answered 503"})
	if want := `{"source":"modelsdev","project":"","failures":3,"last_ok_at":"2026-11-23T14:05:00Z","last_error":"models.dev answered 503"}`; string(n.Data) != want {
		t.Errorf("data %s, want %s", n.Data, want)
	}
	n = staleNotice("vendors", "demo", "demo", core.SourceState{Failures: 3})
	if want := `{"source":"vendors","project":"demo","failures":3,"last_ok_at":"","last_error":""}`; string(n.Data) != want {
		t.Errorf("data %s, want %s", n.Data, want)
	}

	// A 500-byte error is cut to 300 bytes, in the data and in the text; a cut never splits a character.
	n = staleNotice("modelsdev", "", "admin", core.SourceState{Failures: 3, LastError: strings.Repeat("x", 500)})
	n.CreatedAt = at
	var d staleData
	if err := json.Unmarshal(n.Data, &d); err != nil || d.LastError != strings.Repeat("x", 300) {
		t.Errorf("last_error of %d bytes (%v), want 300", len(d.LastError), err)
	}
	if got := texts["catalog.stale"](n); !strings.Contains(got, "\nLast error: "+strings.Repeat("x", 300)+"\n") {
		t.Errorf("text %q, want the error cut to 300 bytes", got)
	}
	n = staleNotice("modelsdev", "", "admin", core.SourceState{Failures: 3, LastError: strings.Repeat("x", 299) + "é" + strings.Repeat("x", 10)})
	if err := json.Unmarshal(n.Data, &d); err != nil || d.LastError != strings.Repeat("x", 299) {
		t.Errorf("last_error %q (%v), want the 299 bytes before the split character", d.LastError, err)
	}
}
