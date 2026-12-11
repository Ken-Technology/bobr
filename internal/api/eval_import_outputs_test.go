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

// With tests.imported_output_days set, an import keeps its outputs that many days from the import, whatever the run's
// own date and whatever tests.output_days says.
func TestImportOutputsExpireAtImportedOutputDays(t *testing.T) {
	e := evaltest.Start(t)
	e.Put(t, core.KindSettings, "project", map[string]any{"tests": map[string]any{"output_days": 7, "imported_output_days": 30}})
	req, err := json.Marshal(map[string]any{
		"file": base64.StdEncoding.EncodeToString([]byte(eiExample(t, "kit-results.json"))), "encoding": "base64",
		"map": eiExample(t, "kit-map.yaml"), "at": "2025-03-01T10:00:00Z",
	})
	if err != nil {
		t.Fatal(err)
	}
	before := time.Now()
	resp, body := e.Srv.Do(t, "POST", "/admin/v1/eval/import?format=json", string(req))
	after := time.Now()
	dsWant(t, "import", resp, body, http.StatusOK)
	ans := dsDecode[eiAnswer](t, body)
	if len(ans.Runs) != 1 || ans.Results != 8 {
		t.Fatalf("import answered %s", body)
	}
	low, high := before.AddDate(0, 0, 30).Add(-time.Second), after.AddDate(0, 0, 30).Add(time.Second)
	for _, r := range e.Results(t, ans.Runs[0].ID) {
		if r.Output == nil || r.OutputExpiresAt == nil || r.OutputExpiresAt.Before(low) || r.OutputExpiresAt.After(high) {
			t.Fatalf("result %s: output %v expiring at %v; want it to expire 30 days from the import, between %s and %s",
				r.CaseID, r.Output, r.OutputExpiresAt, low, high)
		}
	}
	if n, err := e.Srv.Store.ExpireOutputs(context.Background(), time.Now()); err != nil || n != 0 {
		t.Fatalf("ExpireOutputs now: %d, %v; want none expired", n, err)
	}
}
