// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package prompts

import (
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
)

// fakeVersion is one version of a prompt in a fakePrompts.
type fakeVersion struct {
	spec    core.PromptSpec
	version int64
}

// fakePrompts is a lookup over specs keyed by core.PromptKey: "name@vN" for each version, "name@label" for each
// label, "name@latest" for the newest.
type fakePrompts map[string]fakeVersion

// add holds version of name under name@vN and under each of labels.
func (f fakePrompts) add(name string, version int64, spec core.PromptSpec, labels ...string) fakePrompts {
	f[core.PromptKey(core.PromptRef{Name: name, Version: version})] = fakeVersion{spec, version}
	for _, l := range labels {
		f[core.PromptKey(core.PromptRef{Name: name, Label: l})] = fakeVersion{spec, version}
	}
	return f
}

func (f fakePrompts) lookup(ref core.PromptRef) (core.PromptSpec, int64, error) {
	if v, ok := f[core.PromptKey(ref)]; ok {
		return v.spec, v.version, nil
	}
	return core.PromptSpec{}, 0, core.Errorf(core.ErrNotFound, "prompt %s does not exist", ref.Name)
}

func txt(s string) core.PromptSpec { return core.PromptSpec{Type: "text", Text: s} }

// optional is a declared variable that is not required, with default def.
func optional(name, def string) core.PromptVariable {
	no := false
	return core.PromptVariable{Name: name, Required: &no, Default: def}
}

// wantInvalid fails unless err wraps core.ErrInvalid and its text is want.
func wantInvalid(t *testing.T, err error, want string) {
	t.Helper()
	if !errors.Is(err, core.ErrInvalid) || err.Error() != want {
		t.Fatalf("err = %v, want invalid %q", err, want)
	}
}

func TestIncludeRefs(t *testing.T) {
	for _, c := range []struct {
		spec core.PromptSpec
		want []core.PromptRef
	}{
		{txt("A {{> a/b}} B {{> a/c@staging}} {{> a/d@v3}} {{> a/b}}"),
			[]core.PromptRef{{Name: "a/b"}, {Name: "a/c", Label: "staging"}, {Name: "a/d", Version: 3}}},
		{core.PromptSpec{Type: "chat", Messages: []core.PromptMessage{{Role: core.RoleSystem, Content: "{{> s/x}}"},
			{Placeholder: "history"}, {Role: core.RoleUser, Content: "{{> s/y@v1}} {{> s/x}} {{> s/z@latest}}"}}},
			[]core.PromptRef{{Name: "s/x"}, {Name: "s/y", Version: 1}, {Name: "s/z", Label: "latest"}}},
		{txt("Hi {{name}}, {{ name }} and {{> Bad}} {{>"), nil},
		{txt("Plain words"), nil},
	} {
		if got := includeRefs(c.spec); !reflect.DeepEqual(got, c.want) {
			t.Errorf("includeRefs(%+v) = %+v, want %+v", c.spec, got, c.want)
		}
	}
}

func TestExpandText(t *testing.T) {
	f := fakePrompts{}.add("t/tone", 1, txt("Be brief.\n"), "production")
	text, messages, includes, err := expand(txt("Hello {{customer_name}}. {{> t/tone}}"), f.lookup)
	if err != nil || text != "Hello {{customer_name}}. Be brief.\n" || messages != nil {
		t.Fatalf("expand = %q %+v %v", text, messages, err)
	}
	if want := []core.PromptVersionRef{{Name: "t/tone", Version: 1}}; !reflect.DeepEqual(includes, want) {
		t.Fatalf("includes = %+v, want %+v", includes, want)
	}

	// No include: the text as it is, byte for byte, and no includes.
	text, _, includes, err = expand(txt("Hi {{ name }}\r{{ \n"), f.lookup)
	if err != nil || text != "Hi {{ name }}\r{{ \n" || includes != nil {
		t.Fatalf("expand of a plain text = %q %+v %v", text, includes, err)
	}
}

