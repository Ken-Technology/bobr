// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package traces

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"math"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/Ken-Technology/bobr/internal/core"
)

// A trace or a session as an eval reads it (observability task 74): its input, its final output and the steps
// below its root, each side read through the capture reader and cut to the transcript's limits. It is built when
// a dataset is written, never on the call path, and neither it nor any of its text is ever logged.

// Refused is a trace or session no transcript is made of. Reason is core.SkipTraceSensitive or core.SkipNoText.
type Refused struct{ Reason string }

func (r *Refused) Error() string { return "refused: " + r.Reason }

// RefusalReason answers err's skip reason: a *Refused's Reason, or core.SkipNotFound for an error wrapping
// core.ErrNotFound. ok is false for any other error.
func RefusalReason(err error) (reason string, ok bool) {
	var r *Refused
	switch {
	case errors.As(err, &r):
		return r.Reason, true
	case errors.Is(err, core.ErrNotFound):
		return core.SkipNotFound, true
	}
	return "", false
}

// transcriptRowCap is the most ledger rows a transcript reads of one trace, as the trace view reads.
const transcriptRowCap = 50000

// Transcript builds a stored trace's transcript. rd may be nil (no text is read).
func Transcript(ctx context.Context, st core.Store, rd core.CaptureReader, project, traceID string) (*core.TraceTranscript, error) {
	tr, err := traceTranscript(ctx, st, rd, project, traceID, true)
	if err != nil {
		return nil, err
	}
	return tr, textCheck(tr)
}

// SessionTranscript builds a session's transcript from its traces: a turn for each of its last
// TranscriptMaxTurns traces, and the steps of its last TranscriptStepTraces.
func SessionTranscript(ctx context.Context, st core.Store, rd core.CaptureReader, project, sessionID string) (*core.TraceTranscript, error) {
	sums, kept, err := sessionTraces(ctx, st, project, sessionID)
	if err != nil {
		return nil, err
	}
	var nanos int64
	for _, s := range sums {
		nanos += int64(math.Round(s.CostUSD * 1e9))
	}
	last := sums[len(sums)-1]
	tr := &core.TraceTranscript{SessionID: sessionID, Name: kept[0].Name, CostUSD: float64(nanos) / 1e9, Steps: []core.TranscriptStep{},
		DurationMS: last.StartedAt.Add(time.Duration(last.DurationMS) * time.Millisecond).Sub(sums[0].StartedAt).Milliseconds(),
		Tenant:     sums[0].Tenant}
	for i, s := range kept {
		t, err := traceTranscript(ctx, st, rd, project, s.TraceID, i >= len(kept)-core.TranscriptStepTraces)
		turn := core.TranscriptTurn{TraceID: s.TraceID, Status: s.Status, StartedAt: s.StartedAt}
		switch {
		case errors.Is(err, core.ErrNotFound): // deleted since it was listed: a turn with no text
		case err != nil:
			return nil, err
		default:
			var c1, c2 bool
			turn.Input, c1 = cutText(t.Input, core.TranscriptMaxSide)
			turn.Output, c2 = cutText(t.Output, core.TranscriptMaxSide)
			if tr.Input == "" && strings.TrimSpace(t.Input) != "" {
				tr.Input = t.Input
			}
			if strings.TrimSpace(t.Output) != "" {
				tr.Output = t.Output
			}
			tr.Steps = append(tr.Steps, t.Steps...)
			tr.StepsDropped += t.StepsDropped
			tr.Truncated = tr.Truncated || t.Truncated || c1 || c2
		}
		tr.Turns = append(tr.Turns, turn)
	}
	finish(tr)
	return tr, textCheck(tr)
}

