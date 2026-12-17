// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package catalog

import (
	"bytes"
	"encoding/json"
	"strconv"
	"strings"
	"testing"
)

func TestInboxCommands(t *testing.T) {
	build := func(args ...string) (Command, Request) {
		t.Helper()
		c, rest, ok := Find(args)
		if !ok {
			t.Fatalf("no command for %q", args)
		}
		v := Values{}
		for i := 0; i < len(rest); i++ {
			switch rest[i] {
			case "--state", "--cursor":
				v[strings.TrimPrefix(rest[i], "--")] = rest[i+1]
				i++
			case "--limit":
				n, _ := strconv.Atoi(rest[i+1])
				v["limit"] = n
				i++
			case "--kind", "--id":
				name := strings.TrimPrefix(rest[i], "--")
				list, _ := v[name].([]string)
				v[name] = append(list, rest[i+1])
				i++
			case "--undo":
				v["undo"] = true
			default:
				v["id"] = rest[i]
			}
		}
		req, err := c.Prepare(v)
		if err != nil {
			t.Fatalf("%q: %v", args, err)
		}
		return c, req
	}
	body := func(req Request) string {
		if req.Body == nil {
			return ""
		}
		b, _ := json.Marshal(req.Body)
		return string(b)
	}

	c, req := build("inbox", "list")
	if req.Method != "GET" || req.Path != "/admin/v1/inbox" || req.Query.Encode() != "state=open" || req.Body != nil || c.Write || ToolName(c) != "inbox_list" {
		t.Errorf("list: %+v", req)
	}
	_, req = build("inbox", "list", "--state", "dismissed", "--kind", "alert", "--kind", "budget", "--limit", "20", "--cursor", "Mg")
	if req.Query.Encode() != "cursor=Mg&kind=alert&kind=budget&limit=20&state=dismissed" {
		t.Errorf("list with flags: %s", req.Query.Encode())
	}

	c, req = build("inbox", "dismiss", "--id", "alert:slow:all:100", "--id", "catalog_review:12")
	if req.Method != "POST" || req.Path != "/admin/v1/inbox/dismiss" || body(req) != `{"ids":["alert:slow:all:100","catalog_review:12"],"undo":false}` ||
		c.Write || !c.Mutates || ToolName(c) != "inbox_dismiss" {
		t.Errorf("dismiss: %+v body %s", req, body(req))
	}
	if _, req = build("inbox", "dismiss", "--id", "catalog_review:12", "--undo"); body(req) != `{"ids":["catalog_review:12"],"undo":true}` {
		t.Errorf("dismiss --undo: %s", body(req))
	}

	for _, tc := range []struct{ word, action, tool string }{
		{"apply", "apply_price", "inbox_apply"},
		{"follow-price", "follow_price", "inbox_follow_price"},
		{"add-model", "add_model", "inbox_add_model"},
		{"apply-limits", "apply_limits", "inbox_apply_limits"},
		{"undo", "undo", "inbox_undo"},
		{"release", "release_source", "inbox_release"},
	} {
		c, req := build("inbox", tc.word, "price_change:small-1:fake-a:3f9a0c1b2d4e")
		want := `{"action":"` + tc.action + `","id":"price_change:small-1:fake-a:3f9a0c1b2d4e"}`
		if req.Method != "POST" || req.Path != "/admin/v1/inbox/act" || body(req) != want || !c.Write || ToolName(c) != tc.tool {
			t.Errorf("%s: %+v body %s", tc.word, req, body(req))
		}
	}
}

