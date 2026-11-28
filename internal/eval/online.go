// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package eval

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
)

// The loop online: every minute, in one process at a time, it starts a run of kind online for each live
// suite with an online block that is due, over the production calls since its last one. Its runs are the
// server's own: the principal is the key evals with role change. One project's or suite's error is
// logged and the others go on; a log line names the project, the suite and the error, never call text.

func init() {
	RegisterLoop(Loop{Name: "online", Every: time.Minute,
		Run: func(ctx context.Context, s *Service) error { return onlineRound(ctx, s, s.clock.Now()) }})
}

// onlineLag is how far behind now a window ends, so ledger rows written late still fall in it.
const onlineLag = time.Minute

// onlinePrincipal is who the server starts online runs as in project.
func onlinePrincipal(project string) core.Principal {
	return core.Principal{Project: project, Name: "evals", Kind: "key", Role: core.RoleChange}
}

// watermark is where an online suite's next window starts: the later of its newest online run's until
// and from, the earliest its windows may start (for a call suite, when its online block was set), so a
// suite that just got its online block starts there.
func watermark(last *core.EvalRun, from time.Time) time.Time {
	if last != nil && last.CallFilter != nil && last.CallFilter.Until.After(from) {
		return last.CallFilter.Until
	}
	return from
}

// onlineSet answers when an edit last moved the suite's watermark: the time of its newest change that
// moves reports, given the spec before and after (nil for none, or one that does not decode). With no
// such change in the log, it is the suite's last write.
func onlineSet(ctx context.Context, s *Service, project string, obj core.Object, moves func(before, after *core.SuiteSpec) bool) (time.Time, error) {
	const page = 500
	decode := func(spec json.RawMessage) *core.SuiteSpec {
		var v core.SuiteSpec
		if len(spec) == 0 || json.Unmarshal(spec, &v) != nil {
			return nil
		}
		return &v
	}
	var before int64
	for {
		changes, err := s.store.ListChanges(ctx, project, core.KindSuite, obj.Name, before, page)
		if err != nil {
			return time.Time{}, err
		}
		for _, c := range changes {
			if moves(decode(c.Before), decode(c.After)) {
				return c.CreatedAt, nil
			}
		}
		if len(changes) < page {
			return obj.UpdatedAt, nil
		}
		before = changes[len(changes)-1].ID
	}
}

// onlineBlockSet reports whether a change sets the suite's online block: from a spec with none (or no
// spec at all) to one with it. An edit that keeps the block does not move a call suite's watermark.
func onlineBlockSet(before, after *core.SuiteSpec) bool {
	return after != nil && after.Online != nil && (before == nil || before.Online == nil)
}

// onlineWindow answers the window [mark, now - lag) of a suite with period every, and whether the suite
// is due: now - lag >= mark + every.
func onlineWindow(mark, now time.Time, every time.Duration) (since, until time.Time, due bool) {
	until = now.Add(-onlineLag)
	if until.Before(mark.Add(every)) {
		return time.Time{}, time.Time{}, false
	}
	return mark, until, true
}

// onlineRound starts the online runs due at now, in every project.
func onlineRound(ctx context.Context, s *Service, now time.Time) error {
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
			s.log.Warn("eval: the online round could not list a project's suites", "project", project, "err", err)
			continue
		}
		for _, obj := range suites {
			if err := onlineSuite(ctx, s, project, obj, now); err != nil {
				s.log.Warn("eval: the online run of a suite did not start", "project", project, "suite", obj.Name, "err", err)
			}
		}
	}
	return nil
}

// onlineSuite starts an online run of one suite when it has an online block, it scores calls, its
// operation is not sensitive, no online run of it is running or paused, it is due and its window holds a production call.
func onlineSuite(ctx context.Context, s *Service, project string, obj core.Object, now time.Time) error {
	var spec core.SuiteSpec
	if err := json.Unmarshal(obj.Spec, &spec); err != nil {
		return fmt.Errorf("its spec does not decode: %w", err)
	}
	if spec.Online == nil || (spec.Subject != "" && spec.Subject != core.SubjectCall) {
		return nil // a trace or session suite names no operation: its items are not calls
	}
	snap, err := s.registry.Snapshot(project)
	if err != nil {
		return err
	}
	if op, ok := snap.Operations[spec.Operation]; ok && op.Sensitive {
		return nil // its calls keep no capture
	}
	every, err := time.ParseDuration(spec.Online.Every)
	if err != nil || every < time.Minute {
		return fmt.Errorf("online.every %q is not a duration of at least 1m", spec.Online.Every)
	}
	runs, _, err := s.store.ListEvalRuns(ctx, project, core.RunFilter{Suite: obj.Name, Kind: core.RunKindOnline, Limit: 1})
	if err != nil {
		return err
	}
	var last *core.EvalRun
	if len(runs) > 0 {
		last = &runs[0]
		if last.Status == core.RunRunning || last.Status == core.RunPaused {
			return nil
		}
	}
	set := obj.UpdatedAt
	if last == nil || last.CallFilter == nil || obj.UpdatedAt.After(last.CallFilter.Until) {
		// The suite was written since the last window: only setting the online block moves the watermark.
		if set, err = onlineSet(ctx, s, project, obj, onlineBlockSet); err != nil {
			return err
		}
	}
	since, until, due := onlineWindow(watermark(last, set), now, every)
	if !due {
		return nil
	}
	// A window with no production call starts nothing: it grows until a call arrives.
	untagged := false
	rows, _, err := s.store.ListCalls(ctx, project, core.CallFilter{Operation: spec.Operation, Since: since, Until: until,
		Source: core.SourceGateway, Tagged: &untagged, Limit: 1})
	if err != nil || len(rows) == 0 {
		return err
	}
	_, err = s.Start(ctx, onlinePrincipal(project), core.StartRun{Kind: core.RunKindOnline, Suite: obj.Name,
		Candidates: []string{core.CandidateRecorded}, Calls: &core.RunCalls{Since: since, Until: until, Share: spec.Online.Share}})
	return err
}
