// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package prompts

import (
	"context"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
)

func TestVariablesAcrossPrompts(t *testing.T) {
	st := demoStore(t)
	write(t, st,
		putObj(core.KindPrompt, "support/tone", `{"type":"text","text":"Use a {{style}} tone.","variables":[{"name":"style","required":false,"default":"calm"}]}`),
		text("support/triage", "Sort {{message}}. {{> support/tone@latest}}"),
		putObj(core.KindPrompt, "support/reply", `{"type":"text","text":"Reply for {{product}}.","tags":["support"],"variables":[{"name":"product","description":"The product"}]}`),
		text("billing/note", "Note for {{invoice_id}}."),
		labels("billing/note", `{"production":1}`),
		text("support/broken", "Hi {{> support/none}}"),
	)
	ctx := context.Background()

	vars, errs, err := Variables(ctx, st, "demo", VariablesFilter{})
	if err != nil {
		t.Fatal(err)
	}
	want := []VariableUse{
		{Name: "invoice_id", Prompts: []VariableIn{{Prompt: "billing/note", Version: 1, Required: true}}},
		{Name: "message", Prompts: []VariableIn{{Prompt: "support/triage", Version: 1, Required: true}}},
		{Name: "product", Prompts: []VariableIn{{Prompt: "support/reply", Version: 1, Required: true, Description: "The product"}}},
		{Name: "style", Prompts: []VariableIn{
			{Prompt: "support/tone", Version: 1, Default: "calm"},
			{Prompt: "support/triage", Version: 1, Default: "calm"}, // from its include
		}},
	}
	if !reflect.DeepEqual(vars, want) {
		t.Fatalf("variables:\n got %+v\nwant %+v", vars, want)
	}
	if len(errs) != 1 || errs[0].Prompt != "support/broken" || errs[0].Version != 1 || !strings.Contains(errs[0].Message, "support/none") {
		t.Fatalf("errors: %+v", errs)
	}

	// A label reads each prompt that has it, at its version, and leaves out the rest.
	vars, errs, err = Variables(ctx, st, "demo", VariablesFilter{Label: "production"})
	if err != nil || len(errs) != 0 || len(vars) != 1 || vars[0].Name != "invoice_id" {
		t.Fatalf("label production: %+v %+v %v", vars, errs, err)
	}
	// latest is every prompt's newest version, as no label is.
	if got, _, _ := Variables(ctx, st, "demo", VariablesFilter{Label: core.LatestLabel}); !reflect.DeepEqual(got, want) {
		t.Fatalf("label latest: %+v", got)
	}
	// prefix and tag filter as the prompt list does.
	if got, _, _ := Variables(ctx, st, "demo", VariablesFilter{Prefix: "billing/"}); len(got) != 1 || got[0].Name != "invoice_id" {
		t.Fatalf("prefix: %+v", got)
	}
	if got, _, _ := Variables(ctx, st, "demo", VariablesFilter{Tag: "support"}); len(got) != 1 || got[0].Name != "product" {
		t.Fatalf("tag: %+v", got)
	}
}

// A label reads the label's version, not the newest: a variable the newest version added is not listed under it.
func TestVariablesAtLabelVersion(t *testing.T) {
	st := demoStore(t)
	write(t, st,
		text("billing/note", "Note for {{invoice_id}}."),
		text("billing/note", "Note for {{invoice_id}} to {{customer_name}}."),
		labels("billing/note", `{"production":1}`),
	)
	ctx := context.Background()

	vars, _, err := Variables(ctx, st, "demo", VariablesFilter{Label: "production"})
	want := []VariableUse{{Name: "invoice_id", Prompts: []VariableIn{{Prompt: "billing/note", Version: 1, Required: true}}}}
	if err != nil || !reflect.DeepEqual(vars, want) {
		t.Fatalf("label production: %+v %v", vars, err)
	}
	vars, _, err = Variables(ctx, st, "demo", VariablesFilter{})
	if err != nil || len(vars) != 2 || vars[0].Name != "customer_name" || vars[0].Prompts[0].Version != 2 {
		t.Fatalf("newest: %+v %v", vars, err)
	}
}

