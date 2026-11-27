// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package promptfile

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
)

// stepOneFile is the file of acceptance step 1.
const stepOneFile = `---
name: support/reply-system
variables:
  - name: customer_name
  - name: product
examples:
  - name: basic
    variables: {customer_name: Ana, product: Widget}
---
You answer for {{product}}. The customer is {{customer_name}}.
`

func TestParseText(t *testing.T) {
	data := "---\nHi {{name}}\r\n"
	f, err := Parse("a.txt", []byte(data))
	if err != nil {
		t.Fatal(err)
	}
	want := File{Spec: core.PromptSpec{Type: "text", Text: data}}
	if !reflect.DeepEqual(f, want) {
		t.Fatalf("Parse(a.txt) = %#v, want %#v", f, want)
	}

	if _, err := Parse("a.txt", []byte("Hi \xff there")); err == nil || err.Error() != "a.txt: is not UTF-8 text" {
		t.Fatalf("invalid UTF-8: err = %v", err)
	}
	if _, err := Parse("", []byte("\xff")); err == nil || err.Error() != "the file: is not UTF-8 text" {
		t.Fatalf("invalid UTF-8 with no path: err = %v", err)
	}
}

func TestParsePromptFile(t *testing.T) {
	f, err := Parse("reply-system.prompt.md", []byte(stepOneFile))
	if err != nil {
		t.Fatal(err)
	}
	want := File{Name: "support/reply-system", Spec: core.PromptSpec{
		Type:      "text",
		Text:      "You answer for {{product}}. The customer is {{customer_name}}.\n",
		Variables: []core.PromptVariable{{Name: "customer_name"}, {Name: "product"}},
		Examples:  []core.PromptExample{{Name: "basic", Variables: map[string]string{"customer_name": "Ana", "product": "Widget"}}},
	}}
	if !reflect.DeepEqual(f, want) {
		t.Fatalf("Parse(step 1) =\n%#v\nwant\n%#v", f, want)
	}

	f, err = Parse("a.prompt.md", []byte("---\nversion: 3\nlabels: [staging]\nexamples:\n  - name: e\n    variables: {a: 3, b: true}\n---\nHi\n"))
	if err != nil {
		t.Fatal(err)
	}
	if f.Version != 3 || !reflect.DeepEqual(f.Labels, []string{"staging"}) || f.Name != "" {
		t.Fatalf("version and labels: %#v", f)
	}
	if got := f.Spec.Examples[0].Variables; got["a"] != "3" || got["b"] != "true" {
		t.Fatalf("example variables = %#v, want \"3\" and \"true\"", got)
	}

	f, err = Parse("a.prompt.md", []byte("---\nconfig:\n  model: {name: x, size: 2}\n  since: 2026-06-01\n---\nHi\n"))
	if err != nil {
		t.Fatal(err)
	}
	if string(f.Spec.Config) != `{"model":{"name":"x","size":2},"since":"2026-06-01"}` {
		t.Fatalf("config = %s", f.Spec.Config)
	}

	for _, c := range []struct{ data, want string }{
		{"---\nname: a\nlables: [x]\n---\nHi\n", "lables"},
		{"---\nname: a\nHi\n", "a.prompt.md: front matter: no closing --- line"},
		{"---\ntype: image\n---\nHi\n", "a.prompt.md: type: must be text or chat"},
		{"---\nconfig: {1: x}\n---\nHi\n", "config has the key 1, which is not a string"},
	} {
		_, err := Parse("a.prompt.md", []byte(c.data))
		if err == nil || !strings.Contains(err.Error(), c.want) || !strings.HasPrefix(err.Error(), "a.prompt.md: ") {
			t.Errorf("Parse(%q): err = %v, want one naming %q", c.data, err, c.want)
		}
	}
}

func TestParseDetectsFrontMatter(t *testing.T) {
	f, err := Parse("", []byte("---\nname: a/b\n---\nHi\n"))
	if err != nil || f.Name != "a/b" || f.Spec.Text != "Hi\n" {
		t.Fatalf("front matter with no path: %#v, %v", f, err)
	}
	f, err = Parse("", []byte("\xef\xbb\xbf---\r\nname: a/b\r\n---\r\nHi\r\n"))
	if err != nil || f.Name != "a/b" || f.Spec.Text != "Hi\r\n" {
		t.Fatalf("front matter after a byte order mark, with CRLF: %#v, %v", f, err)
	}
	for _, data := range []string{"Hi {{name}}\n---\nname: a\n---\n", " ---\nname: a\n---\n", "----\nx\n---\n", "---"} {
		f, err := Parse("", []byte(data))
		if err != nil || !reflect.DeepEqual(f, File{Spec: core.PromptSpec{Type: "text", Text: data}}) {
			t.Errorf("Parse(%q) = %#v, %v; want a text prompt byte for byte", data, f, err)
		}
	}
}

