// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package prompts

import (
	"context"
	"reflect"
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
