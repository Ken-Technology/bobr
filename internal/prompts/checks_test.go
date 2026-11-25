// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package prompts

import (
	"context"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
)

// checkVersions is one prompt's versions for a check's MoveInput.Read: the spec of each, resolved as the snapshot
// resolves a template with no include. A version in errs answers that error instead.
type checkVersions struct {
	specs map[int64]core.PromptSpec
	errs  map[int64]error
}

// read is MoveInput.Read over the versions. Any other name, or a version it lacks, wraps core.ErrNotFound.
func (c checkVersions) read(_ context.Context, name string, version int64) (core.PromptSpec, *core.ResolvedPrompt, error) {
	if err, ok := c.errs[version]; ok {
		return core.PromptSpec{}, nil, err
	}
	spec, ok := c.specs[version]
	if name != "support/reply-system" || !ok {
		return core.PromptSpec{}, nil, core.Errorf(core.ErrNotFound, "prompt %s has no version %d", name, version)
	}
	return spec, buildResolved(name, version, spec, spec.Text, spec.Messages, nil), nil
}

// moveTo is the move of production of support/reply-system from from to to over vs.
func moveTo(vs checkVersions, from, to int64) MoveInput {
	return MoveInput{Project: "demo", Name: "support/reply-system", Label: "production", From: from, To: to, Read: vs.read}
}

// wantResult fails unless r is the result of check name with ok and message.
func wantResult(t *testing.T, r core.CheckResult, name string, ok bool, message string) {
	t.Helper()
	if r.Name != name || r.OK != ok || r.Message != message || r.Advisory {
		t.Errorf("result = %+v, want %s ok=%v %q, not advisory", r, name, ok, message)
	}
}

func optional() *bool { f := false; return &f }

func TestRenderCheck(t *testing.T) {
	ctx := context.Background()
	v3 := core.PromptSpec{Type: "text", Text: "Help {{customer_name}} with {{product}} on the {{plan}} plan.",
		Examples: []core.PromptExample{
			{Name: "basic", Variables: map[string]string{"customer_name": "Ana", "product": "Lumen", "plan": "team"}},
			{Name: "empty plan", Variables: map[string]string{"customer_name": "Ana", "product": "Lumen", "plan": ""}},
		}}
	vs := checkVersions{specs: map[int64]core.PromptSpec{3: v3}}
	wantResult(t, renderCheck(ctx, moveTo(vs, 1, 3)), "render", true, "2 examples render")

	one := v3
	one.Examples = v3.Examples[:1]
	vs.specs[3] = one
	wantResult(t, renderCheck(ctx, moveTo(vs, 1, 3)), "render", true, "1 example renders")

	lacks := v3
	lacks.Examples = []core.PromptExample{{Name: "basic", Variables: map[string]string{"customer_name": "Ana", "product": "Lumen"}}}
	vs.specs[3] = lacks
	wantResult(t, renderCheck(ctx, moveTo(vs, 1, 3)), "render", false, "example basic: v3 needs variable plan")

	both := v3
	both.Examples = []core.PromptExample{{Name: "bare", Variables: map[string]string{"customer_name": "Ana"}}}
	vs.specs[3] = both
	wantResult(t, renderCheck(ctx, moveTo(vs, 1, 3)), "render", false, "example bare: v3 needs variable product, plan")

	// The first failing example ends the check.
	second := v3
	second.Examples = []core.PromptExample{v3.Examples[0], {Name: "short", Variables: map[string]string{}}, {Name: "later"}}
	vs.specs[3] = second
	wantResult(t, renderCheck(ctx, moveTo(vs, 1, 3)), "render", false, "example short: v3 needs variable customer_name, product, plan")

	empty := core.PromptSpec{Type: "text", Text: "{{note}}", Variables: []core.PromptVariable{{Name: "note", Required: optional()}},
		Examples: []core.PromptExample{{Name: "basic"}}}
	vs.specs[3] = empty
	wantResult(t, renderCheck(ctx, moveTo(vs, 1, 3)), "render", false, "example basic renders empty")

	// Spaces alone are empty too.
	blank := empty
	blank.Examples = []core.PromptExample{{Name: "basic", Variables: map[string]string{"note": "  \n"}}}
	vs.specs[3] = blank
	wantResult(t, renderCheck(ctx, moveTo(vs, 1, 3)), "render", false, "example basic renders empty")

	// A default fills an optional variable the example leaves out.
	withDefault := core.PromptSpec{Type: "text", Text: "{{note}}",
		Variables: []core.PromptVariable{{Name: "note", Required: optional(), Default: "Hello"}}, Examples: []core.PromptExample{{Name: "basic"}}}
	vs.specs[3] = withDefault
	wantResult(t, renderCheck(ctx, moveTo(vs, 1, 3)), "render", true, "1 example renders")

	vs.specs[3] = core.PromptSpec{Type: "text", Text: "Hello {{customer_name}}."}
	wantResult(t, renderCheck(ctx, moveTo(vs, 1, 3)), "render", true, "no examples")

	// A chat version renders each message's content, joined: one message with text is enough.
	chat := core.PromptSpec{Type: "chat", Messages: []core.PromptMessage{
		{Role: core.RoleSystem, Content: "{{intro}}"},
		{Placeholder: "history"},
		{Role: core.RoleUser, Content: "{{question}}"},
	}, Variables: []core.PromptVariable{{Name: "intro", Required: optional()}, {Name: "question", Required: optional()}},
		Examples: []core.PromptExample{{Name: "asks", Variables: map[string]string{"question": "Where is my order?"}}}}
	vs.specs[3] = chat
	wantResult(t, renderCheck(ctx, moveTo(vs, 1, 3)), "render", true, "1 example renders")
	if got := renderText(buildResolved("x", 3, chat, "", chat.Messages, nil), map[string]string{"intro": "Hi", "question": "Why?"}); got != "Hi\nWhy?" {
		t.Errorf("chat render = %q, want the contents joined", got)
	}
	chat.Examples = []core.PromptExample{{Name: "silent"}}
	vs.specs[3] = chat
	wantResult(t, renderCheck(ctx, moveTo(vs, 1, 3)), "render", false, "example silent renders empty")

	vs.errs = map[int64]error{3: core.Errorf(core.ErrInvalid, "includes are not built yet")}
	wantResult(t, renderCheck(ctx, moveTo(vs, 1, 3)), "render", false, "cannot read v3: includes are not built yet")
}

