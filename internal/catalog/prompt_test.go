// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package catalog

import (
	"bytes"
	"io"
	"reflect"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
)

func TestParsePromptRef(t *testing.T) {
	for _, c := range []struct {
		in   string
		want core.PromptRef
	}{
		{"support/reply-system", core.PromptRef{Name: "support/reply-system"}},
		{"support/reply-system@production", core.PromptRef{Name: "support/reply-system", Label: "production"}},
		{"support/reply-system@v12", core.PromptRef{Name: "support/reply-system", Version: 12}},
		{"support/reply-system@latest", core.PromptRef{Name: "support/reply-system", Label: "latest"}},
		{"a@vip", core.PromptRef{Name: "a", Label: "vip"}},
	} {
		got, err := parsePromptRef(c.in)
		if err != nil || !reflect.DeepEqual(*got, c.want) {
			t.Errorf("parsePromptRef(%q) = %+v, %v; want %+v", c.in, got, err, c.want)
		}
	}
	for _, in := range []string{"", "Support/A", "a@", "a@v0", "a@v01", "a@Prod", "a@b@c", "../a"} {
		if got, err := parsePromptRef(in); err == nil {
			t.Errorf("parsePromptRef(%q) = %+v, want an error", in, got)
		}
	}
}

func TestPromptPrinters(t *testing.T) {
	for _, c := range []struct {
		name  string
		print func(w io.Writer, body []byte) error
		body  string
		want  string
	}{
		{"set created", printPromptSet, `{"object":{"name":"a/b","version":1},"change":{"id":4,"before":null}}`, "created a/b v1\n"},
		{"set now", printPromptSet, `{"object":{"name":"a/b","version":2},"change":{"id":5,"before":{"type":"text"}}}`, "a/b is now v2\n"},
		{"set unchanged", printPromptSet, `{"changed":false,"object":{"name":"a/b","version":2}}`, "a/b is unchanged (v2)\n"},
		{"set dry run", printPromptSet, `{"object":{"name":"a/b","version":3},"change":{"id":0}}`,
			"dry run: prompt a/b would be version 3; nothing was written\n"},
		{"label moved", printPromptLabel,
			`{"object":{"name":"a/b"},"change":{"id":7,"before":{"labels":{"production":1}},"after":{"labels":{"production":2}}},` +
				`"warnings":[{"name":"evals","ok":false,"message":"score fell","advisory":true}]}`,
			"a/b: production now names v2 (change 7)\nwarn: evals: score fell\n"},
		{"label unchanged", printPromptLabel, `{"changed":false,"error":{"message":"staging already names v1"},"object":{"name":"a/b"}}`,
			"a/b: staging already names v1\n"},
		{"label dry run", printPromptLabel, `{"object":{"name":"a/b"},"change":{"id":0,"after":{"labels":{"staging":3}}}}`,
			"dry run: staging of a/b would name v3; nothing was written\n"},
		{"bind", printPromptBind,
			`{"object":{"name":"support.reply","version":4},"change":{"id":9,"before":{"type":"chat"},"after":{"type":"chat","settings":{"prompt":{"name":"a/b","version":2}}}}}`,
			"operation support.reply now binds a/b@v2 (change 9)\n"},
		{"bind variant", printPromptBind,
			`{"object":{"name":"support.ab","version":4},"change":{"id":9,"before":{"variants":[{"name":"x"}]},"after":{"variants":[{"name":"x","settings":{"prompt":{"name":"a/b"}}}]}}}`,
			"operation support.ab now binds a/b@production (variant x) (change 9)\n"},
		{"unbind", printPromptBind,
			`{"object":{"name":"support.reply","version":5},"change":{"id":10,"before":{"settings":{"prompt":{"name":"a/b"}}},"after":{"type":"chat"}}}`,
			"operation support.reply binds no prompt (change 10)\n"},
		{"list empty", printPromptList, `{"prompts":[]}`, "no prompts\n"},
		{"list", printPromptList,
			`{"prompts":[{"name":"a/b","type":"text","newest_version":2,"labels":{"staging":2,"production":1},` +
				`"bindings":[{"kind":"operation","name":"support.reply"},{"kind":"operation","name":"support.ab","variant":"x"}]},` +
				`{"name":"c","type":"chat","newest_version":1,"labels":{},"bindings":[]}]}`,
			"NAME  TYPE  NEWEST  LABELS                  BINDINGS\n" +
				"a/b   text  v2      production=1 staging=2  operation support.reply, operation support.ab/x\n" +
				"c     chat  v1      -                       -\n"},
		{"show", printPromptShow,
			`{"name":"a/b","version":1,"newest_version":2,"labels":["production"],"reason":"first","actor":"admin",` +
				`"created_at":"2026-06-01T10:00:00Z","spec":{"type":"text","text":"Hi {{name}} on {{plan}}",` +
				`"variables":[{"name":"name"},{"name":"plan","required":false,"default":"free"}]}}`,
			"a/b v1 (text), newest v2, labels: production\nwritten by admin at 2026-06-01T10:00:00Z: first\n" +
				"variables: name, plan (optional, default \"free\")\n\nHi {{name}} on {{plan}}\n"},
		{"show without a note", printPromptShow,
			`{"name":"c","version":2,"newest_version":2,"labels":[],"reason":"","actor":"x","created_at":"2026-06-01T10:00:00Z",` +
				`"spec":{"type":"text","text":"Hi"}}`,
			"c v2 (text), newest v2, labels: none\nwritten by x at 2026-06-01T10:00:00Z\nvariables: none\n\nHi\n"},
		{"show chat", printPromptShow,
			`{"name":"c","version":1,"newest_version":1,"labels":[],"reason":"r","actor":"x","created_at":"2026-06-01T10:00:00Z",` +
				`"spec":{"type":"chat","messages":[{"role":"system","content":"Be brief."},{"placeholder":"history"}]}}`,
			"c v1 (chat), newest v1, labels: none\nwritten by x at 2026-06-01T10:00:00Z: r\nvariables: none\n\n" +
				"[system] Be brief.\n[placeholder: history]\n"},
		// A stored template cannot drive the terminal: escape codes, a bell, a lone carriage return and a bidi override
		// print as U+FFFD. A tab and a \r\n line end stay readable.
		{"show escapes", printPromptShow,
			`{"name":"a","version":1,"newest_version":1,"labels":[],"reason":"r","actor":"x","created_at":"2026-06-01T10:00:00Z",` +
				`"spec":{"type":"text","text":"Hi\u001b[2K\u001b]0;pwned\u0007 x\ry \u202eevil\r\n\tdone\r\n"}}`,
			"a v1 (text), newest v1, labels: none\nwritten by x at 2026-06-01T10:00:00Z: r\nvariables: none\n\n" +
				"Hi\ufffd[2K\ufffd]0;pwned\ufffd x\ufffdy \ufffdevil\n\tdone\n"},
		{"show chat escapes", printPromptShow,
			`{"name":"c","version":1,"newest_version":1,"labels":[],"reason":"r","actor":"x","created_at":"2026-06-01T10:00:00Z",` +
				`"spec":{"type":"chat","messages":[{"role":"user","content":"Hi\u001b[31m red"}]}}`,
			"c v1 (chat), newest v1, labels: none\nwritten by x at 2026-06-01T10:00:00Z: r\nvariables: none\n\n" +
				"[user] Hi\ufffd[31m red\n"},
	} {
		var buf bytes.Buffer
		if err := c.print(&buf, []byte(c.body)); err != nil || buf.String() != c.want {
			t.Errorf("%s: printed %q, %v; want %q", c.name, buf.String(), err, c.want)
		}
	}
}

