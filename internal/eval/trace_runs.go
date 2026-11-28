// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package eval

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"sync"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/eval/fromtraces"
	"github.com/Ken-Technology/bobr/internal/traces"
)

// Trace and session runs (observability task 75): a trace or session suite scores the traces, or the sessions,
// that its where picks and that ended in the run's window, each with the candidate recorded (its own final
// answer), as a trace_backfill run over a past range or a trace_online run the loop trace_online starts once
// traces settle. Each item is a case built as fromtraces builds one; no case is stored. A trace or session gets
// one item per suite: one already scored by another run of the suite is skipped. A sensitive one, one with no
// text and one gone are refused. The planner counts what it did with each and the end hook writes the counts.
// Nothing here logs a transcript or any span text: errors and log lines name ids only.

func init() {
	RegisterPlanner(core.RunKindTraceBackfill, tracePlanner{})
	RegisterPlanner(core.RunKindTraceOnline, tracePlanner{})
	RegisterStartCheck(traceStartCheck)
	RegisterEndHook(traceEndHook)
	RegisterLoop(Loop{Name: "trace_online", Every: time.Minute,
		Run: func(ctx context.Context, s *Service) error { return traceOnlineRound(ctx, s, s.clock.Now()) }})
}

const (
	traceOnlineMaxItems   = 200            // items a trace_online run scores
	traceBackfillMaxItems = 500            // items a trace_backfill run scores
	traceOnlineMaxGap     = 24 * time.Hour // the oldest watermark the loop starts from; backfill covers the rest
	skipAlreadyScored     = "already_scored"
	skipOverCap           = "over_cap"
	onlineShareSalt       = "bobr:trace-online:v1" // the salt of onlineShare
)

// traceCounts is what a trace run's planner counted, for its end hook (keyed by run id in traceRunCounts).
type traceCounts struct {
	sampled, notSampled int
	skipped             map[string]int
}

// traceRunCounts holds each trace run's counts, by run id, until its end hook takes them.
var traceRunCounts sync.Map

// onlineShare is the online sample value of a trace or session id for a suite, in [0, 1): the first 53 bits of
// sha256("bobr:trace-online:v1" + suite + id) over 2^53.
func onlineShare(suite, id string) float64 {
	sum := sha256.Sum256([]byte(onlineShareSalt + suite + id))
	return float64(binary.BigEndian.Uint64(sum[:8])>>11) / (1 << 53)
}

// traceRunKind reports whether a run kind is trace_backfill or trace_online.
func traceRunKind(kind string) bool {
	return kind == core.RunKindTraceBackfill || kind == core.RunKindTraceOnline
}

// tracePlanner plans a trace_backfill or trace_online run.
type tracePlanner struct{}

func (tracePlanner) Plan(ctx context.Context, x *Exec) ([]*Item, error) {
	run, s := x.Run, x.Svc
	suite, cf := run.Specs.Suite, run.CallFilter
	if suite == nil || cf == nil {
		return nil, fmt.Errorf("run %s has no window", run.ID)
	}
	where, err := traces.ParseWhere(suite.Where)
	if err != nil {
		return nil, fmt.Errorf("run %s: the suite's where does not parse: %w", run.ID, err)
	}
	until := cf.Until
	if until.IsZero() {
		until = run.CreatedAt
	}
	share := cmp.Or(cf.Share, 1)
	session := suite.Subject == core.SubjectSession

	// The candidates: at most FromTracesMaxRead traces (or sessions) of the window, oldest end first.
	type candidate struct{ id, tenant string }
	var cands []candidate
	f := core.TraceFilter{Where: where}
	if session {
		list, err := s.store.SettledSessions(ctx, run.Project, cf.Since, until, f, core.FromTracesMaxRead)
		if err != nil {
			return nil, err
		}
		for _, l := range list {
			cands = append(cands, candidate{id: l.SessionID})
		}
	} else {
		list, err := s.store.SettledTraces(ctx, run.Project, cf.Since, until, f, core.FromTracesMaxRead)
		if err != nil {
			return nil, err
		}
		for _, t := range list {
			cands = append(cands, candidate{t.TraceID, t.Tenant})
		}
	}

	var rd core.CaptureReader // nil when captures are off: every item then has no text
	if a := s.API(); a != nil {
		rd, _ = a.Parts().Capturer.(core.CaptureReader)
	}
	recorded, err := core.ParseCandidate(core.CandidateRecorded)
	if err != nil {
		return nil, err
	}
	maxItems := traceBackfillMaxItems
	if run.Kind == core.RunKindTraceOnline {
		maxItems = traceOnlineMaxItems
	}
	n := traceCounts{skipped: map[string]int{}}
	runs := map[string]string{} // run id to its suite, for the once rule
	items := []*Item{}
	for _, c := range cands {
		keep := keepShare(c.id, share)
		if run.Kind == core.RunKindTraceOnline {
			keep = onlineShare(run.Suite, c.id) < share
		}
		if !keep {
			n.notSampled++
			continue
		}
		done, err := scoredBySuite(ctx, x, session, c.id, runs)
		if err != nil {
			return nil, err
		}
		switch {
		case done:
			n.skipped[skipAlreadyScored]++
			continue
		case len(items) >= maxItems:
			n.skipped[skipOverCap]++
			continue
		}
		build := traces.Transcript
		if session {
			build = traces.SessionTranscript
		}
		tr, err := build(ctx, s.store, rd, run.Project, c.id)
		if reason, ok := traces.RefusalReason(err); ok {
			n.skipped[reason]++
			continue
		}
		if err != nil {
			return nil, err
		}
		tenant := c.tenant
		if session { // the session's first turn's tenant, as fromtraces reads it
			if t, err := s.store.GetTrace(ctx, run.Project, tr.Turns[0].TraceID); err == nil {
				tenant = t.Tenant
			}
		}
		cs := traceCase(session, c.id, tenant, tr)
		items = append(items, &Item{ResultID: core.ResultID(run.ID, cs.ID, recorded.Raw, 0), Case: cs, Candidate: recorded,
			Split: core.SplitDev, Output: cs.Recorded})
		n.sampled++
	}
	traceRunCounts.Store(run.ID, n)
	return items, nil
}

