// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package promptfile

import (
	"reflect"
	"strings"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
)

// triageBody is the body of the chat file of acceptance step 11.
const triageBody = "## system\nSort the ticket for {{product}}.\n\n## placeholder: messages\n\n## assistant\nCategory:\n"

// triageMessages are the messages triageBody holds.
var triageMessages = []core.PromptMessage{
	{Role: core.RoleSystem, Content: "Sort the ticket for {{product}}."},
	{Placeholder: "messages"},
	{Role: core.RoleAssistant, Content: "Category:"},
}

func TestParseChat(t *testing.T) {
	for _, c := range []struct{ name, body string }{
		{"triage", triageBody},
		{"CRLF", strings.ReplaceAll(triageBody, "\n", "\r\n")},
		{"leading blank lines", "\n \t\n\r\n" + triageBody},
		{"no blank lines", "## system\nSort the ticket for {{product}}.\n## placeholder: messages\n## assistant\nCategory:\n"},
		{"no final line end", strings.TrimSuffix(triageBody, "\n")},
	} {
		got, err := parseChat(c.body, 1)
		if err != nil || !reflect.DeepEqual(got, triageMessages) {
			t.Errorf("%s: parseChat = %#v, %v; want %#v", c.name, got, err, triageMessages)
		}
	}

	// Lines that are not exactly a section line are content.
	got, err := parseChat("## user\n## tool\n## System\n##  user\n## user \n## placeholder:x\n", 1)
	want := []core.PromptMessage{{Role: core.RoleUser, Content: "## tool\n## System\n##  user\n## user \n## placeholder:x"}}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("content lines: %#v, %v; want %#v", got, err, want)
	}

	// A section line at the very end, with no line end.
	got, err = parseChat("## user\nHi\n\n## placeholder: messages", 1)
	want = []core.PromptMessage{{Role: core.RoleUser, Content: "Hi"}, {Placeholder: "messages"}}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("last section line with no line end: %#v, %v", got, err)
	}

	for _, c := range []struct{ name, body, want string }{
		{"text first", "Hello\n## user\nHi\n",
			"a chat prompt file starts with a section line: ## system, ## user, ## assistant or ## placeholder: <name>"},
		{"two words", "## user\nHi\n\n## placeholder: two words\n", "line 4: two words is not a placeholder name: letters, digits and _"},
		{"empty name", "## placeholder: \n", "line 1:  is not a placeholder name: letters, digits and _"},
		{"placeholder text", "## placeholder: messages\nHi\n", "placeholder messages holds text; a placeholder section is empty"},
		{"empty", "", "a chat prompt file needs at least one section"},
		{"blank", "\n  \n", "a chat prompt file needs at least one section"},
	} {
		if _, err := parseChat(c.body, 1); err == nil || err.Error() != c.want {
			t.Errorf("%s: err = %v, want %q", c.name, err, c.want)
		}
	}
}

func TestWriteChat(t *testing.T) {
	got, err := writeChat(triageMessages)
	if err != nil || got != triageBody {
		t.Fatalf("writeChat = %q, %v; want %q", got, err, triageBody)
	}
}

func TestWriteChatRoundTrip(t *testing.T) {
	var lists [][]core.PromptMessage
	for _, content := range []string{"Hi", "Hi\n", "Hi\n\n", "", "\nHi", "\n", "a\n\nb"} {
		m := core.PromptMessage{Role: core.RoleUser, Content: content}
		lists = append(lists,
			[]core.PromptMessage{m},
			[]core.PromptMessage{{Role: core.RoleSystem, Content: "First"}, m, {Role: core.RoleAssistant, Content: "Last"}},
			[]core.PromptMessage{{Role: core.RoleSystem, Content: "First"}, m},
			[]core.PromptMessage{m, {Placeholder: "messages"}},
			[]core.PromptMessage{{Placeholder: "messages"}, m},
		)
	}
	lists = append(lists,
		[]core.PromptMessage{{Placeholder: "messages"}},
		[]core.PromptMessage{{Placeholder: "history"}, {Role: core.RoleUser, Content: "Hi"}},
		triageMessages,
		[]core.PromptMessage{{Role: core.RoleUser, Content: "Hi"}, {Placeholder: "messages"}},
		[]core.PromptMessage{{Role: core.RoleUser, Content: ""}, {Role: core.RoleAssistant, Content: ""}},
		[]core.PromptMessage{{Role: core.RoleUser, Content: "## tool\n## System\n"}},
	)
	for _, m := range lists {
		body, err := writeChat(m)
		if err != nil {
			t.Errorf("writeChat(%#v): %v", m, err)
			continue
		}
		got, err := parseChat(body, 1)
		if err != nil || !reflect.DeepEqual(got, m) {
			t.Errorf("round trip of %#v:\nbody %q\ngot %#v, %v", m, body, got, err)
		}
	}
}

func TestWriteChatRefuses(t *testing.T) {
	for _, c := range []struct {
		m    []core.PromptMessage
		want string
	}{
		{[]core.PromptMessage{{Role: core.RoleSystem, Content: "Hi"}, {Role: core.RoleUser, Content: "Hi\n## user\nThere"}},
			`message 2 holds the line "## user", which a prompt file reads as a section line`},
		{[]core.PromptMessage{{Role: core.RoleUser, Content: "## placeholder: x"}},
			`message 1 holds the line "## placeholder: x", which a prompt file reads as a section line`},
		{[]core.PromptMessage{{Placeholder: "messages"}, {Role: core.RoleUser, Content: "a"}, {Role: core.RoleUser, Content: "Hi\r\nThere"}},
			"message 3 holds a carriage return, which a prompt file does not keep"},
		{[]core.PromptMessage{{Role: core.RoleUser, Content: "Hi"}, {Role: core.RoleTool, Content: "Hi"}},
			"message 2: role tool cannot be written as a section"},
		{[]core.PromptMessage{{Role: core.RoleUser, Content: "Hi\n## placeholder: two words"}},
			`message 1 holds the line "## placeholder: two words", which a prompt file reads as a section line`},
		// Lists the server never stores, which no file reads back as.
		{nil, "a chat prompt needs at least one message"},
		{[]core.PromptMessage{{Role: core.RoleUser, Content: "Hi"}, {Placeholder: "two words"}},
			"message 2: two words is not a placeholder name: letters, digits and _"},
		{[]core.PromptMessage{{Placeholder: "messages", Content: "Hi"}},
			"message 1: a placeholder has no role or content"},
	} {
		body, err := writeChat(c.m)
		if err == nil || err.Error() != c.want {
			t.Errorf("writeChat(%#v) = %q, %v; want %q", c.m, body, err, c.want)
		}
	}
}
