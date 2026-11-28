// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package eval

import (
	"cmp"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"math"
	"runtime"
	"runtime/debug"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/registry"
)

// Client runs. A run with executor client is executed by bobr eval run on the person's machine, for
// candidates that run on a subscription runner there. The client plans, generates, scores and runs the
// stop rules as the server executor does (ExecuteClient), and reports to the server, which checks each
// post, writes the results, records the runner calls in its ledger at cost 0 and ends the run
// (PostClientResults, FinishClient). The loop client_gone stops a client run that has not posted for
// clientGoneAfter. The server never starts a runner: the runner generator registered here is a placeholder.

func init() {
	RegisterGenerator(core.CandidateRunner, runnerPlaceholder{})
	RegisterStartCheck(runnerCheck)
	RegisterLoop(Loop{Name: "client_gone", Every: time.Minute,
		Run: func(ctx context.Context, s *Service) error { return s.clientGoneRound(ctx, s.clock.Now()) }})
}

const (
	clientGoneAfter    = 10 * time.Minute // a running client run with no post for longer is stopped
	maxClientResults   = 200              // results a post may hold
	maxClientCalls     = 200              // call rows a post may hold
	maxClientReuse     = 1000             // reuse keys a post may hold
	maxRunnerLatencyMS = 300000
	maxStopReason      = 500             // characters of a client's stop reason the server keeps
	maxVendorModel     = 256             // bytes of a runner call row's vendor model
	clientBatch        = 50              // results the client posts at once
	clientPostAfter    = 5 * time.Second // the client posts what waits this long after its last post
)

// clientHeartbeat is how long after its last post the client posts an empty batch, so its run is not
// stopped as client_gone. Tests set it shorter.
var clientHeartbeat = 60 * time.Second

// ErrStopRun, wrapped by a generator's error, fails the whole client run (a failed runner proof).
var ErrStopRun = errors.New("the client run must stop")

// errRunnerClientOnly is what the placeholder runner generator answers.
var errRunnerClientOnly = errors.New("runner candidates run only in bobr eval run")

// errServerOnly is how a client run ends when its executor reached a store method only the server has.
var errServerOnly = errors.New("the client executor reached a server-only store method")

// runnerPlaceholder is the generator of kind runner on the server. Start refuses a candidate kind with no
// generator before its start checks run, so this lets runnerCheck word the refusal. It starts nothing and
// is never called: a server run with a runner candidate is refused, and the executor skips client runs.
type runnerPlaceholder struct{}

func (runnerPlaceholder) ConfigHash(context.Context, *Exec, *Item) (string, error) {
	return "", errRunnerClientOnly
}

func (runnerPlaceholder) Generate(context.Context, *Exec, *Item) (Generation, error) {
	return Generation{}, errRunnerClientOnly
}

// runnerCheck refuses runners where they cannot run: a runner candidate in a server run, a judge on a
// runner in any run, and a client run that is not of kind run or has no runner candidate. A client run
// reads its cases on the caller's machine, so one that holds held-out cases needs a caller who sees them.
func runnerCheck(_ context.Context, x *Exec, p core.Principal) error {
	run := x.Run
	client := run.Executor == core.ExecutorClient
	hasRunner := false
	for _, c := range run.Candidates {
		if c.Kind != core.CandidateRunner {
			continue
		}
		if !client {
			return core.Errorf(core.ErrInvalid, "candidate %s runs on a subscription runner: run it with bobr eval run, which starts it on your machine", c.Raw)
		}
		hasRunner = true
	}
	for _, name := range slices.Sorted(maps.Keys(run.Specs.Judges)) {
		if run.Specs.Judges[name].Spec.Runner != "" {
			return core.Errorf(core.ErrInvalid, "judge %s runs on a subscription runner, which this version does not run", name)
		}
	}
	switch {
	case client && !hasRunner:
		return core.Errorf(core.ErrInvalid, "a client run needs a runner candidate")
	case client && run.Kind != core.RunKindRun:
		return core.Errorf(core.ErrInvalid, "a client run is of kind run")
	case client && run.Split != core.SplitDev && !core.SeesHoldout(p):
		return core.Errorf(core.ErrInvalid, "a client run sends its cases to this machine: without held-out access, run it with --split dev")
	}
	return nil
}

// clientRun reads a client run for its creator: anyone else is refused, and a server run is a conflict.
func (s *Service) clientRun(ctx context.Context, p core.Principal, runID, refusal string) (*core.EvalRun, error) {
	run, err := s.store.GetEvalRun(ctx, p.Project, runID)
	if err != nil {
		return nil, err
	}
	if p.Name != run.CreatedBy || p.Kind != run.CreatedByKind {
		return nil, core.Errorf(core.ErrForbidden, "%s", refusal)
	}
	if run.Executor != core.ExecutorClient {
		return nil, core.Errorf(core.ErrConflict, "run %s is executed by the server", run.ID)
	}
	return run, nil
}

// PostClientResults records results and the runner call rows of a client run, keeps its heartbeat and
// answers the earlier outputs found for the reuse keys. Every check runs before anything is written.
// resume first takes a paused run, or one stopped because its client was gone, back to running.
func (s *Service) PostClientResults(ctx context.Context, p core.Principal, runID string, results []core.EvalResult,
	calls []core.CallRow, reuse []core.ReuseKey, resume bool) (inserted int, reused []core.EvalResult, err error) {
	run, err := s.clientRun(ctx, p, runID, "only the run's creator posts its results")
	if err != nil {
		return 0, nil, err
	}
	switch {
	case len(results) > maxClientResults:
		return 0, nil, core.Errorf(core.ErrInvalid, "a post holds at most %d results", maxClientResults)
	case len(calls) > maxClientCalls:
		return 0, nil, core.Errorf(core.ErrInvalid, "a post holds at most %d calls", maxClientCalls)
	case len(reuse) > maxClientReuse:
		return 0, nil, core.Errorf(core.ErrInvalid, "a post holds at most %d reuse keys", maxClientReuse)
	}
	if !resumable(run, resume) {
		return 0, nil, core.Errorf(core.ErrConflict, "run %s is %s", run.ID, run.Status)
	}
	post, err := s.checkPost(ctx, run, results, calls)
	if err != nil {
		return 0, nil, err
	}
	if resume {
		if err := s.resumeClient(ctx, run); err != nil {
			return 0, nil, err
		}
	}
	if inserted, err = s.writePost(ctx, p, run, post); err != nil {
		return inserted, nil, err
	}
	if _, err := s.store.HeartbeatRun(ctx, run.Project, run.ID, run.Owner); err != nil {
		return inserted, nil, err
	}
	reused, err = s.reusable(ctx, p, run, reuse)
	return inserted, reused, err
}

