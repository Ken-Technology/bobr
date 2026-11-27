// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store_test

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/store"
)

// The evals objects the reference tests write: rubric helpful, a judge on it and model judge-1, and a suite whose
// judge scorer names that judge.
const (
	evalsRubric = `{"criteria":[{"name":"helpful","question":"q","choices":[{"key":"yes","score":1},{"key":"no","score":0}]}]}`
	evalsJudge  = `{"rubric":"helpful","kind":"classify","model":"judge-1"}`
	evalsSuite  = `{"operation":"support.reply","dataset":"support-gold","scorers":[` +
		`{"name":"non-empty","type":"regex","pattern":"\\S"},{"name":"helpful","type":"judge","judge":"helpful"}]}`
	evalsModel = `{"types":["chat"],"route":[{"vendors":[{"vendor":"fake-a","vendor_model":"judge-1"}]}]}`
)

// evalsWrite is a write of the object kind name in project demo, by the admin key; spec "" deletes it.
func evalsWrite(kind core.Kind, name, spec string) core.PutObject {
	return core.PutObject{Project: "demo", Kind: kind, Name: name, Spec: json.RawMessage(spec), Delete: spec == "",
		Reason: "test", Actor: "admin", ActorKind: "key"}
}

// evalsPut writes the object kind name, which must succeed.
func evalsPut(t *testing.T, st *store.PG, kind core.Kind, name, spec string) {
	t.Helper()
	if _, _, err := st.Put(context.Background(), evalsWrite(kind, name, spec)); err != nil {
		t.Fatalf("put %s %s: %v", kind, name, err)
	}
}

// evalsObjs is refsClean, model judge-1, rubric helpful and judge helpful, with extra added.
func evalsObjs(extra map[store.ObjKey]string) map[store.ObjKey]json.RawMessage {
	objs := map[store.ObjKey]json.RawMessage{}
	for k, spec := range refsClean {
		objs[k] = json.RawMessage(spec)
	}
	objs[store.ObjKey{Kind: core.KindModel, Name: "judge-1"}] = json.RawMessage(evalsModel)
	objs[store.ObjKey{Kind: core.KindRubric, Name: "helpful"}] = json.RawMessage(evalsRubric)
	objs[store.ObjKey{Kind: core.KindJudge, Name: "helpful"}] = json.RawMessage(evalsJudge)
	for k, spec := range extra {
		objs[k] = json.RawMessage(spec)
	}
	return objs
}

func TestEvalsRefRuleClean(t *testing.T) {
	objs := evalsObjs(map[store.ObjKey]string{
		{Kind: core.KindJudge, Name: "helpful-panel"}:   `{"rubric":"helpful","kind":"classify","panel":["judge-1","small-1"]}`,
		{Kind: core.KindJudge, Name: "helpful-runner"}:  `{"rubric":"helpful","kind":"classify","runner":"claude/sonnet"}`,
		{Kind: core.KindSuite, Name: "support-quality"}: evalsSuite,
		// A suite may name an operation and a dataset before they exist: the run start refuses those.
		{Kind: core.KindSuite, Name: "later"}: `{"operation":"support.later","dataset":"none-yet","scorers":[{"name":"n","type":"regex","pattern":"x"}]}`,
		// A model name may be a family's.
		{Kind: core.KindFamily, Name: "swift"}:        `{"catalog_family":"acme/swift","current":"small-1"}`,
		{Kind: core.KindJudge, Name: "helpful-swift"}: `{"rubric":"helpful","kind":"pairwise","model":"swift"}`,
	})
	if got := store.RefProblems(objs); len(got) != 0 {
		t.Errorf("got %+v, want no problem", got)
	}
}

func TestEvalsRefRuleMissing(t *testing.T) {
	key := func(kind core.Kind, name string) store.ObjKey { return store.ObjKey{Kind: kind, Name: name} }
	for _, c := range []struct {
		name     string
		obj      store.ObjKey
		spec     string
		want     string       // "" means no problem
		from, to store.ObjKey // of the problem, when want is set
	}{
		{"a judge on a missing rubric", key(core.KindJudge, "stray"), `{"rubric":"missing","kind":"classify","model":"judge-1"}`,
			"judge stray names rubric missing, which does not exist", key(core.KindJudge, "stray"), key(core.KindRubric, "missing")},
		{"a judge on a missing model", key(core.KindJudge, "stray"), `{"rubric":"helpful","kind":"classify","model":"ghost"}`,
			"judge stray names model ghost, which does not exist", key(core.KindJudge, "stray"), key(core.KindModel, "ghost")},
		{"a panel holding a missing model", key(core.KindJudge, "stray"), `{"rubric":"helpful","kind":"classify","panel":["judge-1","ghost"]}`,
			"judge stray names model ghost, which does not exist", key(core.KindJudge, "stray"), key(core.KindModel, "ghost")},
		{"a pairwise scorer on a missing judge", key(core.KindSuite, "s"),
			`{"operation":"support.reply","dataset":"support-gold","scorers":[{"name":"vs","type":"pairwise","judge":"nobody"}]}`,
			"suite s names judge nobody, which does not exist", key(core.KindSuite, "s"), key(core.KindJudge, "nobody")},
		{"a judge scorer on a missing judge", key(core.KindSuite, "s"),
			`{"operation":"support.reply","dataset":"support-gold","scorers":[{"name":"n","type":"regex","pattern":"x"},{"name":"j","type":"judge","judge":"nobody"}]}`,
			"suite s names judge nobody, which does not exist", key(core.KindSuite, "s"), key(core.KindJudge, "nobody")},
		{"a runner judge names no model", key(core.KindJudge, "stray"), `{"rubric":"helpful","kind":"classify","runner":"claude/ghost"}`,
			"", store.ObjKey{}, store.ObjKey{}},
		{"a judge that does not decode names nothing", key(core.KindJudge, "stray"), `{"rubric":"missing","kind":"classify","model":"ghost","colour":1}`,
			"", store.ObjKey{}, store.ObjKey{}},
		{"a suite that does not decode names nothing", key(core.KindSuite, "s"),
			`{"operation":"support.reply","dataset":"support-gold","scorers":[{"name":"j","type":"judge","judge":"nobody"}],"repeats":99}`,
			"", store.ObjKey{}, store.ObjKey{}},
	} {
		got := store.RefProblems(evalsObjs(map[store.ObjKey]string{c.obj: c.spec}))
		// catalog: a missing model name is a problem to family <name> too, with the same text; this test reads the model one.
		got = slices.DeleteFunc(got, func(p store.RefProblem) bool { return p.To.Kind == core.KindFamily })
		switch {
		case c.want == "" && len(got) != 0:
			t.Errorf("%s: got %+v, want no problem", c.name, got)
		case c.want != "" && (len(got) != 1 || got[0].Text != c.want || got[0].From != c.from || got[0].To != c.to):
			t.Errorf("%s: got %+v, want one problem %q from %v to %v", c.name, got, c.want, c.from, c.to)
		}
	}

	// Without rubric helpful and model judge-1, judge helpful names both.
	objs := evalsObjs(nil)
	delete(objs, key(core.KindRubric, "helpful"))
	delete(objs, key(core.KindModel, "judge-1"))
	var texts []string
	for _, p := range store.RefProblems(objs) {
		texts = append(texts, p.Text)
	}
	want := []string{
		"judge helpful names model judge-1, which does not exist", // catalog: to model judge-1 and to family judge-1
		"judge helpful names model judge-1, which does not exist",
		"judge helpful names rubric helpful, which does not exist",
	}
	if !slices.Equal(texts, want) {
		t.Errorf("without rubric helpful and model judge-1: got %q, want %q", texts, want)
	}
}