// traceCase is the case of a trace or session, built as fromtraces.Collect builds one: id t-<trace id> or its
// session case id, the transcript's input as one user message, its output as the recorded answer.
func traceCase(session bool, id, tenant string, tr *core.TraceTranscript) core.Case {
	c := core.Case{ID: "t-" + id, Split: core.SplitDev, Trace: tr, Meta: core.CaseMeta{Tenant: tenant},
		Input:    core.Request{Messages: []core.Message{{Role: core.RoleUser, Content: []core.ContentPart{{Type: core.PartText, Text: tr.Input}}}}},
		Recorded: &core.Response{Content: []core.ContentPart{{Type: core.PartText, Text: tr.Output}}}}
	if session {
		c.ID, c.Meta.SessionID = fromtraces.SessionCaseID(id), id
	} else {
		c.Meta.TraceID = id
	}
	return c
}

// scoredBySuite reports whether a trace (or session) has a score from another run of x's suite. runs caches
// each run's suite by id for one plan. The current run is left out, so a resumed run plans the same items.
func scoredBySuite(ctx context.Context, x *Exec, session bool, id string, runs map[string]string) (bool, error) {
	target := core.ScoreTarget{TraceID: id}
	if session {
		target = core.ScoreTarget{SessionID: id}
	}
	scores, err := x.Svc.store.ListTargetScores(ctx, x.Svc.keys, x.Run.Project, target)
	if err != nil {
		return false, err
	}
	for _, sc := range scores {
		if sc.RunID == "" || sc.RunID == x.Run.ID {
			continue
		}
		suite, ok := runs[sc.RunID]
		if !ok {
			r, err := x.Svc.store.GetEvalRun(ctx, x.Run.Project, sc.RunID)
			if err != nil && !errors.Is(err, core.ErrNotFound) {
				return false, err
			}
			if r != nil {
				suite = r.Suite
			}
			runs[sc.RunID] = suite
		}
		if suite == x.Run.Suite {
			return true, nil
		}
	}
	return false, nil
}

// traceEndHook writes a trace run's counts: summary.funnel, and context.skipped by reason (every reason above 0,
// {} for none), keeping the context's other keys.
func traceEndHook(_ context.Context, x *Exec) error {
	run := x.Run
	if !traceRunKind(run.Kind) {
		return nil
	}
	var n traceCounts
	if v, ok := traceRunCounts.LoadAndDelete(run.ID); ok {
		n = v.(traceCounts)
	}
	if run.Summary == nil {
		run.Summary = &core.RunSummary{}
	}
	run.Summary.Funnel = &core.Funnel{Sampled: n.sampled, SkippedSampling: n.notSampled,
		SkippedNoCapture: n.skipped[core.SkipTraceSensitive] + n.skipped[core.SkipNoText] + n.skipped[core.SkipNotFound]}
	runCtx := map[string]json.RawMessage{}
	if len(run.Context) > 0 {
		if err := json.Unmarshal(run.Context, &runCtx); err != nil {
			return fmt.Errorf("run %s: its context is not a JSON object", run.ID)
		}
	}
	skipped := map[string]int{}
	for reason, count := range n.skipped {
		if count > 0 {
			skipped[reason] = count
		}
	}
	runCtx["skipped"], _ = json.Marshal(skipped) // a map of ints always marshals
	b, err := json.Marshal(runCtx)
	if err != nil {
		return err
	}
	run.Context = b
	return nil
}

