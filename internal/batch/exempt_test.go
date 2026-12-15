// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package batch_test

import (
	"net/http"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
)

// A row whose model a budget exempts is marked as a call is: budget_action exempt and budget_name the first
// enforced budget by name that exempts it; a budget that only observes never marks it. A money rule: a reader
// leaves exempt rows off a bill by budget_action.
func TestExemptRowMarked(t *testing.T) {
	h := newSched(t, `{}`)
	exempt := `"exempt":[{"models":["small-1"],"until":"` + time.Now().Add(48*time.Hour).UTC().Format(time.RFC3339) + `"}]`
	for name, spec := range map[string]string{
		"a-watch": `{"limit":1,"mode":"observe",` + exempt + `}`,
		"cap":     `{"limit":1000}`, // counts the row and acts on nothing
		"promo-b": `{"match":{"operation":["support.reply"]},"limit":1,` + exempt + `}`,
		"promo-c": `{"limit":1,` + exempt + `}`,
	} {
		h.srv.MustCLI(t, "set", "budget", name, "--spec", spec, "--reason", "test")
	}
	job := h.start(t, batchOnlySpec, chatRows("a", "b")...)
	h.round(t)
	h.pollAgain(t, job.ID)
	h.srv.Settle(t)
	ledger := h.ledger(t, job.ID)
	for c, id := range rowIDs(t, h, job.ID) {
		if rows := ledger[id]; len(rows) != 1 || rows[0].Status != "ok" || rows[0].BudgetAction != core.BudgetExempt || rows[0].BudgetName != "promo-b" {
			t.Errorf("ledger rows of %s: %+v, want one ok row marked exempt by promo-b", c, rows)
		}
	}
}

// A batch row's caller is its job's creator: a budget that exempts the row's model marks it only when its
// match.caller names that creator, never when it names another caller.
func TestExemptRowMarkedByCaller(t *testing.T) {
	h := newSched(t, `{}`)
	job := create(t, h.srv, "", createBody(batchOnlySpec, chatRows("a", "b")...))
	if job.CreatedBy == "" {
		t.Fatalf("job %+v has no creator", job)
	}
	exempt := `"exempt":[{"models":["small-1"],"until":"` + time.Now().Add(48*time.Hour).UTC().Format(time.RFC3339) + `"}]`
	for name, spec := range map[string]string{
		"a-other": `{"match":{"caller":["nightly-job"]},"limit":1,` + exempt + `}`,
		"b-mine":  `{"match":{"caller":["` + job.CreatedBy + `"]},"limit":1,` + exempt + `}`,
	} {
		h.srv.MustCLI(t, "set", "budget", name, "--spec", spec, "--reason", "test")
	}
	s, b := call(t, h.srv, "", "POST", "/v1/batch/jobs/"+job.ID+"/start", "")
	jobOf(t, s, b, http.StatusOK)
	h.round(t)
	h.pollAgain(t, job.ID)
	h.srv.Settle(t)
	ledger := h.ledger(t, job.ID)
	for c, id := range rowIDs(t, h, job.ID) {
		if rows := ledger[id]; len(rows) != 1 || rows[0].Caller != job.CreatedBy || rows[0].BudgetAction != core.BudgetExempt || rows[0].BudgetName != "b-mine" {
			t.Errorf("ledger rows of %s: %+v, want one row of caller %s marked exempt by b-mine", c, rows, job.CreatedBy)
		}
	}
}