// sessionTraces lists a session's traces, oldest first, and answers them and the last TranscriptMaxTurns of them,
// the ones its transcript reads. It refuses the session, reading no text, when a trace listed is sensitive or a
// kept one is refused by loadTrace: a later trace's zero-retention row refuses it before an earlier trace's text
// is read.
func sessionTraces(ctx context.Context, st core.Store, project, sessionID string) (sums, kept []core.TraceSummary, err error) {
	f := core.TraceFilter{Where: []core.Filter{{Key: "session", Op: core.FilterEq, Values: []string{sessionID}}}, Limit: 200}
	for {
		page, next, err := st.ListTraces(ctx, project, f)
		if err != nil {
			return nil, nil, err
		}
		if sums = append(sums, page...); len(sums) >= core.FromTracesMaxRead || next == "" {
			break
		}
		f.Cursor = next
	}
	sums = sums[:min(len(sums), core.FromTracesMaxRead)]
	switch {
	case len(sums) == 0:
		return nil, nil, core.Errorf(core.ErrNotFound, "session %s is not stored", sessionID)
	case slices.ContainsFunc(sums, func(s core.TraceSummary) bool { return s.Sensitive }):
		return nil, nil, &Refused{core.SkipTraceSensitive}
	}
	slices.SortFunc(sums, func(a, b core.TraceSummary) int {
		return cmp.Or(a.StartedAt.Compare(b.StartedAt), strings.Compare(a.TraceID, b.TraceID))
	})
	kept = sums[max(0, len(sums)-core.TranscriptMaxTurns):]
	for _, s := range kept {
		if _, err := loadTrace(ctx, st, project, s.TraceID); err != nil && !errors.Is(err, core.ErrNotFound) {
			return nil, nil, err
		}
	}
	return sums, kept, nil
}

// CheckTrace answers what Transcript would refuse a trace with before reading its text (a *Refused, or an error
// wrapping core.ErrNotFound), another error, or nil. It reads no text, and does not check for no_text.
func CheckTrace(ctx context.Context, st core.Store, project, traceID string) error {
	_, err := loadTrace(ctx, st, project, traceID)
	return err
}

// CheckSession is CheckTrace for SessionTranscript.
func CheckSession(ctx context.Context, st core.Store, project, sessionID string) error {
	_, _, err := sessionTraces(ctx, st, project, sessionID)
	return err
}

func textCheck(tr *core.TraceTranscript) error {
	if strings.TrimSpace(tr.Input) == "" || strings.TrimSpace(tr.Output) == "" {
		return &Refused{core.SkipNoText}
	}
	return nil
}

// item is one step before its text: a span, a call node, or a span "through bobr" merged with its one call node.
type item struct {
	span   *core.SpanRecord
	node   *CallNode
	parent int // the parent item, -1 under the root
	start  time.Time
	id     string
}

func (it item) modelCall() bool { return it.node != nil || it.span.CallID != "" }

// loaded is a stored trace as loadTrace reads it, with no text.
type loaded struct {
	spans []core.SpanRecord
	rows  []core.CallRow
	sum   *core.TraceSummary
	ts    core.TraceSettings
}

// loadTrace loads a trace as getTrace does and refuses a sensitive one; it reads no text.
func loadTrace(ctx context.Context, st core.Store, project, id string) (*loaded, error) {
	spans, err := st.TraceSpans(ctx, project, id)
	if err != nil && !errors.Is(err, core.ErrNotFound) {
		return nil, err
	}
	var rows []core.CallRow
	for f := (core.CallFilter{TraceID: id, Limit: 500}); ; {
		page, next, err := st.ListCalls(ctx, project, f)
		if err != nil {
			return nil, err
		}
		if rows = append(rows, page...); len(rows) >= transcriptRowCap || next == "" {
			rows = rows[:min(len(rows), transcriptRowCap)]
			break
		}
		f.Cursor = next
	}
	if len(spans) == 0 && len(rows) == 0 {
		return nil, core.Errorf(core.ErrNotFound, "trace %s is not stored", id)
	}
	slices.SortFunc(rows, func(x, y core.CallRow) int {
		return cmp.Or(x.StartedAt.Compare(y.StartedAt), strings.Compare(x.ID, y.ID))
	})
	ts, err := ProjectSettings(ctx, st, project)
	if err != nil {
		return nil, err
	}
	sum, err := st.GetTrace(ctx, project, id)
	if errors.Is(err, core.ErrNotFound) {
		s, _ := Summarize(project, id, spans, rows, ts.MaxSpansPerTrace, time.Now().UTC())
		sum, err = &s, nil
	}
	if err != nil {
		return nil, err
	}
	if sum.Sensitive || slices.ContainsFunc(spans, func(s core.SpanRecord) bool { return s.Sensitive }) ||
		slices.ContainsFunc(rows, func(r core.CallRow) bool { return r.Sensitive || zeroRetention(r.Privacy) }) {
		return nil, &Refused{core.SkipTraceSensitive}
	}
	return &loaded{spans: spans, rows: rows, sum: sum, ts: ts}, nil
}

