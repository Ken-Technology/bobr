// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api_test

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/Ken-Technology/bobr/internal/server/servertest"
)

// archiveCount answers how many rows table holds.
func archiveCount(t *testing.T, srv *servertest.Server, table string) int {
	t.Helper()
	var n int
	if err := srv.Store.Pool().QueryRow(context.Background(), `SELECT count(*) FROM `+table).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// A lone UTF-16 surrogate, as an export cut inside an emoji writes, is refused as a 400 on its line before anything
// is stored: Postgres stores no such JSON. A pair, and an escaped backslash before a "u", are text like any other.
func TestABArchiveLoneSurrogate(t *testing.T) {
	srv := servertest.Start(t)
	head := abArchiveLines("subject/short", 0) // lines 1 and 2: the experiment and a readout
	readout := func(payload string) string {
		return `{"type":"readout","experiment":"subject/short","at":"2025-03-11T00:00:00Z","payload":` + payload +
			`,"external_id":"ro-cut"}`
	}
	assignment := `{"type":"assignment","experiment":"subject/short","unit_key":"u1","arm":"short",` +
		`"at":"2025-03-02T00:00:00Z","meta":{"x":"\ud83d"},"external_id":"as-cut"}`
	for _, line := range []string{
		readout(`{"note":"cut emoji \ud83d"}`), readout(`{"note":"\uDE00 low first"}`), readout(`{"note":"\ud83d\u0041"}`),
		readout(`{"note":"\ud83d\\ude00"}`), readout(`{"\ud83d":1}`), assignment,
	} {
		status, v := abArchivePost(t, srv, "", head+line)
		wantPrefix(t, status, v, http.StatusBadRequest, "invalid", "line 3: a lone UTF-16 surrogate cannot be stored")
		if n := archiveCount(t, srv, "ab_archive_experiments"); n != 0 {
			t.Fatalf("%s: the archive holds %d experiments after the refusal", line, n)
		}
	}
	status, v := abArchivePost(t, srv, "", head+readout(`{"note":"whole emoji \ud83d\ude00, text \\ud83d"}`))
	if status != http.StatusOK || at(v, "readouts", "inserted") != 2.0 {
		t.Fatalf("a pair and an escaped backslash: %d %v", status, v)
	}
}

// A number jsonb does not store, in a readout's payload, an assignment's meta, or an experiment's decision, meta or
// arm config, is refused as a 400 on its line before anything is stored, in a dry run too: the import writes
// experiments and readouts in separate transactions, so a 500 from Postgres would leave the experiment stored.
func TestABArchiveJSONBNumber(t *testing.T) {
	srv := servertest.Start(t)
	experiment := func(decision, meta, config string) string {
		return `{"type":"experiment","name":"subject/num","arms":[{"name":"control","control":true,"config":` + config +
			`}],"decision":` + decision + `,"meta":` + meta + `,"origin_at":"2025-03-01T00:00:00Z","external_id":"e-num"}` + "\n"
	}
	ok := experiment(`{"n":1}`, `{}`, `{}`)
	readout := func(payload string) string {
		return `{"type":"readout","experiment":"subject/num","at":"2025-03-02T00:00:00Z","payload":` + payload +
			`,"external_id":"r-num"}` + "\n"
	}
	assignment := func(meta string) string {
		return `{"type":"assignment","experiment":"subject/num","unit_key":"u1","arm":"control","at":"2025-03-02T00:00:00Z",` +
			`"meta":` + meta + `,"external_id":"a-num"}` + "\n"
	}
	for _, bad := range []string{`1e999999`, `1e-999999`, `-1e10000`, `0.` + strings.Repeat("1", 70)} {
		for _, c := range []struct{ body, line string }{
			{ok + readout(`{"v":`+bad+`}`), "line 2"},
			{ok + assignment(`{"v":[`+bad+`]}`), "line 2"},
			{experiment(`{"v":`+bad+`}`, `{}`, `{}`), "line 1"},
			{experiment(`{}`, `{"v":{"w":`+bad+`}}`, `{}`), "line 1"},
			{experiment(`{}`, `{}`, `{"v":`+bad+`}`), "line 1"},
		} {
			for _, query := range []string{"", "?dry_run=true"} {
				status, v := abArchivePost(t, srv, query, c.body)
				wantPrefix(t, status, v, http.StatusBadRequest, "invalid", c.line+": a number cannot be stored")
			}
		}
	}
	if n := archiveCount(t, srv, "ab_archive_experiments"); n != 0 {
		t.Fatalf("the archive holds %d experiments after the refusals", n)
	}
	resp, body := srv.Do(t, "GET", "/admin/v1/ab/archive/subject%2Fnum", "")
	wantPrefix(t, resp.StatusCode, decode(t, body), http.StatusNotFound, "not_found", "")

	// Numbers jsonb holds are stored as given, a 30-digit id with its digits.
	status, v := abArchivePost(t, srv, "", ok+readout(`{"id":123456789012345678901234567890,"tiny":1e-300,"e":2E+300}`))
	if status != http.StatusOK || at(v, "readouts", "inserted") != 1.0 {
		t.Fatalf("import of numbers jsonb holds: %d %v", status, v)
	}
	var id string
	if err := srv.Store.Pool().QueryRow(context.Background(), `SELECT payload->>'id' FROM ab_archive_readouts`).Scan(&id); err != nil ||
		id != "123456789012345678901234567890" {
		t.Fatalf("stored id %q (%v)", id, err)
	}
}
