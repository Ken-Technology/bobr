// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package core

import "context"

// KindTenantDeletion is the change-only kind a tenant data delete writes: named by the tenant, with the reason, the
// scope (the whole tenant, or one session's scores) and the counts.
const KindTenantDeletion Kind = "tenant_deletion"

// The scopes a tenant_deletion change names.
const (
	TenantDeleteAll           = "tenant"         // everything the tenant owns
	TenantDeleteSessionScores = "session_scores" // the scores of one of the tenant's sessions
)

// TenantKeepUsage is the one thing a tenant data delete can keep (keep=usage): the tenant's ledger rows stay as usage
// records, with every column that can hold or point at its content cleared, so spend, budgets, limits and rollups read
// the same totals after the delete as before it.
const TenantKeepUsage = "usage"

// ValidTenantKeep reports whether keep is a value a tenant data delete takes: "" (keep nothing) or TenantKeepUsage.
func ValidTenantKeep(keep string) bool { return keep == "" || keep == TenantKeepUsage }

// TenantDeletion counts what a tenant data delete removed, or on a dry run would remove, by kind, and the usage rows a
// keep=usage delete kept. Every count is present, 0 included, so a caller can tell an empty tenant from a field it
// does not know.
type TenantDeletion struct {
	Calls          int64 `json:"calls"`           // ledger rows, every attempt; 0 when the delete keeps usage
	KeptCalls      int64 `json:"kept_calls"`      // ledger rows kept as usage records, their content cleared (keep=usage)
	Captures       int64 `json:"captures"`        // the stored text of its calls and of its traces' spans
	CallPrefixes   int64 `json:"call_prefixes"`   // the prompt-prefix records of its calls (cache planning)
	CallVerdicts   int64 `json:"call_verdicts"`   // the per-item answers of its evaluation calls
	Scores         int64 `json:"scores"`          // scores on its calls, traces, spans, sessions and eval results
	LabelItems     int64 `json:"label_items"`     // label queue items on its calls, traces, sessions and eval results
	Outcomes       int64 `json:"outcomes"`        // A/B outcomes that name the tenant
	EvalRuns       int64 `json:"eval_runs"`       // imported eval runs that name the tenant, and the runs made from them
	EvalResults    int64 `json:"eval_results"`    // the results of those runs, and results on its calls, traces and sessions
	Traces         int64 `json:"traces"`          // whole traces
	Spans          int64 `json:"spans"`           // their spans, and the tenant's spans in another tenant's trace
	Comments       int64 `json:"comments"`        // comments on its traces, spans and sessions
	Media          int64 `json:"media"`           // media of its traces and of its spans in another tenant's trace
	PromptVersions int64 `json:"prompt_versions"` // prompt archive versions that name the tenant
	ABArchive      int64 `json:"ab_archive"`      // archived A/B experiments that name the tenant, with their readouts and assignments
	TenantKeys     int64 `json:"tenant_keys"`     // its own vendor keys, live and revoked
	Picks          int64 `json:"picks"`           // its stored picks
	CacheEntries   int64 `json:"cache_entries"`   // response cache entries, as bobr cache purge --tenant selects them
	BatchRows      int64 `json:"batch_rows"`      // its batch rows deleted, with their request and result: ended, or queued and canceled first
}

// Add adds d's counts to t.
func (t *TenantDeletion) Add(d TenantDeletion) {
	t.Calls += d.Calls
	t.KeptCalls += d.KeptCalls
	t.Captures += d.Captures
	t.CallPrefixes += d.CallPrefixes
	t.CallVerdicts += d.CallVerdicts
	t.Scores += d.Scores
	t.LabelItems += d.LabelItems
	t.Outcomes += d.Outcomes
	t.EvalRuns += d.EvalRuns
	t.EvalResults += d.EvalResults
	t.Traces += d.Traces
	t.Spans += d.Spans
	t.Comments += d.Comments
	t.Media += d.Media
	t.PromptVersions += d.PromptVersions
	t.ABArchive += d.ABArchive
	t.TenantKeys += d.TenantKeys
	t.Picks += d.Picks
	t.CacheEntries += d.CacheEntries
	t.BatchRows += d.BatchRows
}