func TestExpandLabelVersionLatest(t *testing.T) {
	f := fakePrompts{}.
		add("t/tone", 1, txt("One"), "production").
		add("t/tone", 2, txt("Two")).
		add("t/tone", 3, txt("Three"), "staging").
		add("t/tone", 4, txt("Four"), "latest")
	text, _, includes, err := expand(txt("{{> t/tone@staging}}|{{> t/tone@v2}}|{{> t/tone@latest}}|{{> t/tone}}"), f.lookup)
	if err != nil || text != "Three|Two|Four|One" {
		t.Fatalf("expand = %q %v", text, err)
	}
	want := []core.PromptVersionRef{{Name: "t/tone", Version: 3}, {Name: "t/tone", Version: 2}, {Name: "t/tone", Version: 4}, {Name: "t/tone", Version: 1}}
	if !reflect.DeepEqual(includes, want) {
		t.Fatalf("includes = %+v, want %+v", includes, want)
	}
}

func TestExpandNested(t *testing.T) {
	f := fakePrompts{}.
		add("n/b", 2, txt("B({{> n/c}}|{{> n/c@v1}})"), "production").
		add("n/c", 1, txt("C {{x}}"), "production")
	text, _, includes, err := expand(txt("A({{> n/b}}) {{> n/c}}"), f.lookup)
	if err != nil || text != "A(B(C {{x}}|C {{x}})) C {{x}}" {
		t.Fatalf("expand = %q %v", text, err)
	}
	if want := []core.PromptVersionRef{{Name: "n/b", Version: 2}, {Name: "n/c", Version: 1}}; !reflect.DeepEqual(includes, want) {
		t.Fatalf("includes = %+v, want %+v", includes, want)
	}
}

func TestExpandChatContent(t *testing.T) {
	f := fakePrompts{}.add("t/tone", 1, txt("Be brief."), "production")
	spec := core.PromptSpec{Type: "chat", Messages: []core.PromptMessage{
		{Role: core.RoleSystem, Content: "Rules. {{> t/tone}}"}, {Placeholder: "history"}, {Role: core.RoleUser, Content: "{{question}}"}}}
	text, messages, includes, err := expand(spec, f.lookup)
	if err != nil || text != "" {
		t.Fatalf("expand = %q %v", text, err)
	}
	want := []core.PromptMessage{{Role: core.RoleSystem, Content: "Rules. Be brief."}, {Placeholder: "history"}, {Role: core.RoleUser, Content: "{{question}}"}}
	if !reflect.DeepEqual(messages, want) {
		t.Fatalf("messages = %+v, want %+v", messages, want)
	}
	if spec.Messages[0].Content != "Rules. {{> t/tone}}" {
		t.Fatal("expand changed the spec's own messages")
	}
	if !reflect.DeepEqual(includes, []core.PromptVersionRef{{Name: "t/tone", Version: 1}}) {
		t.Fatalf("includes = %+v", includes)
	}
}