// resumable reports whether a post may go to the run: a running run takes any post, and a resume also
// takes a paused run or one stopped with reason client_gone.
func resumable(run *core.EvalRun, resume bool) bool {
	return run.Status == core.RunRunning ||
		resume && (run.Status == core.RunPaused || run.Status == core.RunStopped && run.StopReason == core.StopClientGone)
}

// resumeClient takes a paused run, or one stopped with reason client_gone, back to running; a running
// run stays as it is. The end of a client_gone stop closed the run's test spend counter: it is opened
// again with the run's cap, so the run's judge and gateway calls are admitted.
func (s *Service) resumeClient(ctx context.Context, run *core.EvalRun) error {
	from := run.Status
	if from == core.RunRunning {
		return nil
	}
	// The counter opens before the run is running: a retry after a failed open finds the run still
	// stopped and opens it again. A run another writer took meanwhile keeps an open counter, which is harmless.
	if from == core.RunStopped {
		if err := s.store.OpenTestRun(ctx, run.Project, run.ID, run.CapUSD); err != nil {
			return err
		}
	}
	run.Status, run.StopReason, run.ResumeAt, run.FinishedAt = core.RunRunning, "", nil, nil
	if err := s.store.UpdateRun(ctx, run, from); err != nil {
		return err
	}
	_, err := s.store.HeartbeatRun(ctx, run.Project, run.ID, run.Owner)
	return err
}

// checkedPost is a post that passed every check.
type checkedPost struct {
	results []core.EvalResult
	rows    map[string]core.CallRow   // the runner call rows, by call id
	cands   map[string]core.Candidate // the run's candidates, by Raw
	expiry  map[string]*time.Time     // a reused result's origin's output expiry, by result id
	noStore map[string]bool           // results whose output and reasons are never stored
}

// checkPost checks every result and call row of a post; one failure refuses the whole post with an
// error wrapping core.ErrInvalid that names the result or call id.
func (s *Service) checkPost(ctx context.Context, run *core.EvalRun, results []core.EvalResult, calls []core.CallRow) (*checkedPost, error) {
	bad := func(format string, args ...any) (*checkedPost, error) {
		return nil, core.Errorf(core.ErrInvalid, format, args...)
	}
	post := &checkedPost{results: results, rows: map[string]core.CallRow{}, cands: map[string]core.Candidate{},
		expiry: map[string]*time.Time{}, noStore: map[string]bool{}}
	for _, c := range run.Candidates {
		post.cands[c.Raw] = c
	}
	for i, c := range calls {
		u := c.Usage
		switch {
		case !core.ValidID(c.CallID):
			return bad("call %d of the post has no valid call_id", i)
		case post.rows[c.CallID].CallID != "":
			return bad("call %s is posted twice", c.CallID)
		case c.Status != "ok" && c.Status != "error":
			return bad("call %s: status must be ok or error", c.CallID)
		case !slices.Contains([]string{"", "stop", "length", "tool_calls", "content_filter"}, c.FinishReason):
			return bad("call %s: finish_reason must be stop, length, tool_calls or content_filter", c.CallID)
		case !knownErrorKind(c.ErrorKind):
			return bad("call %s: error_kind is not an error kind", c.CallID)
		case len(c.VendorModel) > maxVendorModel:
			return bad("call %s: vendor_model is longer than %d bytes", c.CallID, maxVendorModel)
		case min(u.InputTokens, u.OutputTokens, u.CacheReadTokens, u.CacheWriteTokens, u.CacheWriteLongTokens, u.ReasoningTokens) < 0:
			return bad("call %s: usage counts must be at least 0", c.CallID)
		}
		post.rows[c.CallID] = c
	}
	sensitive, err := s.operationSensitive(ctx, run)
	if err != nil {
		return nil, err
	}
	used := map[string]bool{}
	seen := map[string]bool{}
	flushed := false
	repeats := max(run.Repeats, 1)
	for i := range results {
		r := &results[i]
		c, known := post.cands[r.Candidate]
		switch {
		case r.ID != core.ResultID(run.ID, r.CaseID, r.Candidate, r.Repeat):
			return bad("result %s: its id is not the id of its run, case, candidate and repeat", r.ID)
		case seen[r.ID]:
			return bad("result %s is posted twice", r.ID)
		case !known:
			return bad("result %s: its candidate is not one of the run's", r.ID)
		case r.Repeat < 0 || r.Repeat >= repeats:
			return bad("result %s: repeat %d is not within the run's %d repeats", r.ID, r.Repeat, repeats)
		case !slices.Contains([]string{core.ResultOK, core.ResultError, core.ResultReused, core.ResultSkipped}, r.Status):
			return bad("result %s: status must be ok, error, reused or skipped", r.ID)
		case r.Split != core.SplitDev && r.Split != core.SplitHoldout:
			return bad("result %s: split must be dev or holdout", r.ID)
		case !unitScore(r.Score) || !unitScore(r.CodeScore):
			return bad("result %s: a score must be from 0 to 1", r.ID)
		case !(r.CostUSD >= 0) || !(r.GenCostUSD >= 0) || math.IsInf(r.CostUSD, 0) || math.IsInf(r.GenCostUSD, 0) || r.LatencyMS < 0:
			return bad("result %s: costs and latency must be at least 0", r.ID)
		case (r.Status == core.ResultReused) != (r.ReusedFrom != ""):
			return bad("result %s: a reused result, and only one, names reused_from", r.ID)
		}
		seen[r.ID] = true
		for _, sc := range r.Scores {
			if sc.Source != core.ScoreSourceCode && sc.Source != core.ScoreSourceJudge {
				return bad("result %s: a score's source must be code or judge", r.ID)
			}
		}
		post.noStore[r.ID] = sensitive
		if c.Kind == core.CandidateRunner {
			if r.GenCallID == "" {
				if r.Status == core.ResultOK {
					return bad("result %s: a runner result with status ok needs its gen_call_id", r.ID)
				}
			} else {
				row, ok := post.rows[r.GenCallID]
				switch {
				case !ok:
					return bad("result %s: call %s is not posted with it", r.ID, r.GenCallID)
				case used[r.GenCallID]:
					return bad("call %s belongs to more than one result", r.GenCallID)
				case row.Vendor != "runner."+c.Runner:
					return bad("call %s: vendor must be runner.%s", r.GenCallID, c.Runner)
				}
				used[r.GenCallID] = true
			}
		} else {
			if r.GenCallID == "" && r.Status == core.ResultOK {
				return bad("result %s: a gateway result with status ok needs its gen_call_id", r.ID)
			}
			if r.GenCallID != "" {
				row, err := s.store.GetCall(ctx, run.Project, r.GenCallID)
				if errors.Is(err, core.ErrNotFound) && !flushed {
					// The ledger writes in the background: a call just made may not be written yet.
					flushed = true
					if f, ok := s.ledger.(interface{ Flush(context.Context) error }); ok && f.Flush(ctx) == nil {
						row, err = s.store.GetCall(ctx, run.Project, r.GenCallID)
					}
				}
				switch {
				case errors.Is(err, core.ErrNotFound) || err == nil && row.Run != run.ID:
					return bad("result %s: call %s is not a call of run %s", r.ID, r.GenCallID, run.ID)
				case err != nil:
					return nil, err
				}
				post.noStore[r.ID] = sensitive || row.Sensitive
			}
		}
		if r.Status == core.ResultReused {
			prev, err := s.store.GetResult(ctx, s.keys, run.Project, r.ReusedFrom)
			switch {
			case errors.Is(err, core.ErrNotFound):
				return bad("result %s: reused_from %s is not a result of this project", r.ID, r.ReusedFrom)
			case err != nil:
				return nil, err
			case prev.CaseID != r.CaseID || prev.ConfigHash != r.ConfigHash || r.ConfigHash == "":
				return bad("result %s: reused_from %s has another case or config hash", r.ID, r.ReusedFrom)
			}
			post.expiry[r.ID] = prev.OutputExpiresAt
		}
	}
	for _, c := range calls {
		if !used[c.CallID] {
			return bad("call %s belongs to no runner result of the post", c.CallID)
		}
	}
	return post, nil
}