// loopStarted marks a context as the trace_online loop's own start.
type loopStarted struct{}

// traceStartCheck checks a run against its suite's subject. A call suite takes no trace run kind and no trace
// scorer; nothing else is checked on it, so a calibration run (whose suite has no subject) of a trace judge passes.
// A trace or session suite's backfill runs as trace_backfill (a catalog command sends one request and cannot read
// the suite first); only the loop starts its trace_online runs and it has no online run; its runs take the
// candidate recorded; a trace run needs a window; its dataset holds cases of its subject, its where parses and
// every judge's rubric answers its subject, checked in that order. Every refusal is ErrInvalid.
func traceStartCheck(ctx context.Context, x *Exec, _ core.Principal) error {
	run := x.Run
	suite := run.Specs.Suite
	if suite == nil {
		if traceRunKind(run.Kind) {
			return core.Errorf(core.ErrInvalid, "a %s run needs a suite", run.Kind)
		}
		return nil
	}
	subject := cmp.Or(suite.Subject, core.SubjectCall)
	if subject == core.SubjectCall {
		if traceRunKind(run.Kind) {
			return core.Errorf(core.ErrInvalid, "suite %s is a call suite: %s runs need a trace or session suite", run.Suite, run.Kind)
		}
		for _, sc := range suite.Scorers {
			if sc.Type == core.ScorerTraceTools || sc.Type == core.ScorerTraceLoops || sc.Type == core.ScorerTraceLimits {
				return core.Errorf(core.ErrInvalid, "suite %s is a call suite: scorer %s reads a trace", run.Suite, sc.Name)
			}
		}
		return nil
	}

	switch run.Kind {
	case core.RunKindBackfill:
		run.Kind = core.RunKindTraceBackfill
	case core.RunKindOnline:
		return core.Errorf(core.ErrInvalid, "suite %s is a %s suite: the server starts its online runs as trace_online", run.Suite, subject)
	case core.RunKindTraceOnline:
		if ctx.Value(loopStarted{}) != true {
			return core.Errorf(core.ErrInvalid, "only the server starts trace_online runs")
		}
	}
	if run.Kind == core.RunKindRun || traceRunKind(run.Kind) {
		for _, c := range run.Candidates {
			if c.Kind != core.CandidateRecorded {
				return core.Errorf(core.ErrInvalid, "suite %s is a %s suite: its runs take the candidate recorded, not %s", run.Suite, subject, c.Raw)
			}
		}
	}
	if traceRunKind(run.Kind) {
		if run.CallFilter == nil || run.CallFilter.Since.IsZero() {
			return core.Errorf(core.ErrInvalid, "a %s run needs calls.since", run.Kind)
		}
		window := *run.CallFilter
		// An empty until, or a backfill's until after now, becomes now: a resumed run plans the same window.
		if now := x.Svc.clock.Now().UTC(); window.Until.IsZero() || (run.Kind == core.RunKindTraceBackfill && window.Until.After(now)) {
			window.Until = now
		}
		switch {
		case !(window.Share >= 0 && window.Share <= 1):
			return core.Errorf(core.ErrInvalid, "calls.share must be from 0 to 1")
		case !window.Since.Before(window.Until):
			return core.Errorf(core.ErrInvalid, "calls.since must be before calls.until")
		case run.Executor != core.ExecutorServer:
			return core.Errorf(core.ErrInvalid, "a %s run runs on the server", run.Kind)
		}
		run.CallFilter, run.Repeats = &window, 1
	}
	if run.Dataset != "" {
		d, err := x.Svc.store.GetDataset(ctx, run.Project, run.Dataset)
		switch {
		case err == nil && cmp.Or(d.Subject, core.SubjectCall) != subject:
			return core.Errorf(core.ErrInvalid, "suite %s is a %s suite but dataset %s holds %s cases", run.Suite, subject, run.Dataset, cmp.Or(d.Subject, core.SubjectCall))
		case err != nil && !errors.Is(err, core.ErrNotFound): // a missing dataset is left to evals' own checks
			return err
		}
	}
	if _, err := traces.ParseWhere(suite.Where); err != nil {
		return core.Errorf(core.ErrInvalid, "suite %s: where does not parse: %v", run.Suite, err)
	}
	for _, name := range slices.Sorted(maps.Keys(run.Specs.Judges)) {
		rj := run.Specs.Judges[name]
		if rs := cmp.Or(rj.Rubric.Subject, core.SubjectCall); rs != subject {
			return core.Errorf(core.ErrInvalid, "judge %s answers rubric %s of subject %s: suite %s is a %s suite", name, rj.Spec.Rubric, rs, run.Suite, subject)
		}
	}
	return nil
}

