// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package catalog

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
)

// bodyOf is a request's body as JSON, or "" when it has none.
func bodyOf(t *testing.T, req Request) string {
	t.Helper()
	if req.Body == nil {
		return ""
	}
	b, err := json.Marshal(req.Body)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// TestKindCommands checks the request each generic object command makes.
func TestKindCommands(t *testing.T) {
	for _, c := range []struct {
		words  []string
		v      Values
		method string
		path   string
		query  string
		body   string
		reason string
	}{
		{[]string{"get"}, Values{"kind": "model", "name": "small-1"}, "GET", "/admin/v1/objects/model/small-1", "", "", ""},
		{[]string{"get"}, Values{"kind": "settings"}, "GET", "/admin/v1/objects/settings/project", "", "", ""},
		{[]string{"get"}, Values{"kind": "operation", "name": "a b"}, "GET", "/admin/v1/objects/operation/a%20b", "", "", ""},
		{[]string{"list"}, Values{"kind": "model"}, "GET", "/admin/v1/objects/model", "", "", ""},
		{[]string{"set"}, Values{"kind": "model", "name": "small-1", "patch": `{"price": {"input": 2}}`, "reason": "r"},
			"PATCH", "/admin/v1/objects/model/small-1", "", `{"patch":{"price":{"input":2}}}`, "r"},
		{[]string{"set"}, Values{"kind": "group", "name": "billing", "spec": `{}`, "expected-version": 0, "reason": "r"},
			"PUT", "/admin/v1/objects/group/billing", "", `{"expected_version":0,"spec":{}}`, "r"},
		{[]string{"set"}, Values{"kind": "settings", "patch": `{"capture_days":7}`, "expected-version": 2, "reason": "r"},
			"PATCH", "/admin/v1/objects/settings/project", "", `{"expected_version":2,"patch":{"capture_days":7}}`, "r"},
		{[]string{"delete"}, Values{"kind": "group", "name": "billing", "reason": "r"}, "DELETE", "/admin/v1/objects/group/billing", "", "", "r"},
		{[]string{"delete"}, Values{"kind": "group", "name": "billing", "expected-version": 3, "reason": "r"},
			"DELETE", "/admin/v1/objects/group/billing", "expected_version=3", "", "r"},
		{[]string{"revert"}, Values{"kind": "model", "name": "small-1"}, "POST", "/admin/v1/objects/model/small-1/revert", "", "",
			"bobr revert model small-1"},
		{[]string{"revert"}, Values{"kind": "settings"}, "POST", "/admin/v1/objects/settings/project/revert", "", "", "bobr revert settings"},
	} {
		req, err := mustFind(t, c.words...).Prepare(c.v)
		if err != nil {
			t.Errorf("%v %v: %v", c.words, c.v, err)
			continue
		}
		if req.Method != c.method || req.Path != c.path || req.Query.Encode() != c.query || bodyOf(t, req) != c.body ||
			req.Header[core.HeaderReason] != c.reason {
			t.Errorf("%v %v:\n got %s %s ?%s %s reason %q\nwant %s %s ?%s %s reason %q", c.words, c.v,
				req.Method, req.Path, req.Query.Encode(), bodyOf(t, req), req.Header[core.HeaderReason],
				c.method, c.path, c.query, c.body, c.reason)
		}
	}
}

// TestKindCommandsRefuse checks the usage errors of the generic object commands: nothing is sent.
func TestKindCommandsRefuse(t *testing.T) {
	kinds := "kind must be one of " + core.JoinKinds(core.AllKinds)
	for _, c := range []struct {
		words []string
		v     Values
		want  string
	}{
		{[]string{"get"}, Values{"kind": "vendors", "name": "x"}, kinds},
		{[]string{"list"}, Values{"kind": "key"}, kinds},
		{[]string{"delete"}, Values{"kind": "secret", "name": "x", "reason": "r"}, kinds},
		{[]string{"get"}, Values{}, "<kind> is required: bobr get <kind> <name>"},
		{[]string{"get"}, Values{"kind": "model"}, "<name> is required: bobr get <kind> <name>"},
		{[]string{"revert"}, Values{"kind": "vendor"}, "<name> is required"},
		{[]string{"set"}, Values{"kind": "model", "name": "m", "patch": `{}`, "spec": `{}`, "reason": "r"}, "exactly one of --patch and --spec"},
		{[]string{"set"}, Values{"kind": "model", "name": "m", "reason": "r"}, "exactly one of --patch and --spec"},
		{[]string{"set"}, Values{"kind": "model", "name": "m", "patch": `[1]`, "reason": "r"}, "--patch must be a JSON object"},
		{[]string{"set"}, Values{"kind": "model", "name": "m", "spec": `nope`, "reason": "r"}, "--spec must be a JSON object"},
		{[]string{"set"}, Values{"kind": "model", "name": "m", "patch": ``, "reason": "r"}, "--patch must be a JSON object"},
		{[]string{"set"}, Values{"kind": "model", "name": "m", "patch": `{}`}, "--reason is required"},
		{[]string{"delete"}, Values{"kind": "model", "name": "m"}, "--reason is required"},
	} {
		if _, err := mustFind(t, c.words...).Prepare(c.v); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%v %v: %v, want an error holding %q", c.words, c.v, err, c.want)
		}
	}
}

