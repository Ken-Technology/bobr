// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package catalog

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

// sameJSON fails unless got and want are the same JSON.
func sameJSON(t *testing.T, what string, got []byte, want string) {
	t.Helper()
	var g, w any
	if err := json.Unmarshal(got, &g); err != nil {
		t.Fatalf("%s: %v: %s", what, err, got)
	}
	if err := json.Unmarshal([]byte(want), &w); err != nil {
		t.Fatalf("%s: want: %v", what, err)
	}
	if !reflect.DeepEqual(g, w) {
		t.Errorf("%s:\n got %s\nwant %s", what, got, want)
	}
}

// TestListToolAnswers checks the MCP answer of each list command whose route answers a whole object: the list the
// CLI prints, as {"<items>": [...]}, never null, not the object.
func TestListToolAnswers(t *testing.T) {
	settings := func(spec string) string {
		return `{"project":"demo","kind":"settings","name":"project","version":4,"spec":` + spec + `}`
	}
	for _, tc := range []struct {
		words      []string
		body, want string
	}{
		{[]string{"variant", "list"},
			`{"project":"demo","kind":"operation","name":"support.reply","version":3,"spec":{"group":"support","type":"chat",` +
				`"settings":{"model":"small-1"},"variants":[{"name":"default","weight":2},{"name":"big","weight":1,"settings":{"model":"big-1"}}]}}`,
			`{"variants":[{"name":"default","weight":2,"share":0.667,"model":"small-1"},` +
				`{"name":"big","weight":1,"share":0.333,"model":"big-1","settings":{"model":"big-1"}}]}`},
		{[]string{"variant", "list"},
			`{"project":"demo","kind":"operation","name":"support.reply","version":1,"spec":{"group":"support","type":"chat"}}`,
			`{"variants":[{"name":"default","weight":100,"share":1}]}`},
		{[]string{"member", "list"}, settings(`{"members":{"bo@example.com":"read","@example.com":"change"}}`),
			`{"members":[{"who":"@example.com","role":"change"},{"who":"bo@example.com","role":"read"}]}`},
		{[]string{"member", "list"}, settings(`{}`), `{"members":[]}`},
		{[]string{"channel", "list"},
			settings(`{"observability":{"health_channel":"ops","channels":{"ops":{"type":"slack","url_ref":"ops-url"},` +
				`"hook":{"type":"webhook","url":"https://hooks.example.com/bobr","secret_ref":"hook-secret","disabled":true}}}}`),
			`{"channels":[{"name":"hook","type":"webhook","url":"https://hooks.example.com/bobr","secret_ref":"hook-secret","disabled":true},` +
				`{"name":"ops","type":"slack","url_ref":"ops-url"}],"health_channel":"ops"}`},
		{[]string{"channel", "list"}, settings(`{}`), `{"channels":[]}`},
		{[]string{"otel", "exporter", "list"},
			settings(`{"observability":{"exporters":{"tempo":{"endpoint":"https://otel.example.com/v1/traces"},` +
				`"full":{"endpoint":"https://b.example.com/v1/traces","protocol":"http/json","content":"full","sample":0.5,"disabled":true}}}}`),
			`{"exporters":[{"name":"full","endpoint":"https://b.example.com/v1/traces","protocol":"http/json","content":"full","sample":0.5,"disabled":true},` +
				`{"name":"tempo","endpoint":"https://otel.example.com/v1/traces","protocol":"http/protobuf","content":"ref","sample":1}]}`},
		{[]string{"otel", "exporter", "list"}, settings(`{}`), `{"exporters":[]}`},
	} {
		c := mustFind(t, tc.words...)
		if c.ToolAnswer == nil {
			t.Fatalf("bobr %s has no ToolAnswer", strings.Join(tc.words, " "))
		}
		got, err := c.ToolAnswer([]byte(tc.body))
		if err != nil {
			t.Fatalf("bobr %s: %v", strings.Join(tc.words, " "), err)
		}
		sameJSON(t, "bobr "+strings.Join(tc.words, " "), got, tc.want)
	}
	if _, err := mustFind(t, "member", "list").ToolAnswer([]byte(`not json`)); err == nil {
		t.Error("member list's ToolAnswer read an answer that is not JSON")
	}
}

// TestBatchListPrints checks bobr batch list's human form: a table of jobs, then the next page's cursor, or "no
// batch jobs" for none, never the raw JSON.
func TestBatchListPrints(t *testing.T) {
	c := mustFind(t, "batch", "list")
	for _, tc := range []struct{ body, want string }{
		{`{"jobs":[]}`, "no batch jobs\n"},
		{`{"jobs":[{"id":"0193a5d0-7c1e-7000-8000-000000000001","operation":"support.reply","state":"running",` +
			`"counts":{"total":40,"succeeded":12,"failed":1},"cost_usd":0.25,"created_at":"2026-11-20T09:00:00Z"}],` +
			`"next_cursor":"c2"}`,
			"ID                                    OPERATION      STATE    ROWS  SUCCEEDED  FAILED  COST  CREATED\n" +
				"0193a5d0-7c1e-7000-8000-000000000001  support.reply  running  40    12         1       0.25  2026-11-20T09:00:00Z\n" +
				"next cursor: c2\n"},
	} {
		var b strings.Builder
		if err := c.Print(&b, []byte(tc.body)); err != nil {
			t.Fatal(err)
		}
		if b.String() != tc.want {
			t.Errorf("batch list printed\n%s\nwant\n%s", b.String(), tc.want)
		}
	}
}

// TestOneOfMatchesBuild checks each OneOf against its command's Build: a call with none of them, or with all of
// them, is refused with a message that names each, so the MCP description never promises what Build does not check.
func TestOneOfMatchesBuild(t *testing.T) {
	sample := map[ArgKind]any{ArgString: "x", ArgInt: 1, ArgFloat: 1.0, ArgBool: true, ArgList: []string{"x"}}
	seen := 0
	for _, c := range All() {
		if len(c.OneOf) == 0 {
			continue
		}
		seen++
		name := strings.Join(c.Path, " ")
		kinds := map[string]ArgKind{}
		base := Values{}
		for _, a := range c.AllArgs() {
			kinds[a.Name] = a.Kind
			if a.Required && a.Default == "" {
				base[a.Name] = sample[a.Kind]
			}
		}
		all := Values{}
		for k, v := range base {
			all[k] = v
		}
		for _, arg := range c.OneOf {
			kind, ok := kinds[arg]
			if !ok {
				t.Fatalf("bobr %s: OneOf names %s, which is not an argument", name, arg)
			}
			all[arg] = sample[kind]
		}
		for what, v := range map[string]Values{"none": base, "all": all} {
			_, err := c.Prepare(v)
			if err == nil {
				t.Errorf("bobr %s with %s of %v: no error", name, what, c.OneOf)
				continue
			}
			for _, arg := range c.OneOf {
				if !strings.Contains(err.Error(), "--"+arg) {
					t.Errorf("bobr %s with %s of %v: %q does not name --%s", name, what, c.OneOf, err, arg)
				}
			}
		}
	}
	if seen == 0 {
		t.Fatal("no command has OneOf")
	}
}
