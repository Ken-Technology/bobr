// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package prompts

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"reflect"
	"strings"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
)

const replyText = "You answer for {{product}}. The customer is {{customer_name}}.\n"

// replyResolved is a chat call's config bound to text prompt support/reply-system v1, whose two variables are
// required, with v2 the newest version in the snapshot.
func replyResolved() *core.Resolved {
	return &core.Resolved{
		Operation: "support.reply", Type: core.TypeChat,
		Settings:     core.Settings{Prompt: &core.PromptRef{Name: "support/reply-system", Label: "production"}},
		Prompt:       textPrompt("support/reply-system", replyText, []core.PromptVariable{{Name: "customer_name"}, {Name: "product"}}),
		PromptLatest: map[string]int64{"support/reply-system": 2},
	}
}

// unbound is a chat call's config that binds no prompt, with the same snapshot.
func unbound() *core.Resolved {
	r := replyResolved()
	r.Settings.Prompt, r.Prompt = nil, nil
	return r
}

func userTurn(s string) []core.Message {
	return []core.Message{{Role: core.RoleUser, Content: []core.ContentPart{{Type: core.PartText, Text: s}}}}
}

func raw(s string) json.RawMessage { return json.RawMessage(s) }

// fill runs the filler on a copy of caller, as the pipeline does, and returns the copy.
func fill(t *testing.T, ctx context.Context, r *core.Resolved, caller *core.Request, reported string) (*core.Request, core.PromptUse, error) {
	t.Helper()
	req := *caller
	use, err := Filler{}.Fill(ctx, r, &req, reported)
	return &req, use, err
}

func TestFillText(t *testing.T) {
	callerSystem := make([]core.ContentPart, 1, 4) // room to grow, so a write in place would show
	callerSystem[0] = core.ContentPart{Type: core.PartText, Text: "Be brief."}
	callerExtra := map[string]json.RawMessage{"user": raw(`"u1"`)}
	caller := &core.Request{System: callerSystem, Messages: userTurn("Where is my order?"), Extra: callerExtra,
		Variables: map[string]string{"customer_name": "Ana", "product": "Widget"}}

	req, use, err := fill(t, context.Background(), replyResolved(), caller, "")
	if err != nil {
		t.Fatal(err)
	}
	want := []core.ContentPart{
		{Type: core.PartText, Text: "You answer for Widget. The customer is Ana.\n"},
		{Type: core.PartText, Text: "Be brief."},
	}
	if !reflect.DeepEqual(req.System, want) {
		t.Fatalf("System = %+v, want %+v", req.System, want)
	}
	if !reflect.DeepEqual(callerSystem[:cap(callerSystem)], append([]core.ContentPart{{Type: core.PartText, Text: "Be brief."}}, make([]core.ContentPart, 3)...)) ||
		len(caller.System) != 1 {
		t.Fatalf("the caller's system parts changed: %+v", callerSystem[:cap(callerSystem)])
	}
	if !maps.EqualFunc(callerExtra, map[string]json.RawMessage{"user": raw(`"u1"`)}, func(a, b json.RawMessage) bool { return string(a) == string(b) }) ||
		string(req.Extra["user"]) != `"u1"` || len(req.Extra) != 1 {
		t.Fatalf("Extra: the caller's %v, the request's %v", callerExtra, req.Extra)
	}
	if !maps.Equal(req.Variables, map[string]string{"customer_name": "Ana", "product": "Widget"}) {
		t.Fatalf("Variables = %v", req.Variables)
	}
	if use != (core.PromptUse{Name: "support/reply-system", Version: 1}) {
		t.Fatalf("use = %+v", use)
	}
	if len(req.Messages) != 1 || req.Messages[0].Role != core.RoleUser {
		t.Fatalf("Messages = %+v", req.Messages)
	}
}

