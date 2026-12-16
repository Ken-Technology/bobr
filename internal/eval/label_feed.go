// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package eval

import (
	"bytes"
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"math"
	"slices"
	"time"

	"github.com/Ken-Technology/bobr/internal/api"
	"github.com/Ken-Technology/bobr/internal/capture"
	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/traces"
)

// The label queue's service side: what goes in (the outputs of a run, a sample of production calls, or
// traces and sessions), in which order and why, and what a person sees and writes. A person sees the input
// and the output (and a trace's or session's transcript, built when it is handed out), never a judge's
// choice; the judge's choice is answered only after the person's submit. Errors name item, run, case,
// call, trace and session ids only, never eval text, and a transcript is never logged.

func init() {
	RegisterEndHook(func(ctx context.Context, x *Exec) error {
		if x.Run.Kind != core.RunKindOnline && x.Run.Kind != core.RunKindTraceOnline {
			return nil
		}
		// The daily feed never fails the run: a failure is logged and the run ends as it would.
		if err := feedLabels(ctx, x.Svc, x.Run); err != nil {
			x.Svc.log.Warn("eval: the label feed failed", "run", x.Run.ID, "err", err)
		}
		return nil
	})
}

var _ interface {
	EnqueueLabels(context.Context, core.Principal, api.EnqueueLabelsRequest) (api.EnqueueLabelsResult, error)
	NextLabel(context.Context, core.Principal, string) (*core.LabelTask, error)
	SubmitLabel(context.Context, core.Principal, string, api.SubmitLabelRequest) (*api.JudgeChoice, error)
} = (*Service)(nil)

// labelLock is how long a person holds the item next answers.
const labelLock = 10 * time.Minute

// Why an item came in, and its priority: the queue serves the highest first.
const (
	reasonPanelSplit   = "panel_split"
	reasonPositionFlip = "position_flip"
	reasonFeedback     = "feedback_disagrees"
	reasonSample       = "sample"
)

var reasonPriority = map[string]int{reasonPanelSplit: 300, reasonPositionFlip: 300, reasonFeedback: 200, reasonSample: 100}

// The calls an enqueue from calls takes by default and at most, and how many ledger rows one page reads.
const (
	defaultLabelCalls = 50
	maxLabelCalls     = 1000
	labelCallsPage    = 500
)

// errTextGone is what opening an item's text answers when its output, case or capture is gone.
var errTextGone = errors.New("the text is gone")

// subjectKey is what the queue knows an output by: the source cut to 111 bytes, ".", and the first
// 16 hex characters of the output's keyed fingerprint.
func subjectKey(source, mac string) string {
	if len(source) > 111 {
		source = source[:111]
	}
	if len(mac) > 16 {
		mac = mac[:16]
	}
	return source + "." + mac
}

// doubleLabel reports whether an item needs a second person: the first 8 bytes of
// sha256("bobr:double-label:v1" 0x00 key), big-endian, over 2^64, below share.
func doubleLabel(key string, share float64) bool {
	sum := sha256.Sum256([]byte("bobr:double-label:v1\x00" + key))
	return float64(binary.BigEndian.Uint64(sum[:8]))/math.Exp2(64) < share
}

// sampleKey orders a call in a sample: the smallest keys are taken first, so a sample is stable.
func sampleKey(callID string) [32]byte {
	return sha256.Sum256([]byte("bobr:label-sample:v1\x00" + callID))
}

// labelRubric reads a rubric and its version; one that does not exist wraps core.ErrNotFound.
func (s *Service) labelRubric(ctx context.Context, project, name string) (core.RubricSpec, int64, error) {
	obj, err := s.store.GetObject(ctx, project, core.KindRubric, name)
	if errors.Is(err, core.ErrNotFound) {
		return core.RubricSpec{}, 0, core.Errorf(core.ErrNotFound, "rubric %s does not exist", name)
	}
	if err != nil {
		return core.RubricSpec{}, 0, err
	}
	var spec core.RubricSpec
	if err := json.Unmarshal(obj.Spec, &spec); err != nil {
		return core.RubricSpec{}, 0, fmt.Errorf("rubric %s: its spec does not decode: %w", name, err)
	}
	return spec, obj.Version, nil
}

// labelCandidate is an item to enqueue, with what orders a sample of calls.
type labelCandidate struct {
	item   core.LabelItem
	sample [32]byte
}

// newCandidate fills an item of rubric over an output from source.
func newCandidate(project, rubric string, spec core.RubricSpec, source, mac, resultID, callID, reason string) labelCandidate {
	return keyedCandidate(project, rubric, spec, subjectKey(source, mac), resultID, callID, reason)
}

// traceKey is what the queue knows a trace or a session by: trace:<id> or session:<id>.
func traceKey(session bool, id string) string {
	if session {
		return "session:" + id
	}
	return "trace:" + id
}

