// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"sync"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/store"
)

const labelLock = 10 * time.Minute

// labelItem is a pending item of rubric helpful on a result of its own, with priority p.
func labelItem(subject string, p int) core.LabelItem {
	return core.LabelItem{Project: "demo", Rubric: "helpful", SubjectKey: subject, ResultID: core.NewID(),
		Priority: p, Reason: "sample", LabelsNeeded: 1}
}

// enqueue writes items and answers them with their ids, read back by subject key.
func enqueue(t *testing.T, st *store.PG, items ...core.LabelItem) []core.LabelItem {
	t.Helper()
	for i := range items {
		items[i].ID = core.NewID()
	}
	if _, err := st.EnqueueLabels(context.Background(), items); err != nil {
		t.Fatal(err)
	}
	return items
}

// labelExample is the labelled example of an item: its input, its output and person's label.
func labelExample(subject, person string, labels ...core.CaseLabel) *core.Case {
	labels = append(labels, core.CaseLabel{Labeler: person, Choices: map[string]string{"helpful": "yes"}, At: time.Now().UTC().Truncate(time.Second)})
	exp, _ := json.Marshal(labels)
	c := dsCase(subject, "[q01] question 01")
	c.Expected = exp
	c.Recorded = &core.Response{Content: []core.ContentPart{{Type: core.PartText, Text: "GOOD reply"}}}
	c.Meta = core.CaseMeta{SourceCase: "c01"}
	return &c
}

// labelScore is person's score on one criterion of an item.
func labelScore(it core.LabelItem, person, criterion string) core.Score {
	v := 1.0
	return core.Score{ResultID: it.ResultID, Name: "helpful", Criterion: criterion, Source: core.ScoreSourceHuman,
		Rubric: "helpful", RubricVersion: 1, Labeler: person, State: core.StateScored, Choice: "yes", Value: &v}
}

func labelAudit(person string) core.Audit {
	return core.Audit{Reason: "label helpful", Actor: person, ActorKind: "user"}
}

// next takes person's next item of rubric helpful; nil when none is free.
func next(t *testing.T, st *store.PG, person string) *core.LabelItem {
	t.Helper()
	it, err := st.NextLabel(context.Background(), "demo", "helpful", person, labelLock)
	if err != nil {
		t.Fatal(err)
	}
	return it
}

func getItem(t *testing.T, st *store.PG, id string) *core.LabelItem {
	t.Helper()
	it, err := st.GetLabelItem(context.Background(), "demo", id)
	if err != nil {
		t.Fatal(err)
	}
	return it
}

func TestEnqueueLabelsSkipsKnownSubject(t *testing.T) {
	st, _ := dsSetup(t)
	items := []core.LabelItem{labelItem("c01.aaaa", 100), labelItem("c02.bbbb", 100), labelItem("c01.aaaa", 300)}
	for i, want := range []int{2, 0} {
		added, err := st.EnqueueLabels(context.Background(), items)
		if err != nil {
			t.Fatal(err)
		}
		if added != want {
			t.Fatalf("enqueue %d: added %d, want %d", i+1, added, want)
		}
	}
	if _, err := st.EnqueueLabels(context.Background(), []core.LabelItem{{Project: "demo", Rubric: "helpful", SubjectKey: "x", Reason: "sample"}}); !errors.Is(err, core.ErrInvalid) {
		t.Fatalf("an item with no result and no call: %v, want invalid", err)
	}
}

