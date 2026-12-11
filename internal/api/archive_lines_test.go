// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api_test

import (
	"context"
	"net/http"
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