// TestKindCommandsShape checks which generic commands are audited writes and which need a reason.
func TestKindCommandsShape(t *testing.T) {
	for _, c := range []struct {
		word               string
		write, needsReason bool
	}{
		{"get", false, false}, {"list", false, false}, {"set", true, true}, {"delete", true, true}, {"revert", true, false},
	} {
		cmd := mustFind(t, c.word)
		if cmd.Write != c.write || cmd.NeedsReason != c.needsReason || ToolName(cmd) != c.word {
			t.Errorf("%s: write %v, needs reason %v, tool %q", c.word, cmd.Write, cmd.NeedsReason, ToolName(cmd))
		}
	}
	// With NeedsReason the reason is required, so its help names no default (L5).
	for _, a := range mustFind(t, "set").AllArgs() {
		if a.Name == "reason" && (!a.Required || strings.Contains(a.Help, "default")) {
			t.Errorf("set: reason %+v", a)
		}
	}
	for _, a := range mustFind(t, "revert").AllArgs() {
		if a.Name == "reason" && (a.Required || !strings.Contains(a.Help, "default: the command line")) {
			t.Errorf("revert: reason %+v", a)
		}
	}
}

func TestPrintObjects(t *testing.T) {
	var out bytes.Buffer
	body := `[{"project":"demo","kind":"model","name":"small-1","version":2,"spec":{},"updated_at":"2026-11-01T10:00:00Z","updated_by":"admin"}]`
	if err := printObjects(&out, []byte(body)); err != nil {
		t.Fatal(err)
	}
	if want := "NAME     VERSION  UPDATED_AT            UPDATED_BY\nsmall-1  2        2026-11-01T10:00:00Z  admin\n"; out.String() != want {
		t.Errorf("printObjects:\n got %q\nwant %q", out.String(), want)
	}

	// The settings object before its first write has no author and no time.
	out.Reset()
	body = `{"project":"demo","kind":"settings","name":"project","version":0,"spec":{},"updated_at":"0001-01-01T00:00:00Z","updated_by":""}`
	if err := printGot(&out, []byte(body)); err != nil {
		t.Fatal(err)
	}
	if want := "settings project, version 0: not stored (never written, or deleted)\n{}\n"; out.String() != want {
		t.Errorf("printGot of version 0:\n got %q\nwant %q", out.String(), want)
	}
}

// TestMemberCommands checks the requests of member set, member delete and member list.
func TestMemberCommands(t *testing.T) {
	for _, c := range []struct {
		words  []string
		v      Values
		method string
		body   string
	}{
		{[]string{"member", "set"}, Values{"who": "ana@example.com", "role": "admin", "reason": "r"}, "PATCH",
			`{"patch":{"members":{"ana@example.com":"admin"}}}`},
		{[]string{"member", "set"}, Values{"who": "@example.com", "role": "read", "reason": "r"}, "PATCH",
			`{"patch":{"members":{"@example.com":"read"}}}`},
		{[]string{"member", "delete"}, Values{"who": "ana@example.com", "reason": "r"}, "PATCH",
			`{"patch":{"members":{"ana@example.com":null}}}`},
		{[]string{"member", "list"}, Values{}, "GET", ""},
	} {
		req, err := mustFind(t, c.words...).Prepare(c.v)
		if err != nil {
			t.Errorf("%v: %v", c.words, err)
			continue
		}
		if req.Method != c.method || req.Path != "/admin/v1/objects/settings/project" || bodyOf(t, req) != c.body {
			t.Errorf("%v: %s %s %s", c.words, req.Method, req.Path, bodyOf(t, req))
		}
	}
	for _, v := range []Values{{"who": "a@example.com", "role": "admin"}, {"who": "a@example.com", "reason": "r"}} {
		if _, err := mustFind(t, "member", "set").Prepare(v); err == nil {
			t.Errorf("member set %v was accepted", v)
		}
	}

	var out bytes.Buffer
	body := `{"kind":"settings","name":"project","version":3,"spec":{"members":{"zed@example.com":"read","@example.com":"change","ana@example.com":"admin"}}}`
	if err := printMembers(&out, []byte(body)); err != nil {
		t.Fatal(err)
	}
	if want := "WHO              ROLE\n@example.com     change\nana@example.com  admin\nzed@example.com  read\n"; out.String() != want {
		t.Errorf("printMembers:\n got %q\nwant %q", out.String(), want)
	}
}

