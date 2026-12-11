// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api_test

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/eval/evaltest"
)

// eiImportKit imports the kit example, dated 2025-03-01, as an admin, and answers the run's id and when the import ran.
func eiImportKit(t *testing.T, e *evaltest.Env) (run string, before, after time.Time) {
	t.Helper()
	req, err := json.Marshal(map[string]any{
		"file": base64.StdEncoding.EncodeToString([]byte(eiExample(t, "kit-results.json"))), "encoding": "base64",
		"map": eiExample(t, "kit-map.yaml"), "at": "2025-03-01T10:00:00Z",
	})
	if err != nil {
		t.Fatal(err)
	}
	before = time.Now()
	resp, body := e.Srv.Do(t, "POST", "/admin/v1/eval/import?format=json", string(req))
	after = time.Now()
	dsWant(t, "import", resp, body, http.StatusOK)
	ans := dsDecode[eiAnswer](t, body)
	if len(ans.Runs) != 1 || ans.Results != 8 {
		t.Fatalf("import answered %s", body)
	}
	return ans.Runs[0].ID, before, after
}

// eiExpiresIn fails unless every result of run keeps its output and expires days after the import, which ran between
// before and after.
func eiExpiresIn(t *testing.T, e *evaltest.Env, run string, days int, before, after time.Time) {
	t.Helper()
	low, high := before.AddDate(0, 0, days).Add(-time.Second), after.AddDate(0, 0, days).Add(time.Second)
	for _, r := range e.Results(t, run) {
		if r.Output == nil || r.OutputExpiresAt == nil || r.OutputExpiresAt.Before(low) || r.OutputExpiresAt.After(high) {
			t.Fatalf("result %s: output %v expiring at %v; want it to expire %d days from the import, between %s and %s",
				r.CaseID, r.Output, r.OutputExpiresAt, days, low, high)
		}
	}
}

// With tests.imported_output_days set, an import keeps its outputs that many days from the import, whatever the run's
// own date and whatever tests.output_days says.
func TestImportOutputsExpireAtImportedOutputDays(t *testing.T) {
	e := evaltest.Start(t)
	e.Put(t, core.KindSettings, "project", map[string]any{"tests": map[string]any{"output_days": 7, "imported_output_days": 30}})
	run, before, after := eiImportKit(t, e)
	eiExpiresIn(t, e, run, 30, before, after)
	if n, err := e.Srv.Store.ExpireOutputs(context.Background(), time.Now()); err != nil || n != 0 {
		t.Fatalf("ExpireOutputs now: %d, %v; want none expired", n, err)
	}
}

// An admin's tests.output_days binds imports too: with tests.imported_output_days absent, an import's outputs expire
// tests.output_days after the import, and the sweep deletes them. tests.imported_output_days 0 keeps them, and with
// neither set they are kept as well.
func TestImportOutputsFollowOutputDays(t *testing.T) {
	ctx := context.Background()
	e := evaltest.Start(t)

	unset, _, _ := eiImportKit(t, e)
	for _, r := range e.Results(t, unset) {
		if r.Output == nil || r.OutputExpiresAt != nil {
			t.Fatalf("no settings: result %s, output %v expiring at %v; want it kept forever", r.CaseID, r.Output, r.OutputExpiresAt)
		}
	}

	e.Put(t, core.KindSettings, "project", map[string]any{"tests": map[string]any{"output_days": 7}})
	short, before, after := eiImportKit(t, e)
	eiExpiresIn(t, e, short, 7, before, after)

	e.Put(t, core.KindSettings, "project", map[string]any{"tests": map[string]any{"output_days": 7, "imported_output_days": 0}})
	forever, _, _ := eiImportKit(t, e)
	for _, r := range e.Results(t, forever) {
		if r.Output == nil || r.OutputExpiresAt != nil {
			t.Fatalf("imported_output_days 0: result %s, output %v expiring at %v; want it kept forever", r.CaseID, r.Output, r.OutputExpiresAt)
		}
	}

	if n, err := e.Srv.Store.ExpireOutputs(ctx, time.Now().AddDate(1, 0, 0)); err != nil || n != 8 {
		t.Fatalf("ExpireOutputs a year on: %d, %v; want the 8 outputs of the import under output_days 7", n, err)
	}
	for run, kept := range map[string]bool{unset: true, short: false, forever: true} {
		for _, r := range e.Results(t, run) {
			if (r.Output != nil) != kept {
				t.Errorf("run %s, result %s keeps its output: %v, want %v", run, r.CaseID, r.Output != nil, kept)
			}
		}
	}
}