// replyV1 declares customer_name and product, as acceptance step 9's v1 does.
var replyV1 = core.PromptSpec{Type: "text", Text: "Help {{customer_name}} with {{product}}.",
	Variables: []core.PromptVariable{{Name: "customer_name"}, {Name: "product"}}}

func TestVariablesCheck(t *testing.T) {
	ctx := context.Background()
	v3 := core.PromptSpec{Type: "text", Text: "Help {{customer_name}} with {{product}} on {{plan}}.",
		Variables: []core.PromptVariable{{Name: "customer_name"}, {Name: "product"}, {Name: "plan"}}}
	vs := checkVersions{specs: map[int64]core.PromptSpec{1: replyV1, 3: v3}}
	wantResult(t, variablesCheck(ctx, moveTo(vs, 1, 3)), "variables", false, "v3 needs variable plan, which v1 does not declare")

	two := core.PromptSpec{Type: "text", Text: "{{customer_name}} {{tier}} {{product}} {{account}}",
		Variables: []core.PromptVariable{{Name: "customer_name"}, {Name: "tier"}, {Name: "product"}, {Name: "account"}}}
	vs.specs[3] = two
	wantResult(t, variablesCheck(ctx, moveTo(vs, 1, 3)), "variables", false,
		"v3 needs variable account, which v1 does not declare; v3 needs variable tier, which v1 does not declare")

	optionalNew := core.PromptSpec{Type: "text", Text: "{{customer_name}} {{product}} {{plan}}",
		Variables: []core.PromptVariable{{Name: "customer_name"}, {Name: "product"}, {Name: "plan", Required: optional(), Default: "free"}}}
	vs.specs[3] = optionalNew
	wantResult(t, variablesCheck(ctx, moveTo(vs, 1, 3)), "variables", true, "v3 needs no variable v1 does not declare")

	optionalBare := optionalNew
	optionalBare.Variables = []core.PromptVariable{{Name: "customer_name"}, {Name: "product"}, {Name: "plan", Required: optional()}}
	vs.specs[3] = optionalBare
	wantResult(t, variablesCheck(ctx, moveTo(vs, 1, 3)), "variables", true, "v3 needs no variable v1 does not declare")

	// A required variable with a default: the store refuses one, and Missing (task 04) asks a caller for it
	// whatever its default, so the check counts it as required too.
	requiredDefault := optionalNew
	requiredDefault.Variables = []core.PromptVariable{{Name: "customer_name"}, {Name: "product"}, {Name: "plan", Default: "free"}}
	vs.specs[3] = requiredDefault
	wantResult(t, variablesCheck(ctx, moveTo(vs, 1, 3)), "variables", false, "v3 needs variable plan, which v1 does not declare")

	// v1 declares plan as optional in its own list: declared counts, required or not.
	v1Optional := replyV1
	v1Optional.Variables = append(v1Optional.Variables, core.PromptVariable{Name: "plan", Required: optional()})
	vs.specs[1], vs.specs[3] = v1Optional, v3
	wantResult(t, variablesCheck(ctx, moveTo(vs, 1, 3)), "variables", true, "v3 needs no variable v1 does not declare")

	// v1 with no list declares every variable its template uses (inferred).
	vs.specs[1] = core.PromptSpec{Type: "text", Text: "{{customer_name}}, {{product}}, {{plan}}"}
	wantResult(t, variablesCheck(ctx, moveTo(vs, 1, 3)), "variables", true, "v3 needs no variable v1 does not declare")

	// An inferred v3 requires every variable it uses.
	vs.specs[1], vs.specs[3] = replyV1, core.PromptSpec{Type: "text", Text: "{{customer_name}} {{plan}}"}
	wantResult(t, variablesCheck(ctx, moveTo(vs, 1, 3)), "variables", false, "v3 needs variable plan, which v1 does not declare")

	// A new label passes, and needs no version read.
	wantResult(t, variablesCheck(ctx, moveTo(checkVersions{}, 0, 3)), "variables", true, "new label")

	vs.errs = map[int64]error{1: core.Errorf(core.ErrNotFound, "prompt support/reply-system has no version 1")}
	wantResult(t, variablesCheck(ctx, moveTo(vs, 1, 3)), "variables", false,
		"cannot read v1: prompt support/reply-system has no version 1")
	vs.errs = map[int64]error{3: core.Errorf(core.ErrInvalid, "includes are not built yet")}
	wantResult(t, variablesCheck(ctx, moveTo(vs, 1, 3)), "variables", false, "cannot read v3: includes are not built yet")
}