// traceTranscript loads a trace with loadTrace, so a sensitive one is refused before any text is read, and builds
// its transcript with the caps applied: with no steps unless withSteps, and with no no_text check.
func traceTranscript(ctx context.Context, st core.Store, rd core.CaptureReader, project, id string, withSteps bool) (*core.TraceTranscript, error) {
	l, err := loadTrace(ctx, st, project, id)
	if err != nil {
		return nil, err
	}
	spans, rows, sum, ts := l.spans, l.rows, l.sum, l.ts
	ordered, depth := Ordered(spans)
	tr := &core.TraceTranscript{TraceID: id, Name: sum.Name, DurationMS: sum.DurationMS, CostUSD: sum.CostUSD, Steps: []core.TranscriptStep{},
		Tenant: sum.Tenant}
	if len(ordered) > ts.MaxSpansPerTrace {
		ordered, depth, tr.Truncated = ordered[:ts.MaxSpansPerTrace], depth[:ts.MaxSpansPerTrace], true
	}
	root := ""
	if len(ordered) > 0 {
		root = ordered[0].SpanID
	}
	nodes, spanRows := CallNodes(ordered, rows, root)
	items, order := transcriptItems(ordered, depth, nodes)
	t := &textReader{ctx: ctx, rd: rd, project: project}

	if len(ordered) > 0 && ordered[0].HasText && !ordered[0].Sensitive {
		r := ordered[0]
		if req, resp, ok := t.read(cmp.Or(r.CallID, r.ID)); ok && r.CallID != "" {
			tr.Input, tr.Output = lastUserText(req), responseText(resp)
		} else if ok {
			in, _ := decodeSide(req)
			out, _ := decodeSide(resp)
			delete(out, "status_message")
			delete(out, "exceptions")
			tr.Input = rootSide(in, "gen_ai.input.messages", "langfuse.trace.input", core.RoleUser)
			tr.Output = rootSide(out, "gen_ai.output.messages", "langfuse.trace.output", core.RoleAssistant)
		}
	}
	first, last := -1, -1 // the first and the last model call by start
	for k, it := range items {
		if !it.modelCall() {
			continue
		}
		if first < 0 || earlierItem(it, items[first]) {
			first = k
		}
		if last < 0 || earlierItem(items[last], it) {
			last = k
		}
	}
	if tr.Input == "" && first >= 0 {
		req, _ := t.call(items[first])
		tr.Input = lastUserText(req)
	}
	if tr.Output == "" && last >= 0 {
		_, resp := t.call(items[last])
		tr.Output = responseText(resp)
	}

	if withSteps {
		all := make([]core.TranscriptStep, len(order))
		for k, f := range order {
			parent := root
			if p := items[f[0]].parent; p >= 0 {
				parent = items[p].id
			}
			all[k] = stepOf(items[f[0]], parent, f[1], spanRows)
		}
		var idx []int
		tr.Steps, idx = capSteps(all)
		tr.StepsDropped = len(all) - len(tr.Steps)
		for k, i := range idx {
			in, out := t.stepText(items[order[i][0]])
			var c1, c2 bool
			tr.Steps[k].Input, c1 = cutText(in, core.TranscriptMaxSide)
			tr.Steps[k].Output, c2 = cutText(out, core.TranscriptMaxSide)
			tr.Truncated = tr.Truncated || c1 || c2
		}
	}
	tr.Truncated = tr.Truncated || t.truncated
	finish(tr)
	return tr, nil
}

func earlierItem(a, b item) bool {
	return cmp.Or(a.start.Compare(b.start), strings.Compare(a.id, b.id)) < 0
}

