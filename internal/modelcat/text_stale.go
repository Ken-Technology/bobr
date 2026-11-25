// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package modelcat

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
)

func init() {
	addText("catalog.stale", renderStale)
}

// maxStaleError is the most bytes of a source's last error a catalog.stale notice keeps.
const maxStaleError = 300

// staleData is the data of a catalog.stale notice.
type staleData struct {
	Source    string `json:"source"`
	Project   string `json:"project"` // "" for a server source
	Failures  int    `json:"failures"`
	LastOKAt  string `json:"last_ok_at"` // RFC 3339; "" when there was none
	LastError string `json:"last_error"` // at most 300 bytes
}

// staleNotice is the catalog.stale notice about source (vendors of project, or a server source when project is
// ""), for project to, from its state.
func staleNotice(source, project, to string, st core.SourceState) core.Notice {
	d := staleData{Source: source, Project: project, Failures: st.Failures, LastError: st.LastError}
	if len(d.LastError) > maxStaleError {
		d.LastError = strings.ToValidUTF8(d.LastError[:maxStaleError], "") // the cut may split a character
	}
	if !st.LastOKAt.IsZero() {
		d.LastOKAt = st.LastOKAt.UTC().Format(time.RFC3339)
	}
	data, _ := json.Marshal(d)
	return core.Notice{Project: to, Type: "catalog.stale", Subject: "source:" + source, Data: data}
}

// renderStale is the catalog.stale text, from its data and its time:
//
//	Catalog source modelsdev is stale: 3 failed runs in a row, last good run 2026-11-23 14:05 UTC.
//	Last error: models.dev answered 503
//	bobr keeps the last good data. See: bobr catalog runs --source modelsdev
func renderStale(n core.Notice) string {
	var d staleData
	if err := json.Unmarshal(n.Data, &d); err != nil {
		return n.Type + ": " + n.Subject
	}
	var lastOK time.Time
	if d.LastOKAt != "" {
		lastOK, _ = time.Parse(time.RFC3339, d.LastOKAt)
	}
	var b strings.Builder
	b.WriteString("Catalog source " + d.Source)
	if d.Project != "" {
		b.WriteString(" in project " + d.Project)
	}
	b.WriteString(" is stale: ")
	if d.Failures >= staleFailures || lastOK.IsZero() {
		runs := "runs"
		if d.Failures == 1 {
			runs = "run"
		}
		fmt.Fprintf(&b, "%d failed %s in a row", d.Failures, runs)
	} else {
		fmt.Fprintf(&b, "no good run for %d hours", int(n.CreatedAt.Sub(lastOK)/time.Hour))
	}
	if lastOK.IsZero() {
		b.WriteString(", no good run yet.")
	} else {
		b.WriteString(", last good run " + lastOK.UTC().Format("2006-01-02 15:04") + " UTC.")
	}
	if e := strings.Join(strings.Fields(d.LastError), " "); e != "" {
		b.WriteString("\nLast error: " + e)
	}
	b.WriteString("\nbobr keeps the last good data. See: bobr catalog runs --source " + d.Source)
	return b.String()
}