// keyedCandidate fills an item of rubric known by key.
func keyedCandidate(project, rubric string, spec core.RubricSpec, key, resultID, callID, reason string) labelCandidate {
	needed := 1
	if doubleLabel(key, spec.Calibration.DoubleLabelShare) {
		needed = 2
	}
	return labelCandidate{item: core.LabelItem{Project: project, Rubric: rubric, SubjectKey: key, ResultID: resultID,
		CallID: callID, Priority: reasonPriority[reason], Reason: reason, LabelsNeeded: needed}}
}

// maxEnqueueCases is how many case ids one enqueue of a run takes.
const maxEnqueueCases = 1000

// EnqueueLabels puts outputs of a run (all of them, or those of some cases), of a sample of production calls,
// or of traces (or their sessions) into rubric's queue. A trace rubric takes traces, a session rubric sessions
// and a call rubric calls.
func (s *Service) EnqueueLabels(ctx context.Context, p core.Principal, in api.EnqueueLabelsRequest) (api.EnqueueLabelsResult, error) {
	var res api.EnqueueLabelsResult
	sources := 0
	for _, set := range []bool{in.Run != "", in.Calls != nil, in.Traces != nil} {
		if set {
			sources++
		}
	}
	switch {
	case in.Rubric == "":
		return res, core.Errorf(core.ErrInvalid, "rubric is required")
	case sources != 1:
		return res, core.Errorf(core.ErrInvalid, "set one of run, calls and traces")
	case len(in.Cases) > 0 && in.Run == "":
		return res, core.Errorf(core.ErrInvalid, "cases goes only with run")
	case len(in.Cases) > maxEnqueueCases:
		return res, core.Errorf(core.ErrInvalid, "cases holds at most %d case ids", maxEnqueueCases)
	case slices.Contains(in.Cases, ""):
		return res, core.Errorf(core.ErrInvalid, "a case id in cases is empty")
	}
	spec, _, err := s.labelRubric(ctx, p.Project, in.Rubric)
	if err != nil {
		return res, err
	}
	switch subject := cmp.Or(spec.Subject, core.SubjectCall); {
	case in.Traces != nil && subject == core.SubjectCall:
		return res, core.Errorf(core.ErrInvalid, "rubric %s is a call rubric: enqueue calls or a run", in.Rubric)
	case in.Calls != nil && subject != core.SubjectCall:
		return res, core.Errorf(core.ErrInvalid, "rubric %s is a %s rubric: enqueue traces or a run", in.Rubric, subject)
	}
	var cands []labelCandidate
	if in.Traces != nil {
		if cands, res.Skipped, err = s.traceCandidates(ctx, p.Project, in.Rubric, spec, *in.Traces); err != nil {
			return res, err
		}
	} else if in.Run != "" {
		run, err := s.store.GetEvalRun(ctx, p.Project, in.Run)
		if err != nil {
			return res, err
		}
		cands, res.Skipped, err = s.runCandidates(ctx, run, in.Rubric, spec, in.Cases)
		if err != nil {
			return res, err
		}
	} else {
		cands, res.Skipped, err = s.callCandidates(ctx, p.Project, in.Rubric, spec, *in.Calls)
		if err != nil {
			return res, err
		}
	}
	items := make([]core.LabelItem, len(cands))
	for i, c := range cands {
		items[i] = c.item
	}
	if res.Added, err = s.store.EnqueueLabels(ctx, items); err != nil {
		return res, err
	}
	res.Duplicates = len(items) - res.Added
	return res, nil
}

// EnqueueRunLabels puts the stored outputs of a run into rubric's queue and answers how many were added.
func (s *Service) EnqueueRunLabels(ctx context.Context, p core.Principal, rubric, runID string) (added int, err error) {
	res, err := s.EnqueueLabels(ctx, p, api.EnqueueLabelsRequest{Rubric: rubric, Run: runID})
	return res.Added, err
}

// resultOutput answers a result's stored output, following ReusedFrom to the result that holds it;
// nil when it has none (an error, a skipped item, a sensitive or zero-retention call, an expired output).
func (s *Service) resultOutput(ctx context.Context, project string, r *core.EvalResult) (*core.Response, error) {
	for range 10 {
		if r.Output != nil || r.ReusedFrom == "" {
			return r.Output, nil
		}
		next, err := s.store.GetResult(ctx, s.keys, project, r.ReusedFrom)
		if errors.Is(err, core.ErrNotFound) {
			return nil, nil
		}
		if err != nil {
			return nil, err
		}
		r = next
	}
	return nil, nil
}

