// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api_test

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/eval/evaltest"
)

// TestImportTooManyResults: a file of more than 100,000 results is refused before anything is written.
func TestImportTooManyResults(t *testing.T) {
	e := evaltest.Start(t)
	var b strings.Builder
	b.WriteString(`{"type":"run","run":{"id":"big"}}` + "\n")
	const line = `{"type":"result","result":{"case_id":"c01","candidate":"variant:default"}}` + "\n"
	for range 100_001 {
		b.WriteString(line)
	}
	resp, body := e.Srv.Do(t, "POST", "/admin/v1/eval/import?format=bobr", eiBody(t, b.String(), ""))
	dsWant(t, "a file of 100,001 results", resp, body, http.StatusBadRequest, `"invalid"`,
		"the file holds 100001 results; an import takes at most 100000")
	if runs, _, err := e.Srv.Store.ListEvalRuns(context.Background(), e.Srv.Project, core.RunFilter{}); err != nil || len(runs) != 0 {
		t.Fatalf("the refusal made runs: %+v %v", runs, err)
	}
}