// unitScore reports whether a score is none or in [0, 1].
func unitScore(v *float64) bool { return v == nil || (*v >= 0 && *v <= 1) }

// knownErrorKind reports whether a call row's error kind is none or one the gateway records.
func knownErrorKind(k core.ErrorKind) bool {
	_, ok := core.DefaultActions[k]
	return k == "" || ok
}

// operationSensitive reports whether the run's suite operation is sensitive: its results keep no output
// and no reasons.
func (s *Service) operationSensitive(ctx context.Context, run *core.EvalRun) (bool, error) {
	if run.Specs.Suite == nil {
		return false, nil
	}
	obj, err := s.store.GetObject(ctx, run.Project, core.KindOperation, run.Specs.Suite.Operation)
	switch {
	case errors.Is(err, core.ErrNotFound):
		return false, nil
	case err != nil:
		return false, err
	}
	var op core.OperationSpec
	if err := json.Unmarshal(obj.Spec, &op); err != nil {
		return false, fmt.Errorf("operation %s: its spec does not decode: %w", run.Specs.Suite.Operation, err)
	}
	return op.Sensitive, nil
}

// writePost writes the results the run does not hold yet, each with its runner call row recorded in the
// ledger. A result is written alone, so a row is recorded only for a result this post inserted.
func (s *Service) writePost(ctx context.Context, p core.Principal, run *core.EvalRun, post *checkedPost) (int, error) {
	if len(post.results) == 0 {
		return 0, nil
	}
	held, _, err := s.store.ListResults(ctx, run.Project, core.EvalResultFilter{RunID: run.ID})
	if err != nil {
		return 0, err
	}
	have := make(map[string]bool, len(held))
	for _, r := range held {
		have[r.ID] = true
	}
	ts, err := s.TestSettings(ctx, run.Project)
	if err != nil {
		return 0, err
	}
	now := s.clock.Now().UTC()
	inserted := 0
	for _, r := range post.results {
		if have[r.ID] {
			continue
		}
		r.RunID, r.Project, r.OutputMAC, r.CreatedAt = run.ID, run.Project, "", time.Time{}
		expires := run.CreatedAt.AddDate(0, 0, ts.OutputDaysOrDefault())
		if prev := post.expiry[r.ID]; prev != nil && prev.Before(expires) {
			expires = *prev // a reused output keeps its origin's clock
		}
		r.OutputExpiresAt = &expires
		scores := make([]core.Score, len(r.Scores))
		for i, sc := range r.Scores {
			sc.ID, sc.CreatedAt, sc.OutputMAC = "", time.Time{}, ""
			scores[i] = sc
		}
		r.Scores = scores
		if post.noStore[r.ID] {
			r.Output, r.Scores = nil, withoutText(r.Scores)
		}
		n, err := s.store.PutResults(ctx, s.keys, []core.EvalResult{r})
		if err != nil {
			return inserted, err
		}
		if n == 0 {
			continue // written meanwhile: its row was recorded with it
		}
		inserted++
		if row, ok := post.rows[r.GenCallID]; ok && r.GenCallID != "" {
			s.ledger.Record(runnerRow(p, run, post.cands[r.Candidate], row, now))
		}
	}
	return inserted, nil
}

// runnerRow is the ledger row of a runner call a client posted: the server sets every field but the
// start (kept between the run's creation and now), the vendor model, the status and error kind, the
// usage's six token counts, the latency (0 to 300000 ms) and the finish reason.
func runnerRow(p core.Principal, run *core.EvalRun, c core.Candidate, posted core.CallRow, now time.Time) core.CallRow {
	started := posted.StartedAt
	if started.Before(run.CreatedAt) {
		started = run.CreatedAt
	}
	if started.After(now) {
		started = now
	}
	op := ""
	if run.Specs.Suite != nil {
		op = run.Specs.Suite.Operation
	}
	u := posted.Usage
	usage := core.Usage{InputTokens: u.InputTokens, CacheReadTokens: u.CacheReadTokens, CacheWriteTokens: u.CacheWriteTokens,
		CacheWriteLongTokens: u.CacheWriteLongTokens, ReasoningTokens: u.ReasoningTokens, OutputTokens: u.OutputTokens}
	return core.CallRow{
		ID: posted.CallID, CallID: posted.CallID, Attempt: 1, Project: run.Project, StartedAt: started,
		Operation: op, Type: core.TypeChat, Model: c.Model, Vendor: "runner." + c.Runner, VendorModel: posted.VendorModel,
		Status: posted.Status, ErrorKind: posted.ErrorKind, Usage: usage, LatencyMS: min(max(posted.LatencyMS, 0), maxRunnerLatencyMS),
		FinishReason: posted.FinishReason, CostUSD: 0, CostSource: core.CostSubscription, Trusted: false,
		Source: core.SourceEval, Run: run.ID, Caller: p.Name,
	}
}