// traceOnlineRound starts the trace_online runs due at now, in every project.
func traceOnlineRound(ctx context.Context, s *Service, now time.Time) error {
	projects, err := s.store.ListProjects(ctx)
	if err != nil {
		return err
	}
	for _, project := range projects {
		if err := ctx.Err(); err != nil {
			return err
		}
		suites, err := s.store.ListObjects(ctx, project, core.KindSuite)
		if err != nil {
			s.log.Warn("trace online round", "project", project, "err", err)
			continue
		}
		for _, obj := range suites {
			if obj.Deleted {
				continue
			}
			if err := traceOnlineSuite(ctx, s, project, obj, now); err != nil {
				s.log.Warn("trace online round", "project", project, "suite", obj.Name, "err", err)
			}
		}
	}
	return nil
}

// traceOnlineSuite starts a trace_online run of one trace or session suite with an online block when no run of
// it is running or paused, it is due (now - settle >= watermark + every) and its window (watermark, now - settle]
// holds a settled trace (or session) its where picks. The watermark is the later of its newest trace_online run's
// until and the last edit that changed what its windows read (traceReadMoved), and at most traceOnlineMaxGap old.
func traceOnlineSuite(ctx context.Context, s *Service, project string, obj core.Object, now time.Time) error {
	var spec core.SuiteSpec
	if err := json.Unmarshal(obj.Spec, &spec); err != nil {
		return fmt.Errorf("its spec does not decode: %w", err)
	}
	if spec.Online == nil || (spec.Subject != core.SubjectTrace && spec.Subject != core.SubjectSession) {
		return nil
	}
	runs, _, err := s.store.ListEvalRuns(ctx, project, core.RunFilter{Suite: obj.Name, Kind: core.RunKindTraceOnline, Limit: 1})
	if err != nil {
		return err
	}
	var last *core.EvalRun
	if len(runs) > 0 {
		if last = &runs[0]; last.Status == core.RunRunning || last.Status == core.RunPaused {
			return nil
		}
	}
	settle := core.DefaultTraceSettle
	if spec.Subject == core.SubjectSession {
		settle = core.DefaultSessionSettle
	}
	if spec.Online.Settle != "" {
		if settle, err = time.ParseDuration(spec.Online.Settle); err != nil {
			return fmt.Errorf("online.settle %q is not a duration", spec.Online.Settle)
		}
	}
	every, err := time.ParseDuration(spec.Online.Every)
	if err != nil {
		return fmt.Errorf("online.every %q is not a duration", spec.Online.Every)
	}
	set := obj.UpdatedAt
	if last == nil || last.CallFilter == nil || obj.UpdatedAt.After(last.CallFilter.Until) {
		// The suite was written since the last window: only an edit of what its windows read moves the watermark.
		if set, err = onlineSet(ctx, s, project, obj, traceReadMoved); err != nil {
			return err
		}
	}
	wm := watermark(last, set)
	if oldest := now.Add(-traceOnlineMaxGap); wm.Before(oldest) {
		wm = oldest
	}
	end := now.Add(-settle)
	if end.Before(wm.Add(every)) {
		return nil
	}
	where, err := traces.ParseWhere(spec.Where)
	if err != nil {
		return fmt.Errorf("where does not parse: %w", err)
	}
	// A window with no settled trace (or session) starts nothing: it grows until one arrives.
	var found int
	if f := (core.TraceFilter{Where: where}); spec.Subject == core.SubjectSession {
		list, err := s.store.SettledSessions(ctx, project, wm, end, f, 1)
		if err != nil {
			return err
		}
		found = len(list)
	} else {
		list, err := s.store.SettledTraces(ctx, project, wm, end, f, 1)
		if err != nil {
			return err
		}
		found = len(list)
	}
	if found == 0 {
		return nil
	}
	_, err = s.Start(context.WithValue(ctx, loopStarted{}, true), onlinePrincipal(project), core.StartRun{Kind: core.RunKindTraceOnline,
		Suite: obj.Name, Candidates: []string{core.CandidateRecorded}, Calls: &core.RunCalls{Since: wm, Until: end, Share: spec.Online.Share}})
	return err
}

// traceReadMoved reports whether a change of a trace or session suite moves its trace_online watermark: it sets
// the online block, or changes what the windows read, the subject or the where. An edit of a scorer, a weight or
// the online block's other fields does not, so the traces since the last window are still scored.
func traceReadMoved(before, after *core.SuiteSpec) bool {
	if onlineBlockSet(before, after) {
		return true
	}
	return after != nil && after.Online != nil && (before.Subject != after.Subject || before.Where != after.Where)
}
