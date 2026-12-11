// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package eval_test

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
)

func TestExpireLoop(t *testing.T) {
	ctx := context.Background()
	e := smokeEnv(t, 2)
	run := doneRun(t, e, defaultRun)
	for _, r := range e.Results(t, run.ID) {
		// The executor keeps an output for the project's tests.output_days, 90 by default, from the run's start.
		if want := run.CreatedAt.AddDate(0, 0, 90); r.OutputExpiresAt == nil || !r.OutputExpiresAt.Equal(want) {
			t.Fatalf("result %s expires at %v, want %s", r.CaseID, r.OutputExpiresAt, want)
		}
	}
	if _, err := e.Srv.Store.Pool().Exec(ctx, `UPDATE eval_results SET output_expires_at = now() - interval '1 hour'
		WHERE run_id = $1 AND case_id = 'c01'`, run.ID); err != nil {
		t.Fatal(err)
	}
	loopRound(t, e, "expire")
	got := resultsByCase(t, e, run.ID)
	expired, kept := got["c01"], got["c02"]
	if expired.Output != nil || len(expired.Scores) != 1 || expired.Scores[0].Reason != "" || expired.Scores[0].Value == nil ||
		expired.Score == nil || expired.State != core.StateScored || expired.OutputMAC == "" {
		t.Errorf("c01 after the expiry: output %v scores %+v score %v state %s; want no output, no reason, its numbers kept",
			expired.Output, expired.Scores, expired.Score, expired.State)
	}
	if kept.Output == nil || len(kept.Scores) != 1 || kept.Scores[0].Reason == "" {
		t.Errorf("c02, not expired: output %v scores %+v; want both kept", kept.Output, kept.Scores)
	}
	if !kept.OutputExpiresAt.After(time.Now()) {
		t.Errorf("c02 expires at %s, want later", kept.OutputExpiresAt)
	}
}

// A generated run's outputs expire at tests.output_days, whatever tests.imported_output_days says. Exported and
// imported again, they follow the project's settings: with neither tests.output_days nor tests.imported_output_days
// set, the import stores its outputs with no expiry and the loop leaves them alone; with tests.output_days set and
// tests.imported_output_days absent, they expire tests.output_days after the import, so an export and an import
// cannot keep an output past the admin's retention.
func TestExpireLoopImportedOutputs(t *testing.T) {
	ctx := context.Background()
	e := smokeEnv(t, 2)
	e.Put(t, core.KindSettings, "project", map[string]any{"tests": map[string]any{"output_days": 10, "imported_output_days": 30}})
	run := doneRun(t, e, defaultRun)
	for _, r := range e.Results(t, run.ID) {
		if want := run.CreatedAt.AddDate(0, 0, 10); r.OutputExpiresAt == nil || !r.OutputExpiresAt.Equal(want) {
			t.Fatalf("generated result %s expires at %v, want %s", r.CaseID, r.OutputExpiresAt, want)
		}
	}
	resp, export := e.Srv.Do(t, "GET", "/admin/v1/eval/runs/"+run.ID+"/export", "")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("export: %d %s", resp.StatusCode, export)
	}
	body, err := json.Marshal(map[string]string{"file": string(export)})
	if err != nil {
		t.Fatal(err)
	}
	reimport := func() (id string, at time.Time) {
		t.Helper()
		at = time.Now()
		resp, out := e.Srv.Do(t, "POST", "/admin/v1/eval/import?format=bobr", string(body))
		var ans struct {
			Runs []core.EvalRun `json:"runs"`
		}
		if resp.StatusCode != http.StatusOK || json.Unmarshal(out, &ans) != nil || len(ans.Runs) != 1 {
			t.Fatalf("import: %d %s", resp.StatusCode, out)
		}
		return ans.Runs[0].ID, at
	}

	e.Put(t, core.KindSettings, "project", map[string]any{"tests": map[string]any{"run_cap_usd": 5}})
	kept, _ := reimport()
	for _, r := range e.Results(t, kept) {
		if r.Output == nil || r.OutputExpiresAt != nil {
			t.Fatalf("imported result %s, no retention set: output %v expiring at %v; want an output that never expires",
				r.CaseID, r.Output, r.OutputExpiresAt)
		}
	}

	e.Put(t, core.KindSettings, "project", map[string]any{"tests": map[string]any{"output_days": 7}})
	limited, at := reimport()
	for _, r := range e.Results(t, limited) {
		low, high := at.AddDate(0, 0, 7).Add(-time.Second), time.Now().AddDate(0, 0, 7).Add(time.Second)
		if r.Output == nil || r.OutputExpiresAt == nil || r.OutputExpiresAt.Before(low) || r.OutputExpiresAt.After(high) {
			t.Fatalf("imported result %s, output_days 7: output %v expiring at %v; want it to expire 7 days from the import",
				r.CaseID, r.Output, r.OutputExpiresAt)
		}
	}

	if _, err := e.Srv.Store.Pool().Exec(ctx, `UPDATE eval_results SET output_expires_at = now() - interval '1 hour'
		WHERE run_id = ANY($1::uuid[])`, []string{run.ID, limited}); err != nil {
		t.Fatal(err)
	}
	loopRound(t, e, "expire")
	for _, id := range []string{run.ID, limited} {
		for _, r := range e.Results(t, id) {
			if r.Output != nil {
				t.Errorf("result %s of run %s kept its output past its expiry", r.CaseID, id)
			}
		}
	}
	for _, r := range e.Results(t, kept) {
		if r.Output == nil || len(r.Scores) != 1 || r.Scores[0].Reason == "" {
			t.Errorf("imported result %s after the loop: output %v, scores %+v; want both kept", r.CaseID, r.Output, r.Scores)
		}
	}
}
