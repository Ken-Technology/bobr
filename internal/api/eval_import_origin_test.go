// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api_test

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/api"
	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
)

const (
	eoFile = `{"meta":{"at":"2025-03-01T10:00:00Z","by":"alice","id":"exp-7"},` +
		`"items":[{"id":"c1","out":"yes","s":0.5,"note":"close call","when":"2025-03-02T09:00:00Z"},{"id":"c2","out":"no","s":1}]}`
	eoDated = "items: items\ncase_id: id\noutput: out\nrun_at: meta.at\nrun_by: meta.by\nrun_id: meta.id\n" +
		"scores:\n  - name: q\n    value: s\n    comment: note\n    at: when\n"
	eoPlain = "items: items\ncase_id: id\noutput: out\nscores:\n  - name: q\n    value: s\n"
)

type eoAnswer struct {
	Runs    []core.EvalRun `json:"runs"`
	Scores  int            `json:"scores"`
	Skipped []string       `json:"skipped"`
}

// eoImport posts the json import of eoFile with mapping and the request's extra fields (",\"at\":...").
func eoImport(t *testing.T, srv *servertest.Server, mapping, extra string, header ...string) (*http.Response, []byte) {
	t.Helper()
	body := `{"file":"` + base64.StdEncoding.EncodeToString([]byte(eoFile)) + `","encoding":"base64","map":` + jsonText(mapping) + extra + `}`
	return srv.Do(t, "POST", "/admin/v1/eval/import?format=json", body, header...)
}