func TestNextLabelOrderAndLock(t *testing.T) {
	ctx := context.Background()
	st, _ := dsSetup(t)
	items := enqueue(t, st, labelItem("s100", 100), labelItem("s300", 300), labelItem("s200", 200))
	got := next(t, st, "a")
	if got == nil || got.ID != items[1].ID || got.LockedBy != "a" || got.LockedUntil == nil {
		t.Fatalf("a got %+v, want the 300 item locked to a", got)
	}
	if d := time.Until(*got.LockedUntil); d < labelLock-time.Minute || d > labelLock+time.Minute {
		t.Fatalf("locked until %s from now, want about 10 minutes", d)
	}
	if again := next(t, st, "a"); again == nil || again.ID != items[1].ID {
		t.Fatalf("a asking again got %+v, want the same item", again)
	}
	if b := next(t, st, "b"); b == nil || b.ID != items[2].ID {
		t.Fatalf("b got %+v, want the 200 item", b)
	}
	if _, err := st.Pool().Exec(ctx, `UPDATE eval_label_items SET locked_until = now() - interval '1 hour' WHERE id = $1`, items[1].ID); err != nil {
		t.Fatal(err)
	}
	// b holds a valid lock on the 200 item, which comes first for b; c gets the 300 item, whose lock expired.
	if b := next(t, st, "b"); b == nil || b.ID != items[2].ID {
		t.Fatalf("b asking again got %+v, want its own 200 item", b)
	}
	if c := next(t, st, "c"); c == nil || c.ID != items[1].ID || c.LockedBy != "c" {
		t.Fatalf("c got %+v, want the 300 item whose lock expired", c)
	}
	if d := next(t, st, "d"); d == nil || d.ID != items[0].ID {
		t.Fatalf("d got %+v, want the 100 item", d)
	}
	if e := next(t, st, "e"); e != nil {
		t.Fatalf("e got %+v, want nothing: every item is locked", e)
	}
}

func TestNextLabelNotTwiceByOnePerson(t *testing.T) {
	ctx := context.Background()
	st, k := dsSetup(t)
	it := labelItem("c01.aaaa", 100)
	it.LabelsNeeded = 2
	items := enqueue(t, st, it)
	if got := next(t, st, "a"); got == nil || got.ID != items[0].ID {
		t.Fatalf("a got %+v", got)
	}
	done, err := st.SubmitLabel(ctx, k, "demo", items[0].ID, []core.Score{labelScore(items[0], "a", "helpful")},
		labelExample("c01.aaaa", "a"), labelAudit("a"))
	if err != nil {
		t.Fatal(err)
	}
	if done.Status != core.LabelPending || done.LabelsDone != 1 || !reflect.DeepEqual(done.Labelers, []string{"a"}) {
		t.Fatalf("after one of two labels: %+v", done)
	}
	if got := next(t, st, "a"); got != nil {
		t.Fatalf("a got %+v again, want nothing: a labelled it", got)
	}
	if got := next(t, st, "b"); got == nil || got.ID != items[0].ID {
		t.Fatalf("b got %+v, want the item", got)
	}
}

func TestNextLabelConcurrent(t *testing.T) {
	st, _ := dsSetup(t)
	var items []core.LabelItem
	for i := range 10 {
		items = append(items, labelItem(fmt.Sprintf("s%02d", i), 100))
	}
	enqueue(t, st, items...)
	var mu sync.Mutex
	seen := map[string]string{}
	var wg sync.WaitGroup
	for i := range 10 {
		wg.Go(func() {
			person := fmt.Sprintf("p%02d", i)
			it, err := st.NextLabel(context.Background(), "demo", "helpful", person, labelLock)
			mu.Lock()
			defer mu.Unlock()
			switch {
			case err != nil:
				t.Errorf("%s: %v", person, err)
			case it == nil:
				t.Errorf("%s got nothing", person)
			case seen[it.ID] != "":
				t.Errorf("%s and %s both got item %s", seen[it.ID], person, it.ID)
			default:
				seen[it.ID] = person
			}
		})
	}
	wg.Wait()
	if len(seen) != 10 {
		t.Fatalf("%d distinct items, want 10", len(seen))
	}
}

// One person's next sent many times at once (a double click) answers one item, and that person holds one lock.
func TestNextLabelConcurrentOnePerson(t *testing.T) {
	ctx := context.Background()
	st, _ := dsSetup(t)
	var items []core.LabelItem
	for i := range 20 {
		items = append(items, labelItem(fmt.Sprintf("s%02d", i), 100))
	}
	enqueue(t, st, items...)
	const calls = 8
	// Open the pool's connections first, so the calls below run at the same moment rather than one after
	// another while each dials its own. A connection that does not open only makes the race less likely.
	var warm sync.WaitGroup
	for range calls {
		warm.Go(func() { _, _ = st.Pool().Exec(ctx, `SELECT pg_sleep(0.2)`) })
	}
	warm.Wait()
	got := make([]string, calls)
	start := make(chan struct{})
	var wg sync.WaitGroup
	for i := range calls {
		wg.Go(func() {
			<-start
			it, err := st.NextLabel(ctx, "demo", "helpful", "ana", labelLock)
			switch {
			case err != nil:
				t.Errorf("call %d: %v", i, err)
			case it == nil:
				t.Errorf("call %d got nothing", i)
			default:
				got[i] = it.ID
			}
		})
	}
	close(start)
	wg.Wait()
	for i, id := range got {
		if id != got[0] {
			t.Errorf("call %d got item %s, call 0 got %s: want the same item", i, id, got[0])
		}
	}
	var locked int
	if err := st.Pool().QueryRow(ctx, `SELECT count(*) FROM eval_label_items WHERE project = 'demo' AND locked_by = 'ana'`).Scan(&locked); err != nil {
		t.Fatal(err)
	}
	if locked != 1 {
		t.Fatalf("ana holds %d locks, want 1", locked)
	}
}

