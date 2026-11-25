// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package prompts

import (
	"reflect"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
)

// chatPrompt is a chat prompt of messages as the snapshot would serve it, version 1, with declared variables
// (none: inferred, all required).
func chatPrompt(messages []core.PromptMessage, declared []core.PromptVariable) *core.ResolvedPrompt {
	spec := core.PromptSpec{Type: "chat", Messages: messages, Variables: declared}
	return buildResolved("support/triage", 1, spec, "", spec.Messages, nil)
}

func textPart(s string) core.ContentPart { return core.ContentPart{Type: core.PartText, Text: s} }

func turn(role core.Role, s string) core.Message {
	return core.Message{Role: role, Content: []core.ContentPart{textPart(s)}}
}

// triageMessages are the messages of acceptance step 11.
var triageMessages = []core.PromptMessage{
	{Role: core.RoleSystem, Content: "Sort the ticket for {{product}}."},
	{Placeholder: "messages"},
	{Role: core.RoleAssistant, Content: "Category:"},
}

// renderOn runs renderChat on a request with system and messages, and returns it.
func renderOn(t *testing.T, p *core.ResolvedPrompt, vars map[string]string, system []core.ContentPart, messages []core.Message) *core.Request {
	t.Helper()
	req := &core.Request{System: system, Messages: messages}
	if err := renderChat(p, vars, req); err != nil {
		t.Fatal(err)
	}
	return req
}

func wantRender(t *testing.T, req *core.Request, system []core.ContentPart, messages []core.Message) {
	t.Helper()
	if !reflect.DeepEqual(req.System, system) {
		t.Errorf("System = %+v, want %+v", req.System, system)
	}
	if !reflect.DeepEqual(req.Messages, messages) {
		t.Errorf("Messages = %+v, want %+v", req.Messages, messages)
	}
}

func TestRenderChatOrder(t *testing.T) {
	req := renderOn(t, chatPrompt(triageMessages, nil), map[string]string{"product": "Widget"},
		[]core.ContentPart{textPart("Be short.")},
		[]core.Message{turn(core.RoleUser, "Order 1 is late"), turn(core.RoleUser, "And order 2")})
	wantRender(t, req,
		[]core.ContentPart{textPart("Sort the ticket for Widget."), textPart("Be short.")},
		[]core.Message{turn(core.RoleUser, "Order 1 is late"), turn(core.RoleUser, "And order 2"), turn(core.RoleAssistant, "Category:")})
}

func TestRenderChatNoPlaceholder(t *testing.T) {
	p := chatPrompt([]core.PromptMessage{{Role: core.RoleUser, Content: "Hello {{name}}"}}, nil)
	req := renderOn(t, p, map[string]string{"name": "Ana"}, nil,
		[]core.Message{turn(core.RoleUser, "One"), turn(core.RoleAssistant, "Two")})
	wantRender(t, req, nil,
		[]core.Message{turn(core.RoleUser, "Hello Ana"), turn(core.RoleUser, "One"), turn(core.RoleAssistant, "Two")})
}

func TestRenderChatOtherPlaceholders(t *testing.T) {
	caller := []core.Message{turn(core.RoleUser, "One"), turn(core.RoleUser, "Two")}

	p := chatPrompt([]core.PromptMessage{
		{Role: core.RoleUser, Content: "Before"},
		{Placeholder: "history"},
		{Placeholder: "messages"},
		{Role: core.RoleAssistant, Content: "After"},
	}, nil)
	req := renderOn(t, p, nil, nil, caller)
	wantRender(t, req, nil, []core.Message{turn(core.RoleUser, "Before"), turn(core.RoleUser, "One"), turn(core.RoleUser, "Two"),
		turn(core.RoleAssistant, "After")})

	p = chatPrompt([]core.PromptMessage{
		{Role: core.RoleUser, Content: "Before"},
		{Placeholder: "history"},
		{Role: core.RoleAssistant, Content: "After"},
	}, nil)
	req = renderOn(t, p, nil, nil, caller)
	wantRender(t, req, nil, []core.Message{turn(core.RoleUser, "Before"), turn(core.RoleAssistant, "After"), turn(core.RoleUser, "One"),
		turn(core.RoleUser, "Two")})
}

func TestRenderChatSystemAnywhere(t *testing.T) {
	p := chatPrompt([]core.PromptMessage{
		{Role: core.RoleSystem, Content: "First"},
		{Role: core.RoleUser, Content: "Ask"},
		{Role: core.RoleSystem, Content: "Second"},
		{Placeholder: "messages"},
	}, nil)
	req := renderOn(t, p, nil, []core.ContentPart{textPart("Caller")}, []core.Message{turn(core.RoleUser, "Hi")})
	wantRender(t, req,
		[]core.ContentPart{textPart("First"), textPart("Second"), textPart("Caller")},
		[]core.Message{turn(core.RoleUser, "Ask"), turn(core.RoleUser, "Hi")})
}

func TestRenderChatValuesAndDefaults(t *testing.T) {
	no := false
	p := chatPrompt([]core.PromptMessage{
		{Role: core.RoleSystem, Content: "For {{customer}} on {{plan}}{{note}}."},
		{Role: core.RoleUser, Content: "{{customer}}"},
	}, []core.PromptVariable{
		{Name: "customer"},
		{Name: "plan", Required: &no, Default: "free"},
		{Name: "note", Required: &no},
	})
	req := renderOn(t, p, map[string]string{"customer": "{{plan}}"}, nil, nil)
	wantRender(t, req,
		[]core.ContentPart{textPart("For {{plan}} on free.")},
		[]core.Message{turn(core.RoleUser, "{{plan}}")})
}

func TestRenderChatLeavesCaller(t *testing.T) {
	// Room to grow in both, so a write in place would show past each length.
	system := make([]core.ContentPart, 1, 4)
	system[0] = textPart("Be short.")
	messages := make([]core.Message, 2, 8)
	messages[0], messages[1] = turn(core.RoleUser, "Order 1 is late"), turn(core.RoleUser, "And order 2")
	wantSystem := append([]core.ContentPart(nil), system[:cap(system)]...)
	wantMessages := append([]core.Message(nil), messages[:cap(messages)]...)

	caller := &core.Request{System: system, Messages: messages}
	req := *caller
	if err := renderChat(chatPrompt(triageMessages, nil), map[string]string{"product": "Widget"}, &req); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(system[:cap(system)], wantSystem) || len(caller.System) != 1 {
		t.Errorf("the caller's system parts changed: %+v", system[:cap(system)])
	}
	if !reflect.DeepEqual(messages[:cap(messages)], wantMessages) || len(caller.Messages) != 2 {
		t.Errorf("the caller's messages changed: %+v", messages[:cap(messages)])
	}
	if len(req.System) != 2 || len(req.Messages) != 3 {
		t.Errorf("the request: System %+v, Messages %+v", req.System, req.Messages)
	}
}
