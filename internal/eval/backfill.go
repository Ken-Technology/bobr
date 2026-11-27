// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package eval

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"math"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/Ken-Technology/bobr/internal/capture"
	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/eval/fromcalls"
)

// Backfill and online runs score production calls of the suite's operation with the candidate recorded,
// the answer each call already got: the planner sets each item's output, so nothing is generated and the
// run's ledger rows are its judges' only. Each item is a call: its case id and call id are the call id, so
// each result and each score points at the call. The planner counts what it did with every call it read
// (the funnel) and the end hook writes it into the run's summary. Errors name run ids and call ids only.

func init() {
	RegisterPlanner(core.RunKindBackfill, callsPlanner{})
	RegisterPlanner(core.RunKindOnline, callsPlanner{})
	RegisterStartCheck(callsStart)
	RegisterEndHook(funnelEnd)
}

const (
	shareSalt   = "bobr:backfill-sample:v1" // the salt of callShare
	onlineFloor = 20                        // the calls of a variant an online run keeps at least, when it had that many
	callsPage   = 500                       // the rows one ListCalls answers
	// lateRows is how long after a window's until the planner reads the ledger at the earliest, for a
	// window that ended at most that long ago: a call's row is written in a batch up to 200ms after it
	// was recorded, so a backfill up to now misses none.
	lateRows = time.Second
)

// maxCallItems is the most calls one backfill or online run scores: past it, the sampled calls with
// the smallest share. callsScanLimit is the most ledger rows its planner reads. Variables, so a test
// can lower them.
var (
	maxCallItems   = 10_000
	callsScanLimit = 100_000
)

// funnels holds the funnel the planner counted for each run, by run id, until the end hook takes it.
// A resumed run's planner counts it again.
var funnels sync.Map

// callShare is a call's place in a sample, in [0, 1): the first 8 bytes of
// sha256("bobr:backfill-sample:v1" 0x00 id), big-endian, over 2^64. The same id always has the same share.
func callShare(id string) float64 {
	sum := sha256.Sum256([]byte(shareSalt + "\x00" + id))
	return float64(binary.BigEndian.Uint64(sum[:8])) / math.Exp2(64)
}

// keepShare reports whether a backfill with share p keeps a call: callShare(id) < p. A p of 1 keeps every call.
func keepShare(id string, p float64) bool {
	return p >= 1 || callShare(id) < p
}

// keepPerVariant answers the calls an online run with share p keeps: of a variant's n calls, the
// k = max(ceil(p × n), min(20, n)) with the smallest share, so a small arm still gets calls scored.
func keepPerVariant(byVariant map[string][]string, p float64) map[string]bool {
	kept := map[string]bool{}
	for _, ids := range byVariant {
		n := len(ids)
		// The small slack keeps a product such as 0.07 × 100 = 7.000000000000001 from rounding up to 8.
		k := min(max(int(math.Ceil(p*float64(n)-1e-9)), min(onlineFloor, n)), n)
		for _, id := range smallestShares(ids, k) {
			kept[id] = true
		}
	}
	return kept
}

// smallestShares answers the k ids with the smallest callShare (ties by id), in that order.
func smallestShares(ids []string, k int) []string {
	type ranked struct {
		id    string
		share float64
	}
	rs := make([]ranked, len(ids))
	for i, id := range ids {
		rs[i] = ranked{id, callShare(id)}
	}
	slices.SortFunc(rs, func(a, b ranked) int { return cmp.Or(cmp.Compare(a.share, b.share), strings.Compare(a.id, b.id)) })
	out := make([]string, 0, min(k, len(rs)))
	for _, r := range rs[:min(k, len(rs))] {
		out = append(out, r.id)
	}
	return out
}

// scorableRow reports whether a row's call can be scored from it: status ok, a capture, not sensitive
// and not zero retention.
func scorableRow(r core.CallRow) bool {
	return r.Status == "ok" && r.HasCapture && !r.Sensitive && !zeroRetention(r.Privacy)
}

// scorable answers the first row of a call's rows its call can be scored from.
func scorable(rows []core.CallRow) (core.CallRow, bool) {
	for _, r := range rows {
		if scorableRow(r) {
			return r, true
		}
	}
	return core.CallRow{}, false
}

// zeroRetention reports whether a row's privacy requirement, such as "zdr, region=eu", asks for zero
// retention. One that does not parse counts as asking for it.
func zeroRetention(privacy string) bool {
	need, err := core.ParsePrivacy(privacy)
	return err != nil || (need != nil && need.ZDR)
}