func TestVariablesEmptyProject(t *testing.T) {
	vars, errs, err := Variables(context.Background(), demoStore(t), "demo", VariablesFilter{})
	if err != nil || vars == nil || errs == nil || len(vars) != 0 || len(errs) != 0 {
		t.Fatalf("got %#v %#v %v, want two empty lists", vars, errs, err)
	}
}

// Each prompt's variables are the ones the call path resolves for it, and a prompt the call path cannot resolve is
// an error with the same message: an inferred variable an include declares, a chat prompt, an include read at the
// label's version, a clash of declared defaults and an include that was deleted.
func TestVariablesMatchTheCallPath(t *testing.T) {
	st := demoStore(t)
	write(t, st,
		putObj(core.KindPrompt, "support/tone", `{"type":"text","text":"Use a {{style}} tone.","variables":[{"name":"style","required":false,"default":"calm"}]}`),
		text("support/reply", "Reply in a {{style}} way about {{product}}. {{> support/tone@latest}}"),
		putObj(core.KindPrompt, "agents/plan", `{"type":"chat","messages":[{"role":"system","content":"Plan {{goal}}. {{> support/tone@latest}}"},{"role":"user","content":"{{question}}"}]}`),
		text("support/sign", "Thanks."),
		putObj(core.KindPrompt, "support/sign", `{"type":"text","text":"Thanks, {{agent}}.","variables":[{"name":"agent","description":"Who signs"}]}`),
		labels("support/sign", `{"production":2}`),
		text("support/close", "Bye. {{> support/sign}}"),
		putObj(core.KindPrompt, "support/clash", `{"type":"text","text":"{{style}} {{> support/tone@latest}}","variables":[{"name":"style","required":false,"default":"warm"}]}`),
		text("support/old", "Old {{x}}."),
		text("support/gone", "Gone {{> support/old@latest}}"),
		del(core.KindPrompt, "support/old"),
	)
	ctx := context.Background()

	vars, errs, err := Variables(ctx, st, "demo", VariablesFilter{})
	if err != nil {
		t.Fatal(err)
	}
	byPrompt := map[string][]VariableIn{}
	for _, v := range vars {
		for _, in := range v.Prompts {
			in.Description = v.Name + "|" + in.Description // keep the variable's name with its use
			byPrompt[in.Prompt] = append(byPrompt[in.Prompt], in)
		}
	}
	for _, name := range []string{"agents/plan", "support/close", "support/reply", "support/sign", "support/tone"} {
		rp, err := Load(ctx, st, "demo", core.PromptRef{Name: name, Label: core.LatestLabel})
		if err != nil {
			t.Fatalf("load %s: %v", name, err)
		}
		var want []VariableIn
		for _, pv := range rp.Variables {
			want = append(want, VariableIn{Prompt: name, Version: rp.Version, Required: pv.IsRequired(), Default: pv.Default,
				Description: pv.Name + "|" + pv.Description})
		}
		slices.SortFunc(want, func(a, b VariableIn) int { return strings.Compare(a.Description, b.Description) })
		if got := byPrompt[name]; !reflect.DeepEqual(got, want) {
			t.Errorf("%s:\n got %+v\nwant %+v", name, got, want)
		}
	}
	// The inferred style of support/reply is the optional one support/tone declares.
	if got := byPrompt["support/reply"]; len(got) != 2 || got[1].Description != "style|" || got[1].Required || got[1].Default != "calm" {
		t.Errorf("support/reply: %+v", got)
	}
	// support/close includes support/sign at production, v2, which declares agent.
	if got := byPrompt["support/close"]; len(got) != 1 || got[0].Description != "agent|Who signs" || !got[0].Required {
		t.Errorf("support/close: %+v", got)
	}

	var gotErrs []string
	for _, e := range errs {
		if len(byPrompt[e.Prompt]) != 0 {
			t.Errorf("%s is an error and lists variables %+v", e.Prompt, byPrompt[e.Prompt])
		}
		_, loadErr := Load(ctx, st, "demo", core.PromptRef{Name: e.Prompt, Label: core.LatestLabel})
		if loadErr == nil || loadErr.Error() != e.Message {
			t.Errorf("%s: message %q, the call path says %v", e.Prompt, e.Message, loadErr)
		}
		gotErrs = append(gotErrs, e.Prompt)
	}
	if strings.Join(gotErrs, ",") != "support/clash,support/gone" {
		t.Fatalf("errors: %+v", errs)
	}
	if !strings.Contains(errs[0].Message, `variable style has default "warm" in support/clash v1 and "calm" in support/tone v1`) {
		t.Errorf("clash message: %q", errs[0].Message)
	}
}