func TestInboxPrint(t *testing.T) {
	render := func(f func(w *bytes.Buffer) error) string {
		t.Helper()
		var b bytes.Buffer
		if err := f(&b); err != nil {
			t.Fatal(err)
		}
		return b.String()
	}

	list := `{"items": [
		{"id": "price_change:small-1:fake-a:3f9a0c1b2d4e", "kind": "price_change", "group": "models", "state": "open",
		 "title": "fake-a lowered the price of small-1.", "subject": {"kind": "model", "name": "small-1"}, "touches": [],
		 "actions": ["apply_price", "follow_price", "dismiss"], "created_at": "2026-11-20T09:00:00Z", "updated_at": "2026-11-20T09:00:00Z"},
		{"id": "catalog_review:12", "kind": "catalog_review", "group": "models", "state": "open",
		 "title": "fake-a lists small-1-1214, and no catalog model matches it.", "subject": {"kind": "vendor", "name": "fake-a"},
		 "touches": [], "actions": ["open", "dismiss"], "created_at": "2026-11-19T09:00:00Z", "updated_at": "2026-11-19T09:00:00Z"}],
		"counts": {"open": 3, "auto_applied": 2, "dismissed": 1, "by_kind": {}, "by_group": {}},
		"next_cursor": "Mg", "truncated": true, "unavailable": ["budget"]}`
	got := render(func(w *bytes.Buffer) error { return printInboxList(w, []byte(list)) })
	lines := strings.Split(strings.TrimSuffix(got, "\n"), "\n")
	if len(lines) != 7 || lines[0] != "3 need you, 2 applied automatically this week" || !strings.HasPrefix(lines[1], "KIND  ") ||
		!strings.HasSuffix(lines[1], "  ID") || lines[4] != "could not read: budget" ||
		lines[5] != "cut: only the newest 1000 stored items were read; --kind lists more of one kind" || lines[6] != "more: --cursor Mg" {
		t.Fatalf("list printed:\n%s", got)
	}
	for i, want := range [][4]string{
		{"price_change", "fake-a lowered the price of small-1.", "apply_price, follow_price, dismiss", "price_change:small-1:fake-a:3f9a0c1b2d4e"},
		{"catalog_review", "fake-a lists small-1-1214, and no catalog model matches it.", "open, dismiss", "catalog_review:12"},
	} {
		line := lines[2+i]
		if !strings.HasPrefix(line, want[0]+"  ") || !strings.Contains(line, "  "+want[1]+"  ") || !strings.Contains(line, "  "+want[2]+"  ") ||
			!strings.HasSuffix(line, "  "+want[3]) {
			t.Errorf("row %d: %q, want %q", i, line, want)
		}
	}
	// A list that was not cut prints what it printed before truncated existed: no cut line.
	whole := strings.Replace(list, `"truncated": true`, `"truncated": false`, 1)
	if got := render(func(w *bytes.Buffer) error { return printInboxList(w, []byte(whole)) }); got !=
		strings.Join(append(append([]string{}, lines[:5]...), lines[6]), "\n")+"\n" {
		t.Errorf("a whole list printed:\n%s", got)
	}
	empty := `{"items": [], "counts": {"open": 1, "auto_applied": 0, "dismissed": 0, "by_kind": {}, "by_group": {}}, "next_cursor": "", "unavailable": []}`
	if got := render(func(w *bytes.Buffer) error { return printInboxList(w, []byte(empty)) }); got != "1 needs you, 0 applied automatically this week\nno inbox items\n" {
		t.Errorf("an empty list printed %q", got)
	}
	// The unmatched ids no route sends: one line after the rows, only above 0, before the other lines.
	waiting := strings.Replace(list, `"truncated": true`, `"truncated": true, "review_unrouted": 450`, 1)
	got = render(func(w *bytes.Buffer) error { return printInboxList(w, []byte(waiting)) })
	if want := strings.Join(append(append(append([]string{}, lines[:4]...),
		"review queue: 450 unmatched ids that nothing routes to (bobr catalog review list)"), lines[4:]...), "\n") + "\n"; got != want {
		t.Errorf("a list with unrouted ids printed:\n%s\nwant:\n%s", got, want)
	}
	one := strings.Replace(empty, `"unavailable": []`, `"unavailable": [], "review_unrouted": 1`, 1)
	if got := render(func(w *bytes.Buffer) error { return printInboxList(w, []byte(one)) }); got !=
		"1 needs you, 0 applied automatically this week\nno inbox items\nreview queue: 1 unmatched id that nothing routes to (bobr catalog review list)\n" {
		t.Errorf("an empty list with one unrouted id printed %q", got)
	}
	zero := strings.Replace(empty, `"unavailable": []`, `"unavailable": [], "review_unrouted": 0`, 1)
	if got := render(func(w *bytes.Buffer) error { return printInboxList(w, []byte(zero)) }); strings.Contains(got, "review queue") {
		t.Errorf("a list with no unrouted ids printed %q", got)
	}
	both := strings.Replace(empty, `"unavailable": []`, `"unavailable": [], "review_unrouted": 450, "review_unrouted_prices": 12`, 1)
	if got := render(func(w *bytes.Buffer) error { return printInboxList(w, []byte(both)) }); got != "1 needs you, 0 applied automatically this week\nno inbox items\n"+
		"review queue: 450 unmatched ids that nothing routes to, 12 held prices at offers no model uses (bobr catalog review list)\n" {
		t.Errorf("a list with unrouted ids and prices printed %q", got)
	}
	onePrice := strings.Replace(empty, `"unavailable": []`, `"unavailable": [], "review_unrouted_prices": 1`, 1)
	if got := render(func(w *bytes.Buffer) error { return printInboxList(w, []byte(onePrice)) }); got != "1 needs you, 0 applied automatically this week\nno inbox items\n"+
		"review queue: 1 held price at an offer no model uses (bobr catalog review list)\n" {
		t.Errorf("a list with one held price printed %q", got)
	}

	dismissed := `{"items": [{"id": "alert:slow:all:100", "state": "dismissed"}, {"id": "catalog_review:12", "state": "open"}]}`
	if got := render(func(w *bytes.Buffer) error { return printInboxDismiss(w, []byte(dismissed)) }); got != "dismissed alert:slow:all:100\nrestored catalog_review:12\n" {
		t.Errorf("dismiss printed %q", got)
	}

	applied := `{"item": {"id": "price_change:small-1:fake-a:3f9a0c1b2d4e", "state": "applied"},
		"changes": [{"id": 41, "kind": "model", "name": "small-1"}],
		"warnings": [{"name": "route", "ok": false, "message": "fake-b has no key"}, {"name": "price", "ok": true}]}`
	if got := render(func(w *bytes.Buffer) error { return printInboxAct(w, Values{}, []byte(applied)) }); got !=
		"inbox item price_change:small-1:fake-a:3f9a0c1b2d4e is applied\nchange 41: model small-1\nwarning: route: fake-b has no key\n" {
		t.Errorf("apply printed %q", got)
	}
	added := `{"item": {"id": "new_version:fake-a/small-1-1214:small-1", "state": "applied", "new_model": "small-1-1214", "price_confirmed": false},
		"changes": [{"id": 42, "kind": "model", "name": "small-1-1214"}], "warnings": []}`
	if got := render(func(w *bytes.Buffer) error { return printInboxAct(w, Values{}, []byte(added)) }); got !=
		"inbox item new_version:fake-a/small-1-1214:small-1 is applied\nchange 42: model small-1-1214\n"+
			"added model small-1-1214; its price was copied and no catalog lists it yet\n" {
		t.Errorf("add-model printed %q", got)
	}
	dry := `{"item": {"id": "price_change:small-1:fake-a:3f9a0c1b2d4e", "state": "applied"},
		"changes": [{"id": 0, "kind": "model", "name": "small-1"}], "warnings": []}`
	if got := render(func(w *bytes.Buffer) error { return printInboxAct(w, Values{"dry-run": true}, []byte(dry)) }); got !=
		"dry run: inbox item price_change:small-1:fake-a:3f9a0c1b2d4e would be applied; nothing was written\nwould write model small-1\n" {
		t.Errorf("dry run printed %q", got)
	}
}