// reusable answers the earlier outputs found for the reuse keys; none for a fresh run. A held-out output
// is answered only to a caller who sees held-out detail; one that does not open is left out.
func (s *Service) reusable(ctx context.Context, p core.Principal, run *core.EvalRun, keys []core.ReuseKey) ([]core.EvalResult, error) {
	out := []core.EvalResult{}
	if run.Fresh {
		return out, nil
	}
	for _, k := range keys {
		if k.ConfigHash == "" {
			continue
		}
		found, err := s.store.FindReusable(ctx, s.keys, run.Project, k)
		switch {
		case errors.Is(err, core.ErrNotFound):
			continue
		case err != nil && ctx.Err() != nil:
			return nil, err
		case err != nil:
			s.log.Warn("eval: an earlier output could not be reused", "run", run.ID, "case", k.CaseID, "err", err)
			continue
		case found.Split == core.SplitHoldout && !core.SeesHoldout(p):
			continue
		}
		out = append(out, *found)
	}
	return out, nil
}

// firstRunes is s cut to its first n runes, read in place: a long s is never copied whole.
func firstRunes(s string, n int) string {
	for i := range s {
		if n == 0 {
			return s[:i]
		}
		n--
	}
	return s
}

// FinishClient ends a running client run as its client says: done, failed, stopped (with a reason) or
// paused (with a reason and a resume time in the future).
func (s *Service) FinishClient(ctx context.Context, p core.Principal, runID, status, reason string, resumeAt *time.Time) (*core.EvalRun, error) {
	run, err := s.clientRun(ctx, p, runID, "only the run's creator finishes it")
	if err != nil {
		return nil, err
	}
	if strings.ContainsRune(reason, 0) {
		return nil, core.Errorf(core.ErrInvalid, "a stop_reason holds no NUL")
	}
	reason = firstRunes(reason, maxStopReason)
	switch status {
	case core.RunDone:
		if reason != core.StopPrecision { // a done run's only reason: the precision stop rule ended it
			reason = ""
		}
		resumeAt = nil
	case core.RunFailed:
		resumeAt = nil
	case core.RunStopped:
		if reason == "" {
			return nil, core.Errorf(core.ErrInvalid, "a stopped run needs a stop_reason")
		}
		resumeAt = nil
	case core.RunPaused:
		if reason == "" || resumeAt == nil || !resumeAt.After(s.clock.Now()) {
			return nil, core.Errorf(core.ErrInvalid, "a paused run needs a stop_reason and a resume_at in the future")
		}
	default:
		return nil, core.Errorf(core.ErrInvalid, "status must be done, failed, stopped or paused")
	}
	if run.Status != core.RunRunning {
		return nil, core.Errorf(core.ErrConflict, "run %s is %s", run.ID, run.Status)
	}
	return s.endClientRun(ctx, run, status, reason, resumeAt)
}

// endClientRun ends a running client run. A pause writes its status, reason and resume time. Any other
// end does what the server executor does at the end of a run, over every result the run holds: the
// summary, the spend, the end time, the end hooks in order, and the update, made only while the run is
// running (else an error wrapping core.ErrConflict).
func (s *Service) endClientRun(ctx context.Context, run *core.EvalRun, status, reason string, resumeAt *time.Time) (*core.EvalRun, error) {
	// The client may go away now: the run's last writes do not.
	wctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), finishWait)
	defer cancel()
	if status == core.RunPaused {
		run.Status, run.StopReason, run.ResumeAt = status, reason, resumeAt
		if err := s.store.UpdateRun(wctx, run, core.RunRunning); err != nil {
			return nil, err
		}
		return run, nil
	}
	results, _, err := s.store.ListResults(wctx, run.Project, core.EvalResultFilter{RunID: run.ID})
	if err != nil {
		return nil, err
	}
	// ListResults answers no scores: the end hooks read them (the pairwise summary counts the pair scores).
	scores, err := s.store.ListScores(wctx, s.keys, run.Project, core.ScoreFilter{RunID: run.ID})
	if err != nil {
		return nil, err
	}
	byResult := map[string][]core.Score{}
	for _, sc := range scores {
		byResult[sc.ResultID] = append(byResult[sc.ResultID], sc)
	}
	for i := range results {
		results[i].Scores = byResult[results[i].ID]
	}
	x := &Exec{Run: run, Svc: s}
	if a := s.API(); a != nil {
		x.Caller = a
	}
	for _, r := range results {
		it := &Item{ResultID: r.ID, Case: core.Case{ID: r.CaseID}, Candidate: candidateOf(run, r.Candidate), Repeat: r.Repeat,
			Split: r.Split, CallID: r.CallID}
		x.finished = append(x.finished, Outcome{Item: it, Result: r})
	}
	now := s.clock.Now().UTC()
	run.Status, run.StopReason, run.ResumeAt, run.FinishedAt = status, reason, nil, &now
	run.Summary, run.SpentUSD = summarize(x), spent(x)
	for i, h := range endHooks {
		if err := h(wctx, x); err != nil {
			s.log.Warn("eval: an end hook failed", "run", run.ID, "hook", i, "err", err)
		}
	}
	if err := s.store.UpdateRun(wctx, run, core.RunRunning); err != nil {
		return nil, err
	}
	return run, nil
}

// clientGoneRound stops, in every project, each running client run whose client has not posted for
// clientGoneAfter before now. One project's error is logged and the others still run.
func (s *Service) clientGoneRound(ctx context.Context, now time.Time) error {
	projects, err := s.store.ListProjects(ctx)
	if err != nil {
		return err
	}
	for _, project := range projects {
		if err := s.clientGoneIn(ctx, project, now); err != nil {
			if ctx.Err() != nil {
				return nil // the server is stopping
			}
			s.log.Warn("eval: client runs whose client is gone could not be stopped", "project", project, "err", err)
		}
	}
	return nil
}