// transcriptItems answers the items below the root and their tree order as (item, depth) pairs: each span but the
// root, left out when it is an event or starts when it ends with nothing under it (its children hang from its
// nearest kept ancestor); a via_gateway span with exactly one call node under it merged with that node; every
// other call node its own item. Children come by start, then id.
func transcriptItems(ordered []core.SpanRecord, depth []int, nodes []CallNode) ([]item, [][2]int) {
	parent := Parents(ordered, depth)
	at := spanIndex(ordered)
	kids := make([]int, len(ordered))
	nodesUnder := make([][]int, len(ordered))
	for i := range ordered {
		if parent[i] >= 0 {
			kids[parent[i]]++
		}
	}
	for j, n := range nodes {
		if p, ok := at[n.ParentSpanID]; ok {
			kids[p]++
			nodesUnder[p] = append(nodesUnder[p], j)
		}
	}
	var items []item
	up := make([]int, len(ordered)) // the item a child of span i hangs from: -1 under the root
	merged := make([]bool, len(nodes))
	for i, s := range ordered {
		up[i] = -1
		if i == 0 {
			continue
		}
		hang := -1
		if parent[i] >= 0 {
			hang = up[parent[i]]
		}
		if s.Type == core.SpanTypeEvent || s.StartedAt.Equal(s.EndedAt) && kids[i] == 0 {
			up[i] = hang
			continue
		}
		it := item{span: &ordered[i], parent: hang, start: s.StartedAt, id: s.SpanID}
		if s.ViaGateway && len(nodesUnder[i]) == 1 {
			j := nodesUnder[i][0]
			it.node, merged[j] = &nodes[j], true
		}
		up[i] = len(items)
		items = append(items, it)
	}
	for j := range nodes {
		if merged[j] {
			continue
		}
		hang := -1
		if p, ok := at[nodes[j].ParentSpanID]; ok {
			hang = up[p]
		}
		items = append(items, item{node: &nodes[j], parent: hang, start: nodes[j].StartedAt, id: nodes[j].NodeID})
	}
	children := make([][]int, len(items)+1) // the last list is the root's
	for k, it := range items {
		p := it.parent
		if p < 0 {
			p = len(items)
		}
		children[p] = append(children[p], k)
	}
	stack := [][2]int{}
	push := func(list []int, d int) {
		slices.SortFunc(list, func(a, b int) int {
			return cmp.Or(items[a].start.Compare(items[b].start), strings.Compare(items[a].id, items[b].id))
		})
		for _, k := range slices.Backward(list) {
			stack = append(stack, [2]int{k, d})
		}
	}
	push(children[len(items)], 1)
	order := make([][2]int, 0, len(items))
	for len(stack) > 0 {
		f := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		order = append(order, f)
		push(children[f[0]], f[1]+1)
	}
	return items, order
}

// stepOf is an item's step with no text. Its cost is the rows its span names plus a merged node's, in nano-dollars.
func stepOf(it item, parent string, depth int, spanRows map[string][]core.CallRow) core.TranscriptStep {
	st := core.TranscriptStep{SpanID: it.id, ParentSpanID: parent, Depth: depth}
	var nanos int64
	if s := it.span; s != nil {
		st.Type, st.Name, st.Tool, st.Agent, st.Model = s.Type, s.Name, s.Tool, s.Agent, s.Model
		st.Status, st.ErrorType, st.LatencyMS = s.Status, s.ErrorType, s.LatencyMS
		nanos = CostNanos(spanRows[s.SpanID])
	}
	if n := it.node; n != nil {
		st.Type, st.Name, st.Model = core.SpanTypeGeneration, n.Operation, cmp.Or(st.Model, n.Model)
		if it.span == nil {
			st.Status, st.LatencyMS = core.SpanStatusOK, n.LatencyMS
		}
		if n.Status != "ok" {
			st.Status = core.SpanStatusError
		}
		if st.ErrorType == "" && len(n.Attempts) > 0 {
			st.ErrorType = n.Attempts[len(n.Attempts)-1].ErrorKind
		}
		nanos += n.costNanos
	}
	st.CostUSD = float64(nanos) / 1e9
	return st
}

// capSteps keeps, past TranscriptMaxSteps steps, the first TranscriptKeepFirst, the last TranscriptKeepLast and
// every failed step between them, in order, and answers the indexes kept.
func capSteps(steps []core.TranscriptStep) ([]core.TranscriptStep, []int) {
	n := len(steps)
	kept, idx := make([]core.TranscriptStep, 0, min(n, core.TranscriptMaxSteps)), make([]int, 0, min(n, core.TranscriptMaxSteps))
	for i, s := range steps {
		if n <= core.TranscriptMaxSteps || i < core.TranscriptKeepFirst || i >= n-core.TranscriptKeepLast || s.Status == core.SpanStatusError {
			kept, idx = append(kept, s), append(idx, i)
		}
	}
	return kept, idx
}