// runCandidates answers an item per result of run with a stored output, in queue order (priority,
// then the run's result order), and counts the results with none in skipped. With cases, only the results of
// those case ids count, and the others are neither items nor skipped. A trace rubric's item is a
// result's trace (trace:<id>) and a session rubric's its session (session:<id>); a result over no trace or
// session, or over the other subject, counts in skipped on such a rubric, and one over a trace or session on
// a call rubric.
func (s *Service) runCandidates(ctx context.Context, run *core.EvalRun, rubric string, spec core.RubricSpec, cases []string) ([]labelCandidate, int, error) {
	list, _, err := s.store.ListResults(ctx, run.Project, core.EvalResultFilter{RunID: run.ID})
	if err != nil {
		return nil, 0, err
	}
	var only map[string]bool
	if len(cases) > 0 {
		only = make(map[string]bool, len(cases))
		for _, id := range cases {
			only[id] = true
		}
	}
	var cands []labelCandidate
	skipped := 0
	for _, r := range list {
		if only != nil && !only[r.CaseID] {
			continue
		}
		if r.Status != core.ResultOK && r.Status != core.ResultReused {
			skipped++
			continue
		}
		full, err := s.store.GetResult(ctx, s.keys, run.Project, r.ID)
		if err != nil {
			return nil, 0, err
		}
		out, err := s.resultOutput(ctx, run.Project, full)
		if err != nil {
			return nil, 0, err
		}
		if out == nil {
			skipped++
			continue
		}
		key, traceID, sessionID := subjectKey(cmp.Or(full.CallID, full.CaseID), s.keys.OutputMAC(run.Project, out)), "", ""
		switch subject := cmp.Or(spec.Subject, core.SubjectCall); {
		case subject == core.SubjectTrace && full.TraceID != "":
			key, traceID = traceKey(false, full.TraceID), full.TraceID
		case subject == core.SubjectSession && full.SessionID != "":
			key, sessionID = traceKey(true, full.SessionID), full.SessionID
		case subject != core.SubjectCall || full.TraceID != "" || full.SessionID != "":
			skipped++
			continue
		}
		var onCall []core.Score
		if full.CallID != "" {
			if onCall, err = s.store.ListScores(ctx, s.keys, run.Project, core.ScoreFilter{CallID: full.CallID}); err != nil {
				return nil, 0, err
			}
		}
		c := keyedCandidate(run.Project, rubric, spec, key, full.ID, full.CallID, labelReason(full.Scores, onCall, rubric))
		c.item.TraceID, c.item.SessionID = traceID, sessionID
		cands = append(cands, c)
	}
	slices.SortStableFunc(cands, func(a, b labelCandidate) int { return b.item.Priority - a.item.Priority })
	return cands, skipped, nil
}

// labelReason answers why an output comes in: a judge score of rubric among scores with a split panel
// or a flipped order, else feedback and a judge that disagree among onCall (the scores on the output's
// call; nil when it has none), else a sample.
func labelReason(scores, onCall []core.Score, rubric string) string {
	for _, code := range []string{core.CodePanelSplit, core.CodePositionFlip} {
		for _, sc := range scores {
			if sc.Source == core.ScoreSourceJudge && sc.Rubric == rubric && slices.Contains(sc.Codes, code) {
				return code
			}
		}
	}
	if feedbackDisagrees(onCall, rubric) {
		return reasonFeedback
	}
	return reasonSample
}

// feedbackDisagrees reports whether the newest feedback score (up at 0.5 or more) and the newest judge
// verdict of rubric (passing when the mean value of its scored rows is 0.5 or more) disagree.
// scores are oldest first.
func feedbackDisagrees(scores []core.Score, rubric string) bool {
	var feedback *core.Score
	for i := range scores {
		if sc := &scores[i]; sc.Source == core.ScoreSourceFeedback && sc.State == core.StateScored && sc.Value != nil {
			feedback = sc
		}
	}
	verdict := newestVerdict(scores, rubric, func(sc core.Score) bool { return sc.Value != nil })
	if feedback == nil || len(verdict) == 0 {
		return false
	}
	var sum float64
	for _, sc := range verdict {
		sum += *sc.Value
	}
	up, pass := *feedback.Value >= 0.5, sum/float64(len(verdict)) >= 0.5
	return up != pass
}

// newestVerdict answers the scored judge rows of rubric that keep holds, of the newest verdict among
// them: the rows of the same judge, version, run and result as the newest. scores are oldest first.
func newestVerdict(scores []core.Score, rubric string, keep func(core.Score) bool) []core.Score {
	var rows []core.Score
	for _, sc := range scores {
		if sc.Source == core.ScoreSourceJudge && sc.Rubric == rubric && sc.State == core.StateScored && keep(sc) {
			rows = append(rows, sc)
		}
	}
	if len(rows) == 0 {
		return nil
	}
	last := rows[len(rows)-1]
	return slices.DeleteFunc(rows, func(sc core.Score) bool {
		return sc.Judge != last.Judge || sc.JudgeVersion != last.JudgeVersion || sc.RunID != last.RunID || sc.ResultID != last.ResultID
	})
}

// callRows answers the calls of an enqueue from calls in the order the ledger answers them, and which of
// them may be labelled (labelledRow holds for one of their rows). Only ids are kept, not the rows.
func (s *Service) callRows(ctx context.Context, project string, in api.EnqueueCalls) ([]string, map[string]bool, error) {
	untagged := false
	f := core.CallFilter{Operation: in.Operation, Since: in.Since, Until: in.Until, Source: core.SourceGateway, Tagged: &untagged, Limit: labelCallsPage}
	var order []string
	labelled := map[string]bool{}
	for {
		rows, next, err := s.store.ListCalls(ctx, project, f)
		if err != nil {
			return nil, nil, err
		}
		for _, r := range rows {
			ok, seen := labelled[r.CallID]
			if !seen {
				order = append(order, r.CallID)
			}
			labelled[r.CallID] = ok || labelledRow(r)
		}
		if next == "" || len(rows) == 0 {
			return order, labelled, nil
		}
		f.Cursor = next
	}
}