func (s *Service) clientGoneIn(ctx context.Context, project string, now time.Time) error {
	gone := func(r *core.EvalRun) bool {
		return r.Status == core.RunRunning && (r.HeartbeatAt == nil || now.Sub(*r.HeartbeatAt) > clientGoneAfter)
	}
	var ids []string
	f := core.RunFilter{Status: core.RunRunning, Executor: core.ExecutorClient, Limit: leasePage}
	for {
		runs, next, err := s.store.ListEvalRuns(ctx, project, f)
		if err != nil {
			return err
		}
		for i := range runs {
			if gone(&runs[i]) {
				ids = append(ids, runs[i].ID)
			}
		}
		if next == "" {
			break
		}
		f.Cursor = next
	}
	var errs []error
	for _, id := range ids {
		run, err := s.store.GetEvalRun(ctx, project, id) // a post may have come since the list
		if err != nil {
			errs = append(errs, err)
			continue
		}
		if !gone(run) || run.Executor != core.ExecutorClient {
			continue
		}
		if _, err := s.endClientRun(ctx, run, core.RunStopped, core.StopClientGone, nil); err != nil && !errors.Is(err, core.ErrConflict) {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

// ClientBackend is the server a client run reports to; internal/eval/client implements it over HTTP.
type ClientBackend interface {
	GetObject(ctx context.Context, kind core.Kind, name string) (*core.Object, error)
	ListCases(ctx context.Context, run *core.EvalRun) ([]core.Case, error)
	ListResults(ctx context.Context, runID string) ([]core.EvalResult, error)
	Post(ctx context.Context, runID string, b ClientBatch) (ClientAnswer, error) // a 409 wraps core.ErrConflict
	Finish(ctx context.Context, runID string, s Stop) (*core.EvalRun, error)     // Status done, failed, stopped or paused
}

// ClientBatch is one post of a client run.
type ClientBatch struct {
	Results []core.EvalResult
	Reuse   []core.ReuseKey
	Resume  bool
}

// ClientAnswer is the server's answer to a post.
type ClientAnswer struct {
	Inserted int
	Reused   []core.EvalResult
}

// ClientOptions is what a client run reaches outside the process through.
type ClientOptions struct {
	Backend    ClientBackend
	Caller     Caller               // the gateway over HTTP
	Generators map[string]Generator // by candidate kind
	Resume     bool
	Clock      func() time.Time // nil: time.Now
	Log        *slog.Logger
}

// clockFunc is a core.Clock.
type clockFunc func() time.Time

func (f clockFunc) Now() time.Time { return f() }

// refusingBox is the client's secret box: the client seals and opens no eval text.
type refusingBox struct{}

var errClientSeal = errors.New("the client seals no eval text")

func (refusingBox) Seal([]byte, []byte) ([]byte, error) { return nil, errClientSeal }
func (refusingBox) Open([]byte, []byte) ([]byte, error) { return nil, errClientSeal }

// clientStore is the store a client run's parts read: the backend for the objects and the cases, the
// results made in this process, and no earlier output or verdict. Any other method panics on the nil
// Store, which ExecuteClient turns into a failed run.
type clientStore struct {
	core.Store
	b   ClientBackend
	run *core.EvalRun

	x *Exec // the run as this process executes it

	mu      sync.Mutex
	outputs map[string]*core.EvalResult
}

// ListResults answers the run's results as this process knows them: those the server held when it
// started and those finished here. The precision stop rule reads them.
func (s *clientStore) ListResults(_ context.Context, _ string, f core.EvalResultFilter) ([]core.EvalResult, string, error) {
	if s.x == nil || f.RunID != s.run.ID {
		return nil, "", nil
	}
	fin := s.x.Finished()
	results := make([]core.EvalResult, len(fin))
	for i, o := range fin {
		results[i] = o.Result
	}
	return results, "", nil
}

func (s *clientStore) GetObject(ctx context.Context, _ string, kind core.Kind, name string) (*core.Object, error) {
	return s.b.GetObject(ctx, kind, name)
}

func (s *clientStore) ListCases(ctx context.Context, _ core.EvalKeys, _, _ string, _ core.CaseFilter) ([]core.Case, string, error) {
	cases, err := s.b.ListCases(ctx, s.run)
	return cases, "", err
}

func (s *clientStore) FindReusable(_ context.Context, _ core.EvalKeys, _ string, key core.ReuseKey) (*core.EvalResult, error) {
	return nil, core.Errorf(core.ErrNotFound, "no reusable output for case %s", key.CaseID)
}

func (s *clientStore) FindVerdict(context.Context, core.EvalKeys, string, core.VerdictKey) ([]core.Score, error) {
	return nil, nil
}

func (s *clientStore) GetResult(_ context.Context, _ core.EvalKeys, _, id string) (*core.EvalResult, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if r := s.outputs[id]; r != nil {
		c := *r
		return &c, nil
	}
	return nil, core.Errorf(core.ErrNotFound, "result %s not found", id)
}

// LoadSnapshot answers a snapshot with only the models the run's judges name, read from the backend:
// the judge scorer reads its model's capabilities from the registry. A name that is no model is read as a
// family, with its current model, which the gateway runs for it.
func (s *clientStore) LoadSnapshot(ctx context.Context, project string) (*core.Snapshot, error) {
	snap := &core.Snapshot{Project: project, Models: map[string]core.ModelSpec{}, Families: map[string]core.FamilySpec{}}
	for _, name := range slices.Sorted(maps.Keys(s.run.Specs.Judges)) {
		rj := s.run.Specs.Judges[name]
		for _, m := range append([]string{rj.Spec.Model}, rj.Spec.Panel...) {
			_, isFamily := snap.Families[m]
			if _, done := snap.Models[m]; m == "" || done || isFamily {
				continue
			}
			found, err := s.loadModel(ctx, snap, m)
			if err != nil {
				return nil, err
			}
			if found {
				continue
			}
			obj, err := s.b.GetObject(ctx, core.KindFamily, m)
			if errors.Is(err, core.ErrNotFound) {
				continue // the judge scorer says the model does not exist
			}
			if err != nil {
				return nil, err
			}
			var fam core.FamilySpec
			if err := json.Unmarshal(obj.Spec, &fam); err != nil {
				return nil, fmt.Errorf("family %s: its spec does not decode: %w", m, err)
			}
			snap.Families[m] = fam
			if _, done := snap.Models[fam.Current]; fam.Current != "" && !done {
				if _, err := s.loadModel(ctx, snap, fam.Current); err != nil {
					return nil, err
				}
			}
		}
	}
	return snap, nil
}

// loadModel reads model m from the backend into snap, and reports whether it exists.
func (s *clientStore) loadModel(ctx context.Context, snap *core.Snapshot, m string) (bool, error) {
	obj, err := s.b.GetObject(ctx, core.KindModel, m)
	if errors.Is(err, core.ErrNotFound) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	var spec core.ModelSpec
	if err := json.Unmarshal(obj.Spec, &spec); err != nil {
		return false, fmt.Errorf("model %s: its spec does not decode: %w", m, err)
	}
	snap.Models[m] = spec
	return true, nil
}

// clientExec is one client run as ExecuteClient runs it.
type clientExec struct {
	o     ClientOptions
	x     *Exec
	store *clientStore
	log   *slog.Logger

	ps       *pairState
	queue    []string        // the ids of finished results waiting to be posted, in order
	held     map[string]bool // candidate results waiting for their baseline's output, for the pair scorers
	lastPost time.Time
	dropping bool // a runner proof failed: what is not posted is dropped
}

// ExecuteClient executes a client run in this process and answers the run as the server holds it at the end.
func ExecuteClient(ctx context.Context, run *core.EvalRun, o ClientOptions) (end *core.EvalRun, err error) {
	if o.Backend == nil {
		return nil, errors.New("a client run needs a backend")
	}
	clock := o.Clock
	if clock == nil {
		clock = time.Now
	}
	log := o.Log
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	// The client's keys fingerprint under a key of its own and seal nothing: the server fills
	// output_mac when it writes a result.
	fp := make([]byte, 32)
	_, _ = rand.Read(fp)
	cs := &clientStore{b: o.Backend, run: run, outputs: map[string]*core.EvalResult{}}
	svc := &Service{store: cs, registry: registry.New(cs, time.Hour, log), keys: core.NewEvalKeys(refusingBox{}, fp),
		clock: clockFunc(clock), log: log, owner: "client"}
	c := &clientExec{o: o, x: &Exec{Run: run, Svc: svc, Caller: o.Caller}, store: cs, log: log, held: map[string]bool{},
		lastPost: time.Now()}
	cs.x = c.x
	defer func() {
		if v := recover(); v != nil {
			log.Warn("eval: the client executor panicked", "run", run.ID, "panic", panicText(v), "stack", string(debug.Stack()))
			end, err = c.end(ctx, nil, runEnd{status: core.RunFailed, err: panicError(v)})
		}
	}()
	return c.execute(ctx)
}

// panicError is how a run that panicked fails. It is called from the deferred function that recovered
// v, so the stack still holds the panic: a runtime error raised in a method the client store gets from
// its nil Store is a store method only the server has; any other panic is the executor's own.
func panicError(v any) error {
	if _, ok := v.(runtime.Error); ok && serverOnlyCall() {
		return errServerOnly
	}
	return errors.New("the client executor panicked")
}

// serverOnlyCall reports whether the panic being recovered was raised in a method clientStore does not
// override: the first frame under the panic that is not the runtime's is the compiler's wrapper of it.
func serverOnlyCall() bool {
	pcs := make([]uintptr, 64)
	frames := runtime.CallersFrames(pcs[:runtime.Callers(1, pcs)])
	panicking := false
	for {
		f, more := frames.Next()
		switch {
		case f.Function == "runtime.gopanic":
			panicking = true
		case panicking && !strings.HasPrefix(f.Function, "runtime."):
			return f.File == "<autogenerated>" && strings.Contains(f.Function, "clientStore")
		}
		if !more {
			return false
		}
	}
}

// clientDone is what one item's goroutine hands the client loop.
type clientDone struct {
	itemDone
	stop error // a generator error wrapping ErrStopRun
}

func (c *clientExec) execute(ctx context.Context) (*core.EvalRun, error) {
	x, run := c.x, c.x.Run
	for _, cand := range run.Candidates {
		if _, ok := c.o.Generators[cand.Kind]; !ok {
			return nil, core.Errorf(core.ErrInvalid, "candidate %s: kind %s does not run in bobr eval run", cand.Raw, cand.Kind)
		}
	}
	if c.o.Resume {
		if _, err := c.post(ctx, ClientBatch{Resume: true}); err != nil {
			return nil, err
		}
		run.Status, run.StopReason, run.ResumeAt, run.FinishedAt = core.RunRunning, "", nil, nil
	}
	failed := func(err error) (*core.EvalRun, error) {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return c.end(ctx, nil, runEnd{status: core.RunFailed, err: err})
	}
	planner, ok := plannerFor(core.RunKindRun)
	if !ok {
		return failed(errors.New("run kind run is not supported"))
	}
	plan, err := planner.Plan(ctx, x)
	if err != nil {
		return failed(err)
	}
	byID := make(map[string]*Item, len(plan))
	for _, it := range plan {
		byID[it.ResultID] = it
	}

	// The results the server holds are finished: their items are not run again.
	existing, err := c.o.Backend.ListResults(ctx, run.ID)
	if err != nil {
		return nil, err
	}
	c.ps = newPairState(run)
	for _, r := range existing {
		it := byID[r.ID]
		if it == nil {
			it = &Item{ResultID: r.ID, Case: core.Case{ID: r.CaseID}, Candidate: candidateOf(run, r.Candidate), Repeat: r.Repeat, Split: r.Split, CallID: r.CallID}
		}
		x.finished = append(x.finished, Outcome{Item: it, Result: r})
		c.ps.index[r.ID] = len(x.finished) - 1
	}

	// The suite's scorers, built once, as the server builds them.
	var itemScorers []builtScorer
	var pairs []builtPair
	if suite := run.Specs.Suite; suite != nil {
		for _, spec := range suite.Scorers {
			if f, ok := scorerFor(spec.Type); ok {
				sc, err := f(x, spec)
				if err != nil {
					return failed(err)
				}
				itemScorers = append(itemScorers, builtScorer{Spec: spec, Scorer: sc})
				continue
			}
			if f, ok := pairScorerFor(spec.Type); ok {
				ps, err := f(x, spec)
				if err != nil {
					return failed(err)
				}
				pairs = append(pairs, builtPair{Spec: spec, Scorer: ps})
				continue
			}
			return failed(fmt.Errorf("scorer %s: type %s is not built in this version", spec.Name, spec.Type))
		}
	}

	// Each remaining item's config hash, and the earlier outputs the server holds for them.
	var remaining []*Item
	hashes := map[string]string{}
	badHash := map[string]bool{}
	var keys []core.ReuseKey
	for _, it := range plan {
		if _, done := c.ps.index[it.ResultID]; done {
			continue
		}
		remaining = append(remaining, it)
		if it.Output != nil {
			continue
		}
		h, err := c.o.Generators[it.Candidate.Kind].ConfigHash(ctx, x, it)
		switch {
		case err != nil && ctx.Err() != nil:
			return nil, ctx.Err()
		case err != nil:
			badHash[it.ResultID] = true
		default:
			hashes[it.ResultID] = h
			if h != "" && it.Candidate.Kind == core.CandidateRunner && !run.Fresh {
				keys = append(keys, core.ReuseKey{CaseID: it.Case.ID, CaseValidFrom: it.Case.ValidFrom, ConfigHash: h, Repeat: it.Repeat})
			}
		}
	}
	found := map[string]*core.EvalResult{}
	for len(keys) > 0 {
		n := min(len(keys), maxClientReuse)
		ans, err := c.post(ctx, ClientBatch{Reuse: keys[:n]})
		if err != nil {
			return nil, err
		}
		for i := range ans.Reused {
			r := &ans.Reused[i]
			found[reuseID(r.CaseID, r.ConfigHash, r.Repeat)] = r
		}
		keys = keys[n:]
	}

	// The items run at most itemsAtOnce at a time; their outcomes come back one at a time.
	ictx, cancelItems := context.WithCancelCause(ctx)
	defer cancelItems(nil)
	results := make(chan clientDone, len(remaining))
	go func() {
		var wg sync.WaitGroup
		sem := make(chan struct{}, itemsAtOnce)
	feed:
		for _, it := range remaining {
			select {
			case sem <- struct{}{}:
			case <-ictx.Done():
				break feed
			}
			wg.Go(func() {
				d := c.runItemSafely(ictx, it, hashes[it.ResultID], badHash[it.ResultID], found, itemScorers)
				<-sem
				results <- d
			})
		}
		wg.Wait()
		close(results)
	}()

	var end runEnd
	var postErr error
	ending := func(e runEnd) {
		if end.status == "" {
			end = e
			cancelItems(errRunEnding)
		}
	}
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	for results != nil {
		select {
		case d, ok := <-results:
			switch {
			case !ok:
				results = nil
			case postErr != nil || c.dropping:
				// The client is ending: nothing more is kept.
			case d.stop != nil:
				reason := "runner proof failed: " + strings.TrimPrefix(d.stop.Error(), ErrStopRun.Error()+": ")
				ending(runEnd{status: core.RunFailed, err: errors.New(reason)})
				c.dropping, c.queue = true, nil
				clear(c.held)
			case d.err != nil:
				ending(runEnd{status: core.RunFailed, err: d.err})
			case d.o != nil:
				x.mu.Lock()
				x.finished = append(x.finished, *d.o)
				c.ps.index[d.o.Result.ID] = len(x.finished) - 1
				x.mu.Unlock()
				if d.out != nil {
					c.ps.memory[d.o.Result.ID] = pairOutput{out: d.out, noStore: d.noStore}
				}
				c.enqueue(d.o.Item, byID, len(pairs) > 0)
				if end.status == "" {
					// The stop rules run in this one goroutine, the only writer of finished, so they may read x.Finished().
					for _, rule := range stopRules {
						if st := rule(x, d.o); st != nil {
							ending(runEnd{status: st.Status, stop: st})
							break
						}
					}
				}
				if end.status == "" && ctx.Err() == nil {
					if err := c.scorePairs(ctx, d.o.Item, pairs); err != nil && ctx.Err() == nil {
						ending(runEnd{status: core.RunFailed, err: err})
					}
				}
				if len(c.queue) >= clientBatch && ctx.Err() == nil {
					postErr = c.flush(ctx, false)
				}
			}
		case <-ticker.C:
			switch since := time.Since(c.lastPost); {
			case postErr != nil || ctx.Err() != nil || c.dropping:
			case len(c.queue) > 0 && since >= clientPostAfter:
				postErr = c.flush(ctx, true)
			case since >= clientHeartbeat:
				_, postErr = c.post(ctx, ClientBatch{})
			}
		}
		if postErr != nil {
			cancelItems(postErr) // the items stop, and the loop drains them
		}
	}
	switch {
	case postErr != nil:
		return nil, postErr
	case ctx.Err() != nil:
		// Interrupted: what finished is posted, and the run stays running for a resume.
		if !c.dropping {
			wctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), finishWait)
			defer cancel()
			c.release()
			if err := c.flush(wctx, true); err != nil {
				c.log.Warn("eval: the finished results of an interrupted client run could not be posted", "run", run.ID, "err", err)
			}
		}
		return nil, ctx.Err()
	}
	if end.status == "" {
		end = runEnd{status: core.RunDone}
	}
	return c.end(ctx, plan, end)
}

// reuseID names a reuse key by what a plan holds once: case, config hash and repeat.
func reuseID(caseID, hash string, repeat int) string {
	return caseID + "\x00" + hash + "\x00" + strconv.Itoa(repeat)
}

// enqueue queues a finished result to be posted, or holds a candidate's result with an output for the
// pair scorers, until scorePairs has seen its baseline's.
func (c *clientExec) enqueue(it *Item, byID map[string]*Item, pairs bool) {
	run := c.x.Run
	if pairs && run.Baseline != "" && it.Candidate.Raw != run.Baseline {
		_, planned := byID[core.ResultID(run.ID, it.Case.ID, run.Baseline, it.Repeat)]
		if _, hasOutput := c.ps.memory[it.ResultID]; planned && hasOutput {
			c.held[it.ResultID] = true
			return
		}
	}
	c.queue = append(c.queue, it.ResultID)
}

// release queues every held result.
func (c *clientExec) release() {
	for _, id := range slices.Sorted(maps.Keys(c.held)) {
		c.queue = append(c.queue, id)
	}
	clear(c.held)
}

// scorePairs runs the pair scorers on each pair the item completes, as the server does, when both
// outputs were made in this process; the scores go on the candidate's result before it is posted.
func (c *clientExec) scorePairs(ctx context.Context, it *Item, scorers []builtPair) error {
	x, run, ps := c.x, c.x.Run, c.ps
	if run.Baseline == "" || len(scorers) == 0 {
		return nil
	}
	var cands []*Item
	if it.Candidate.Raw == run.Baseline {
		for _, cand := range run.Candidates {
			if cand.Raw != run.Baseline {
				cands = append(cands, &Item{ResultID: core.ResultID(run.ID, it.Case.ID, cand.Raw, it.Repeat), Case: it.Case,
					Candidate: cand, Repeat: it.Repeat, Split: it.Split, CallID: it.CallID, NoStore: it.NoStore})
			}
		}
	} else {
		cands = []*Item{it}
	}
	for _, cand := range cands {
		base := &Item{ResultID: core.ResultID(run.ID, cand.Case.ID, run.Baseline, cand.Repeat), Case: cand.Case,
			Candidate: candidateOf(run, run.Baseline), Repeat: cand.Repeat, Split: cand.Split, CallID: cand.CallID, NoStore: cand.NoStore}
		if _, baseDone := ps.index[base.ResultID]; !c.held[cand.ResultID] || !baseDone {
			continue // not held, or its baseline has not finished
		}
		idx := ps.index[cand.ResultID]
		candOut := ps.memory[cand.ResultID]
		baseOut, baseOK := ps.memory[base.ResultID]
		if !baseOK {
			// The baseline has no output made here (an error, or posted before a resume): no pair.
			delete(c.held, cand.ResultID)
			c.queue = append(c.queue, cand.ResultID)
			continue
		}
		noStore := candOut.noStore || baseOut.noStore || cand.NoStore || base.NoStore
		for _, b := range scorers {
			ans, err := b.Scorer.ScorePair(ctx, x, cand, base, candOut.out, baseOut.out)
			if err != nil {
				return fmt.Errorf("scorer %s: %w", b.Spec.Name, err)
			}
			scores := slices.Clone(ans.Scores)
			if noStore {
				scores = withoutText(scores)
			}
			x.mu.Lock()
			o := &x.finished[idx]
			o.Result.Scores = append(o.Result.Scores, scores...)
			o.Result.CostUSD += ans.CostUSD
			if ans.Budget != nil {
				o.Budgets = append(o.Budgets, *ans.Budget)
			}
			x.mu.Unlock()
		}
		delete(c.held, cand.ResultID)
		c.queue = append(c.queue, cand.ResultID)
	}
	return nil
}

// post sends one batch.
func (c *clientExec) post(ctx context.Context, b ClientBatch) (ClientAnswer, error) {
	ans, err := c.o.Backend.Post(ctx, c.x.Run.ID, b)
	c.lastPost = time.Now()
	return ans, err
}

// flush posts the queued results in batches of at most clientBatch: one batch, or all of them.
func (c *clientExec) flush(ctx context.Context, all bool) error {
	for len(c.queue) > 0 {
		n := min(len(c.queue), clientBatch)
		batch := make([]core.EvalResult, 0, n)
		c.x.mu.Lock()
		for _, id := range c.queue[:n] {
			batch = append(batch, c.x.finished[c.ps.index[id]].Result)
		}
		c.x.mu.Unlock()
		if _, err := c.post(ctx, ClientBatch{Results: batch}); err != nil {
			return err
		}
		c.queue = c.queue[n:]
		if !all {
			return nil
		}
	}
	return nil
}

// end posts what is left (a stopped run's unrun items first get skipped results) and finishes the run.
// A run whose runner proof failed posts nothing more.
func (c *clientExec) end(ctx context.Context, plan []*Item, e runEnd) (*core.EvalRun, error) {
	x, run := c.x, c.x.Run
	if e.status == core.RunStopped && !c.dropping {
		for _, it := range plan {
			if _, done := c.ps.index[it.ResultID]; done {
				continue
			}
			r := core.EvalResult{ID: it.ResultID, RunID: run.ID, Project: run.Project, CaseID: it.Case.ID, CallID: it.CallID,
				Candidate: it.Candidate.Raw, Repeat: it.Repeat, Split: it.Split, Status: core.ResultSkipped}
			if !it.Case.ValidFrom.IsZero() {
				t := it.Case.ValidFrom
				r.CaseValidFrom = &t
			}
			x.mu.Lock()
			x.finished = append(x.finished, Outcome{Item: it, Result: r})
			c.ps.index[r.ID] = len(x.finished) - 1
			x.mu.Unlock()
			c.queue = append(c.queue, r.ID)
		}
	}
	if !c.dropping && c.ps != nil {
		c.release()
		if err := c.flush(ctx, true); err != nil {
			return nil, err
		}
	}
	st := Stop{Status: e.status}
	switch e.status {
	case core.RunStopped, core.RunPaused:
		st.Reason, st.ResumeAt = e.stop.Reason, e.stop.ResumeAt
	case core.RunDone:
		if e.stop != nil { // a stop rule ended the run as done: the precision rule, whose reason the server keeps
			st.Reason = e.stop.Reason
		}
	case core.RunFailed:
		st.Reason = e.err.Error()
	}
	return c.o.Backend.Finish(ctx, run.ID, st)
}

// runItemSafely is runItem with a panic recovered: it is logged and fails the run.
func (c *clientExec) runItemSafely(ctx context.Context, it *Item, hash string, badHash bool, found map[string]*core.EvalResult, scorers []builtScorer) (d clientDone) {
	defer func() {
		if v := recover(); v != nil {
			c.log.Warn("eval: a client item panicked", "run", c.x.Run.ID, "result", it.ResultID, "panic", panicText(v), "stack", string(debug.Stack()))
			d = clientDone{itemDone: itemDone{err: panicError(v)}}
		}
	}()
	return c.runItem(ctx, it, hash, badHash, found, scorers)
}

// runItem generates or reuses, then scores one item, as the server's runItem does, writing nothing:
// the result waits in memory for its post.
func (c *clientExec) runItem(ctx context.Context, it *Item, hash string, badHash bool, found map[string]*core.EvalResult, scorers []builtScorer) clientDone {
	x, run := c.x, c.x.Run
	var (
		out                              *core.Response
		status                           = core.ResultOK
		errorKind, genCallID, reusedFrom string
		genCost                          float64
		latency                          int64
		budgets                          []core.BudgetMark
		noStore                          = it.NoStore
	)
	prev := found[reuseID(it.Case.ID, hash, it.Repeat)]
	switch {
	case it.Output != nil:
		out = it.Output
	case badHash:
		status, errorKind = core.ResultError, "invalid"
	case hash != "" && prev != nil && prev.Output != nil:
		// An earlier output: nothing is generated and it costs nothing.
		out, status, reusedFrom = prev.Output, core.ResultReused, cmp.Or(prev.ReusedFrom, prev.ID)
	default:
		g, err := c.o.Generators[it.Candidate.Kind].Generate(ctx, x, it)
		switch {
		case errors.Is(err, ErrStopRun):
			return clientDone{stop: err}
		case ctx.Err() != nil && (err != nil || g.ErrorKind != ""):
			return clientDone{} // cut short by the run's end: no result for it
		case err != nil:
			status, errorKind = core.ResultError, "error"
		default:
			genCost, latency, genCallID, noStore = g.CostUSD, g.LatencyMS, g.GenCallID, noStore || g.NoStore
			if g.Budget != nil {
				budgets = append(budgets, *g.Budget)
			}
			if g.ErrorKind != "" {
				status, errorKind = core.ResultError, g.ErrorKind
			} else {
				out = g.Output
			}
		}
	}

	var sc itemScore
	if status != core.ResultError {
		var err error
		sc, err = scoreItem(ctx, x, it, out, scorers)
		if ctx.Err() != nil {
			return clientDone{} // a scorer cut short decided nothing
		}
		if err != nil {
			return clientDone{itemDone: itemDone{err: err}}
		}
		budgets = append(budgets, sc.Budgets...)
	}
	r := core.EvalResult{
		ID: it.ResultID, RunID: run.ID, Project: run.Project, CaseID: it.Case.ID, CallID: it.CallID,
		Candidate: it.Candidate.Raw, Repeat: it.Repeat, Split: it.Split, ConfigHash: hash, Status: status,
		ErrorKind: errorKind, GenCallID: genCallID, Score: sc.Score, CodeScore: sc.CodeScore, State: sc.State,
		DecidedBy: sc.DecidedBy, CostUSD: genCost + sc.CostUSD, GenCostUSD: genCost, LatencyMS: latency,
		ReusedFrom: reusedFrom, Output: out, Scores: sc.Scores,
	}
	if !it.Case.ValidFrom.IsZero() {
		t := it.Case.ValidFrom
		r.CaseValidFrom = &t
	}
	if out != nil {
		kept := r
		c.store.mu.Lock()
		c.store.outputs[r.ID] = &kept
		c.store.mu.Unlock()
	}
	if noStore {
		r.Output = nil
		r.Scores = withoutText(r.Scores)
	}
	return clientDone{itemDone: itemDone{o: &Outcome{Item: it, Result: r, Budgets: budgets}, out: out, noStore: noStore}}
}
