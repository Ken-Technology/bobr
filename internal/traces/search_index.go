// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package traces

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"log/slog"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
)

// The job observability.trace_search (observability task 73): it keeps the full-text index of trace text true
// to each project's observability.traces.search_text, to the registry's sensitive rules and to the captures. It
// logs counts only: never a search term, a word or a text.

// SearchDeps are what one round reads.
type SearchDeps struct {
	Store     core.Store
	Snapshots interface {
		Snapshot(project string) (*core.Snapshot, error)
	}
	Reader core.CaptureReader // nil when captures are off: marks are dropped
	Now    func() time.Time
	Log    *slog.Logger
}

// Searcher runs the rounds of observability.trace_search and keeps, per project, the hash of the sensitive
// operations and zdr tenants it last swept for, and when.
type Searcher struct {
	mu     sync.Mutex
	hashes map[string]swept
}

// swept is the hash a sweep finished for, and when.
type swept struct {
	hash string
	at   time.Time
}

// resweepAfter is how long a sweep's hash is kept: past it the project is swept again even when its rules look
// the same, since another process may have indexed an owner while the rules were briefly different.
const resweepAfter = 10 * time.Minute

// NewSearcher answers a Searcher that has swept nothing yet: its first round sweeps every project with search on.
func NewSearcher() *Searcher { return &Searcher{hashes: map[string]swept{}} }

// searchCounts are what a round did, for its Debug line.
type searchCounts struct {
	claimed, indexed, requeued, dropped, backfilling int
	deleted                                          int64
}

// Round is one round of observability.trace_search, stopped after TextRound: sync the listed projects with their
// switch, drain the projects turned off, sweep the rows that became sensitive, index up to TextIndexBatch marks,
// and backfill the projects turned on. Each project is its own failure boundary: an error is logged at Warn with
// the project and the step, and the round goes on. It returns an error only when it cannot list the projects, read
// their switches or sync them while the round has time: a switch read as off would empty that project's index.
func (s *Searcher) Round(ctx context.Context, d SearchDeps) error {
	ctx, cancel := context.WithTimeout(ctx, core.TextRound)
	defer cancel()
	var c searchCounts
	warn := func(project, step string, err error) {
		d.Log.Warn("trace search: a step failed", "project", project, "step", step, "error", err)
	}
	projects, err := d.Store.ListProjects(ctx)
	if err != nil {
		return stopped(ctx, err)
	}
	on := map[string]bool{}
	for _, p := range projects {
		ts, err := ProjectSettings(ctx, d.Store, p)
		if err != nil {
			return stopped(ctx, err) // the next round reads it again
		}
		on[p] = ts.SearchText
	}
	if ctx.Err() != nil {
		return nil
	}
	if err := d.Store.SyncTextSearch(ctx, on); err != nil {
		return stopped(ctx, err)
	}

	budget := int64(core.TextDeleteBatch)
	for _, p := range projects {
		if !on[p] && budget > 0 && ctx.Err() == nil {
			n, err := d.Store.DeleteTraceText(ctx, p, nil, nil, int(budget))
			budget, c.deleted = budget-n, c.deleted+n
			if err != nil {
				warn(p, "drain", err)
			}
		}
	}

	snaps := map[string]*core.Snapshot{}
	for _, p := range projects {
		if !on[p] || ctx.Err() != nil {
			continue
		}
		snap, err := d.Snapshots.Snapshot(p)
		if err != nil {
			warn(p, "snapshot", err)
			continue
		}
		snaps[p] = snap
		budget = s.sweep(ctx, d, p, snap, budget, &c)
	}

	s.index(ctx, d, on, snaps, &c)

	for _, p := range projects {
		if on[p] && ctx.Err() == nil {
			done, err := d.Store.MarkTextBackfill(ctx, p, core.TextBackfillBatch)
			if err != nil {
				warn(p, "backfill", err)
			} else if !done {
				c.backfilling++
			}
		}
	}
	d.Log.Debug("trace search round", "claimed", c.claimed, "indexed", c.indexed, "requeued", c.requeued,
		"dropped", c.dropped, "deleted", c.deleted, "backfilling", c.backfilling)
	return nil
}

