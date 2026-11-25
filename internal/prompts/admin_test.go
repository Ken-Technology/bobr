// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package prompts

import (
	"context"
	"reflect"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
)

func TestBindings(t *testing.T) {
	ctx := context.Background()
	st := demoStore(t)
	write(t, st, text("a", "Hi"), text("b", "Hello"), labels("a", `{"production":1,"staging":1}`), labels("b", `{"production":1}`),
		putObj(core.KindSettings, "project", `{"defaults":{"prompt":{"name":"a"}}}`),
		putObj(core.KindGroup, "support", `{"settings":{"prompt":{"name":"b","version":1}}}`),
		putObj(core.KindOperation, "support.reply", `{"group":"support","type":"chat","settings":{"prompt":{"name":"a","label":"staging"}},`+
			`"variants":[{"name":"x","weight":50},{"name":"y","weight":50,"settings":{"prompt":{"name":"b"}}}]}`),
		putObj(core.KindOperation, "support.gone", `{"group":"support","type":"chat","settings":{"prompt":{"name":"a"}}}`),
		putObj(core.KindOperation, "support.none", `{"group":"support","type":"chat"}`),
		putObj(core.KindOverride, "t1", `{"tenant":"t1","operation":"support.none","settings":{"prompt":{"name":"a","label":"production"}}}`))
	del := putObj(core.KindOperation, "support.gone", "")
	del.Delete = true
	write(t, st, del)

	got, err := Bindings(ctx, st, "demo")
	if err != nil {
		t.Fatal(err)
	}
	want := []Binding{
		{Kind: core.KindGroup, Name: "support", Ref: core.PromptRef{Name: "b", Version: 1}},
		{Kind: core.KindOperation, Name: "support.reply", Ref: core.PromptRef{Name: "a", Label: "staging"}},
		{Kind: core.KindOperation, Name: "support.reply", Variant: "y", Ref: core.PromptRef{Name: "b"}},
		{Kind: core.KindOverride, Name: "t1", Ref: core.PromptRef{Name: "a", Label: "production"}},
		{Kind: core.KindSettings, Name: "project", Ref: core.PromptRef{Name: "a"}},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("Bindings =\n%+v\nwant\n%+v", got, want)
	}
}

func TestProtected(t *testing.T) {
	ctx := context.Background()
	st := demoStore(t)
	check := func(label string, want bool) {
		t.Helper()
		if got, err := Protected(ctx, st, "demo", label); err != nil || got != want {
			t.Errorf("Protected(%q) = %v, %v; want %v", label, got, err, want)
		}
	}
	check("production", true)
	check("staging", false)

	write(t, st, putObj(core.KindSettings, "project", `{"prompts":{"protected_labels":["staging"]}}`))
	check("production", false)
	check("staging", true)
}