func TestExpandRefuses(t *testing.T) {
	expandErr := func(f fakePrompts, spec core.PromptSpec) error {
		_, _, _, err := expand(spec, f.lookup)
		return err
	}

	t.Run("missing target", func(t *testing.T) {
		wantInvalid(t, expandErr(fakePrompts{}, txt("Hi {{> t/none@staging}}")), "include {{> t/none@staging}}: prompt t/none does not exist")
	})

	t.Run("chat target", func(t *testing.T) {
		f := fakePrompts{}.add("t/chat", 1, core.PromptSpec{Type: "chat", Messages: []core.PromptMessage{{Role: core.RoleUser, Content: "Hi"}}}, "production")
		wantInvalid(t, expandErr(f, txt("{{> t/chat}}")), "include {{> t/chat}}: t/chat is a chat prompt; only a text prompt can be included")
	})

	t.Run("depth", func(t *testing.T) {
		f := fakePrompts{}.add("c/p6", 1, txt("end"), "production")
		for i := 1; i <= 5; i++ {
			f.add("c/p"+string(rune('0'+i)), 1, txt("{{> c/p"+string(rune('1'+i))+"}}"), "production")
		}
		wantInvalid(t, expandErr(f, txt("{{> c/p1}}")),
			"includes nest deeper than 5 levels: c/p1 -> c/p2 -> c/p3 -> c/p4 -> c/p5 -> c/p6")
		if text, _, _, err := expand(txt("{{> c/p2}}"), f.lookup); err != nil || text != "end" {
			t.Fatalf("five levels: %q %v", text, err)
		}
	})

	t.Run("count", func(t *testing.T) {
		f := fakePrompts{}.add("t/tone", 1, txt("x"), "production")
		wantInvalid(t, expandErr(f, txt(strings.Repeat("{{> t/tone}}", 51))), "the template has more than 50 includes")
		if text, _, _, err := expand(txt(strings.Repeat("{{> t/tone}}", 50)), f.lookup); err != nil || text != strings.Repeat("x", 50) {
			t.Fatalf("50 includes: %d bytes, %v", len(text), err)
		}
		// Nested includes count too, and a chat prompt's messages share the count.
		f.add("t/ten", 1, txt(strings.Repeat("{{> t/tone}}", 10)), "production")
		chat := core.PromptSpec{Type: "chat", Messages: []core.PromptMessage{
			{Role: core.RoleSystem, Content: strings.Repeat("{{> t/ten}}", 4)}, {Role: core.RoleUser, Content: "{{> t/ten}}"}}}
		wantInvalid(t, expandErr(f, chat), "the template has more than 50 includes")
	})

	t.Run("size", func(t *testing.T) {
		f := fakePrompts{}.add("t/big", 1, txt(strings.Repeat("x", 1<<18)), "production")
		if text, _, _, err := expand(txt(strings.Repeat("{{> t/big}}", 4)), f.lookup); err != nil || len(text) != 1<<20 {
			t.Fatalf("exactly 1 MiB: %d bytes, %v", len(text), err)
		}
		wantInvalid(t, expandErr(f, txt("y"+strings.Repeat("{{> t/big}}", 4))), "the expanded template is larger than 1 MiB")
		chat := core.PromptSpec{Type: "chat", Messages: []core.PromptMessage{
			{Role: core.RoleSystem, Content: strings.Repeat("{{> t/big}}", 2)}, {Role: core.RoleUser, Content: "{{> t/big}}{{> t/big}}."}}}
		wantInvalid(t, expandErr(f, chat), "the expanded template is larger than 1 MiB")
	})

	t.Run("cycle", func(t *testing.T) {
		f := fakePrompts{}.
			add("l/a", 1, txt("A {{> l/b}}"), "production").
			add("l/b", 1, txt("B {{> l/a}}"), "production")
		wantInvalid(t, expandErr(f, txt("{{> l/a}}")), "include {{> l/a}} makes a cycle: l/a -> l/b -> l/a")
		// A prompt that includes itself.
		f.add("l/self", 3, txt("S {{> l/self@v3}}"))
		wantInvalid(t, expandErr(f, txt("{{> l/self@v3}}")), "include {{> l/self@v3}} makes a cycle: l/self -> l/self")
	})
}