// An include at production behind a newer draft: support/close includes support/sign with no label, which reads
// sign's production version, v1, while sign's newest is a draft v2. The gateway's snapshot, Load and Variables all
// read v1, and so does a prompt that reaches sign through support/close at its newest version.
func TestIncludeAtProductionBehindADraft(t *testing.T) {
	st := demoStore(t)
	write(t, st,
		putObj(core.KindPrompt, "support/sign", `{"type":"text","text":"Thanks, {{agent}}.","variables":[{"name":"agent","description":"Who signs"}]}`),
		labels("support/sign", `{"production":1}`),
		text("support/sign", "Thanks, {{agent}} from {{team}}."), // v2, a draft: production stays on v1
		text("support/close", "Bye. {{> support/sign}}"),
		text("support/footer", "-- {{> support/close@latest}}"),
	)
	ctx := context.Background()
	snap := snapshot(t, st, nil)

	for _, name := range []string{"support/close", "support/footer"} {
		gw := snap.Prompt(core.PromptRef{Name: name, Version: 1})
		if gw == nil {
			t.Fatalf("the gateway left %s v1 out of the snapshot", name)
		}
		want := []core.PromptVariable{{Name: "agent", Description: "Who signs"}}
		if !reflect.DeepEqual(gw.Variables, want) || !slices.Contains(gw.Includes, core.PromptVersionRef{Name: "support/sign", Version: 1}) {
			t.Fatalf("the gateway's %s v1 = %+v", name, gw)
		}
		// Load agrees with the gateway, by version and at latest (both are the newest version, 1).
		got, err := Load(ctx, st, "demo", core.PromptRef{Name: name, Version: 1})
		if err != nil {
			t.Fatalf("Load(%s v1): %v", name, err)
		}
		if !reflect.DeepEqual(got, gw) {
			t.Fatalf("Load(%s v1) = %+v, the gateway's = %+v", name, got, gw)
		}
		latest, err := Load(ctx, st, "demo", core.PromptRef{Name: name, Label: core.LatestLabel})
		if err != nil || latest.Version != 1 || !reflect.DeepEqual(latest.Variables, want) {
			t.Fatalf("Load(%s@latest) = %+v, %v", name, latest, err)
		}
	}

	// Variables reads each prompt at its newest version: close and footer get agent from sign v1, and only sign
	// itself, at its draft v2, lists team.
	vars, errs, err := Variables(ctx, st, "demo", VariablesFilter{})
	if err != nil {
		t.Fatal(err)
	}
	if len(errs) != 0 {
		t.Fatalf("errors: %+v", errs)
	}
	byName := map[string][]string{}
	for _, v := range vars {
		for _, in := range v.Prompts {
			byName[v.Name] = append(byName[v.Name], fmt.Sprintf("%s v%d", in.Prompt, in.Version))
		}
	}
	if got := strings.Join(byName["agent"], ","); got != "support/close v1,support/footer v1,support/sign v2" {
		t.Fatalf("agent is used by %s", got)
	}
	if got := strings.Join(byName["team"], ","); got != "support/sign v2" {
		t.Fatalf("team is used by %s", got)
	}
}