// eoRuns counts the project's runs of kind import.
func eoRuns(t *testing.T, srv *servertest.Server) int {
	t.Helper()
	var n int
	if err := srv.Store.Pool().QueryRow(context.Background(), `SELECT count(*) FROM eval_runs WHERE kind = 'import'`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func TestEvalImportOrigin(t *testing.T) {
	srv := servertest.Start(t)
	keys := rolesKeys(t, srv)
	change := []string{"Authorization", "Bearer " + keys[core.RoleChange]}

	for _, c := range []struct{ mapping, extra string }{
		{eoDated, ""},
		{eoPlain, `,"at":"2025-03-01T10:00:00Z"`},
		{eoPlain, `,"by":"alice"`},
	} {
		resp, out := eoImport(t, srv, c.mapping, c.extra, change...)
		if resp.StatusCode != http.StatusForbidden || !strings.Contains(string(out), "at and by need an admin key") {
			t.Fatalf("change key %q %q: %d %s, want 403", c.mapping, c.extra, resp.StatusCode, out)
		}
	}
	for _, extra := range []string{`,"at":"1999-01-01T00:00:00Z"`, `,"at":"` + time.Now().Add(time.Hour).UTC().Format(time.RFC3339) + `"`,
		`,"by":"` + strings.Repeat("a", 257) + `"`, `,"by":"a\u0007b"`, `,"external_id":"` + strings.Repeat("a", 257) + `"`} {
		if resp, out := eoImport(t, srv, eoPlain, extra); resp.StatusCode != http.StatusBadRequest {
			t.Errorf("%s: %d %s, want 400", extra, resp.StatusCode, out)
		}
	}
	if n := eoRuns(t, srv); n != 0 {
		t.Fatalf("refused imports wrote %d runs", n)
	}

	resp, out := eoImport(t, srv, eoDated, "")
	var ans eoAnswer
	if err := json.Unmarshal(out, &ans); err != nil || resp.StatusCode != http.StatusOK || len(ans.Runs) != 1 || ans.Skipped == nil || len(ans.Skipped) != 0 {
		t.Fatalf("admin import: %d %s", resp.StatusCode, out)
	}
	at := time.Date(2025, 3, 1, 10, 0, 0, 0, time.UTC)
	run := ans.Runs[0]
	if !run.CreatedAt.Equal(at) || run.FinishedAt == nil || !run.FinishedAt.Equal(at) || run.CreatedBy != "alice" || run.ExternalID != "exp-7" ||
		!strings.Contains(string(run.Context), `"imported_by"`) || !strings.Contains(string(run.Context), `"imported_at"`) {
		t.Fatalf("run %+v context %s", run, run.Context)
	}
	resp, out = srv.Do(t, "GET", "/admin/v1/eval/runs/"+run.ID, "")
	var shown core.EvalRun
	if err := json.Unmarshal(out, &shown); err != nil || resp.StatusCode != http.StatusOK || shown.ExternalID != "exp-7" || !shown.CreatedAt.Equal(at) {
		t.Fatalf("the run read back: %d %s", resp.StatusCode, out)
	}
	var scored, sealed bool
	var c1At, c2At time.Time
	pool := srv.Store.Pool()
	ctx := context.Background()
	if err := pool.QueryRow(ctx, `SELECT s.created_at, s.comment IS NOT NULL FROM eval_scores s JOIN eval_results r ON r.id = s.result_id
		WHERE s.run_id = $1 AND r.case_id = 'c1'`, run.ID).Scan(&c1At, &sealed); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `SELECT s.created_at, s.comment IS NULL FROM eval_scores s JOIN eval_results r ON r.id = s.result_id
		WHERE s.run_id = $1 AND r.case_id = 'c2'`, run.ID).Scan(&c2At, &scored); err != nil {
		t.Fatal(err)
	}
	if !c1At.Equal(time.Date(2025, 3, 2, 9, 0, 0, 0, time.UTC)) || !sealed || !c2At.Equal(at) || !scored {
		t.Fatalf("score c1 at %s (comment %v), c2 at %s (no comment %v)", c1At, sealed, c2At, scored)
	}

	resp, out = eoImport(t, srv, eoDated, "")
	ans = eoAnswer{}
	if err := json.Unmarshal(out, &ans); err != nil || resp.StatusCode != http.StatusOK || len(ans.Runs) != 0 ||
		len(ans.Skipped) != 1 || ans.Skipped[0] != "exp-7" {
		t.Fatalf("second import: %d %s, want exp-7 skipped", resp.StatusCode, out)
	}
	if n := eoRuns(t, srv); n != 1 {
		t.Fatalf("the second import left %d runs, want 1", n)
	}

	resp, out = eoImport(t, srv, eoPlain, `,"external_id":"plain-1"`, change...)
	ans = eoAnswer{}
	if err := json.Unmarshal(out, &ans); err != nil || resp.StatusCode != http.StatusOK || len(ans.Runs) != 1 ||
		ans.Runs[0].ExternalID != "plain-1" || ans.Runs[0].CreatedBy != "k-change" || time.Since(ans.Runs[0].CreatedAt) > time.Minute {
		t.Fatalf("change key with an external id: %d %s", resp.StatusCode, out)
	}
}

// eoInspect posts an inspect import of logs, one log per task name, with the request's extra fields.
func eoInspect(t *testing.T, srv *servertest.Server, extra string, tasks ...string) (*http.Response, []byte) {
	t.Helper()
	logs := make([]string, len(tasks))
	for i, task := range tasks {
		logs[i] = `{"version":2,"status":"success","eval":{"task":"` + task + `","model":"m"},"samples":[{"id":"s1","epoch":1}]}`
	}
	return srv.Do(t, "POST", "/admin/v1/eval/import?format=inspect", `{"file":`+jsonText("["+strings.Join(logs, ",")+"]")+extra+`}`)
}

func TestEvalImportOriginRuns(t *testing.T) {
	srv := servertest.Start(t)
	resp, out := eoInspect(t, srv, `,"external_id":"batch-1"`, "t1", "t2")
	var ans eoAnswer
	if err := json.Unmarshal(out, &ans); err != nil || resp.StatusCode != http.StatusOK || len(ans.Runs) != 2 ||
		ans.Runs[0].ExternalID != "batch-1/t1" || ans.Runs[1].ExternalID != "batch-1/t2" {
		t.Fatalf("two runs: %d %s, want external ids batch-1/t1 and batch-1/t2", resp.StatusCode, out)
	}
	resp, out = eoInspect(t, srv, `,"external_id":"batch-1"`, "t1", "t3")
	ans = eoAnswer{}
	if err := json.Unmarshal(out, &ans); err != nil || resp.StatusCode != http.StatusOK || len(ans.Runs) != 1 ||
		ans.Runs[0].ExternalID != "batch-1/t3" || len(ans.Skipped) != 1 || ans.Skipped[0] != "batch-1/t1" {
		t.Fatalf("t1 again and t3: %d %s, want t1 skipped and t3 written", resp.StatusCode, out)
	}
	if resp, out = eoInspect(t, srv, `,"external_id":"batch-2"`, "t4", "t4"); resp.StatusCode != http.StatusBadRequest ||
		!strings.Contains(string(out), "same external id") {
		t.Fatalf("two runs with one external id: %d %s, want 400", resp.StatusCode, out)
	}
	if n := eoRuns(t, srv); n != 3 {
		t.Fatalf("%d runs, want 3: the refused import wrote one", n)
	}
	// A label import takes no origin.
	resp, out = srv.Do(t, "POST", "/admin/v1/eval/labels/import?format=csv", `{"file":"subject,rubric,labeler\n","external_id":"x"}`)
	if resp.StatusCode != http.StatusBadRequest || !strings.Contains(string(out), "for bobr eval import only") {
		t.Fatalf("label import with an external id: %d %s, want 400", resp.StatusCode, out)
	}
}

// eoStore fails PutResults and UpdateRun while down is set, the way a server that stops between an import's run and
// its results leaves the run; with twin set, a successful PutResults is followed by another run taking twin as its
// external id, the way a second import of the same run that finishes first does.
type eoStore struct {
	core.Store
	down *atomic.Bool
	twin string
}

var errEOStopped = errors.New("the server stopped")

func (s eoStore) PutResults(ctx context.Context, k core.EvalKeys, results []core.EvalResult) (int, error) {
	if s.down.Load() {
		return 0, errEOStopped
	}
	n, err := s.Store.PutResults(ctx, k, results)
	if err != nil || s.twin == "" || len(results) == 0 {
		return n, err
	}
	run, err := s.Store.GetEvalRun(ctx, results[0].Project, results[0].RunID)
	if err != nil {
		return n, err
	}
	twin := *run
	twin.ID, twin.ExternalID, twin.CreatedAt = core.NewID(), s.twin, time.Time{}
	return n, s.Store.CreateRun(ctx, &twin)
}

func (s eoStore) UpdateRun(ctx context.Context, r *core.EvalRun, ifStatus ...string) error {
	if s.down.Load() {
		return errEOStopped
	}
	return s.Store.UpdateRun(ctx, r, ifStatus...)
}

// An import whose results were never stored holds no external id, so importing the run again writes it.
func TestEvalImportRunWithoutResultsIsNotSkipped(t *testing.T) {
	down := new(atomic.Bool)
	srv := servertest.Start(t, func(p *api.Parts) { p.Store = eoStore{Store: p.Store, down: down} })
	down.Store(true)
	if resp, out := eoImport(t, srv, eoDated, ""); resp.StatusCode != http.StatusInternalServerError {
		t.Fatalf("the import the server stopped in: %d %s, want 500", resp.StatusCode, out)
	}
	down.Store(false)
	var held int
	if err := srv.Store.Pool().QueryRow(context.Background(), `SELECT count(*) FROM eval_runs WHERE external_id = 'exp-7'`).Scan(&held); err != nil || held != 0 {
		t.Fatalf("%d runs hold exp-7 with no results stored (%v), want 0", held, err)
	}
	resp, out := eoImport(t, srv, eoDated, "")
	var ans eoAnswer
	if err := json.Unmarshal(out, &ans); err != nil || resp.StatusCode != http.StatusOK || len(ans.Runs) != 1 ||
		ans.Runs[0].ExternalID != "exp-7" || len(ans.Skipped) != 0 {
		t.Fatalf("the import again: %d %s, want exp-7 written", resp.StatusCode, out)
	}
	var results int
	if err := srv.Store.Pool().QueryRow(context.Background(), `SELECT count(*) FROM eval_results WHERE run_id = $1`, ans.Runs[0].ID).Scan(&results); err != nil || results != 2 {
		t.Fatalf("the run holds %d results (%v), want 2", results, err)
	}
}

// When another import took the external id while this one stored its results, this one answers 409 and its run is
// marked failed, without the id.
func TestEvalImportExternalIDTakenMeanwhile(t *testing.T) {
	srv := servertest.Start(t, func(p *api.Parts) { p.Store = eoStore{Store: p.Store, down: new(atomic.Bool), twin: "exp-7"} })
	resp, out := eoImport(t, srv, eoDated, "")
	if resp.StatusCode != http.StatusConflict || !strings.Contains(string(out), "exp-7") {
		t.Fatalf("an import whose id was taken meanwhile: %d %s, want 409 naming exp-7", resp.StatusCode, out)
	}
	rows, err := srv.Store.Pool().Query(context.Background(), `SELECT status, COALESCE(external_id, '') FROM eval_runs
		WHERE kind = 'import' ORDER BY external_id NULLS FIRST`)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for rows.Next() {
		var status, external string
		if err := rows.Scan(&status, &external); err != nil {
			t.Fatal(err)
		}
		got = append(got, status+" "+external)
	}
	if rows.Err() != nil || strings.Join(got, ", ") != "failed , done exp-7" {
		t.Fatalf("runs %q (%v), want this import's failed with no id and the other's done with exp-7", got, rows.Err())
	}
}