// A held source's item prints its lines after its title, and a release says what it did.
func TestInboxPrintHeld(t *testing.T) {
	list := `{"items": [{"id": "catalog_review:source:demo:1795507200", "kind": "catalog_review", "group": "models", "state": "open",
		"title": "The demo source has written nothing since 2026-11-24 because 1 problem holds it: the batch is empty: it has no models and no offers.",
		"lines": ["Its run 7 would have changed nothing.", "Release runs it once without its guards, writes what it reads then, and accepts the one open guard item of this source."],
		"subject": {"kind": "source", "name": "demo"}, "touches": [{"kind": "source", "name": "demo"}], "actions": ["release_source", "open", "dismiss"],
		"created_at": "2026-11-24T09:00:00Z", "updated_at": "2026-11-24T09:00:00Z"}],
		"counts": {"open": 1, "auto_applied": 0, "dismissed": 0, "by_kind": {}, "by_group": {}}, "next_cursor": "", "unavailable": []}`
	var b bytes.Buffer
	if err := printInboxList(&b, []byte(list)); err != nil {
		t.Fatal(err)
	}
	row := strings.Split(b.String(), "\n")[2]
	if want := "  The demo source has written nothing since 2026-11-24 because 1 problem holds it: the batch is empty: it has no models and no offers. " +
		"Its run 7 would have changed nothing. Release runs it once without its guards, writes what it reads then, and accepts the one open " +
		"guard item of this source.  release_source, open, dismiss  "; !strings.Contains(row, want) {
		t.Errorf("row %q, want it to hold %q", row, want)
	}
	released := `{"item": {"id": "catalog_review:source:demo:1795507200", "kind": "catalog_review", "state": "applied",
		"subject": {"kind": "source", "name": "demo"}}, "changes": [], "warnings": []}`
	b.Reset()
	if err := printInboxAct(&b, Values{}, []byte(released)); err != nil {
		t.Fatal(err)
	}
	if got := b.String(); got != "inbox item catalog_review:source:demo:1795507200 is applied\n"+
		"released catalog source demo; its open guard items are accepted, and any held price that could not be written is closed\n" {
		t.Errorf("release printed %q", got)
	}
}