// stopped is err, or nil when the round's context ended: a round that ran out of time stops without an error.
func stopped(ctx context.Context, err error) error {
	if ctx.Err() != nil {
		return nil
	}
	return err
}

// sweep deletes, from the round's delete budget, the index rows of project p whose operation or tenant the
// snapshot makes sensitive, when those changed since the last sweep this process finished for p or that sweep is
// resweepAfter old. It answers the budget left.
func (s *Searcher) sweep(ctx context.Context, d SearchDeps, p string, snap *core.Snapshot, budget int64, c *searchCounts) int64 {
	ops, tenants, all := sensitiveLists(snap)
	sum := sha256.Sum256([]byte(strings.Join(ops, "\n") + "\x00" + strings.Join(tenants, "\n") + "\x00" + strconv.FormatBool(all)))
	hash := hex.EncodeToString(sum[:])
	s.mu.Lock()
	kept, ok := s.hashes[p]
	s.mu.Unlock()
	if ok && kept.hash == hash && d.Now().Sub(kept.at) < resweepAfter {
		return budget
	}
	if all {
		ops, tenants = nil, nil // every unregistered operation is sensitive: every row goes
	}
	for all || len(ops) > 0 || len(tenants) > 0 {
		if budget <= 0 || ctx.Err() != nil {
			return budget // the next round goes on
		}
		n, err := d.Store.DeleteTraceText(ctx, p, ops, tenants, int(budget))
		asked := budget
		budget, c.deleted = budget-n, c.deleted+n
		if err != nil {
			d.Log.Warn("trace search: a step failed", "project", p, "step", "sweep", "error", err)
			return budget
		}
		if n < asked {
			break
		}
	}
	s.mu.Lock()
	s.hashes[p] = swept{hash, d.Now()}
	s.mu.Unlock()
	return budget
}

// sensitiveLists answers what makes a stored owner of the snapshot's project sensitive: its operation is in ops
// (rules 1 and 2), its tenant in tenants (rule 3), or all (the defaults require zdr, or the snapshot cannot rule
// a rule out). Both lists are sorted and never nil.
func sensitiveLists(snap *core.Snapshot) (ops, tenants []string, all bool) {
	ops, tenants = []string{}, []string{}
	all = sensitiveOwner(snap, "", "")
	for name := range snap.Operations {
		if sensitiveOwner(snap, name, "") {
			ops = append(ops, name)
		}
	}
	ops = append(ops, snap.SkippedNames[core.KindOperation]...)
	for _, o := range snap.Overrides {
		if o.Tenant != "" && o.Settings.Privacy != nil && o.Settings.Privacy.ZDR {
			tenants = append(tenants, o.Tenant)
		}
	}
	slices.Sort(ops)
	slices.Sort(tenants)
	return slices.Compact(ops), slices.Compact(tenants), all
}

// sensitiveOwner is task 43's rules 1 to 3 (ownSensitive in internal/otlp, which is unexported and reads a span
// being ingested) over a stored owner: its operation is registered sensitive, or the snapshot cannot rule that out
// (the operation, or any group, override or settings object, was skipped); the settings merged for its operation
// (the project defaults when it is not registered) require zdr; or an override for its tenant requires zdr.
func sensitiveOwner(snap *core.Snapshot, operation, tenant string) bool {
	op, ok := snap.Operations[operation]
	if op.Sensitive || slices.Contains(snap.SkippedNames[core.KindOperation], operation) ||
		len(snap.SkippedNames[core.KindGroup]) > 0 || len(snap.SkippedNames[core.KindOverride]) > 0 ||
		len(snap.SkippedNames[core.KindSettings]) > 0 {
		return true
	}
	merged := snap.Settings.Defaults
	if ok {
		merged = core.MergeSettings(core.MergeSettings(snap.Settings.Defaults, snap.Groups[op.Group].Settings), op.Settings)
	}
	if merged.Privacy != nil && merged.Privacy.ZDR {
		return true
	}
	return tenant != "" && slices.ContainsFunc(snap.Overrides, func(o core.OverrideSpec) bool {
		return o.Tenant == tenant && o.Settings.Privacy != nil && o.Settings.Privacy.ZDR
	})
}