// TestCallsShow checks calls show's request, and that it prints each attempt's fields in the order of the
// row's JSON, skipping empty ones.
func TestCallsShow(t *testing.T) {
	req, err := mustFind(t, "calls", "show").Prepare(Values{"id": "0193-a/b"})
	if err != nil || req.Method != "GET" || req.Path != "/admin/v1/calls/0193-a%2Fb" {
		t.Fatalf("calls show: %+v %v", req, err)
	}
	var out bytes.Buffer
	body := `{"call_id":"c1","attempts":[` +
		`{"id":"c1","call_id":"c1","attempt":1,"vendor":"fake-a","error_message":"","tier":0,"usage":{"input_tokens":3},"tenant":null,"cost_usd":0.5},` +
		`{"id":"c2","attempt":2,"vendor":"fake-b","trusted":false}]}`
	if err := printCall(&out, []byte(body)); err != nil {
		t.Fatal(err)
	}
	want := "id: c1\ncall_id: c1\nattempt: 1\nvendor: fake-a\ntier: 0\nusage: {\"input_tokens\":3}\ncost_usd: 0.5\n\n" +
		"id: c2\nattempt: 2\nvendor: fake-b\ntrusted: false\n"
	if out.String() != want {
		t.Errorf("printCall:\n got %q\nwant %q", out.String(), want)
	}

	// A string with a control character, as a vendor's error text can hold, prints as JSON on its one line:
	// a line break, an escape sequence, and DEL and a C1 control, which JSON may carry as they are.
	out.Reset()
	body = "{\"attempts\":[{\"id\":\"c1\",\"error_message\":\"bad\\nline\\u001b[31mred\u007f\u009b2J\",\"note\":\"tab\\there\"," +
		"\"vendor_error\":{\"text\":\"x\u009by\"}}]}"
	if err := printCall(&out, []byte(body)); err != nil {
		t.Fatal(err)
	}
	want = `id: c1` + "\n" + `error_message: "bad\nline\u001b[31mred\u007f\u009b2J"` + "\n" + `note: "tab\there"` + "\n" +
		`vendor_error: {"text":"x\u009by"}` + "\n"
	if out.String() != want {
		t.Errorf("printCall with control characters:\n got %q\nwant %q", out.String(), want)
	}
}

// TestKindHelpNamesEveryKind checks that the kind argument's help and the unknown-kind error name every kind of
// core.AllKinds, so a new kind shows up there with no edit.
func TestKindHelpNamesEveryKind(t *testing.T) {
	_, err := mustFind(t, "get").Prepare(Values{"kind": "vendors", "name": "x"})
	if err == nil {
		t.Fatal("get vendors: no error")
	}
	for _, words := range [][]string{{"get"}, {"list"}, {"set"}, {"delete"}, {"revert"}} {
		for _, a := range mustFind(t, words...).Args {
			if a.Name != "kind" {
				continue
			}
			if want := "the object kind: " + core.JoinKinds(core.AllKinds); a.Help != want {
				t.Errorf("bobr %s <kind> help: %q, want %q", words[0], a.Help, want)
			}
		}
	}
	for _, k := range core.AllKinds {
		if !strings.Contains(kindArg.Help, string(k)) || !strings.Contains(err.Error(), string(k)) {
			t.Errorf("kind %s: help %q, error %q; want both to name it", k, kindArg.Help, err)
		}
	}
}