// labelledRow reports whether a call's row may be labelled: status ok, a capture, not sensitive and not
// zero retention.
func labelledRow(r core.CallRow) bool {
	return r.Status == "ok" && r.HasCapture && !r.Sensitive && r.Privacy != "zdr"
}

// callScores answers the scores on each of the calls ids, oldest first, read labelCallsPage calls at a time.
func (s *Service) callScores(ctx context.Context, project string, ids []string) (map[string][]core.Score, error) {
	out := make(map[string][]core.Score, len(ids))
	for page := range slices.Chunk(ids, labelCallsPage) {
		scores, err := s.store.ListScores(ctx, s.keys, project, core.ScoreFilter{CallIDs: page})
		if err != nil {
			return nil, err
		}
		for _, sc := range scores {
			out[sc.CallID] = append(out[sc.CallID], sc)
		}
	}
	return out, nil
}

// callCandidates answers the n items of a sample of production calls: those with a reason first, then
// the rest by their sample key. A call that may not be labelled, or whose capture is gone, truncated or
// not decodable, is counted in skipped.
func (s *Service) callCandidates(ctx context.Context, project, rubric string, spec core.RubricSpec, in api.EnqueueCalls) ([]labelCandidate, int, error) {
	n := in.N
	switch {
	case in.Operation == "" || in.Since.IsZero():
		return nil, 0, core.Errorf(core.ErrInvalid, "calls needs an operation and since")
	case n == 0:
		n = defaultLabelCalls
	case n < 0 || n > maxLabelCalls:
		return nil, 0, core.Errorf(core.ErrInvalid, "n must be 1 to %d", maxLabelCalls)
	}
	snap, err := s.registry.Snapshot(project)
	if err != nil {
		return nil, 0, err
	}
	if op, ok := snap.Operations[in.Operation]; ok && op.Sensitive {
		return nil, 0, core.Errorf(core.ErrInvalid, "operation %s is sensitive: its calls are never labelled", in.Operation)
	}
	order, labelled, err := s.callRows(ctx, project, in)
	if err != nil {
		return nil, 0, err
	}
	skipped := 0
	var ids []string
	for _, id := range order {
		if !labelled[id] {
			skipped++
			continue
		}
		ids = append(ids, id)
	}
	byCall, err := s.callScores(ctx, project, ids)
	if err != nil {
		return nil, 0, err
	}
	var picks []labelCandidate
	for _, id := range ids {
		onCall := byCall[id]
		reason := labelReason(onCall, onCall, rubric)
		picks = append(picks, labelCandidate{item: core.LabelItem{CallID: id, Reason: reason, Priority: reasonPriority[reason]}, sample: sampleKey(id)})
	}
	slices.SortFunc(picks, func(a, b labelCandidate) int {
		return cmp.Or(b.item.Priority-a.item.Priority, bytes.Compare(a.sample[:], b.sample[:]))
	})
	var cands []labelCandidate
	for _, pk := range picks {
		if len(cands) == n {
			break
		}
		_, out, err := s.callText(ctx, project, pk.item.CallID)
		if errors.Is(err, errTextGone) {
			skipped++
			continue
		}
		if err != nil {
			return nil, 0, err
		}
		c := newCandidate(project, rubric, spec, pk.item.CallID, s.keys.OutputMAC(project, out), "", pk.item.CallID, pk.item.Reason)
		c.sample = pk.sample
		cands = append(cands, c)
	}
	return cands, skipped, nil
}