func TestVariablesOf(t *testing.T) {
	plan := fakePrompts{}.
		add("v/plan", 1, core.PromptSpec{Type: "text", Text: "Plan {{plan}}.", Variables: []core.PromptVariable{optional("plan", "free")}}, "production").
		add("v/pro", 2, core.PromptSpec{Type: "text", Text: "Pro {{plan}}.", Variables: []core.PromptVariable{optional("plan", "pro")}}, "production").
		add("v/inferred", 1, txt("Your {{plan}} {{seats}}."), "production")
	vars := func(spec core.PromptSpec) []core.PromptVariable {
		t.Helper()
		got, err := variablesOf(spec, plan.lookup)
		if err != nil {
			t.Fatalf("variablesOf(%+v): %v", spec, err)
		}
		return got
	}

	// An inferred root and an include that declares plan with a default.
	if got, want := vars(txt("Hi {{name}}. {{> v/plan}}")), []core.PromptVariable{{Name: "name"}, optional("plan", "free")}; !reflect.DeepEqual(got, want) {
		t.Fatalf("variables = %+v, want %+v", got, want)
	}

	// Two declared plans with different defaults are refused, naming both prompts.
	_, err := variablesOf(txt("{{> v/plan}} {{> v/pro}}"), plan.lookup)
	wantInvalid(t, err, `variable plan has default "free" in v/plan v1 and "pro" in v/pro v2`)
	_, err = mergedVariables("support/x", core.PromptSpec{Type: "text", Text: "{{plan}} {{> v/pro}}",
		Variables: []core.PromptVariable{optional("plan", "free")}}, plan.lookup)
	wantInvalid(t, err, `variable plan has default "free" in support/x and "pro" in v/pro v2`)
	_, err = variablesOf(core.PromptSpec{Type: "text", Text: "{{plan}} {{> v/pro}}", Variables: []core.PromptVariable{optional("plan", "free")}}, plan.lookup)
	wantInvalid(t, err, `variable plan has default "free" in this prompt and "pro" in v/pro v2`)

	// A declared and an inferred plan give the declared one, whichever comes first; its place is the first one's.
	if got, want := vars(txt("{{plan}} {{name}} {{> v/plan}}")), []core.PromptVariable{optional("plan", "free"), {Name: "name"}}; !reflect.DeepEqual(got, want) {
		t.Fatalf("inferred then declared = %+v, want %+v", got, want)
	}
	if got, want := vars(txt("{{> v/plan}} {{> v/inferred}}")), []core.PromptVariable{optional("plan", "free"), {Name: "seats"}}; !reflect.DeepEqual(got, want) {
		t.Fatalf("declared then inferred = %+v, want %+v", got, want)
	}
	// Two declared with the same default are one.
	same := core.PromptSpec{Type: "text", Text: "{{plan}} {{> v/plan}}", Variables: []core.PromptVariable{optional("plan", "free")}}
	if got, want := vars(same), []core.PromptVariable{optional("plan", "free")}; !reflect.DeepEqual(got, want) {
		t.Fatalf("same defaults = %+v, want %+v", got, want)
	}

	// The root's variables first, then each include's in order of first use, each name once.
	order := fakePrompts{}.
		add("o/x", 1, txt("{{c}} {{b}} {{> o/y}}"), "production").
		add("o/y", 1, txt("{{d}} {{a}}"), "production")
	got, err := variablesOf(txt("{{b}} {{> o/x}} {{a}}"), order.lookup)
	if want := []core.PromptVariable{{Name: "b"}, {Name: "a"}, {Name: "c"}, {Name: "d"}}; err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("order = %+v %v, want %+v", got, err, want)
	}

	// No variables is an empty list, never nil; an include that breaks a rule is expand's error.
	if got := vars(txt("Plain")); got == nil || len(got) != 0 {
		t.Fatalf("no variables = %#v", got)
	}
	_, err = variablesOf(txt("{{> v/none}}"), plan.lookup)
	wantInvalid(t, err, "include {{> v/none}}: prompt v/none does not exist")
}

func TestIncludeRefsManyDistinct(t *testing.T) {
	// A template at the stored maximum can hold some 20,000 distinct includes, which the guard reads before its
	// limits refuse them: reading them stays linear.
	const n = 20000
	var b strings.Builder
	for i := range n {
		fmt.Fprintf(&b, "{{>a@v%d}}", i+1)
	}
	start := time.Now()
	refs := includeRefs(txt(b.String()))
	if elapsed := time.Since(start); elapsed > 2*time.Second {
		t.Fatalf("includeRefs of %d distinct includes took %s", n, elapsed)
	}
	if len(refs) != n || refs[0] != (core.PromptRef{Name: "a", Version: 1}) || refs[n-1] != (core.PromptRef{Name: "a", Version: n}) {
		t.Fatalf("includeRefs = %d refs, first %+v", len(refs), refs[0])
	}
}
