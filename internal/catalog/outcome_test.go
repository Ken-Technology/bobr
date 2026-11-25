// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package catalog_test

import (
	"bytes"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/Ken-Technology/bobr/internal/catalog"
	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
)

// outcomeCommand finds the command bobr outcome <verb>, or fails the test.
func outcomeCommand(t *testing.T, verb string) catalog.Command {
	t.Helper()
	c, rest, ok := catalog.Find([]string{"outcome", verb})
	if !ok || len(rest) != 0 || c.Write {
		t.Fatalf("outcome %s: found %v, rest %v, write %v", verb, ok, rest, c.Write)
	}
	return c
}

// bodyJSON is the request body as JSON.
func bodyJSON(t *testing.T, req catalog.Request) string {
	t.Helper()
	b, err := json.Marshal(req.Body)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestOutcomeAddBuild(t *testing.T) {
	c := outcomeCommand(t, "add")
	call := core.NewID()
	req, err := c.Prepare(catalog.Values{"name": "reply", "call": call, "value": 2.0, "external-id": "x1"})
	if err != nil {
		t.Fatal(err)
	}
	if req.Method != "POST" || req.Path != "/v1/outcomes" || req.Query != nil || req.Header != nil {
		t.Fatalf("request = %+v", req)
	}
	if got, want := bodyJSON(t, req), `{"outcomes":[{"name":"reply","call_id":"`+call+`","value":2,"external_id":"x1"}]}`; got != want {
		t.Fatalf("body = %s, want %s", got, want)
	}

	// Only the fields given; at passes through; a value of 0 is sent.
	req, err = c.Prepare(catalog.Values{"name": "booked", "unit": "u0001", "at": "2026-11-24T10:03:00Z", "value": 0.0})
	if err != nil {
		t.Fatal(err)
	}
	if got, want := bodyJSON(t, req), `{"outcomes":[{"name":"booked","unit":"u0001","value":0,"at":"2026-11-24T10:03:00Z"}]}`; got != want {
		t.Fatalf("body = %s, want %s", got, want)
	}
	req, err = c.Prepare(catalog.Values{"name": "deal", "tenant": "t1"})
	if err != nil {
		t.Fatal(err)
	}
	if got, want := bodyJSON(t, req), `{"outcomes":[{"name":"deal","tenant":"t1"}]}`; got != want {
		t.Fatalf("body = %s, want %s", got, want)
	}

	for name, v := range map[string]catalog.Values{
		"no subject":   {"name": "reply"},
		"two subjects": {"name": "reply", "unit": "u1", "entity": "e1"},
	} {
		if _, err := c.Prepare(v); err == nil || !strings.Contains(err.Error(), "--unit, --tenant, --entity and --call") {
			t.Errorf("%s: %v, want an error naming the four flags", name, err)
		}
	}
	if _, err := c.Prepare(catalog.Values{"name": "reply", "unit": "u1", "at": "yesterday"}); err == nil || !strings.Contains(err.Error(), "--at") {
		t.Errorf("--at yesterday: %v, want an error naming --at", err)
	}
	if _, err := c.Prepare(catalog.Values{"unit": "u1"}); err == nil || !strings.Contains(err.Error(), "--name") {
		t.Errorf("no name: %v, want an error naming --name", err)
	}
}

func TestOutcomeListBuild(t *testing.T) {
	c := outcomeCommand(t, "list")
	req, err := c.Prepare(catalog.Values{})
	if err != nil {
		t.Fatal(err)
	}
	if req.Method != "GET" || req.Path != "/admin/v1/outcomes" || len(req.Query) != 0 || req.Body != nil {
		t.Fatalf("request = %+v", req)
	}
	req, err = c.Prepare(catalog.Values{"name": "reply", "unit": "u1", "tenant": "t1", "entity": "e1", "since": "2026-11-01",
		"limit": 2, "cursor": "abc"})
	if err != nil {
		t.Fatal(err)
	}
	want := "cursor=abc&entity=e1&limit=2&name=reply&since=2026-11-01T00%3A00%3A00Z&tenant=t1&unit=u1"
	if got := req.Query.Encode(); got != want {
		t.Fatalf("query = %s, want %s", got, want)
	}
	if _, err := c.Prepare(catalog.Values{"since": "soon"}); err == nil || !strings.Contains(err.Error(), "--since") {
		t.Fatalf("--since soon: %v", err)
	}
}

func TestOutcomeListPrint(t *testing.T) {
	c := outcomeCommand(t, "list")
	var b bytes.Buffer
	body := `{"outcomes":[` +
		`{"id":"x","name":"reply","unit":"u0042","call_id":"c1","value":1,"at":"2026-11-24T10:03:01Z","external_id":"reply-u0042","received_at":"2026-11-24T10:04:00Z"},` +
		`{"id":"y","name":"booked","tenant":"t1","value":2.5,"at":"2026-11-24T10:03:00Z","received_at":"2026-11-24T10:04:00Z"}],` +
		`"next_cursor":"abc"}`
	if err := c.Print(&b, []byte(body)); err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimRight(b.String(), "\n"), "\n")
	want := [][]string{
		{"2026-11-24T10:03:01Z", "reply", "unit=u0042", "call_id=c1", "1", "reply-u0042"},
		{"2026-11-24T10:03:00Z", "booked", "tenant=t1", "2.5", "-"},
		{"next", "page:", "--cursor", "abc"},
	}
	if len(lines) != len(want) {
		t.Fatalf("printed:\n%s", b.String())
	}
	for i, l := range lines {
		if got := strings.Fields(l); strings.Join(got, " ") != strings.Join(want[i], " ") {
			t.Errorf("line %d = %q, want %q", i, got, want[i])
		}
	}
	b.Reset()
	if err := c.Print(&b, []byte(`{"outcomes":[],"next_cursor":""}`)); err != nil || b.String() != "no outcomes\n" {
		t.Fatalf("no outcomes printed %q, %v", b.String(), err)
	}
}