func TestIncludesCheck(t *testing.T) {
	ctx := context.Background()
	vs := checkVersions{specs: map[int64]core.PromptSpec{1: replyV1, 3: replyV1},
		errs: map[int64]error{3: core.Errorf(core.ErrInvalid, "prompt support/reply-system v3 includes support/tone@staging, which has no label staging")}}
	wantResult(t, includesCheck(ctx, moveTo(vs, 1, 3)), "includes", false,
		"prompt support/reply-system v3 includes support/tone@staging, which has no label staging")

	vs.errs = nil
	wantResult(t, includesCheck(ctx, moveTo(vs, 1, 3)), "includes", true, "no includes")

	withIncludes := func(_ context.Context, name string, version int64) (core.PromptSpec, *core.ResolvedPrompt, error) {
		rp := buildResolved(name, version, replyV1, replyV1.Text, nil, []core.PromptVersionRef{{Name: "support/tone", Version: 2}})
		return replyV1, rp, nil
	}
	in := moveTo(vs, 1, 3)
	in.Read = withIncludes
	wantResult(t, includesCheck(ctx, in), "includes", true, "includes resolve")
}

// TestCheckMoveStackedGuards: with one guard inside another, as when a test or another workstream wraps the store
// again with one more check, CheckMove lists each guard's results once: the inner guard's, then the outer's.
func TestCheckMoveStackedGuards(t *testing.T) {
	ctx := context.Background()
	st := demoStore(t)
	inner := guardedStore(st, DefaultChecks()...)
	extra := func(context.Context, MoveInput) core.CheckResult {
		return core.CheckResult{Name: "evals", Message: "score fell", Advisory: true}
	}
	outer := guardedStore(outerStore{inner}, extra)
	write(t, inner, as(core.RoleAdmin, text("a", "Hello {{name}}")), as(core.RoleAdmin, text("a", "Hello {{name}} on {{plan}}")),
		as(core.RoleAdmin, labels("a", `{"production":1}`)))
	results, err := CheckMove(ctx, outer, "demo", "a", "production", 2)
	if err != nil {
		t.Fatal(err)
	}
	want := []core.CheckResult{
		{Name: "render", OK: true, Message: "no examples"},
		{Name: "variables", Message: "v2 needs variable plan, which v1 does not declare"},
		{Name: "includes", OK: true, Message: "no includes"},
		{Name: "evals", Message: "score fell", Advisory: true},
	}
	if len(results) != len(want) {
		t.Fatalf("CheckMove through two guards = %+v, want %+v", results, want)
	}
	for i := range want {
		if results[i] != want[i] {
			t.Errorf("result %d = %+v, want %+v", i, results[i], want[i])
		}
	}
}

func TestDefaultChecksOrder(t *testing.T) {
	ctx := context.Background()
	vs := checkVersions{specs: map[int64]core.PromptSpec{1: replyV1, 3: replyV1}}
	var names []string
	for _, check := range DefaultChecks() {
		r := check(ctx, moveTo(vs, 1, 3))
		names = append(names, r.Name)
		if !r.OK || r.Advisory {
			t.Errorf("%s on an unchanged prompt = %+v, want a pass that counts", r.Name, r)
		}
	}
	if len(names) != 3 || names[0] != "render" || names[1] != "variables" || names[2] != "includes" {
		t.Fatalf("DefaultChecks names = %v, want render, variables, includes", names)
	}
}