func TestFillVariableSources(t *testing.T) {
	ctx := context.Background()
	rendered := func(t *testing.T, req *core.Request) string {
		t.Helper()
		if len(req.System) != 1 || req.System[0].Type != core.PartText {
			t.Fatalf("System = %+v", req.System)
		}
		return req.System[0].Text
	}

	// From the request's own variables.
	req, _, err := fill(t, ctx, replyResolved(), &core.Request{Messages: userTurn("Hi"),
		Variables: map[string]string{"customer_name": "Ana", "product": "Widget"}}, "")
	if err != nil || rendered(t, req) != "You answer for Widget. The customer is Ana.\n" {
		t.Fatalf("from Variables: %v, %+v", err, req.System)
	}

	// From bobr_variables in Extra, with a number and a boolean: the key leaves the request, not the caller's map.
	callerExtra := map[string]json.RawMessage{"user": raw(`"u1"`), varsKey: raw(`{"customer_name": true, "product": 3}`)}
	req, use, err := fill(t, ctx, replyResolved(), &core.Request{Messages: userTurn("Hi"), Extra: callerExtra}, "")
	if err != nil || rendered(t, req) != "You answer for 3. The customer is true.\n" || use.Version != 1 {
		t.Fatalf("from bobr_variables: %v, %+v, %+v", err, req.System, use)
	}
	if _, ok := req.Extra[varsKey]; ok || string(req.Extra["user"]) != `"u1"` {
		t.Fatalf("the request's Extra = %v", req.Extra)
	}
	if _, ok := callerExtra[varsKey]; !ok || len(callerExtra) != 2 {
		t.Fatalf("the caller's Extra = %v", callerExtra)
	}
	if !maps.Equal(req.Variables, map[string]string{"customer_name": "true", "product": "3"}) {
		t.Fatalf("Variables = %v", req.Variables)
	}

	// bobr_variables alone in Extra leaves no Extra at all.
	req, _, err = fill(t, ctx, replyResolved(), &core.Request{Messages: userTurn("Hi"),
		Extra: map[string]json.RawMessage{varsKey: raw(`{"customer_name":"Ana","product":"Widget"}`)}}, "")
	if err != nil || req.Extra != nil {
		t.Fatalf("Extra = %v, err %v", req.Extra, err)
	}

	// bobr_variables null counts as not sent.
	req, _, err = fill(t, ctx, replyResolved(), &core.Request{Messages: userTurn("Hi"),
		Variables: map[string]string{"customer_name": "Ana", "product": "Widget"},
		Extra:     map[string]json.RawMessage{varsKey: raw(`null`)}}, "")
	if err != nil || rendered(t, req) != "You answer for Widget. The customer is Ana.\n" || req.Extra != nil {
		t.Fatalf("bobr_variables null: %v, %+v, %v", err, req.System, req.Extra)
	}

	// Both set.
	_, use, err = fill(t, ctx, replyResolved(), &core.Request{Messages: userTurn("Hi"),
		Variables: map[string]string{"customer_name": "Ana"},
		Extra:     map[string]json.RawMessage{varsKey: raw(`{"product":"Widget"}`)}}, "")
	if !errors.Is(err, core.ErrInvalid) || !strings.Contains(err.Error(), "variables are set twice") || use != (core.PromptUse{}) {
		t.Fatalf("both set: %v, %+v", err, use)
	}

	// Not an object.
	_, use, err = fill(t, ctx, replyResolved(), &core.Request{Messages: userTurn("Hi"),
		Extra: map[string]json.RawMessage{varsKey: raw(`["Ana"]`)}}, "")
	if !errors.Is(err, core.ErrInvalid) || !strings.Contains(err.Error(), "support/reply-system v1") || use.Version != 1 {
		t.Fatalf("not an object: %v, %+v", err, use)
	}

	// No prompt bound: bobr_variables still never reaches the vendor, dropped unparsed.
	callerExtra = map[string]json.RawMessage{varsKey: raw(`{"x":["not","a","value"]}`), "user": raw(`"u1"`)}
	req, use, err = fill(t, ctx, unbound(), &core.Request{Messages: userTurn("Hi"), Extra: callerExtra}, "")
	if err != nil || use != (core.PromptUse{}) || len(req.System) != 0 || req.Variables != nil {
		t.Fatalf("no prompt: %v, %+v, %+v, %v", err, use, req.System, req.Variables)
	}
	if _, ok := req.Extra[varsKey]; ok || len(req.Extra) != 1 || len(callerExtra) != 2 {
		t.Fatalf("no prompt: Extra %v, the caller's %v", req.Extra, callerExtra)
	}

	// No prompt bound: Variables stay as sent.
	req, _, err = fill(t, ctx, unbound(), &core.Request{Messages: userTurn("Hi"), Variables: map[string]string{"a": "b"}}, "")
	if err != nil || !maps.Equal(req.Variables, map[string]string{"a": "b"}) || len(req.System) != 0 {
		t.Fatalf("no prompt: %v, Variables %v", err, req.Variables)
	}
}

