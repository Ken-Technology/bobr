// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package catalog

import (
	"bytes"
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
)

// upstreamPrepare finds the command of args, reads its positionals in order and its flags, and prepares it.
func upstreamPrepare(t *testing.T, args ...string) (Request, error) {
	t.Helper()
	c, rest, ok := Find(args)
	if !ok {
		t.Fatalf("no command for %q", args)
	}
	var names []string
	for _, a := range c.Args {
		if a.Positional {
			names = append(names, a.Name)
		}
	}
	v := Values{}
	for i := 0; i < len(rest); i++ {
		switch rest[i] {
		case "--vendor", "--from", "--name", "--reason":
			v[strings.TrimPrefix(rest[i], "--")] = rest[i+1]
			i++
		case "--id":
			v["id"] = append(v.List("id"), rest[i+1])
			i++
		case "--dry-run":
			v["dry-run"] = true
		default:
			v[names[0]] = rest[i]
			names = names[1:]
		}
	}
	return c.Prepare(v)
}

func TestUpstreamCommands(t *testing.T) {
	body := func(req Request) string {
		if req.Body == nil {
			return ""
		}
		b, _ := json.Marshal(req.Body)
		return string(b)
	}
	must := func(args ...string) Request {
		t.Helper()
		req, err := upstreamPrepare(t, args...)
		if err != nil {
			t.Fatalf("%q: %v", args, err)
		}
		return req
	}

	for _, c := range []struct {
		args       []string
		path       string
		acceptJSON bool
	}{
		{[]string{"upstream", "models"}, "/admin/v1/upstream/models", false},
		{[]string{"upstream", "stats"}, "/admin/v1/upstream/stats", false},
		{[]string{"upstream", "rules"}, "/admin/v1/export", true},
		{[]string{"vendor", "models", "fake-a"}, "/admin/v1/upstream/vendors/fake-a/models", false},
	} {
		req := must(c.args...)
		if req.Method != "GET" || req.Path != c.path || req.Body != nil || (req.Header["Accept"] == "application/json") != c.acceptJSON {
			t.Errorf("%q: %+v", c.args, req)
		}
	}

	// With no note, no X-Bobr-Reason is sent: the note is optional.
	req := must("upstream", "set", "price_change", "auto")
	_, noted := req.Header[core.HeaderReason]
	if req.Method != "PATCH" || req.Path != "/admin/v1/objects/settings/project" ||
		body(req) != `{"patch":{"catalog":{"upstream":{"price_change":"auto"}}}}` || noted {
		t.Errorf("set for the project: %+v body %s", req, body(req))
	}
	req = must("upstream", "set", "new_model", "ignore", "--vendor", "fake-a", "--reason", "fake-a is a gateway")
	if req.Method != "PATCH" || req.Path != "/admin/v1/objects/vendor/fake-a" || body(req) != `{"patch":{"upstream":{"new_model":"ignore"}}}` ||
		req.Header[core.HeaderReason] != "fake-a is a gateway" {
		t.Errorf("set for a vendor: %+v body %s", req, body(req))
	}
	req = must("upstream", "set", "new_version", "default", "--vendor", "fake-a", "--dry-run")
	if body(req) != `{"patch":{"upstream":{"new_version":null}}}` || req.Query.Get("dry_run") != "true" {
		t.Errorf("set default: %+v body %s", req, body(req))
	}
	if _, err := upstreamPrepare(t, "upstream", "set", "price", "auto"); err == nil || !strings.Contains(err.Error(), "kind must be price_change") {
		t.Errorf("a bad kind: %v", err)
	}
	if _, err := upstreamPrepare(t, "upstream", "set", "price_change", "always"); err == nil || !strings.Contains(err.Error(), "rule must be ask, auto, ignore or default") {
		t.Errorf("a bad rule: %v", err)
	}

	req = must("vendor", "add-models", "fake-a", "--id", "small-1-1214", "--id", "large-1-1214", "--from", "small-1")
	_, noted = req.Header[core.HeaderReason]
	if req.Method != "POST" || req.Path != "/admin/v1/upstream/vendors/fake-a/models" ||
		body(req) != `{"models":[{"from":"small-1","id":"small-1-1214"},{"from":"small-1","id":"large-1-1214"}]}` || noted {
		t.Errorf("add-models: %+v body %s", req, body(req))
	}
	req = must("vendor", "add-models", "fake-a", "--id", "small-1-1214", "--name", "small-2")
	if body(req) != `{"models":[{"id":"small-1-1214","name":"small-2"}]}` {
		t.Errorf("add-models --name: body %s", body(req))
	}
	if _, err := upstreamPrepare(t, "vendor", "add-models", "fake-a", "--id", "a", "--id", "b", "--name", "small-2"); err == nil ||
		!strings.Contains(err.Error(), "--name names one model") {
		t.Errorf("--name with two ids: %v", err)
	}
	if _, err := upstreamPrepare(t, "vendor", "add-models", "fake-a"); err == nil || !strings.Contains(err.Error(), "--id is required") {
		t.Errorf("no --id: %v", err)
	}
}