func TestSubmitLabelOneTransaction(t *testing.T) {
	ctx := context.Background()
	st, k := dsSetup(t)
	items := enqueue(t, st, labelItem("c01.aaaa", 200), labelItem("c02.bbbb", 100))
	if got := next(t, st, "a"); got == nil || got.ID != items[0].ID {
		t.Fatalf("a got %+v", got)
	}
	scores := []core.Score{labelScore(items[0], "a", "helpful"), labelScore(items[0], "a", "kind")}
	ex := labelExample("c01.aaaa", "a")
	done, err := st.SubmitLabel(ctx, k, "demo", items[0].ID, scores, ex, labelAudit("a"))
	if err != nil {
		t.Fatal(err)
	}
	if done.Status != core.LabelDone || done.LabelsDone != 1 || !reflect.DeepEqual(done.Labelers, []string{"a"}) ||
		done.LockedBy != "" || done.LockedUntil != nil {
		t.Fatalf("item after the submit: %+v, want done with labelers [a] and no lock", done)
	}
	if got := getItem(t, st, items[0].ID); !reflect.DeepEqual(got, done) {
		t.Fatalf("read back %+v, want %+v", got, done)
	}
	stored, err := st.ListScores(ctx, k, "demo", core.ScoreFilter{ResultID: items[0].ResultID})
	if err != nil {
		t.Fatal(err)
	}
	if len(stored) != 2 || stored[0].Labeler != "a" || stored[1].Labeler != "a" || stored[0].Source != core.ScoreSourceHuman {
		t.Fatalf("scores %+v, want two human scores by a", stored)
	}
	d, err := st.GetDataset(ctx, "demo", core.LabelsDataset("helpful"))
	if err != nil {
		t.Fatal(err)
	}
	if d.Kind != core.DatasetLabels || d.Rubric != "helpful" || d.Cases != 1 {
		t.Fatalf("dataset %+v, want a labels dataset of rubric helpful with one case", d)
	}
	cases, _, err := st.ListCases(ctx, k, "demo", d.Name, core.CaseFilter{})
	if err != nil {
		t.Fatal(err)
	}
	if len(cases) != 1 || cases[0].ID != "c01.aaaa" || !reflect.DeepEqual(cases[0].Input, ex.Input) ||
		!reflect.DeepEqual(cases[0].Recorded, ex.Recorded) || cases[0].Meta != ex.Meta || cases[0].Split != core.LabelSplit("c01") {
		t.Fatalf("cases %+v, want the example", cases)
	}
	var labels []core.CaseLabel
	if err := json.Unmarshal(cases[0].Expected, &labels); err != nil || len(labels) != 1 || labels[0].Labeler != "a" {
		t.Fatalf("expected %s, want a's label", cases[0].Expected)
	}
	if ch := dsChanges(t, st, d.Name); len(ch) != 1 || ch[0].Actor != "a" {
		t.Fatalf("change rows %+v, want one by a", ch)
	}

	// A submit whose example has no id fails, and leaves the item, the scores and the dataset as they were.
	if got := next(t, st, "a"); got == nil || got.ID != items[1].ID {
		t.Fatalf("a got %+v", got)
	}
	before := getItem(t, st, items[1].ID)
	bad := labelExample("", "a")
	if _, err := st.SubmitLabel(ctx, k, "demo", items[1].ID, []core.Score{labelScore(items[1], "a", "helpful")}, bad, labelAudit("a")); err == nil {
		t.Fatal("a submit with an example with no id worked")
	}
	if got := getItem(t, st, items[1].ID); !reflect.DeepEqual(got, before) {
		t.Fatalf("the item changed: %+v, was %+v", got, before)
	}
	if stored, err := st.ListScores(ctx, k, "demo", core.ScoreFilter{ResultID: items[1].ResultID}); err != nil || len(stored) != 0 {
		t.Fatalf("scores %+v, %v; want none", stored, err)
	}
	if d, err := st.GetDataset(ctx, "demo", d.Name); err != nil || d.Cases != 1 {
		t.Fatalf("dataset %+v, %v; want one case still", d, err)
	}
	if ch := dsChanges(t, st, d.Name); len(ch) != 1 {
		t.Fatalf("%d change rows, want 1", len(ch))
	}
}