func TestFillMissingAndBad(t *testing.T) {
	ctx := context.Background()
	reply := core.PromptUse{Name: "support/reply-system", Version: 1}

	_, use, err := fill(t, ctx, replyResolved(), &core.Request{Messages: userTurn("Hi"),
		Variables: map[string]string{"customer_name": "Ana"}}, "")
	if !errors.Is(err, core.ErrInvalid) || err.Error() != "support/reply-system v1 needs variable product" || use != reply {
		t.Fatalf("without product: %v, %+v", err, use)
	}

	_, use, err = fill(t, ctx, replyResolved(), &core.Request{Messages: userTurn("Hi")}, "")
	if !errors.Is(err, core.ErrInvalid) || err.Error() != "support/reply-system v1 needs variables customer_name, product" || use != reply {
		t.Fatalf("without both: %v, %+v", err, use)
	}

	req, use, err := fill(t, ctx, replyResolved(), &core.Request{Messages: userTurn("Hi"),
		Extra: map[string]json.RawMessage{varsKey: raw(`{"customer_name":"Ana","product":{"name":"Widget"}}`)}}, "")
	if !errors.Is(err, core.ErrInvalid) || !strings.Contains(err.Error(), "support/reply-system v1") ||
		!strings.Contains(err.Error(), "product") || use != reply {
		t.Fatalf("product an object: %v, %+v", err, use)
	}
	if strings.Contains(err.Error(), "Widget") || strings.Contains(err.Error(), "Ana") {
		t.Fatalf("the refusal holds a value: %v", err)
	}
	if _, ok := req.Extra[varsKey]; ok {
		t.Fatalf("bobr_variables kept after a refusal: %v", req.Extra)
	}
}

func TestFillNotHeld(t *testing.T) {
	r := replyResolved()
	r.Prompt = nil
	_, use, err := fill(t, context.Background(), r, &core.Request{Messages: userTurn("Hi"),
		Variables: map[string]string{"customer_name": "Ana", "product": "Widget"}}, "support/reply-system@1")
	if !errors.Is(err, core.ErrNotFound) || !strings.Contains(err.Error(), "support/reply-system@production") ||
		!strings.Contains(err.Error(), "support.reply") || use != (core.PromptUse{}) {
		t.Fatalf("%v, %+v", err, use)
	}

	// Bound by the call's own settings (an eval run's or a climb's): the refusal names them, not the operation.
	r.Settings.Prompt, r.PromptFromOverride = &core.PromptRef{Name: "support/reply-system", Version: 1}, true
	_, use, err = fill(t, context.Background(), r, &core.Request{Messages: userTurn("Hi")}, "")
	if !errors.Is(err, core.ErrNotFound) || use != (core.PromptUse{}) ||
		!strings.HasPrefix(err.Error(), "the call's settings bind prompt support/reply-system@v1, which this server cannot serve") ||
		strings.Contains(err.Error(), "support.reply") {
		t.Fatalf("bound by the call's settings: %v, %+v", err, use)
	}
}

func TestFillReported(t *testing.T) {
	for _, c := range []struct {
		reported string
		want     core.PromptUse
	}{
		{"support/reply-system@2", core.PromptUse{Name: "support/reply-system", Version: 2}},
		{"support/reply-system@1", core.PromptUse{Name: "support/reply-system", Version: 1}},
		{"support/reply-system@3", core.PromptUse{}}, // above the newest
		{"support/reply-system@0", core.PromptUse{}},
		{"support/reply-system@-1", core.PromptUse{}},
		{"support/reply-system@+1", core.PromptUse{}},
		{"support/reply-system@v1", core.PromptUse{}},
		{"other@1", core.PromptUse{}},
		{"support/reply-system", core.PromptUse{}},
		{"support/reply-system@x", core.PromptUse{}},
		{"support/reply-system@", core.PromptUse{}},
		{"@1", core.PromptUse{}},
		{"support/reply-system@99999999999999999999", core.PromptUse{}},
		{"", core.PromptUse{}},
	} {
		req, use, err := fill(t, context.Background(), unbound(), &core.Request{Messages: userTurn("Hi")}, c.reported)
		if err != nil || use != c.want || len(req.System) != 0 {
			t.Fatalf("reported %q: %+v, %v, want %+v", c.reported, use, err, c.want)
		}
	}

	// A bound prompt wins over the header.
	_, use, err := fill(t, context.Background(), replyResolved(), &core.Request{Messages: userTurn("Hi"),
		Variables: map[string]string{"customer_name": "Ana", "product": "Widget"}}, "support/reply-system@2")
	if err != nil || use != (core.PromptUse{Name: "support/reply-system", Version: 1}) {
		t.Fatalf("bound and reported: %+v, %v", use, err)
	}
}