// squash is out's lines with each run of spaces made one, so a test reads the columns, not tabwriter's padding.
func squash(out string) []string {
	var lines []string
	for _, l := range strings.Split(strings.TrimRight(out, "\n"), "\n") {
		lines = append(lines, strings.Join(strings.Fields(l), " "))
	}
	return lines
}

func TestUpstreamPrint(t *testing.T) {
	printed := func(words []string, body string) []string {
		t.Helper()
		c, _, ok := Find(words)
		if !ok {
			t.Fatalf("no command %q", words)
		}
		var b bytes.Buffer
		if err := c.Print(&b, []byte(body)); err != nil {
			t.Fatalf("%q: %v", words, err)
		}
		return squash(b.String())
	}
	check := func(name string, got, want []string) {
		t.Helper()
		if !slices.Equal(got, want) {
			t.Errorf("%s printed\n%s\nwant\n%s", name, strings.Join(got, "\n"), strings.Join(want, "\n"))
		}
	}

	check("upstream models", printed([]string{"upstream", "models"}, `{"models": [
		{"model": "large-1", "state": "price_changed", "item_id": "price_change:large-1:fake-a:a1", "retires_at": "", "newer": "", "price": "follows", "price_vendor": "fake-a"},
		{"model": "small-1", "state": "up_to_date", "item_id": "", "retires_at": "", "newer": "", "price": "set_by_hand", "price_vendor": ""},
		{"model": "small-1-1017", "state": "newer_version", "item_id": "new_version:fake-b/small-1-1214:small-1-1017", "retires_at": "", "newer": "small-1-1214", "price": "not_confirmed", "price_vendor": "fake-b"},
		{"model": "large-1-1017", "state": "retiring", "item_id": "", "retires_at": "2027-01-04", "newer": "", "price": "none", "price_vendor": ""}]}`),
		[]string{
			"MODEL STATE PRICE NEWER/RETIRES",
			"large-1 price_changed follows fake-a -",
			"small-1 up_to_date set by hand -",
			"small-1-1017 newer_version not confirmed at fake-b small-1-1214",
			"large-1-1017 retiring - 2027-01-04",
		})

	check("upstream stats", printed([]string{"upstream", "stats"}, `{"days": 30, "kinds": [
		{"kind": "price_change", "seen": 5, "waiting": 1, "applied": 1, "auto_applied": 1, "dismissed": 1, "closed_by_bobr": 0, "undone": 1},
		{"kind": "new_version", "seen": 2, "waiting": 0, "applied": 0, "auto_applied": 0, "dismissed": 0, "closed_by_bobr": 2, "undone": 0},
		{"kind": "new_model", "seen": 1, "waiting": 0, "applied": 0, "auto_applied": 1, "dismissed": 0, "closed_by_bobr": 0, "undone": 0},
		{"kind": "limits_change", "seen": 0, "waiting": 0, "applied": 0, "auto_applied": 0, "dismissed": 0, "closed_by_bobr": 0, "undone": 0}]}`),
		[]string{
			"Last 30 days:",
			"KIND SEEN WAITING APPLIED AUTO DISMISSED BY_BOBR UNDONE",
			"price_change 5 1 1 1 1 0 1",
			"new_version 2 0 0 0 0 2 0",
			"new_model 1 0 0 1 0 0 0",
			"limits_change 0 0 0 0 0 0 0",
		})

	export := `[
		{"kind": "settings", "name": "project", "spec": {"catalog": {"upstream": {"price_change": "auto"}}}},
		{"kind": "vendor", "name": "fake-b", "spec": {"adapter": "openai", "base_url": "https://fake-b.example.com/v1", "upstream": {"new_model": "ignore"}}},
		{"kind": "vendor", "name": "fake-a", "spec": {"adapter": "openai", "base_url": "https://fake-a.example.com/v1", "upstream": {"price_change": "ask", "limits_change": "auto"}}},
		{"kind": "vendor", "name": "fake-c", "spec": {"adapter": "openai", "base_url": "https://fake-c.example.com/v1"}},
		{"kind": "model", "name": "small-1", "spec": {"types": ["chat"], "route": []}}]`
	check("upstream rules", printed([]string{"upstream", "rules"}, export), []string{
		"SCOPE PRICE_CHANGE NEW_VERSION NEW_MODEL LIMITS_CHANGE",
		"project auto ask ask ask",
		"vendor fake-a ask - - auto",
		"vendor fake-b - - ignore -",
	})
	rules, _, _ := Find([]string{"upstream", "rules"})
	got, err := rules.ToolAnswer([]byte(export))
	want := `{"project":{"price_change":"auto","new_version":"ask","new_model":"ask","limits_change":"ask"},` +
		`"vendors":[{"vendor":"fake-a","price_change":"ask","limits_change":"auto"},{"vendor":"fake-b","new_model":"ignore"}]}`
	if err != nil || string(got) != want {
		t.Errorf("upstream_rules answered %s %v, want %s", got, err, want)
	}
	if got, err := rules.ToolAnswer([]byte(`[]`)); err != nil ||
		string(got) != `{"project":{"price_change":"ask","new_version":"ask","new_model":"ask","limits_change":"ask"},"vendors":[]}` {
		t.Errorf("upstream_rules with nothing set: %s %v", got, err)
	}

	check("vendor models", printed([]string{"vendor", "models"}, `{"vendor": "fake-a", "listed_at": "2026-11-20T09:30:00Z", "models": [
		{"id": "small-1-1017", "model": "small-1", "status": "in_use", "first_seen": "2026-10-17T09:00:00Z",
		 "price": {"input": 1, "output": 4, "source_url": "https://example.com/models.json", "as_of": "2026-11-20"}, "context_window": 128000},
		{"id": "small-1-1214", "model": "", "status": "new", "first_seen": "2026-11-20T09:30:00Z", "price": null, "context_window": 0}]}`),
		[]string{
			"ID MODEL STATUS PRICE CONTEXT",
			"small-1-1017 small-1 in_use input 1, output 4 128000",
			"small-1-1214 - new - -",
		})
	check("vendor models, never listed", printed([]string{"vendor", "models"}, `{"vendor": "fake-c", "listed_at": null, "models": []}`),
		[]string{"fake-c has not been listed yet."})
	check("vendor models, not listed", printed([]string{"vendor", "models"},
		`{"vendor": "fake-b", "listed_at": null, "models": [], "not_listed": "it has no catalog block; add one to list it"}`),
		[]string{"bobr does not list fake-b: it has no catalog block; add one to list it."})
	// A vendor bobr listed before and no longer lists says why first, then keeps the ids it listed.
	check("vendor models, not listed with ids listed before", printed([]string{"vendor", "models"},
		`{"vendor": "fake-a", "listed_at": "2026-11-20T09:30:00Z", "not_listed": "its catalog.list is off", "models": [
		{"id": "small-1-1017", "model": "small-1", "status": "in_use", "first_seen": "2026-10-17T09:00:00Z", "price": null, "context_window": 0}]}`),
		[]string{
			"bobr does not list fake-a: its catalog.list is off.",
			"ID MODEL STATUS PRICE CONTEXT",
			"small-1-1017 small-1 in_use - -",
		})

	check("vendor add-models", printed([]string{"vendor", "add-models"}, `{"created": [
		{"name": "small-1-1214", "vendor_model": "small-1-1214", "price_confirmed": false},
		{"name": "large-1-1214", "vendor_model": "large-1-1214", "price_confirmed": true}], "changes": [{"id": 41}, {"id": 42}]}`),
		[]string{
			"MODEL ID PRICE",
			"small-1-1214 small-1-1214 not confirmed",
			"large-1-1214 large-1-1214 confirmed",
		})
	check("vendor add-models, dry run", printed([]string{"vendor", "add-models"}, `{"created": [
		{"name": "small-1-1214", "vendor_model": "small-1-1214", "price_confirmed": false}], "changes": [{"id": 0}]}`),
		[]string{
			"MODEL ID PRICE",
			"small-1-1214 small-1-1214 not confirmed",
			"dry run: nothing was written",
		})
	check("vendor add-models, a warning", printed([]string{"vendor", "add-models"}, `{"created": [
		{"name": "small-1-1214", "vendor_model": "small-1-1214", "price_confirmed": false}], "changes": [{"id": 43}],
		"warnings": [{"name": "registry_reload", "message": "this process could not reload the registry"}]}`),
		[]string{
			"MODEL ID PRICE",
			"small-1-1214 small-1-1214 not confirmed",
			"warn: registry_reload: this process could not reload the registry",
		})
}