func TestEvalsRefRuleInList(t *testing.T) {
	if names := store.RefRuleNames(); !slices.Contains(names, "evalsRefRule") {
		t.Errorf("refRules %q has no evalsRefRule", names)
	}
}

// TestEvalRefsThroughTheStore: a write that names a missing rubric, model or judge is refused and writes no change
// row; a batch is checked as a whole, in any order; deleting what a judge or suite names is a conflict.
func TestEvalRefsThroughTheStore(t *testing.T) {
	ctx := context.Background()
	st := refsStore(t)
	evalsPut(t, st, core.KindModel, "judge-1", evalsModel)
	last := func() int64 {
		t.Helper()
		id, err := st.LastChangeID(ctx, "demo")
		if err != nil {
			t.Fatal(err)
		}
		return id
	}

	before := last()
	_, _, err := st.Put(ctx, evalsWrite(core.KindJudge, "stray", `{"rubric":"missing","kind":"classify","model":"judge-1"}`))
	if want := "this change names objects that do not exist: judge stray names rubric missing, which does not exist"; !errors.Is(err, core.ErrInvalid) || err.Error() != want {
		t.Errorf("a judge on a missing rubric: got %v, want invalid %q", err, want)
	}
	_, _, err = st.Put(ctx, evalsWrite(core.KindSuite, "s", evalsSuite))
	if !errors.Is(err, core.ErrInvalid) || !strings.Contains(err.Error(), "suite s names judge helpful, which does not exist") {
		t.Errorf("a suite on a missing judge: got %v, want invalid naming judge helpful", err)
	}
	if got := last(); got != before {
		t.Fatalf("refused writes moved the last change from %d to %d", before, got)
	}
	if _, err := st.GetObject(ctx, "demo", core.KindJudge, "stray"); !errors.Is(err, core.ErrNotFound) {
		t.Fatalf("judge stray after a refused write: %v, want not found", err)
	}

	// One batch, each object before what it names.
	if _, _, err := st.PutMany(ctx, []core.PutObject{
		evalsWrite(core.KindSuite, "support-quality", evalsSuite),
		evalsWrite(core.KindJudge, "helpful", evalsJudge),
		evalsWrite(core.KindRubric, "helpful", evalsRubric),
	}); err != nil {
		t.Fatalf("a suite, its judge and the judge's rubric in one batch: %v", err)
	}
	// A new version of the judge passes.
	evalsPut(t, st, core.KindJudge, "helpful", `{"rubric":"helpful","kind":"classify","panel":["judge-1","small-1"]}`)

	before = last()
	for _, c := range []struct {
		kind core.Kind
		name string
		want string
	}{
		{core.KindRubric, "helpful", "rubric helpful is still used by judge helpful"},
		{core.KindModel, "small-1", "model small-1 is still used by group support, judge helpful, operation support.reply"},
		{core.KindJudge, "helpful", "judge helpful is still used by suite support-quality"},
	} {
		_, _, err := st.Put(ctx, evalsWrite(c.kind, c.name, ""))
		if !errors.Is(err, core.ErrConflict) || err.Error() != c.want {
			t.Errorf("delete %s %s: got %v, want conflict %q", c.kind, c.name, err, c.want)
		}
	}
	if got := last(); got != before {
		t.Fatalf("refused deletes moved the last change from %d to %d", before, got)
	}
	// Deleting the users first, in the same batch, is fine.
	if _, _, err := st.PutMany(ctx, []core.PutObject{
		evalsWrite(core.KindRubric, "helpful", ""), evalsWrite(core.KindJudge, "helpful", ""), evalsWrite(core.KindSuite, "support-quality", ""),
	}); err != nil {
		t.Fatalf("delete a rubric, its judge and the suite on it: %v", err)
	}
}