// traceCandidates checks a trace source and answers its n items (n defaults to 50, or to the number of ids named):
// the stored traces it names or its where picks (at most core.FromTracesMaxRead, newest first), or on a session
// rubric their sessions, the smallest by sampleKey that their transcripts would not refuse. A trace not stored or
// sensitive, or with a zero-retention call, a trace with no session on a session rubric and a session with such
// a trace count in skipped, each once; those past the first n kept are not checked.
func (s *Service) traceCandidates(ctx context.Context, project, rubric string, spec core.RubricSpec, in core.TraceLabelSource) ([]labelCandidate, int, error) {
	switch {
	case len(in.TraceIDs) > 0 && in.Where != "":
		return nil, 0, core.Errorf(core.ErrInvalid, "set traces.trace_ids or traces.where, not both")
	case len(in.TraceIDs) == 0 && in.Where == "":
		return nil, 0, core.Errorf(core.ErrInvalid, "set traces.trace_ids or traces.where")
	case len(in.TraceIDs) > core.FromTracesMaxIDs:
		return nil, 0, core.Errorf(core.ErrInvalid, "at most %d traces.trace_ids", core.FromTracesMaxIDs)
	case in.Where != "" && in.Since.IsZero():
		return nil, 0, core.Errorf(core.ErrInvalid, "traces.since is required with traces.where")
	case !in.Until.IsZero() && !in.Until.After(in.Since):
		return nil, 0, core.Errorf(core.ErrInvalid, "traces.since must be before traces.until")
	case in.N < 0 || in.N > maxLabelCalls:
		return nil, 0, core.Errorf(core.ErrInvalid, "traces.n must be from 0 to %d", maxLabelCalls)
	}
	for i, id := range in.TraceIDs {
		if !traces.ValidTraceID(id) {
			return nil, 0, core.Errorf(core.ErrInvalid, "traces.trace_ids[%d] must be 32 lowercase hex characters, not all zeros", i)
		}
	}
	where, err := traces.ParseWhere(in.Where)
	if err != nil {
		return nil, 0, core.Errorf(core.ErrInvalid, "%s", err.Error())
	}

	skipped := 0
	var sums []core.TraceSummary
	if in.Where != "" {
		f := core.TraceFilter{Where: where, Since: in.Since, Until: in.Until, Limit: 200}
		for len(sums) < core.FromTracesMaxRead {
			page, next, err := s.store.ListTraces(ctx, project, f)
			if err != nil {
				return nil, 0, err
			}
			if sums = append(sums, page...); next == "" || len(page) == 0 {
				break
			}
			f.Cursor = next
		}
		sums = sums[:min(len(sums), core.FromTracesMaxRead)]
	}
	for _, id := range in.TraceIDs {
		sum, err := s.store.GetTrace(ctx, project, id)
		switch {
		case errors.Is(err, core.ErrNotFound):
			skipped++
		case err != nil:
			return nil, 0, err
		default:
			sums = append(sums, *sum)
		}
	}
	session := spec.Subject == core.SubjectSession
	var ids []string
	for _, sum := range sums {
		switch {
		case session && sum.SessionID == "":
			skipped++
		case session: // a session with a sensitive trace is refused by its check below, once
			ids = append(ids, sum.SessionID)
		case sum.Sensitive:
			skipped++
		default:
			ids = append(ids, sum.TraceID)
		}
	}
	slices.Sort(ids)
	ids = slices.Compact(ids)
	slices.SortFunc(ids, func(a, b string) int {
		ka, kb := sampleKey(a), sampleKey(b)
		return bytes.Compare(ka[:], kb[:])
	})
	n := cmp.Or(in.N, defaultLabelCalls)
	if in.N == 0 && len(in.TraceIDs) > 0 {
		n = len(in.TraceIDs) // every id named
	}
	// Checked in sample order until n are kept, as their transcripts will be: a sensitive span, a sensitive or
	// zero-retention row, or on a session any sensitive trace, counts in skipped. No text is read.
	check := traces.CheckTrace
	if session {
		check = traces.CheckSession
	}
	var cands []labelCandidate
	for _, id := range ids {
		if len(cands) == n {
			break
		}
		err := check(ctx, s.store, project, id)
		if _, refused := traces.RefusalReason(err); refused {
			skipped++
			continue
		}
		if err != nil {
			return nil, 0, err
		}
		c := keyedCandidate(project, rubric, spec, traceKey(session, id), "", "", reasonSample)
		if session {
			c.item.SessionID = id
		} else {
			c.item.TraceID = id
		}
		cands = append(cands, c)
	}
	return cands, skipped, nil
}

// captureReader is the reading side of the capture writer, as internal/api's getCapture asserts it.
type captureReader interface {
	Read(ctx context.Context, project, callID string) (request, response []byte, truncated bool, err error)
}

// callText opens a call's capture: the request sent, cleared of its transport and cache fields, and
// the response got. A capture that is gone, truncated or not decodable answers errTextGone.
func (s *Service) callText(ctx context.Context, project, callID string) (core.Request, *core.Response, error) {
	a := s.API()
	if a == nil {
		return core.Request{}, nil, errNotBound
	}
	rd, ok := a.Parts().Capturer.(captureReader)
	if !ok {
		return core.Request{}, nil, errTextGone
	}
	reqJSON, respJSON, truncated, err := rd.Read(ctx, project, callID)
	switch {
	case errors.Is(err, core.ErrNotFound), errors.Is(err, capture.ErrCannotOpen), err == nil && truncated:
		return core.Request{}, nil, errTextGone
	case err != nil:
		return core.Request{}, nil, err
	}
	var req core.Request
	out := new(core.Response)
	if json.Unmarshal(reqJSON, &req) != nil || json.Unmarshal(respJSON, out) != nil {
		return core.Request{}, nil, errTextGone
	}
	return asInput(req), out, nil
}

// asInput clears a captured request of its transport and cache fields, as a case from a call is.
func asInput(req core.Request) core.Request {
	req.Stream, req.PromptCacheKey, req.SessionID, req.Format, req.Extra = false, "", "", "", nil
	return req
}

// labelText is an item's text, opened, and where it came from.
type labelText struct {
	input  core.Request
	output *core.Response
	result *core.EvalResult      // nil for an item from a call
	run    *core.EvalRun         // nil for an item from a call
	callID string                // the call the output answered, when it did
	caseID string                // the case the output answered, when it did
	meta   core.CaseMeta         // tenant, entity and unit, when known
	row    *core.CallRow         // the row of the call that made the output: the generation call or the production call
	trace  *core.TraceTranscript // a trace or session item's transcript, built when it is opened
}

