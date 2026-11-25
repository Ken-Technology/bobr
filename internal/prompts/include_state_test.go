// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package prompts

import (
	"context"
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
)

// stateWith is project demo's state after writing spec as the next version of prompt name, built as the guard
// builds it: loadState, with the write applied to the live objects before the versions are read.
func stateWith(t *testing.T, st core.Store, name string, spec core.PromptSpec) *state {
	t.Helper()
	b, err := json.Marshal(spec)
	if err != nil {
		t.Fatal(err)
	}
	s, err := loadState(context.Background(), st, "demo", func(objs map[core.Kind]map[string]core.Object) {
		version := objs[core.KindPrompt][name].Version + 1
		objs[core.KindPrompt][name] = core.Object{Project: "demo", Kind: core.KindPrompt, Name: name, Version: version, Spec: b}
	})
	if err != nil {
		t.Fatal(err)
	}
	return s
}

// checkWrite is checkIncludes of spec written as the next version of name, against the state after that write.
func checkWrite(t *testing.T, st core.Store, name string, spec core.PromptSpec) error {
	t.Helper()
	return checkIncludes(stateWith(t, st, name, spec), name, spec)
}

func TestCheckIncludesTargets(t *testing.T) {
	st := demoStore(t)
	write(t, st, text("support/tone", "Be brief."), text("support/tone", "Be warm."), labels("support/tone", `{"production":1}`))

	wantInvalid(t, checkWrite(t, st, "support/reply", txt("Hi {{> support/none}}")),
		"include {{> support/none}}: prompt support/none does not exist")
	wantInvalid(t, checkWrite(t, st, "support/reply", txt("Hi {{> support/tone@staging}}")),
		"include {{> support/tone@staging}}: prompt support/tone has no label staging")
	wantInvalid(t, checkWrite(t, st, "support/reply", txt("Hi {{> support/tone@v3}}")),
		"include {{> support/tone@v3}}: prompt support/tone has no version 3")
	for _, ok := range []string{"{{> support/tone}}", "{{> support/tone@production}}", "{{> support/tone@v2}}", "{{> support/tone@latest}}"} {
		if err := checkWrite(t, st, "support/reply", txt("Hi "+ok)); err != nil {
			t.Fatalf("include %s: %v", ok, err)
		}
	}

	// Through the guard, the refusal is the write's answer and nothing is written.
	w := guardedStore(st)
	wantRefused(t, put(w, as(core.RoleAdmin, text("support/reply", "Hi {{> support/tone@staging}}"))), core.ErrInvalid,
		"include {{> support/tone@staging}}: prompt support/tone has no label staging")
	write(t, w, as(core.RoleChange, text("support/reply", "Hi {{> support/tone}}")))
}

func TestCheckIncludesNameCycle(t *testing.T) {
	st := demoStore(t)
	write(t, st, text("support/tone", "Be brief."), labels("support/tone", `{"production":1}`),
		text("support/reply-system", "Hello."), labels("support/reply-system", `{"production":1}`),
		text("support/reply-system", "Hello. {{> support/tone}}"))

	// Production of reply-system is v1, which includes nothing, so no version loops today; v2 includes tone, so a
	// move of the label would make one.
	const want = "include {{> support/reply-system}} makes a cycle: support/tone -> support/reply-system -> support/tone"
	wantInvalid(t, checkWrite(t, st, "support/tone", txt("Be brief. {{> support/reply-system}}")), want)
	wantRefused(t, put(guardedStore(st), as(core.RoleAdmin, text("support/tone", "Be brief. {{> support/reply-system}}"))), core.ErrInvalid, want)

	// A prompt that includes itself, and a longer loop.
	wantInvalid(t, checkWrite(t, st, "support/tone", txt("{{> support/tone@v1}}")),
		"include {{> support/tone@v1}} makes a cycle: support/tone -> support/tone")
	write(t, st, text("support/footer", "Bye. {{> support/reply-system@v2}}"), labels("support/footer", `{"production":1}`))
	wantInvalid(t, checkWrite(t, st, "support/tone", txt("{{> support/footer}}")),
		"include {{> support/footer}} makes a cycle: support/tone -> support/footer -> support/reply-system -> support/tone")

	// An include of a prompt with no path back passes.
	write(t, st, text("support/sign", "Thanks."), labels("support/sign", `{"production":1}`))
	if err := checkWrite(t, st, "support/tone", txt("Be brief. {{> support/sign}}")); err != nil {
		t.Fatalf("include with no cycle: %v", err)
	}
}

