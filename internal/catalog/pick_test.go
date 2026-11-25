// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package catalog

import (
	"bytes"
	"net/url"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
)

func TestPickCommands(t *testing.T) {
	set := mustFind(t, "pick", "set")
	if !set.Write || set.CLIOnly || ToolName(set) != "pick_set" {
		t.Fatalf("pick set: write %v, CLI only %v, tool %s", set.Write, set.CLIOnly, ToolName(set))
	}
	req, err := set.Prepare(Values{"op": "support.pickable", "tenant": "t2", "model": "alt-1"})
	if err != nil {
		t.Fatal(err)
	}
	if req.Method != "PUT" || req.Path != "/admin/v1/picks" || req.Query != nil ||
		bodyOf(t, req) != `{"model":"alt-1","operation":"support.pickable","tenant":"t2"}` ||
		req.Header[core.HeaderReason] != "bobr pick set" {
		t.Fatalf("pick set: %+v, body %s", req, bodyOf(t, req))
	}
	req, err = set.Prepare(Values{"group": "support", "entity": "e9", "model": "small-1", "dry-run": true, "reason": "try"})
	if err != nil {
		t.Fatal(err)
	}
	if bodyOf(t, req) != `{"entity":"e9","group":"support","model":"small-1"}` || req.Query.Get("dry_run") != "true" ||
		req.Header[core.HeaderReason] != "try" {
		t.Fatalf("pick set on a group: %+v, body %s", req, bodyOf(t, req))
	}
	if _, err := set.Prepare(Values{"op": "support.pickable", "tenant": "t2"}); err == nil || err.Error() != "--model is required" {
		t.Fatalf("pick set with no model: %v", err)
	}

	list := mustFind(t, "pick", "list")
	if list.Write || list.CLIOnly || ToolName(list) != "pick_list" {
		t.Fatalf("pick list: write %v, CLI only %v", list.Write, list.CLIOnly)
	}
	req, err = list.Prepare(Values{"op": "support.pickable", "tenant": "t2", "entity": "e9", "group": "support", "limit": 20, "cursor": "c1"})
	if err != nil {
		t.Fatal(err)
	}
	want := url.Values{"operation": {"support.pickable"}, "tenant": {"t2"}, "entity": {"e9"}, "group": {"support"}, "limit": {"20"}, "cursor": {"c1"}}
	if req.Method != "GET" || req.Path != "/admin/v1/picks" || req.Query.Encode() != want.Encode() || req.Body != nil || req.Header != nil {
		t.Fatalf("pick list: %+v", req)
	}
	if req, err = list.Prepare(Values{}); err != nil || len(req.Query) != 0 {
		t.Fatalf("pick list with no flags: %+v, %v", req, err)
	}

	del := mustFind(t, "pick", "delete")
	if !del.Write || del.CLIOnly || ToolName(del) != "pick_delete" {
		t.Fatalf("pick delete: write %v, CLI only %v", del.Write, del.CLIOnly)
	}
	req, err = del.Prepare(Values{"op": "support.pickable", "tenant": "t2"})
	if err != nil {
		t.Fatal(err)
	}
	want = url.Values{"operation": {"support.pickable"}, "tenant": {"t2"}}
	if req.Method != "DELETE" || req.Path != "/admin/v1/picks" || req.Query.Encode() != want.Encode() || req.Body != nil ||
		req.Header[core.HeaderReason] != "bobr pick delete" {
		t.Fatalf("pick delete: %+v", req)
	}
}

func TestPrintPickWrite(t *testing.T) {
	const pick = `"pick":{"project":"demo","operation":"support.pickable","tenant":"t2","entity":"e9","model":"alt-1","set_at":"2026-11-24T12:00:00Z","set_by":"app"}`
	const groupPick = `"pick":{"project":"demo","group":"support","tenant":"t7","model":"alt-1","set_at":"2026-11-24T12:00:00Z","set_by":"app"}`
	for _, c := range []struct{ body, want string }{
		{`{` + pick + `,"change":{"id":7,"kind":"pick","after":{"model":"alt-1"}}}`,
			"Set pick: operation support.pickable, tenant t2, entity e9 picks alt-1.\n"},
		{`{` + groupPick + `,"change":{"id":7,"kind":"pick","after":{"model":"alt-1"}}}`,
			"Set pick: group support, tenant t7 picks alt-1.\n"},
		{`{` + pick + `,"change":null}`,
			"Pick unchanged: operation support.pickable, tenant t2, entity e9 already picks alt-1.\n"},
		{`{` + pick + `,"change":{"id":8,"kind":"pick","before":{"model":"alt-1"}}}`,
			"Deleted pick: operation support.pickable, tenant t2, entity e9 no longer picks alt-1.\n"},
		{`{` + pick + `,"change":{"id":0,"kind":"pick","after":{"model":"alt-1"}}}`,
			"dry run: operation support.pickable, tenant t2, entity e9 would pick alt-1; nothing was written\n"},
		{`{` + pick + `,"change":{"id":0,"kind":"pick","before":{"model":"alt-1"}}}`,
			"dry run: the pick of alt-1 for operation support.pickable, tenant t2, entity e9 would be deleted; nothing was written\n"},
	} {
		var out bytes.Buffer
		if err := printPickWrite(&out, []byte(c.body)); err != nil {
			t.Fatalf("%s: %v", c.body, err)
		}
		if out.String() != c.want {
			t.Errorf("printed %q, want %q", out.String(), c.want)
		}
	}
	if err := printPickWrite(&bytes.Buffer{}, []byte(`{"pick":null,"change":null}`)); err == nil {
		t.Error("an answer with no pick printed")
	}
}

func TestPrintPicks(t *testing.T) {
	var out bytes.Buffer
	body := `{"picks":[
		{"project":"demo","group":"support","tenant":"t7","model":"alt-1","set_at":"2026-11-24T12:00:00.5Z","set_by":"app"},
		{"project":"demo","operation":"support.pickable","entity":"e9","model":"small-1","set_at":"2026-11-24T13:00:00Z","set_by":"admin"}
	],"next_cursor":"abc"}`
	if err := printPicks(&out, []byte(body)); err != nil {
		t.Fatal(err)
	}
	const want = "SCOPE                       TENANT  ENTITY  MODEL    SET_BY  SET_AT\n" +
		"group support               t7      -       alt-1    app     2026-11-24T12:00:00Z\n" +
		"operation support.pickable  -       e9      small-1  admin   2026-11-24T13:00:00Z\n" +
		"next cursor: abc\n"
	if out.String() != want {
		t.Fatalf("printed:\n%s\nwant:\n%s", out.String(), want)
	}
	out.Reset()
	if err := printPicks(&out, []byte(`{"picks":[],"next_cursor":""}`)); err != nil || out.String() != "no stored picks\n" {
		t.Fatalf("an empty page printed %q, %v", out.String(), err)
	}
}