func TestSubmitLabelLockedByOther(t *testing.T) {
	ctx := context.Background()
	st, k := dsSetup(t)
	items := enqueue(t, st, labelItem("c01.aaaa", 100))
	if got := next(t, st, "a"); got == nil {
		t.Fatal("a got nothing")
	}
	submit := func(person string) error {
		_, err := st.SubmitLabel(ctx, k, "demo", items[0].ID, []core.Score{labelScore(items[0], person, "helpful")},
			labelExample("c01.aaaa", person), labelAudit(person))
		return err
	}
	if err := submit("b"); !errors.Is(err, core.ErrConflict) {
		t.Fatalf("b submitting a's item: %v, want a conflict", err)
	}
	if _, err := st.Pool().Exec(ctx, `UPDATE eval_label_items SET locked_until = now() - interval '1 minute' WHERE id = $1`, items[0].ID); err != nil {
		t.Fatal(err)
	}
	if err := submit("a"); err != nil {
		t.Fatalf("a submitting after its lock expired, nobody else having taken it: %v", err)
	}
	if err := submit("a"); !errors.Is(err, core.ErrConflict) {
		t.Fatalf("a submitting a done item: %v, want a conflict", err)
	}
	if _, err := st.SubmitLabel(ctx, k, "demo", core.NewID(), nil, labelExample("c09.cccc", "a"), labelAudit("a")); !errors.Is(err, core.ErrNotFound) {
		t.Fatalf("submitting an unknown item: %v, want not found", err)
	}
}

func TestSkipExpireAndQueues(t *testing.T) {
	ctx := context.Background()
	st, k := dsSetup(t)
	other := labelItem("o1", 100)
	other.Rubric = "accurate"
	items := enqueue(t, st, labelItem("s1", 500), labelItem("s2", 400), labelItem("s3", 300), labelItem("s4", 200), other)

	if got := next(t, st, "a"); got == nil || got.ID != items[0].ID {
		t.Fatalf("a got %+v", got)
	}
	if err := st.SkipLabel(ctx, "demo", items[0].ID, "b"); !errors.Is(err, core.ErrConflict) {
		t.Fatalf("b skipping a's item: %v, want a conflict", err)
	}
	if err := st.SkipLabel(ctx, "demo", items[0].ID, "a"); err != nil {
		t.Fatal(err)
	}
	if got := getItem(t, st, items[0].ID); got.Status != core.LabelSkipped || got.LockedBy != "" || got.LockedUntil != nil {
		t.Fatalf("after the skip: %+v", got)
	}
	if err := st.SkipLabel(ctx, "demo", items[0].ID, "a"); !errors.Is(err, core.ErrConflict) {
		t.Fatalf("skipping a skipped item: %v, want a conflict", err)
	}
	if err := st.SkipLabel(ctx, "demo", core.NewID(), "a"); !errors.Is(err, core.ErrNotFound) {
		t.Fatalf("skipping an unknown item: %v, want not found", err)
	}

	if err := st.ExpireLabel(ctx, "demo", items[1].ID); err != nil {
		t.Fatal(err)
	}
	if got := getItem(t, st, items[1].ID); got.Status != core.LabelExpired {
		t.Fatalf("after the expiry: %+v", got)
	}

	if got := next(t, st, "a"); got == nil || got.ID != items[2].ID {
		t.Fatalf("a got %+v, want the 300 item", got)
	}
	if _, err := st.SubmitLabel(ctx, k, "demo", items[2].ID, []core.Score{labelScore(items[2], "a", "helpful")},
		labelExample("s3", "a"), labelAudit("a")); err != nil {
		t.Fatal(err)
	}
	if got := next(t, st, "c"); got == nil || got.ID != items[3].ID {
		t.Fatalf("c got %+v, want the 200 item", got)
	}

	queues, err := st.LabelQueues(ctx, "demo")
	if err != nil {
		t.Fatal(err)
	}
	want := []core.LabelQueue{{Rubric: "accurate", Pending: 1}, {Rubric: "helpful", Pending: 1, Done: 1, Skipped: 1, Locked: 1}}
	if !reflect.DeepEqual(queues, want) {
		t.Fatalf("queues %+v, want %+v", queues, want)
	}
}