func TestCheckIncludesPinnedOldVersion(t *testing.T) {
	st := demoStore(t)
	write(t, st, text("support/footer", "F1"), text("support/footer", "F2"))

	spec := txt("X {{> support/footer@v1}}")
	s := stateWith(t, st, "support/pinned", spec)
	if !s.holds("support/footer", 1) {
		t.Fatal("the state after the write did not read support/footer v1")
	}
	if err := checkIncludes(s, "support/pinned", spec); err != nil {
		t.Fatalf("pin of an old version: %v", err)
	}
	// A pinned version that pins another is read too.
	write(t, st, text("support/outer", "O1 {{> support/footer@v1}}"), text("support/outer", "O2"))
	spec = txt("{{> support/outer@v1}}")
	if s = stateWith(t, st, "support/pinned", spec); !s.holds("support/outer", 1) || !s.holds("support/footer", 1) {
		t.Fatal("the state did not read the versions a pinned version pins")
	}
	if err := checkIncludes(s, "support/pinned", spec); err != nil {
		t.Fatalf("pin of a pin: %v", err)
	}

	write(t, guardedStore(st), as(core.RoleChange, text("support/pinned", "X {{> support/footer@v1}}")))
	snap := snapshot(t, st, nil)
	if p := snap.Prompts["support/pinned@latest"]; p == nil || p.Text != "X F1" {
		t.Fatalf("snapshot support/pinned@latest = %+v", p)
	}
	if snap.Prompts["support/footer@v1"] == nil {
		t.Fatal("the snapshot does not hold the pinned version")
	}
}

func TestSnapshotIncludedVariables(t *testing.T) {
	st := demoStore(t)
	write(t, st,
		putObj(core.KindPrompt, "support/tone", `{"type":"text","text":"Be {{mood}}.","variables":[{"name":"mood","required":false,"default":"calm"}]}`),
		labels("support/tone", `{"production":1}`),
		text("support/reply-system", "Hello {{customer_name}}. {{> support/tone}}"))
	p := snapshot(t, st, nil).Prompts["support/reply-system@latest"]
	if p == nil {
		t.Fatal("the snapshot left reply-system out")
	}
	want := []core.PromptVariable{{Name: "customer_name"}, optional("mood", "calm")}
	if p.Text != "Hello {{customer_name}}. Be {{mood}}." || !reflect.DeepEqual(p.Variables, want) ||
		!reflect.DeepEqual(p.Includes, []core.PromptVersionRef{{Name: "support/tone", Version: 1}}) {
		t.Fatalf("reply-system = %+v", p)
	}
	if p.Hash != hashPrompt(p) {
		t.Fatal("the hash does not cover the merged variables")
	}
}

func TestCheckIncludesVariables(t *testing.T) {
	st := demoStore(t)
	write(t, st, putObj(core.KindPrompt, "support/tone", `{"type":"text","text":"Be {{plan}}.","variables":[{"name":"plan","required":false,"default":"pro"}]}`),
		labels("support/tone", `{"production":1}`))

	spec := core.PromptSpec{Type: "text", Text: "On {{plan}}. {{> support/tone}}", Variables: []core.PromptVariable{optional("plan", "free")}}
	const want = `variable plan has default "free" in support/x and "pro" in support/tone v1`
	wantInvalid(t, checkWrite(t, st, "support/x", spec), want)
	b, err := json.Marshal(spec)
	if err != nil {
		t.Fatal(err)
	}
	wantRefused(t, put(guardedStore(st), as(core.RoleAdmin, putObj(core.KindPrompt, "support/x", string(b)))), core.ErrInvalid, want)

	// Equal defaults merge.
	spec.Variables = []core.PromptVariable{optional("plan", "pro")}
	if err := checkWrite(t, st, "support/x", spec); err != nil {
		t.Fatalf("equal defaults: %v", err)
	}
}