// callsStart checks a backfill or online run of a call suite (trace_runs.go checks a trace or session suite's):
// only the server starts an online run, calls with a since, a share from 0 to 1 (0 means 1), the server as its
// executor and recorded as its only candidate. An empty until, or a backfill's until after now, becomes
// the time the run starts, which the run keeps, so a resumed run plans the same window; an online run's
// window is the loop's own. The run plans repeat 0 only, so its repeats are 1.
func callsStart(_ context.Context, x *Exec, p core.Principal) error {
	run := x.Run
	if run.Kind != core.RunKindBackfill && run.Kind != core.RunKindOnline {
		return nil
	}
	if s := run.Specs.Suite; s != nil && s.Subject != "" && s.Subject != core.SubjectCall {
		return nil // a trace or session suite: traceStartCheck runs its backfill as trace_backfill and refuses online
	}
	if run.Kind == core.RunKindOnline && !serverPrincipal(p) {
		return core.Errorf(core.ErrForbidden, "the server starts online runs for suites with an online block: start a backfill instead")
	}
	if run.CallFilter == nil || run.CallFilter.Since.IsZero() {
		return core.Errorf(core.ErrInvalid, "a %s run needs calls.since", run.Kind)
	}
	calls := *run.CallFilter
	if now := x.Svc.clock.Now().UTC(); calls.Until.IsZero() || (run.Kind == core.RunKindBackfill && calls.Until.After(now)) {
		calls.Until = now
	}
	switch {
	case !calls.Since.Before(calls.Until):
		return core.Errorf(core.ErrInvalid, "calls.since must be before calls.until")
	case !(calls.Share >= 0 && calls.Share <= 1):
		return core.Errorf(core.ErrInvalid, "calls.share must be above 0 and at most 1 (0 means 1)")
	case run.Executor != core.ExecutorServer:
		return core.Errorf(core.ErrInvalid, "a %s run runs on the server", run.Kind)
	case len(run.Candidates) != 1 || run.Candidates[0].Kind != core.CandidateRecorded:
		return core.Errorf(core.ErrInvalid, "a %s run's only candidate is recorded: the answer each call already got", run.Kind)
	}
	run.CallFilter, run.Repeats = &calls, 1
	return nil
}

// callsPlanner plans a backfill or online run: one item per sampled scorable production call of the
// suite's operation in the run's window, at most maxCallItems, from the first callsScanLimit ledger rows.
type callsPlanner struct{}

// planCall is what the planner keeps of one call while it reads the ledger.
type planCall struct {
	row      core.CallRow // the scorable row: the fields a case needs
	scorable bool
}