// source is what the item's output answered: its call, else its case.
func (t *labelText) source() string { return cmp.Or(t.callID, t.caseID) }

// callRow answers a call's row that answered, or its last row; nil when the ledger has none.
func (s *Service) callRow(ctx context.Context, project, callID string) (*core.CallRow, error) {
	if callID == "" {
		return nil, nil
	}
	rows, _, err := s.store.ListCalls(ctx, project, core.CallFilter{CallID: callID, Limit: labelCallsPage})
	if err != nil || len(rows) == 0 {
		return nil, err
	}
	if i := slices.IndexFunc(rows, labelledRow); i >= 0 {
		return &rows[i], nil
	}
	for _, r := range rows {
		if r.Status == "ok" {
			return &r, nil
		}
	}
	return &rows[len(rows)-1], nil
}

// openTrace opens a trace or session item: its transcript, built now, as a case from traces holds it, and the
// result and run it came from when it has them. A transcript refused or not found answers errTextGone; any other
// error is answered as it is, so a passing failure does not expire the item.
func (s *Service) openTrace(ctx context.Context, project string, it *core.LabelItem) (*labelText, error) {
	var rd core.CaptureReader // nil when captures are off: the transcript then has no text
	if a := s.API(); a != nil {
		rd, _ = a.Parts().Capturer.(core.CaptureReader)
	}
	session, id, build := it.SessionID != "", it.TraceID, traces.Transcript
	if session {
		id, build = it.SessionID, traces.SessionTranscript
	}
	tr, err := build(ctx, s.store, rd, project, id)
	if _, gone := traces.RefusalReason(err); gone {
		return nil, errTextGone
	}
	if err != nil {
		return nil, err
	}
	c := traceCase(session, id, "", tr)
	t := &labelText{input: c.Input, output: c.Recorded, trace: tr, callID: it.CallID}
	if it.ResultID == "" {
		return t, nil
	}
	r, err := s.store.GetResult(ctx, s.keys, project, it.ResultID)
	switch {
	case errors.Is(err, core.ErrNotFound):
		return t, nil
	case err != nil:
		return nil, err
	}
	if t.run, err = s.store.GetEvalRun(ctx, project, r.RunID); err != nil {
		return nil, err
	}
	t.result, t.caseID = r, r.CaseID
	return t, nil
}

// openLabel opens an item's input and output. A text that is gone answers errTextGone.
func (s *Service) openLabel(ctx context.Context, project string, it *core.LabelItem) (*labelText, error) {
	if it.TraceID != "" || it.SessionID != "" {
		return s.openTrace(ctx, project, it)
	}
	if it.ResultID == "" {
		in, out, err := s.callText(ctx, project, it.CallID)
		if err != nil {
			return nil, err
		}
		t := &labelText{input: in, output: out, callID: it.CallID}
		if t.row, err = s.callRow(ctx, project, it.CallID); err != nil {
			return nil, err
		}
		if t.row != nil {
			t.meta = core.CaseMeta{Tenant: t.row.Tenant, Entity: t.row.Entity, Unit: t.row.UnitKey}
		}
		return t, nil
	}
	r, err := s.store.GetResult(ctx, s.keys, project, it.ResultID)
	if errors.Is(err, core.ErrNotFound) {
		return nil, errTextGone
	}
	if err != nil {
		return nil, err
	}
	out, err := s.resultOutput(ctx, project, r)
	if err != nil {
		return nil, err
	}
	if out == nil {
		return nil, errTextGone
	}
	run, err := s.store.GetEvalRun(ctx, project, r.RunID)
	if err != nil {
		return nil, err
	}
	t := &labelText{output: out, result: r, run: run, callID: r.CallID, caseID: r.CaseID}
	if r.CallID != "" {
		if t.input, _, err = s.callText(ctx, project, r.CallID); err != nil {
			return nil, err
		}
		if t.row, err = s.callRow(ctx, project, r.CallID); err != nil {
			return nil, err
		}
		if t.row != nil {
			t.meta = core.CaseMeta{Tenant: t.row.Tenant, Entity: t.row.Entity, Unit: t.row.UnitKey}
		}
	} else {
		asOf := time.Time{}
		switch {
		case r.CaseValidFrom != nil:
			asOf = *r.CaseValidFrom
		case run.DatasetAsOf != nil:
			asOf = *run.DatasetAsOf
		}
		cases, _, err := s.store.ListCases(ctx, s.keys, project, run.Dataset, core.CaseFilter{AsOf: asOf, IDs: []string{r.CaseID}})
		switch {
		case errors.Is(err, core.ErrNotFound):
			return nil, errTextGone
		case err != nil:
			return nil, err
		case len(cases) == 0:
			return nil, errTextGone
		}
		t.input = cases[0].Input
		t.meta = core.CaseMeta{Tenant: cases[0].Meta.Tenant, Entity: cases[0].Meta.Entity, Unit: cases[0].Meta.Unit}
	}
	if r.GenCallID != "" {
		row, err := s.callRow(ctx, project, r.GenCallID)
		if err != nil {
			return nil, err
		}
		if row != nil {
			t.row = row
		}
	}
	return t, nil
}

