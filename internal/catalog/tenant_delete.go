// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package catalog

import (
	"encoding/json"
	"fmt"
	"io"
	"net/url"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
)

// bobr tenant delete and bobr tenant delete-session-scores: the tenant data delete. Both are audited writes that need
// an admin key or one with the tenant_data grant, and a note unless --dry-run, and both are CLI only: deleting a
// customer's data cannot be undone, so it is a step a person takes, never a tool an agent picks.

// tenantDeleteTimeout is how long the CLI waits for a tenant delete: a large tenant's runs for minutes.
const tenantDeleteTimeout = 30 * time.Minute

func init() {
	register(Command{
		Path: []string{"tenant", "delete"},
		Summary: "Delete everything one tenant owns: its ledger rows, traces, sessions' scores, imported runs and prompts, " +
			"A/B outcomes, tenant keys, picks and cache entries; --dry-run counts them, --keep-usage keeps its ledger rows as usage",
		Args: []Arg{
			{Name: "tenant", Kind: ArgString, Positional: true, Required: true, Help: "the tenant, as calls send it in X-Bobr-Tenant"},
			{Name: "keep-usage", Kind: ArgBool, Help: "keep the tenant's ledger rows as usage records (time, operation, model, " +
				"vendor, tokens, cost) with their content cleared, so spend, budgets and limits read the same totals; the rest goes"},
		},
		Write:    true,
		CLIOnly:  true,
		NoteHelp: "why the tenant's data is deleted, kept on its tenant_deletion change; required unless --dry-run; the delete needs a key with admin or tenant_data",
		Build: func(v Values) (Request, error) {
			tenant, err := pathSegment("tenant", v.String("tenant"))
			if err != nil {
				return Request{}, err
			}
			req := Request{Method: "DELETE", Path: "/admin/v1/tenants/" + tenant + "/data", Timeout: tenantDeleteTimeout}
			if v.Bool("keep-usage") {
				req.Query = url.Values{"keep": {core.TenantKeepUsage}}
			}
			return req, nil
		},
		Print: printTenantDelete,
	})
	register(Command{
		Path: []string{"tenant", "delete-session-scores"},
		Summary: "Delete the scores of one of a tenant's sessions: on the session itself, on the tenant's calls and traces in it, " +
			"and its results in the tenant's imported runs",
		Args: []Arg{
			{Name: "tenant", Kind: ArgString, Positional: true, Required: true, Help: "the tenant, as calls send it in X-Bobr-Tenant"},
			{Name: "session", Kind: ArgString, Positional: true, Required: true, Help: "the session, as calls send it in X-Bobr-Session"},
		},
		Write:    true,
		CLIOnly:  true,
		NoteHelp: "why the scores are deleted, kept on the tenant_deletion change; required unless --dry-run; the delete needs a key with admin or tenant_data",
		Build: func(v Values) (Request, error) {
			tenant, err := pathSegment("tenant", v.String("tenant"))
			if err != nil {
				return Request{}, err
			}
			session, err := pathSegment("session", v.String("session"))
			if err != nil {
				return Request{}, err
			}
			return Request{Method: "DELETE", Path: "/admin/v1/tenants/" + tenant + "/sessions/" + session + "/scores"}, nil
		},
		Print: printSessionScoresDelete,
	})
}

// tenantDeleteRows are the counts of a tenant delete in the order printTenantDelete shows them, with their names.
func tenantDeleteRows(d core.TenantDeletion) []struct {
	name string
	n    int64
} {
	return []struct {
		name string
		n    int64
	}{
		{"calls", d.Calls}, {"kept_calls", d.KeptCalls}, {"captures", d.Captures}, {"call_prefixes", d.CallPrefixes},
		{"call_verdicts", d.CallVerdicts}, {"scores", d.Scores}, {"label_items", d.LabelItems}, {"outcomes", d.Outcomes},
		{"eval_runs", d.EvalRuns}, {"eval_results", d.EvalResults}, {"traces", d.Traces}, {"spans", d.Spans},
		{"comments", d.Comments}, {"media", d.Media}, {"prompt_versions", d.PromptVersions}, {"ab_archive", d.ABArchive},
		{"tenant_keys", d.TenantKeys}, {"picks", d.Picks}, {"cache_entries", d.CacheEntries}, {"batch_rows", d.BatchRows},
	}
}