// finish applies the step cap, the step text cap and the input and output cap.
func finish(tr *core.TraceTranscript) {
	n := len(tr.Steps)
	tr.Steps, _ = capSteps(tr.Steps)
	tr.StepsDropped += n - len(tr.Steps)
	cut := capText(tr.Steps)
	var c1, c2 bool
	tr.Input, c1 = cutText(tr.Input, core.TranscriptMaxIO)
	tr.Output, c2 = cutText(tr.Output, core.TranscriptMaxIO)
	tr.Truncated = tr.Truncated || cut || c1 || c2
}

// capText cuts the step text to TranscriptMaxText bytes in all: every side longer than the largest c with the sum
// of min(len(side), c) at most the cap is cut to c. It reports whether it cut.
func capText(steps []core.TranscriptStep) bool {
	sum := func(c int) (n int) {
		for _, s := range steps {
			n += min(len(s.Input), c) + min(len(s.Output), c)
		}
		return n
	}
	lo, hi := 0, core.TranscriptMaxText+1
	if sum(hi) <= core.TranscriptMaxText {
		return false
	}
	for lo+1 < hi {
		if mid := (lo + hi) / 2; sum(mid) <= core.TranscriptMaxText {
			lo = mid
		} else {
			hi = mid
		}
	}
	for i := range steps {
		steps[i].Input, _ = cutText(steps[i].Input, lo)
		steps[i].Output, _ = cutText(steps[i].Output, lo)
	}
	return true
}

// cutText cuts s to at most n bytes at a rune boundary and reports whether it cut.
func cutText(s string, n int) (string, bool) {
	if len(s) <= n {
		return s, false
	}
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n], true
}

func zeroRetention(privacy string) bool {
	need, _ := core.ParsePrivacy(privacy)
	return need != nil && need.ZDR
}

// textReader reads captures; any error leaves the text empty and is not an error.
type textReader struct {
	ctx       context.Context
	rd        core.CaptureReader
	project   string
	truncated bool // a capture read was cut when it was stored
}

func (t *textReader) read(id string) (req, resp []byte, ok bool) {
	if t.rd == nil {
		return nil, nil, false
	}
	req, resp, cut, err := t.rd.Read(t.ctx, t.project, id)
	t.truncated = t.truncated || err == nil && cut
	return req, resp, err == nil
}

// call reads a model call's capture: a call node's under its call id, a model-call span's under its own.
func (t *textReader) call(it item) (req, resp []byte) {
	switch {
	case it.node != nil && !it.node.Sensitive:
		req, resp, _ = t.read(it.node.CallID)
	case it.node == nil && it.span.HasText && !it.span.Sensitive:
		req, resp, _ = t.read(cmp.Or(it.span.CallID, it.span.ID))
	}
	return req, resp
}

// stepText is an item's two sides: a model call's messages after the request's last assistant message and its
// response's text and tool calls; another span's text, each side one value or compact JSON, with an
// "error: <message>" line per exception (else one for the status message) on the output.
func (t *textReader) stepText(it item) (in, out string) {
	if it.modelCall() {
		req, resp := t.call(it)
		var rq core.Request
		if json.Unmarshal(req, &rq) == nil {
			from := 0
			for i, m := range rq.Messages {
				if m.Role == core.RoleAssistant {
					from = i + 1
				}
			}
			lines := []string{}
			for _, m := range rq.Messages[from:] {
				lines = append(lines, string(m.Role)+": "+partsText(m.Content, " "))
			}
			in = strings.Join(lines, "\n")
		}
		var rs core.Response
		if json.Unmarshal(resp, &rs) == nil {
			lines := []string{}
			if text := partsText(rs.Content, ""); text != "" {
				lines = append(lines, text)
			}
			for _, c := range rs.ToolCalls {
				lines = append(lines, "tool call "+c.Name+" "+compactJSON(c.Arguments))
			}
			out = strings.Join(lines, "\n")
		}
		return in, out
	}
	if !it.span.HasText || it.span.Sensitive {
		return "", ""
	}
	req, resp, ok := t.read(it.span.ID)
	if !ok {
		return "", ""
	}
	inSide, c1 := decodeSide(req)
	outSide, c2 := decodeSide(resp)
	t.truncated = t.truncated || c1 || c2
	var errs []string
	var exceptions []struct {
		Message string `json:"message"`
	}
	_ = json.Unmarshal(outSide["exceptions"], &exceptions)
	for _, e := range exceptions {
		if e.Message != "" {
			errs = append(errs, "error: "+e.Message)
		}
	}
	var status string
	if json.Unmarshal(outSide["status_message"], &status) == nil && status != "" && len(errs) == 0 {
		errs = append(errs, "error: "+status)
	}
	delete(outSide, "exceptions")
	delete(outSide, "status_message")
	in, out = sideText(inSide), sideText(outSide)
	if len(errs) > 0 {
		out = strings.TrimPrefix(out+"\n"+strings.Join(errs, "\n"), "\n")
	}
	return in, out
}

