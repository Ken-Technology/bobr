// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
)

func TestWriteStoreErrorCheckAndForbidden(t *testing.T) {
	a, _ := testAPI()
	serve := func(f ErrorFormat, err error) (int, map[string]any) {
		t.Helper()
		rec := httptest.NewRecorder()
		a.writeStoreError(rec, f, err)
		var v map[string]any
		if err := json.Unmarshal(rec.Body.Bytes(), &v); err != nil {
			t.Fatalf("%v: %s", err, rec.Body)
		}
		return rec.Code, v
	}
	checks := []core.CheckResult{{Name: "variables", OK: false, Message: "the new version needs plan"}, {Name: "render", OK: true}}
	ce := fmt.Errorf("label production: %w", &core.CheckError{Checks: checks})

	code, v := serve(FormatAdmin, ce)
	e, _ := v["error"].(map[string]any)
	wantChecks := []any{
		map[string]any{"name": "variables", "ok": false, "message": "the new version needs plan"},
		map[string]any{"name": "render", "ok": true},
	}
	if code != http.StatusConflict || e["code"] != "check_failed" ||
		e["message"] != "label production: checks failed: variables: the new version needs plan" ||
		!reflect.DeepEqual(e["checks"], wantChecks) {
		t.Errorf("check error: %d %v", code, v)
	}

	// In another format the code and status hold, without the checks.
	code, v = serve(FormatOpenAI, ce)
	if e, _ := v["error"].(map[string]any); code != http.StatusConflict || e["code"] != "check_failed" || e["checks"] != nil {
		t.Errorf("check error, openai format: %d %v", code, v)
	}

	code, v = serve(FormatAdmin, core.Errorf(core.ErrCheckFailed, "the move failed its checks"))
	if e, _ := v["error"].(map[string]any); code != http.StatusConflict || e["code"] != "check_failed" ||
		e["message"] != "the move failed its checks" || e["checks"] != nil {
		t.Errorf("plain check failure: %d %v", code, v)
	}

	code, v = serve(FormatAdmin, core.Errorf(core.ErrForbidden, "label production is protected; moving it needs admin"))
	if e, _ := v["error"].(map[string]any); code != http.StatusForbidden || e["code"] != "forbidden" ||
		e["message"] != "label production is protected; moving it needs admin" {
		t.Errorf("forbidden: %d %v", code, v)
	}

	// Errors with no check keep their answers.
	code, v = serve(FormatAdmin, core.Errorf(core.ErrConflict, "in use"))
	if e, _ := v["error"].(map[string]any); code != http.StatusConflict || e["code"] != "conflict" || e["checks"] != nil {
		t.Errorf("conflict: %d %v", code, v)
	}
}