// printTenantDelete prints a line that says what happened, then each kind with a count above 0, one per line. A
// delete that keeps usage says so, and counts the usage rows it kept as kept_calls.
func printTenantDelete(w io.Writer, body []byte) error {
	var res core.TenantDeleteResult
	if err := json.Unmarshal(body, &res); err != nil {
		return err
	}
	keeping := ""
	if res.Keep == core.TenantKeepUsage {
		keeping = ", keeping its usage rows"
	}
	deleted := res.Counts
	deleted.KeptCalls = 0
	var head string
	switch {
	case deleted == (core.TenantDeletion{}) && res.DryRun:
		head = fmt.Sprintf("Tenant %s holds no data to delete%s", res.Tenant, keeping)
	case deleted == (core.TenantDeletion{}):
		head = fmt.Sprintf("Tenant %s held no data to delete%s (change %d)", res.Tenant, keeping, res.ChangeID)
	case res.DryRun:
		head = fmt.Sprintf("Would delete the data of tenant %s%s", res.Tenant, keeping)
	default:
		head = fmt.Sprintf("Deleted the data of tenant %s%s (change %d)", res.Tenant, keeping, res.ChangeID)
	}
	// A colon when count lines follow, a full stop when none does.
	end := ":"
	if res.Counts == (core.TenantDeletion{}) {
		end = "."
	}
	if _, err := fmt.Fprintln(w, head+end); err != nil {
		return err
	}
	for _, r := range tenantDeleteRows(res.Counts) {
		if r.n == 0 {
			continue
		}
		if _, err := fmt.Fprintf(w, "  %-16s %d\n", r.name, r.n); err != nil {
			return err
		}
	}
	if res.Complete == nil || *res.Complete || res.Remaining == nil {
		return nil
	}
	// Rows of the tenant came in while the delete ran: say what is left and how to finish.
	if _, err := fmt.Fprintf(w, "Not complete: tenant %s still has\n", res.Tenant); err != nil {
		return err
	}
	left := res.Remaining
	for _, r := range []struct {
		name string
		n    int64
	}{{"calls", left.Calls}, {"spans", left.Spans}, {"eval_runs", left.EvalRuns}, {"tenant_keys", left.TenantKeys},
		{"picks", left.Picks}, {"cache_entries", left.CacheEntries}, {"batch_rows", left.BatchRows}} {
		if r.n == 0 {
			continue
		}
		if _, err := fmt.Fprintf(w, "  %-16s %d\n", r.name, r.n); err != nil {
			return err
		}
	}
	wait := "wait a minute"
	if left.BatchRows > 0 {
		// A batch row goes once it has ended, and once its job's vendor batches are no longer polled for late answers.
		wait = "wait until its batch jobs and their vendor batches end and a minute more"
	}
	_, err := fmt.Fprintln(w, "Stop its traffic and revoke the keys bound to it, "+wait+" so queued captures and span "+
		"exports land, then run the delete again.")
	return err
}

// printSessionScoresDelete prints one line: how many scores of the session went, or would go, and how many imported
// results when any.
func printSessionScoresDelete(w io.Writer, body []byte) error {
	var res core.SessionScoreDeleteResult
	if err := json.Unmarshal(body, &res); err != nil {
		return err
	}
	what := fmt.Sprintf("%d scores", res.Counts.Scores)
	if res.Counts.EvalResults > 0 {
		what += fmt.Sprintf(" and %d imported results", res.Counts.EvalResults)
	}
	var err error
	if res.DryRun {
		_, err = fmt.Fprintf(w, "Would delete %s of session %s of tenant %s.\n", what, res.Session, res.Tenant)
	} else {
		_, err = fmt.Fprintf(w, "Deleted %s of session %s of tenant %s (change %d).\n", what, res.Session, res.Tenant, res.ChangeID)
	}
	return err
}