func TestFillDraft(t *testing.T) {
	draft := buildResolved("support/x", 0, core.PromptSpec{Type: "text", Text: "Draft for {{plan}}."}, "Draft for {{plan}}.", nil, nil)
	ctx := WithDraft(context.Background(), draft)
	if draftFrom(ctx) != draft || draftFrom(context.Background()) != nil {
		t.Fatal("draftFrom does not give back what WithDraft stored")
	}

	req, use, err := fill(t, ctx, replyResolved(), &core.Request{Messages: userTurn("Hi"),
		Variables: map[string]string{"plan": "pro"}}, "")
	if err != nil || use != (core.PromptUse{Name: "support/x", Version: 0}) {
		t.Fatalf("%+v, %v", use, err)
	}
	if len(req.System) != 1 || req.System[0].Text != "Draft for pro." {
		t.Fatalf("System = %+v", req.System)
	}

	// A draft fills an operation that binds nothing too.
	if _, use, err = fill(t, ctx, unbound(), &core.Request{Messages: userTurn("Hi"),
		Variables: map[string]string{"plan": "pro"}}, ""); err != nil || use.Name != "support/x" {
		t.Fatalf("unbound: %+v, %v", use, err)
	}

	_, use, err = fill(t, ctx, replyResolved(), &core.Request{Messages: userTurn("Hi")}, "")
	if !errors.Is(err, core.ErrInvalid) || err.Error() != "support/x (draft) needs variable plan" || use.Name != "support/x" {
		t.Fatalf("missing: %v, %+v", err, use)
	}
}

func TestFillChat(t *testing.T) {
	r := replyResolved()
	spec := core.PromptSpec{Type: "chat", Messages: []core.PromptMessage{
		{Role: core.RoleSystem, Content: "You answer for {{product}}."},
		{Placeholder: "messages"},
		{Role: core.RoleAssistant, Content: "Reply to {{customer_name}}:"},
	}}
	r.Prompt = buildResolved("support/reply-chat", 1, spec, "", spec.Messages, nil)
	chatUse := core.PromptUse{Name: "support/reply-chat", Version: 1}

	req, use, err := fill(t, context.Background(), r, &core.Request{System: []core.ContentPart{{Type: core.PartText, Text: "Be brief."}},
		Messages: userTurn("Hi"), Variables: map[string]string{"product": "Widget", "customer_name": "Ana"}}, "")
	if err != nil || use != chatUse {
		t.Fatalf("%v, %+v", err, use)
	}
	wantSystem := []core.ContentPart{{Type: core.PartText, Text: "You answer for Widget."}, {Type: core.PartText, Text: "Be brief."}}
	wantMessages := append(userTurn("Hi"), core.Message{Role: core.RoleAssistant, Content: []core.ContentPart{{Type: core.PartText, Text: "Reply to Ana:"}}})
	if !reflect.DeepEqual(req.System, wantSystem) || !reflect.DeepEqual(req.Messages, wantMessages) {
		t.Fatalf("System %+v, Messages %+v", req.System, req.Messages)
	}

	// A required variable used only in a later message is still refused, by name.
	_, use, err = fill(t, context.Background(), r, &core.Request{Messages: userTurn("Hi"),
		Variables: map[string]string{"product": "Widget"}}, "")
	if !errors.Is(err, core.ErrInvalid) || err.Error() != "support/reply-chat v1 needs variable customer_name" || use != chatUse {
		t.Fatalf("missing: %v, %+v", err, use)
	}
}

func TestFillNotChat(t *testing.T) {
	r := replyResolved()
	r.Prompt = nil // a binding the snapshot does not hold is no matter for a call that is not a chat
	use, err := Filler{}.Fill(context.Background(), r, nil, "support/reply-system@1")
	if err != nil || use != (core.PromptUse{}) {
		t.Fatalf("%+v, %v", use, err)
	}
}