// SessionScoreDeletion counts what a session scores delete removed, or on a dry run would remove. Every count is
// present, 0 included.
type SessionScoreDeletion struct {
	Scores      int64 `json:"scores"`       // scores on the session, its calls, traces and spans, and its imported results
	EvalResults int64 `json:"eval_results"` // results of the session in the tenant's imported runs, and the runs made from them
	LabelItems  int64 `json:"label_items"`  // label queue items on those results
}

// TenantRemaining counts what of the tenant a delete found left at its end: rows written while it ran, such as calls
// of traffic that did not stop. Each kind is one indexed lookup by the tenant, in its last transaction, but Spans and
// BatchRows, read just before it. It does not look at captures, trace summaries, or spans of traces summed up since
// they came.
type TenantRemaining struct {
	Calls        int64 `json:"calls"`         // ledger rows; with keep=usage, those that still hold content
	Spans        int64 `json:"spans"`         // spans of traces not summed up yet, such as an agent span that came last
	EvalRuns     int64 `json:"eval_runs"`     // eval runs that name the tenant
	TenantKeys   int64 `json:"tenant_keys"`   // its own vendor keys
	Picks        int64 `json:"picks"`         // its stored picks
	CacheEntries int64 `json:"cache_entries"` // response cache entries
	BatchRows    int64 `json:"batch_rows"`    // its batch rows left: still running, or of a job whose vendor batch is still polled late
}

// TenantDeleteResult is what a tenant data delete answers. ForgottenKeys are the ids of the live tenant keys it
// deleted, so the API can drop them from its own process; the JSON answer leaves them out. ChangeID is the run's last
// tenant_deletion change: done, or stopped when an error ended the run. A real run that reaches its end answers
// Complete, true when its last check found nothing of the tenant left, and Remaining, what that check found; a dry
// run answers neither. Keep is what the delete kept, TenantKeepUsage or "" (nothing), on a dry run too.
type TenantDeleteResult struct {
	Tenant        string           `json:"tenant"`
	Keep          string           `json:"keep,omitempty"`
	DryRun        bool             `json:"dry_run"`
	Counts        TenantDeletion   `json:"counts"`
	ChangeID      int64            `json:"change_id,omitempty"`
	Complete      *bool            `json:"complete,omitempty"`
	Remaining     *TenantRemaining `json:"remaining,omitempty"`
	ForgottenKeys []string         `json:"-"`
}

// SessionScoreDeleteResult is what a session scores delete answers.
type SessionScoreDeleteResult struct {
	Tenant   string               `json:"tenant"`
	Session  string               `json:"session"`
	DryRun   bool                 `json:"dry_run"`
	Counts   SessionScoreDeletion `json:"counts"`
	ChangeID int64                `json:"change_id,omitempty"`
}

// TenantDataStore deletes what one tenant owns. Embedded in Store.
type TenantDataStore interface {
	// DeleteTenantData deletes every row the tenant owns in project, in batches of their own transactions. The first
	// writes a tenant_deletion change with stage started and deletes the tenant's keys and picks; the last writes one
	// with stage done, the counts, and whether it found nothing of the tenant left (complete, remaining); a run an
	// error stops writes one with stage stopped and the counts so far. Running it again deletes what is left. A dry
	// run only reads, takes no lock a delete takes, counts what the delete would remove and writes nothing. tenant
	// must be a valid, non-empty tenant, and a.Reason non-empty unless dryRun. keep is "" or TenantKeepUsage: with
	// usage, the tenant's ledger rows stay as usage records, their content columns cleared, and everything else goes.
	DeleteTenantData(ctx context.Context, project, tenant, keep string, dryRun bool, a Audit) (TenantDeleteResult, error)
	// DeleteSessionScores deletes the scores of one session of the tenant: those on the session itself when nothing of
	// another tenant carries it (no call, trace or span, and no result of a run another tenant's import named), those
	// on the tenant's calls in it and on its traces of that session, and the results of the session in the runs an
	// import tagged with the tenant (and the runs made from them), with their scores and label items. It writes one
	// tenant_deletion change with the counts; a dry run only reads, counts and writes nothing.
	DeleteSessionScores(ctx context.Context, project, tenant, session string, dryRun bool, a Audit) (SessionScoreDeleteResult, error)
}