// NextLabel takes person p's next item of rubric and answers it with its text opened, never with a
// judge's choice; nil when nothing is free. An item whose text is gone is marked expired and the next
// one is served.
func (s *Service) NextLabel(ctx context.Context, p core.Principal, rubric string) (*core.LabelTask, error) {
	if _, _, err := s.labelRubric(ctx, p.Project, rubric); err != nil {
		return nil, err
	}
	for {
		it, err := s.store.NextLabel(ctx, p.Project, rubric, p.Name, labelLock)
		if err != nil || it == nil {
			return nil, err
		}
		t, err := s.openLabel(ctx, p.Project, it)
		if errors.Is(err, errTextGone) {
			if err := s.store.ExpireLabel(ctx, p.Project, it.ID); err != nil {
				return nil, err
			}
			continue
		}
		if err != nil {
			return nil, err
		}
		task := &core.LabelTask{ID: it.ID, Rubric: it.Rubric, Reason: it.Reason, Input: t.input, Output: outputText(t.output),
			Trace: t.trace, CallID: t.callID, CaseID: t.caseID}
		if it.LockedUntil != nil {
			task.LockedUntil = *it.LockedUntil
		}
		if t.run != nil {
			task.RunID = t.run.ID
			if t.run.Specs.Suite != nil {
				task.Operation = t.run.Specs.Suite.Operation
			}
			if c := candidateOf(t.run, t.result.Candidate); c.Kind == core.CandidateVariant {
				task.Variant = c.Variant
			}
		}
		if t.row != nil {
			task.Operation = cmp.Or(task.Operation, t.row.Operation)
			task.Variant = cmp.Or(task.Variant, t.row.Variant)
			task.Model = t.row.Model
		}
		return task, nil
	}
}

// checkLabel checks a submit against the rubric: every criterion has one of its choice keys, no other
// criterion appears, and every code is one of the rubric's.
func checkLabel(rubric string, spec core.RubricSpec, in api.SubmitLabelRequest) error {
	for _, name := range slices.Sorted(maps.Keys(in.Choices)) {
		if !slices.ContainsFunc(spec.Criteria, func(c core.Criterion) bool { return c.Name == name }) {
			return core.Errorf(core.ErrInvalid, "rubric %s has no criterion %s", rubric, name)
		}
	}
	for _, c := range spec.Criteria {
		key, ok := in.Choices[c.Name]
		if !ok {
			return core.Errorf(core.ErrInvalid, "criterion %s needs a choice", c.Name)
		}
		if !slices.ContainsFunc(c.Choices, func(ch core.Choice) bool { return ch.Key == key }) {
			return core.Errorf(core.ErrInvalid, "criterion %s has no choice %s", c.Name, key)
		}
	}
	for _, code := range in.Codes {
		if !slices.ContainsFunc(spec.Codes, func(c core.Code) bool { return c.Key == code }) {
			return core.Errorf(core.ErrInvalid, "rubric %s has no code %s", rubric, code)
		}
	}
	return nil
}

