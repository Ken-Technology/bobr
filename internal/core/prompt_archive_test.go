// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package core

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestValidateArchivedPrompt(t *testing.T) {
	for i, c := range []struct {
		spec PromptSpec
		want string
	}{
		{PromptSpec{Type: "text", Text: "Hi {{name"}, ""}, // an unparsed template is kept as written
		{PromptSpec{Type: "chat", Messages: []PromptMessage{{Role: RoleSystem, Content: "Be brief."}, {Role: RoleUser, Content: "{{q}}"}}}, ""},
		{PromptSpec{Type: "html", Text: "x"}, `type must be "text" or "chat", not "html"`},
		{PromptSpec{Type: "text", Messages: []PromptMessage{{Role: RoleUser}}}, "a text prompt has text, not messages"},
		{PromptSpec{Type: "chat"}, "a chat prompt has 1 to 100 messages"},
		{PromptSpec{Type: "chat", Messages: []PromptMessage{{Placeholder: "history"}}}, "messages[0]: role must be system, user or assistant"},
		{PromptSpec{Type: "text", Text: strings.Repeat("x", MaxPromptTemplateBytes+1)}, "text is over 262144 bytes"},
		{PromptSpec{Type: "text", Text: "x", Description: "kept", Tags: []string{}, Config: json.RawMessage("null")}, ""},
		{PromptSpec{Type: "text", Text: "x", Variables: []PromptVariable{{Name: "q"}}}, "variables are not kept in the archive"},
		{PromptSpec{Type: "text", Text: "x", Examples: []PromptExample{{}}}, "examples are not kept in the archive"},
		{PromptSpec{Type: "text", Text: "x", Tags: []string{"t"}}, "tags are not kept in the archive"},
		{PromptSpec{Type: "text", Text: "x", Config: json.RawMessage(`{"a":"\ud800"}`)}, "config is not kept in the archive"},
	} {
		got := ""
		if err := ValidateArchivedPrompt(c.spec); err != nil {
			got = err.Error()
		}
		if got != c.want {
			t.Errorf("case %d: %q, want %q", i, got, c.want)
		}
	}
}