// TestPromptSetFile: prompt set --file reads a .txt file byte for byte, as prompt push does, even when it starts
// with a --- line. A file of another name, standard input and the MCP server's content are read for front matter.
func TestPromptSetFile(t *testing.T) {
	c, _, _ := Find([]string{"prompt", "set"})
	const data = "---\n---\nHi {{name}}\n"
	spec := func(file string) (any, error) {
		v := Values{"name": "a", "file": data}
		if file != "" {
			v.SetFileName("file", file)
		}
		req, err := c.Prepare(v)
		if err != nil {
			return nil, err
		}
		return req.Body.(map[string]any)["spec"], nil
	}
	if got, err := spec("defaults/a.txt"); err != nil || !reflect.DeepEqual(got, core.PromptSpec{Type: "text", Text: data}) {
		t.Errorf("a .txt file: spec %#v, %v; want the text byte for byte", got, err)
	}
	for _, file := range []string{"", "a.prompt.md"} {
		if got, err := spec(file); err != nil || !reflect.DeepEqual(got, core.PromptSpec{Type: "text", Text: "Hi {{name}}\n"}) {
			t.Errorf("file name %q: spec %#v, %v; want the body after the front matter", file, got, err)
		}
	}
	// A parse error names the file.
	v := Values{"name": "a", "file": "---\nname: a\n"}
	v.SetFileName("file", "a.prompt.md")
	if _, err := c.Prepare(v); err == nil ||
		err.Error() != "a.prompt.md: front matter: no closing --- line" {
		t.Errorf("unclosed front matter: %v", err)
	}
}