// index claims up to TextIndexBatch marks and writes the index rows of the ones it may index. A mark whose owner
// is not stored yet, or whose project's rules were not read, goes back with its first mark's time until
// TextOrphanKeep has passed; a mark the round had no time for goes back too. Every other mark is dropped: its
// project is off, its owner is outside a trace or sensitive, or its text is gone.
func (s *Searcher) index(ctx context.Context, d SearchDeps, on map[string]bool, snaps map[string]*core.Snapshot, c *searchCounts) {
	if ctx.Err() != nil {
		return
	}
	owners, err := d.Store.ClaimTextDirty(ctx, core.TextIndexBatch)
	if err != nil {
		d.Log.Warn("trace search: a step failed", "step", "claim", "error", err)
		return
	}
	c.claimed = len(owners)
	var rows []core.TraceTextRow
	var back []core.TextOwner
	for _, o := range owners {
		snap, young := snaps[o.Project], d.Now().Sub(o.MarkedAt) < core.TextOrphanKeep
		switch {
		case ctx.Err() != nil:
			back = append(back, o) // no time left: the next round
			continue
		case !on[o.Project] || d.Reader == nil:
		case (!o.Found || snap == nil) && young:
			back = append(back, o) // the owner is not stored yet, or the project's rules were not read
			continue
		case !o.Found || snap == nil || o.TraceID == "" || o.Sensitive || sensitiveOwner(snap, o.Operation, o.Tenant):
		default:
			if r, ok := textRow(ctx, d.Reader, o); ok {
				rows = append(rows, r)
				continue
			} else if ctx.Err() != nil {
				back = append(back, o) // the read was cut off by the round's end
				continue
			}
		}
		c.dropped++
	}
	// The writes outlive the round's end, briefly, so the marks claimed are not lost.
	wctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancel()
	if len(rows) > 0 {
		n, err := d.Store.PutTraceText(wctx, rows)
		c.indexed, c.dropped = n, c.dropped+len(rows)-n
		if err != nil {
			d.Log.Warn("trace search: a step failed", "step", "index", "error", err)
		}
	}
	if err := d.Store.RequeueTextDirty(wctx, back); err != nil {
		d.Log.Warn("trace search: a step failed", "step", "requeue", "error", err)
	}
	c.requeued = len(back)
}

// textRow reads an owner's capture and answers its index row: a span's sides through SpanSideText, a model
// call's through CallSidesText, each as its words joined by spaces. No capture, or no word: false.
func textRow(ctx context.Context, rd core.CaptureReader, o core.TextOwner) (core.TraceTextRow, bool) {
	req, resp, _, err := rd.Read(ctx, o.Project, o.CaptureID)
	if err != nil {
		return core.TraceTextRow{}, false
	}
	in, out := SpanSideText(req), SpanSideText(resp)
	if o.CallID != "" {
		in, out = CallSidesText(req, resp)
	}
	in, out = strings.Join(TextWords(in), " "), strings.Join(TextWords(out), " ")
	return core.TraceTextRow{CaptureID: o.CaptureID, Project: o.Project, TraceID: o.TraceID, SpanID: o.SpanID, CallID: o.CallID,
		Operation: o.Operation, Tenant: o.Tenant, Input: in, Output: out}, in != "" || out != ""
}