// labelRun writes a run of kind and suite, and one result per case id, answering the result ids.
func labelRun(t *testing.T, st *store.PG, k core.EvalKeys, kind, suite string, cases ...string) []string {
	t.Helper()
	ctx := context.Background()
	r := &core.EvalRun{ID: core.NewID(), Project: "demo", Kind: kind, Suite: suite, Split: core.SplitAll, Repeats: 1,
		Candidates: []core.Candidate{{Kind: core.CandidateStable, Raw: "stable"}}, Executor: core.ExecutorServer,
		Status: core.RunDone, CapUSD: 1, CreatedBy: "admin", CreatedByKind: "key"}
	if err := st.CreateRun(ctx, r); err != nil {
		t.Fatal(err)
	}
	var ids []string
	var results []core.EvalResult
	for _, c := range cases {
		id := core.ResultID(r.ID, c, "stable", 0)
		ids = append(ids, id)
		results = append(results, core.EvalResult{ID: id, RunID: r.ID, Project: "demo", CaseID: c, Candidate: "stable",
			Split: core.SplitDev, Status: core.ResultOK, State: core.StateScored})
	}
	if _, err := st.PutResults(ctx, k, results); err != nil {
		t.Fatal(err)
	}
	return ids
}

func TestCountOnlineLabels(t *testing.T) {
	ctx := context.Background()
	st, k := dsSetup(t)
	online := labelRun(t, st, k, core.RunKindOnline, "s", "c01", "c02")
	plain := labelRun(t, st, k, core.RunKindRun, "s", "c01")
	otherSuite := labelRun(t, st, k, core.RunKindOnline, "t", "c01")
	items := []core.LabelItem{labelItem("i1", 100), labelItem("i2", 100), labelItem("i3", 100), labelItem("i4", 100)}
	items[0].ResultID, items[1].ResultID, items[2].ResultID, items[3].ResultID = online[0], plain[0], online[1], otherSuite[0]
	items = enqueue(t, st, items...)
	if _, err := st.Pool().Exec(ctx, `UPDATE eval_label_items SET created_at = now() - interval '2 days' WHERE id = $1`, items[2].ID); err != nil {
		t.Fatal(err)
	}
	n, err := st.CountOnlineLabels(ctx, "demo", "helpful", "s", time.Now().Add(-time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if n != 1 {
		t.Fatalf("counted %d, want 1", n)
	}
	if n, err := st.CountOnlineLabels(ctx, "demo", "accurate", "s", time.Now().Add(-time.Hour)); err != nil || n != 0 {
		t.Fatalf("another rubric: %d, %v; want 0", n, err)
	}
}

// Observability task 76: an item's trace and session round-trip, the labels dataset takes its first example's subject
// and holds its transcript, and CountOnlineLabels counts the items of trace_online runs too.
func TestLabelItemTraceColumns(t *testing.T) {
	ctx := context.Background()
	st, k := dsSetup(t)
	const trace = "0af7651916cd43dd8448eb211c80319c"
	items := enqueue(t, st,
		core.LabelItem{Project: "demo", Rubric: "agent", SubjectKey: "trace:" + trace, TraceID: trace, Priority: 100, Reason: "sample", LabelsNeeded: 1},
		core.LabelItem{Project: "demo", Rubric: "agent", SubjectKey: "session:sess-42", SessionID: "sess-42", Priority: 50, Reason: "sample", LabelsNeeded: 1})
	got, err := st.NextLabel(ctx, "demo", "agent", "ana", labelLock)
	if err != nil || got == nil || got.ID != items[0].ID || got.TraceID != trace || got.SessionID != "" || got.ResultID != "" || got.CallID != "" {
		t.Fatalf("next: %+v, %v; want the trace item", got, err)
	}
	if it := getItem(t, st, items[1].ID); it.SessionID != "sess-42" || it.TraceID != "" {
		t.Fatalf("the session item: %+v", it)
	}

	v := 1.0
	score := func(it *core.LabelItem) core.Score {
		return core.Score{TraceID: it.TraceID, SessionID: it.SessionID, Name: "agent", Criterion: "ok", Source: core.ScoreSourceHuman,
			Rubric: "agent", RubricVersion: 1, Labeler: "ana", State: core.StateScored, Choice: "yes", Value: &v}
	}
	example := labelExample("t-"+trace, "ana")
	example.Meta = core.CaseMeta{SourceCase: "trace:" + trace, TraceID: trace}
	example.Trace = &core.TraceTranscript{TraceID: trace, Input: "[q01] question 01", Output: "GOOD reply",
		Steps: []core.TranscriptStep{{SpanID: "00f067aa0ba90202", Depth: 1, Type: "tool", Name: "execute_tool lookup_order", Status: "ok"}}}
	if _, err := st.SubmitLabel(ctx, k, "demo", got.ID, []core.Score{score(got)}, example, labelAudit("ana")); err != nil {
		t.Fatal(err)
	}
	if d, err := st.GetDataset(ctx, "demo", "labels.agent"); err != nil || d.Subject != core.SubjectTrace || d.Kind != core.DatasetLabels || d.Cases != 1 {
		t.Fatalf("labels.agent: %+v, %v; want a labels dataset of subject trace with 1 case", d, err)
	}
	cases, _, err := st.ListCases(ctx, k, "demo", "labels.agent", core.CaseFilter{})
	if err != nil || len(cases) != 1 || cases[0].Trace == nil || !reflect.DeepEqual(cases[0].Trace.Steps, example.Trace.Steps) ||
		cases[0].Meta.TraceID != trace {
		t.Fatalf("cases %+v, %v; want t-<trace> with its transcript", cases, err)
	}
	// A session example does not go into the trace dataset.
	ses, err := st.NextLabel(ctx, "demo", "agent", "ana", labelLock)
	if err != nil || ses == nil || ses.ID != items[1].ID {
		t.Fatalf("next: %+v, %v; want the session item", ses, err)
	}
	other := labelExample("s-sess-42", "ana")
	other.Meta, other.Trace = core.CaseMeta{SourceCase: "session:sess-42", SessionID: "sess-42"}, example.Trace
	if _, err := st.SubmitLabel(ctx, k, "demo", ses.ID, []core.Score{score(ses)}, other, labelAudit("ana")); !errors.Is(err, core.ErrConflict) {
		t.Fatalf("a session example into labels.agent: %v, want a conflict", err)
	}

	// A call example makes a call dataset.
	call := enqueue(t, st, labelItem("c01.x", 100))[0]
	if it := next(t, st, "ana"); it == nil || it.ID != call.ID {
		t.Fatalf("next: %+v, want the call item", it)
	}
	if _, err := st.SubmitLabel(ctx, k, "demo", call.ID, []core.Score{labelScore(call, "ana", "helpful")}, labelExample("c01", "ana"), labelAudit("ana")); err != nil {
		t.Fatal(err)
	}
	if d, err := st.GetDataset(ctx, "demo", "labels.helpful"); err != nil || d.Subject != core.SubjectCall {
		t.Fatalf("labels.helpful: %+v, %v; want subject call", d, err)
	}

	online := labelRun(t, st, k, core.RunKindTraceOnline, "s", "t-"+trace)
	item := labelItem("trace:"+trace, 100)
	item.ResultID, item.TraceID = online[0], trace
	enqueue(t, st, item)
	if n, err := st.CountOnlineLabels(ctx, "demo", "helpful", "s", time.Now().Add(-time.Hour)); err != nil || n != 1 {
		t.Fatalf("CountOnlineLabels: %d, %v; want the trace_online run's item", n, err)
	}
}