func TestFormatRoundTrip(t *testing.T) {
	no := false
	full := File{
		Name:    "support/reply-system",
		Version: 4,
		Labels:  []string{"staging", "canary"},
		Spec: core.PromptSpec{
			Type: "text",
			Text: "You answer for {{product}}.\n\nThe plan is {{plan}}.",
			Variables: []core.PromptVariable{
				{Name: "product", Description: "what we sell"},
				{Name: "plan", Required: &no, Default: "3"},
			},
			Examples: []core.PromptExample{
				{Name: "basic", Variables: map[string]string{"product": "Widget", "plan": "true"}},
				{Name: "second", Variables: map[string]string{"product": "3"}},
			},
			Description: "The reply system prompt.\nTwo lines.",
			Tags:        []string{"support", "v2"},
			Config:      json.RawMessage(`{"model":{"temperature":0.5},"retries":3,"stop":["---"]}`),
		},
	}
	starts := full
	starts.Spec.Text = "---\nnot front matter\n---\n"
	bare := File{Spec: core.PromptSpec{Type: "text", Text: "Hi {{name}}"}}

	for _, f := range []File{full, starts, bare} {
		data, err := Format(f)
		if err != nil {
			t.Fatal(err)
		}
		got, err := Parse(".prompt.md", data)
		if err != nil {
			t.Fatalf("Parse(Format(f)): %v\n%s", err, data)
		}
		if !reflect.DeepEqual(got, f) {
			t.Errorf("round trip:\n%#v\nwant\n%#v\nfile:\n%s", got, f, data)
		}
	}

	data, err := Format(full)
	if err != nil {
		t.Fatal(err)
	}
	s := string(data)
	if !strings.HasPrefix(s, "---\nname: support/reply-system\n") || strings.Index(s, "name:") > strings.Index(s, "variables:") {
		t.Errorf("Format does not write name first, before variables:\n%s", s)
	}
	if strings.Contains(s, "type:") {
		t.Errorf("Format writes type for a text prompt:\n%s", s)
	}
	if !strings.HasSuffix(s, "---\n"+full.Spec.Text) {
		t.Errorf("Format does not end with the text as it is:\n%s", s)
	}
	if data, err := Format(bare); err != nil || string(data) != "---\n---\nHi {{name}}" {
		t.Errorf("Format(bare) = %q, %v", data, err)
	}
}

func TestChatFileRoundTrip(t *testing.T) {
	data := "---\nname: support/triage\ntype: chat\n---\n" + triageBody
	f, err := Parse("t.prompt.md", []byte(data))
	if err != nil {
		t.Fatal(err)
	}
	want := File{Name: "support/triage", Spec: core.PromptSpec{Type: "chat", Messages: triageMessages}}
	if !reflect.DeepEqual(f, want) {
		t.Fatalf("Parse(triage) =\n%#v\nwant\n%#v", f, want)
	}
	out, err := Format(f)
	if err != nil {
		t.Fatal(err)
	}
	if string(out) != data {
		t.Errorf("Format(Parse(triage)) =\n%s\nwant\n%s", out, data)
	}
	back, err := Parse("t.prompt.md", out)
	if err != nil || !reflect.DeepEqual(back, f) {
		t.Errorf("Parse(Format(f)) = %#v, %v; want %#v", back, err, f)
	}

	// A chat body's error names the file; a list Format cannot write is refused.
	if _, err := Parse("t.prompt.md", []byte("---\ntype: chat\n---\nHello\n")); err == nil ||
		!strings.HasPrefix(err.Error(), "t.prompt.md: a chat prompt file starts with a section line") {
		t.Errorf("Parse of a chat file with text first: err = %v", err)
	}
	// A line error counts the lines of the file, front matter included: the bad line is the file's eighth.
	for _, data := range []string{
		"---\nname: a\ntype: chat\n---\n## user\nHi\n\n## placeholder: two words\n",
		"\xef\xbb\xbf---\r\nname: a\r\ntype: chat\r\n---\r\n## user\r\nHi\r\n\r\n## placeholder: two words\r\n",
	} {
		if _, err := Parse("t.prompt.md", []byte(data)); err == nil ||
			err.Error() != "t.prompt.md: line 8: two words is not a placeholder name: letters, digits and _" {
			t.Errorf("Parse(%q): err = %v, want line 8", data, err)
		}
	}
	if _, err := Parse("t.prompt.md", []byte("---\ntype: chat\n---\n## placeholder: x y\n")); err == nil ||
		!strings.HasPrefix(err.Error(), "t.prompt.md: line 4: ") {
		t.Errorf("Parse of a bad first line: err = %v, want line 4", err)
	}
	bad := File{Spec: core.PromptSpec{Type: "chat", Messages: []core.PromptMessage{{Role: core.RoleUser, Content: "Hi\r\n"}}}}
	if _, err := Format(bad); err == nil || err.Error() != "message 1 holds a carriage return, which a prompt file does not keep" {
		t.Errorf("Format of a carriage return: err = %v", err)
	}
}