func (callsPlanner) Plan(ctx context.Context, x *Exec) ([]*Item, error) {
	run, s := x.Run, x.Svc
	suite, window := run.Specs.Suite, run.CallFilter
	switch {
	case suite == nil:
		return nil, core.Errorf(core.ErrInvalid, "run %s has no suite", run.ID)
	case window == nil:
		return nil, core.Errorf(core.ErrInvalid, "run %s has no calls to score", run.ID)
	}
	p := window.Share
	if p == 0 {
		p = 1
	}
	// A window that ended in the last second, such as a backfill up to the time it started, waits for that
	// second's rows. One that ends later than now does not wait: its rows are not all made yet.
	if wait := window.Until.Add(lateRows).Sub(s.clock.Now()); wait > 0 && wait <= lateRows {
		select {
		case <-time.After(wait):
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}

	// The production rows of the window, grouped by call id in the order the ledger answers them.
	var order []string
	calls := map[string]*planCall{}
	untagged := false
	f := core.CallFilter{Operation: suite.Operation, Since: window.Since, Until: window.Until, Source: core.SourceGateway,
		Tagged: &untagged, Limit: callsPage}
	for read := 0; ; {
		rows, next, err := s.store.ListCalls(ctx, run.Project, f)
		if err != nil {
			return nil, err
		}
		if room := callsScanLimit - read; len(rows) >= room {
			if len(rows) > room || next != "" {
				s.log.Warn("eval: a run's window holds more ledger rows than a run reads; the rest are left out", "run_id", run.ID, "rows", callsScanLimit)
			}
			rows, next = rows[:room], ""
		}
		read += len(rows)
		for _, r := range rows {
			// The filter leaves out other sources and tagged rows; this keeps a store that ignores it honest.
			if r.Source != core.SourceGateway || r.Run != "" {
				continue
			}
			c := calls[r.CallID]
			if c == nil {
				c = &planCall{}
				calls[r.CallID] = c
				order = append(order, r.CallID)
			}
			if !c.scorable && scorableRow(r) {
				c.row = core.CallRow{CallID: r.CallID, Variant: r.Variant, Tenant: r.Tenant, Entity: r.Entity, UnitKey: r.UnitKey}
				c.scorable = true
			}
		}
		if next == "" || len(rows) == 0 {
			break
		}
		f.Cursor = next
	}

	// Every call read is counted once: no capture, not sampled, or sampled.
	var fn core.Funnel
	var ids []string
	byVariant := map[string][]string{}
	for _, id := range order {
		c := calls[id]
		if !c.scorable {
			fn.SkippedNoCapture++
			continue
		}
		ids = append(ids, id)
		byVariant[c.row.Variant] = append(byVariant[c.row.Variant], id)
	}
	keep := func(id string) bool { return keepShare(id, p) }
	if run.Kind == core.RunKindOnline {
		kept := keepPerVariant(byVariant, p)
		keep = func(id string) bool { return kept[id] }
	}

	cand, err := core.ParseCandidate(core.CandidateRecorded)
	if err != nil {
		return nil, err
	}
	// An operation marked sensitive since its calls were made keeps their scores but no output or reason.
	snap, err := s.registry.Snapshot(run.Project)
	if err != nil {
		return nil, err
	}
	op, known := snap.Operations[suite.Operation]
	noStore := known && op.Sensitive

	var sampled []string
	for _, id := range ids {
		if keep(id) {
			sampled = append(sampled, id)
		}
	}
	// Past maxCallItems, the calls with the smallest share: the same window and share keep the same calls.
	if len(sampled) > maxCallItems {
		sampled = smallestShares(sampled, maxCallItems)
	}
	fn.SkippedSampling = len(ids) - len(sampled)

	items := []*Item{}
	for _, id := range sampled {
		// Only a sampled call's capture is read; one that is gone by now counts as no capture.
		c, err := s.callCase(ctx, run.Project, calls[id].row)
		if errors.Is(err, errTextGone) {
			fn.SkippedNoCapture++
			continue
		}
		if err != nil {
			return nil, err
		}
		c.Split = core.SplitDev
		items = append(items, &Item{ResultID: core.ResultID(run.ID, id, cand.Raw, 0), Case: c, Candidate: cand,
			Split: core.SplitDev, CallID: id, Output: c.Recorded, NoStore: noStore})
	}
	fn.Sampled = len(items)
	funnels.Store(run.ID, fn)
	return items, nil
}

// callCase opens a call's capture as a case (fromcalls.CaseFrom): the request sent, cleared of its
// transport and cache fields, and the answer as the recorded output. A capture that is gone, truncated,
// does not open or does not decode answers errTextGone.
func (s *Service) callCase(ctx context.Context, project string, row core.CallRow) (core.Case, error) {
	a := s.API()
	if a == nil {
		return core.Case{}, errNotBound
	}
	rd, ok := a.Parts().Capturer.(captureReader)
	if !ok {
		return core.Case{}, errTextGone
	}
	req, resp, truncated, err := rd.Read(ctx, project, row.CallID)
	switch {
	case errors.Is(err, capture.ErrCannotOpen):
		s.log.Warn("eval: a capture cannot be decrypted", "call_id", row.CallID)
		return core.Case{}, errTextGone
	case errors.Is(err, core.ErrNotFound), err == nil && truncated:
		return core.Case{}, errTextGone
	case err != nil:
		return core.Case{}, err
	}
	c, err := fromcalls.CaseFrom(row, req, resp)
	if err != nil {
		return core.Case{}, errTextGone
	}
	return c, nil
}

// funnelEnd writes the funnel the planner counted into a backfill or online run's summary: all zero
// when the planner counted none. Other runs are left alone.
func funnelEnd(_ context.Context, x *Exec) error {
	run := x.Run
	if run.Kind != core.RunKindBackfill && run.Kind != core.RunKindOnline {
		return nil
	}
	var fn core.Funnel
	if v, ok := funnels.LoadAndDelete(run.ID); ok {
		fn = v.(core.Funnel)
	}
	if run.Summary == nil {
		run.Summary = &core.RunSummary{}
	}
	run.Summary.Funnel = &fn
	return nil
}