// partsText joins the text of text and tool_result parts with sep.
func partsText(parts []core.ContentPart, sep string) string {
	var texts []string
	for _, p := range parts {
		if p.Type == core.PartText || p.Type == core.PartToolResult {
			texts = append(texts, p.Text)
		}
	}
	return strings.Join(texts, sep)
}

// lastUserText is the text of a captured request's last user message.
func lastUserText(req []byte) string {
	var rq core.Request
	_ = json.Unmarshal(req, &rq)
	for _, m := range slices.Backward(rq.Messages) {
		if m.Role == core.RoleUser {
			return partsText(m.Content, " ")
		}
	}
	return ""
}

// responseText is the text of a captured response.
func responseText(resp []byte) string {
	var rs core.Response
	_ = json.Unmarshal(resp, &rs)
	return partsText(rs.Content, "")
}

// decodeSide decodes one side of a span's text; its "truncated" mark is taken out and answered.
func decodeSide(b []byte) (map[string]json.RawMessage, bool) {
	side := map[string]json.RawMessage{}
	if json.Unmarshal(b, &side) != nil {
		return map[string]json.RawMessage{}, false
	}
	cut := string(side["truncated"]) == "true"
	delete(side, "truncated")
	return side, cut
}

// sideText is a side's one value (a string as it is, else compact JSON), or the side as compact JSON.
func sideText(side map[string]json.RawMessage) string {
	if len(side) == 1 {
		for _, v := range side {
			var s string
			if json.Unmarshal(v, &s) == nil {
				return s
			}
			return compactJSON(v)
		}
	}
	if len(side) == 0 {
		return ""
	}
	return compactJSON(side)
}

func compactJSON(v any) string {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	if enc.Encode(v) != nil {
		return ""
	}
	return strings.TrimSuffix(b.String(), "\n")
}

// rootSide is a trace's input or output from one side of its root's text: the last message of role in the
// messages list of key or langfuse, else the side's text as a step's.
func rootSide(side map[string]json.RawMessage, key, langfuse string, role core.Role) string {
	for _, k := range []string{key, langfuse} {
		raw := side[k]
		var s string
		if json.Unmarshal(raw, &s) == nil {
			raw = json.RawMessage(s) // a list kept as a string
		}
		type part struct {
			Type          string
			Content, Text any
		}
		var msgs []struct {
			Role    string
			Parts   []part
			Content any
		}
		if json.Unmarshal(raw, &msgs) != nil || len(msgs) == 0 {
			continue
		}
		text := ""
		for _, m := range msgs {
			if m.Role != string(role) {
				continue
			}
			var texts []string
			if c, ok := m.Content.(string); ok {
				texts = append(texts, c)
			}
			if list, ok := m.Content.([]any); ok {
				for _, x := range list {
					if p, ok := x.(map[string]any); ok {
						m.Parts = append(m.Parts, part{Type: asString(p["type"]), Content: p["content"], Text: p["text"]})
					}
				}
			}
			for _, p := range m.Parts {
				if p.Type == "" || p.Type == "text" {
					texts = append(texts, cmp.Or(asString(p.Content), asString(p.Text)))
				}
			}
			if t := strings.Join(texts, " "); t != "" {
				text = t
			}
		}
		return text
	}
	return sideText(side)
}

func asString(v any) string {
	s, _ := v.(string)
	return s
}