// An older version on the way: support/footer v1, at production behind a draft v2, includes support/close@latest,
// close's newest (held), which includes support/sign at production behind a draft. Load of footer v1, by version
// and by label, and Variables at production read every version on the way and agree with the gateway.
func TestIncludeThroughAnOlderVersion(t *testing.T) {
	st := demoStore(t)
	write(t, st,
		putObj(core.KindPrompt, "support/sign", `{"type":"text","text":"Thanks, {{agent}}.","variables":[{"name":"agent","description":"Who signs"}]}`),
		labels("support/sign", `{"production":1}`),
		text("support/sign", "Thanks, {{agent}} from {{team}}."), // v2, a draft
		text("support/close", "Bye. {{> support/sign}}"),
		text("support/footer", "-- {{> support/close@latest}}"),
		labels("support/footer", `{"production":1}`),
		text("support/footer", "-- draft"), // v2, a draft
	)
	ctx := context.Background()
	want := []core.PromptVariable{{Name: "agent", Description: "Who signs"}}
	gw := snapshot(t, st, nil).Prompt(core.PromptRef{Name: "support/footer", Label: core.DefaultPromptLabel})
	if gw == nil || gw.Version != 1 || gw.Text != "-- Bye. Thanks, {{agent}}." || !reflect.DeepEqual(gw.Variables, want) {
		t.Fatalf("the gateway's support/footer@production = %+v", gw)
	}
	for _, ref := range []core.PromptRef{{Name: "support/footer", Version: 1}, {Name: "support/footer", Label: core.DefaultPromptLabel}} {
		got, err := Load(ctx, st, "demo", ref)
		if err != nil {
			t.Fatalf("Load(%+v): %v", ref, err)
		}
		if got.Version != 1 || got.Text != gw.Text || got.Hash != gw.Hash || !reflect.DeepEqual(got.Variables, want) ||
			!reflect.DeepEqual(got.Includes, gw.Includes) {
			t.Fatalf("Load(%+v) = %+v, the gateway's = %+v", ref, got, gw)
		}
	}

	vars, errs, err := Variables(ctx, st, "demo", VariablesFilter{Label: core.DefaultPromptLabel})
	if err != nil {
		t.Fatal(err)
	}
	if len(errs) != 0 {
		t.Fatalf("errors: %+v", errs)
	}
	var got []string
	for _, v := range vars {
		for _, in := range v.Prompts {
			got = append(got, fmt.Sprintf("%s: %s v%d", v.Name, in.Prompt, in.Version))
		}
	}
	if strings.Join(got, ",") != "agent: support/footer v1,agent: support/sign v1" {
		t.Fatalf("variables at production: %v", got)
	}
}

// The gateway's snapshot reads the same versions now that a held version names its includes: each version a label
// or an include names that is not a prompt's newest, once, and it holds the same entries.
func TestSnapshotReadsTheSameVersions(t *testing.T) {
	st := demoStore(t)
	write(t, st,
		text("support/sign", "Thanks, {{agent}}."),
		text("support/sign", "Thanks, {{agent}} from {{team}}."),
		labels("support/sign", `{"production":1,"staging":2}`),
		text("support/close", "Bye. {{> support/sign}}"),
		text("support/close", "See you. {{> support/sign@latest}}"),
		labels("support/close", `{"production":1}`),
		text("support/footer", "-- {{> support/close@latest}}"),
	)
	c := &countingStore{Store: st}
	snap := snapshot(t, c, nil)
	var read []string
	for _, v := range c.versions {
		read = append(read, fmt.Sprintf("%s v%d", v.Name, v.Version))
	}
	slices.Sort(read)
	if got := strings.Join(read, ","); got != "support/close v1,support/sign v1" {
		t.Fatalf("the snapshot read %s", got)
	}
	want := "support/close@latest,support/close@production,support/close@v1,support/close@v2,support/footer@latest," +
		"support/footer@v1,support/sign@latest,support/sign@production,support/sign@staging,support/sign@v1,support/sign@v2"
	if got := strings.Join(sortedKeys(snap.Prompts), ","); got != want {
		t.Fatalf("the snapshot holds %s", got)
	}
}