// SubmitLabel writes person p's label of an item: a human score per criterion, the label counted on
// the item and the labelled example in labels.<rubric>, in one transaction. Then it answers the
// newest judge verdict's choices on the same output, or nil when there is none or it cannot be read.
func (s *Service) SubmitLabel(ctx context.Context, p core.Principal, itemID string, in api.SubmitLabelRequest) (*api.JudgeChoice, error) {
	project := p.Project
	it, err := s.store.GetLabelItem(ctx, project, itemID)
	if err != nil {
		return nil, err
	}
	spec, version, err := s.labelRubric(ctx, project, it.Rubric)
	if err != nil {
		return nil, err
	}
	if err := checkLabel(it.Rubric, spec, in); err != nil {
		return nil, err
	}
	if it.Status != core.LabelPending || it.LockedBy != p.Name {
		return nil, core.Errorf(core.ErrConflict, "label item %s is %s and not taken by %s: take it with next first", itemID, it.Status, p.Name)
	}
	t, err := s.openLabel(ctx, project, it)
	if errors.Is(err, errTextGone) {
		if err := s.store.ExpireLabel(ctx, project, itemID); err != nil {
			return nil, err
		}
		if it.TraceID != "" || it.SessionID != "" {
			return nil, core.Errorf(core.ErrConflict, "item %s: its trace text is gone", itemID)
		}
		return nil, core.Errorf(core.ErrConflict, "label item %s: its text is gone", itemID)
	}
	if err != nil {
		return nil, err
	}
	mac := s.keys.OutputMAC(project, t.output)
	runID := ""
	if t.run != nil {
		runID = t.run.ID
	}
	scores := make([]core.Score, 0, len(spec.Criteria))
	for _, c := range spec.Criteria {
		key := in.Choices[c.Name]
		i := slices.IndexFunc(c.Choices, func(ch core.Choice) bool { return ch.Key == key })
		v := c.Choices[i].Score
		scores = append(scores, core.Score{Project: project, ResultID: it.ResultID, CallID: t.callID, RunID: runID,
			TraceID: it.TraceID, SessionID: it.SessionID, Name: it.Rubric,
			Criterion: c.Name, Source: core.ScoreSourceHuman, Rubric: it.Rubric, RubricVersion: version, Labeler: p.Name,
			State: core.StateScored, Choice: key, Value: &v, Codes: in.Codes, OutputMAC: mac})
	}

	// The labelled example holds this person's label; the store merges it into the live one's labels in its
	// transaction, so a label written meanwhile is kept. A trace or session item's is the case from traces of it
	// (t-<trace id> or its session case id), its source trace:<id> or session:<id>.
	meta := t.meta
	meta.CallID, meta.SourceCase = t.callID, t.source()
	example := &core.Case{ID: it.SubjectKey, Input: t.input, Recorded: t.output, Meta: meta}
	if t.trace != nil {
		c := traceCase(it.SessionID != "", cmp.Or(it.SessionID, it.TraceID), "", t.trace)
		c.Meta.SourceCase = it.SubjectKey
		example = &c
	}
	labels := []core.CaseLabel{{Labeler: p.Name, Choices: in.Choices, Codes: in.Codes, At: s.clock.Now().UTC()}}
	if example.Expected, err = json.Marshal(labels); err != nil {
		return nil, err
	}
	audit := core.Audit{Reason: "label " + it.Rubric, Actor: p.Name, ActorKind: p.Kind}
	if _, err := s.store.SubmitLabel(ctx, s.keys, project, itemID, scores, example, audit); err != nil {
		return nil, err
	}

	// The judge's choice: on the item's result when it has one, else on its trace or session, else its call.
	var judged []core.Score
	switch {
	case it.ResultID != "":
		judged, err = s.store.ListScores(ctx, s.keys, project, core.ScoreFilter{ResultID: it.ResultID, Source: core.ScoreSourceJudge})
	case it.TraceID != "" || it.SessionID != "":
		judged, err = s.store.ListTargetScores(ctx, s.keys, project, core.ScoreTarget{TraceID: it.TraceID, SessionID: it.SessionID})
	default:
		judged, err = s.store.ListScores(ctx, s.keys, project, core.ScoreFilter{CallID: it.CallID, Source: core.ScoreSourceJudge})
	}
	if err != nil {
		// The label is saved: an error here would make the person label again and get a conflict.
		s.log.Warn("eval: the judge's choice could not be read after a label", "item", itemID, "err", err)
		return nil, nil
	}
	verdict := newestVerdict(judged, it.Rubric, func(sc core.Score) bool { return sc.Choice != "" })
	if len(verdict) == 0 {
		return nil, nil
	}
	jc := &api.JudgeChoice{Judge: verdict[0].Judge, Version: verdict[0].JudgeVersion, Choices: map[string]string{}}
	for _, sc := range verdict {
		jc.Choices[cmp.Or(sc.Criterion, sc.Name)] = sc.Choice
	}
	return jc, nil
}

// startOfDay is the start of t's day in UTC.
func startOfDay(t time.Time) time.Time {
	y, m, d := t.UTC().Date()
	return time.Date(y, m, d, 0, 0, 0, 0, time.UTC)
}

// feedLabels enqueues, for each rubric of the suite's judge scorers, up to what is left of the day's
// online.label_per_day from the outputs of an online run, in queue order. What this suite's online
// runs fed since the start of today (UTC) counts against it.
func feedLabels(ctx context.Context, s *Service, run *core.EvalRun) error {
	suite := run.Specs.Suite
	if suite == nil || suite.Online == nil || suite.Online.LabelPerDay <= 0 {
		return nil
	}
	var rubrics []string
	for _, sc := range suite.Scorers {
		if sc.Type != core.ScorerJudge {
			continue
		}
		if rj, ok := run.Specs.Judges[sc.Judge]; ok && !slices.Contains(rubrics, rj.Spec.Rubric) {
			rubrics = append(rubrics, rj.Spec.Rubric)
		}
	}
	since := startOfDay(s.clock.Now())
	for _, rubric := range rubrics {
		fed, err := s.store.CountOnlineLabels(ctx, run.Project, rubric, run.Suite, since)
		if err != nil {
			return err
		}
		left := suite.Online.LabelPerDay - fed
		if left <= 0 {
			continue
		}
		spec, _, err := s.labelRubric(ctx, run.Project, rubric)
		if err != nil {
			return err
		}
		cands, _, err := s.runCandidates(ctx, run, rubric, spec, nil)
		if err != nil {
			return err
		}
		// A duplicate adds nothing, so the next candidates fill its place until the allowance is met.
		for left > 0 && len(cands) > 0 {
			take := cands[:min(left, len(cands))]
			cands = cands[len(take):]
			items := make([]core.LabelItem, len(take))
			for i, c := range take {
				items[i] = c.item
			}
			added, err := s.store.EnqueueLabels(ctx, items)
			if err != nil {
				return err
			}
			left -= added
		}
	}
	return nil
}