func TestCheckIncludesCountsFirst(t *testing.T) {
	// More than 50 distinct includes are refused before any is looked up.
	many := func(n int) core.PromptSpec {
		var b strings.Builder
		for i := range n {
			fmt.Fprintf(&b, "{{> a/p%d}}", i)
		}
		return txt(b.String())
	}
	wantInvalid(t, checkIncludes(&state{}, "p", many(51)), "the template has more than 50 includes")
	wantInvalid(t, checkIncludes(&state{}, "p", many(50)), "include {{> a/p0}}: prompt a/p0 does not exist")
}

func TestCheckIncluders(t *testing.T) {
	st := demoStore(t)
	w := guardedStore(st)
	admin := func(p core.PutObject) core.PutObject { return as(core.RoleAdmin, p) }
	refused := func(p core.PutObject, want string) {
		t.Helper()
		last := lastChange(t, st)
		wantRefused(t, put(w, admin(p)), core.ErrInvalid, want)
		if lastChange(t, st) != last {
			t.Fatal("a refused write wrote")
		}
	}
	mood := func(name, text, def string) core.PutObject {
		return putObj(core.KindPrompt, name, `{"type":"text","text":`+quote(text)+`,"variables":[{"name":"mood","required":false,"default":"`+def+`"}]}`)
	}

	// A label move to a version whose default clashes with an includer's.
	write(t, w, admin(text("support/tone", "Be brief.")), admin(labels("support/tone", `{"production":1}`)),
		admin(mood("support/reply-system", "Hi, {{mood}}. {{> support/tone}}", "neutral")),
		admin(mood("support/tone", "Be {{mood}}.", "calm")))
	refused(labels("support/tone", `{"production":2}`),
		`prompt support/reply-system v1 would no longer expand: variable mood has default "neutral" in support/reply-system v1 and "calm" in support/tone v2`)
	write(t, w, admin(mood("support/tone", "Be {{mood}}.", "neutral")), admin(labels("support/tone", `{"production":3}`)))

	// A label moved back to an old version that closes a cycle no held version made.
	write(t, w, admin(text("x/a", "A1")), admin(labels("x/a", `{"production":1}`)),
		admin(text("x/b", "B1 {{> x/a}}")), admin(text("x/b", "B2")), admin(labels("x/b", `{"production":2}`)),
		admin(text("x/a", "A2 {{> x/b}}")), admin(labels("x/a", `{"production":2}`)))
	refused(labels("x/b", `{"production":1}`), "prompt x/a v2 would no longer expand: include {{> x/b}} makes a cycle: x/b -> x/a -> x/b")

	// A new version that an include of the newest takes at once.
	write(t, w, admin(text("y/b", "B1")),
		admin(putObj(core.KindPrompt, "y/a", `{"type":"text","text":"A {{plan}} {{> y/b@latest}}","variables":[{"name":"plan","required":false,"default":"free"}]}`)))
	refused(putObj(core.KindPrompt, "y/b", `{"type":"text","text":"B {{plan}}","variables":[{"name":"plan","required":false,"default":"pro"}]}`),
		`prompt y/a v1 would no longer expand: variable plan has default "free" in y/a v1 and "pro" in y/b v2`)

	// A new version that nests an includer deeper than 5 levels.
	write(t, w, admin(text("c/p6", "end")), admin(text("c/p5", "5")))
	for i := 4; i >= 0; i-- {
		write(t, w, admin(text(fmt.Sprintf("c/p%d", i), fmt.Sprintf("%d {{> c/p%d@latest}}", i, i+1))))
	}
	refused(text("c/p5", "5 {{> c/p6@latest}}"),
		"prompt c/p0 v1 would no longer expand: includes nest deeper than 5 levels: c/p1 -> c/p2 -> c/p3 -> c/p4 -> c/p5 -> c/p6")
}