func TestOutcomeToolNames(t *testing.T) {
	for verb, want := range map[string]string{"add": "outcome_add", "list": "outcome_list"} {
		c := outcomeCommand(t, verb)
		if got := catalog.ToolName(c); got != want || c.CLIOnly {
			t.Errorf("outcome %s: tool %s, CLIOnly %v; want %s on MCP", verb, got, c.CLIOnly, want)
		}
	}
}

func TestOutcomeCLI(t *testing.T) {
	srv := servertest.Start(t)
	resp, body := srv.Do(t, "POST", "/admin/v1/keys", `{"name":"app","role":"call"}`, core.HeaderReason, "test")
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("create a call key: %d %s", resp.StatusCode, body)
	}
	var key struct {
		Key string `json:"key"`
	}
	if err := json.Unmarshal(body, &key); err != nil || key.Key == "" {
		t.Fatalf("create a call key: %v %s", err, body)
	}

	srv.Env["BOBR_KEY"] = key.Key
	out, stderr, code := srv.CLI(t, "outcome", "add", "--name", "booked", "--unit", "u0001")
	if code != 0 || out != "inserted 1, duplicates 0\n" {
		t.Fatalf("outcome add with a call key: exit %d\nstdout: %s\nstderr: %s", code, out, stderr)
	}
	if out, stderr, code := srv.CLI(t, "outcome", "list"); code != 5 {
		t.Fatalf("outcome list with a call key: exit %d, want 5\nstdout: %s\nstderr: %s", code, out, stderr)
	}

	srv.Env["BOBR_KEY"] = srv.AdminKey
	out = srv.MustCLI(t, "outcome", "list", "--name", "booked", "--json")
	var list struct {
		Outcomes []core.Outcome `json:"outcomes"`
	}
	if err := json.Unmarshal([]byte(out), &list); err != nil || len(list.Outcomes) != 1 || list.Outcomes[0].Unit != "u0001" ||
		list.Outcomes[0].Value != 1 {
		t.Fatalf("outcome list --json: %v\n%s", err, out)
	}
}
