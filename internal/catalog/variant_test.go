// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package catalog_test

import (
	"bytes"
	"context"
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/Ken-Technology/bobr/internal/catalog"
	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/fakevendor"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
)

// variantCommand finds the command bobr variant <word>.
func variantCommand(t *testing.T, word string) catalog.Command {
	t.Helper()
	c, rest, ok := catalog.Find([]string{"variant", word})
	if !ok || len(rest) != 0 {
		t.Fatalf("no command variant %s", word)
	}
	return c
}

// variantBody is req's body as a generic JSON value, nil for none.
func variantBody(t *testing.T, req catalog.Request) any {
	t.Helper()
	if req.Body == nil {
		return nil
	}
	b, err := json.Marshal(req.Body)
	if err != nil {
		t.Fatal(err)
	}
	var v any
	if err := json.Unmarshal(b, &v); err != nil {
		t.Fatal(err)
	}
	return v
}

// jsonValue is s decoded as a generic JSON value.
func jsonValue(t *testing.T, s string) any {
	t.Helper()
	var v any
	if err := json.Unmarshal([]byte(s), &v); err != nil {
		t.Fatalf("%v: %s", err, s)
	}
	return v
}

func TestVariantAddBuild(t *testing.T) {
	add := variantCommand(t, "add")
	for _, tc := range []struct {
		values catalog.Values
		body   string
	}{
		{catalog.Values{"op": "support.reply", "name": "concise", "model": "small-2", "prompt": "p1@staging"},
			`{"name":"concise","weight":0,"settings":{"model":"small-2","prompt":{"name":"p1","label":"staging"}}}`},
		{catalog.Values{"op": "support.reply", "name": "concise", "prompt": "p1"},
			`{"name":"concise","weight":0,"settings":{"prompt":{"name":"p1"}}}`},
		{catalog.Values{"op": "support.reply", "name": "concise", "weight": 5, "max-tokens": 256, "temperature": 0.2},
			`{"name":"concise","weight":5,"settings":{"max_tokens":256,"temperature":0.2}}`},
		{catalog.Values{"op": "support.reply", "name": "concise"}, `{"name":"concise","weight":0}`},
	} {
		req, err := add.Prepare(tc.values)
		if err != nil {
			t.Fatalf("%v: %v", tc.values, err)
		}
		if req.Method != "POST" || req.Path != "/admin/v1/operations/support.reply/variants" {
			t.Errorf("%v: %s %s", tc.values, req.Method, req.Path)
		}
		if got := variantBody(t, req); !reflect.DeepEqual(got, jsonValue(t, tc.body)) {
			t.Errorf("%v: body %v, want %s", tc.values, got, tc.body)
		}
		if req.Header[core.HeaderReason] != "" {
			t.Errorf("%v: note %q, want none", tc.values, req.Header[core.HeaderReason])
		}
	}
	for _, bad := range []string{"@x", "P1@x"} {
		if _, err := add.Prepare(catalog.Values{"op": "support.reply", "name": "concise", "prompt": bad}); err == nil {
			t.Errorf("--prompt %s: no error", bad)
		}
	}
}

func TestVariantSetBuild(t *testing.T) {
	set := variantCommand(t, "set")
	for _, tc := range []struct {
		values catalog.Values
		body   string
	}{
		{catalog.Values{"weight": 0}, `{"weight":0}`},
		{catalog.Values{"max-tokens": 128}, `{"settings":{"max_tokens":128}}`},
		{catalog.Values{"weight": 10, "model": "small-2"}, `{"weight":10,"settings":{"model":"small-2"}}`},
		// A prompt replaces the stored one whole, so a label or version it does not give is removed.
		{catalog.Values{"prompt": "p1"}, `{"settings":{"prompt":{"name":"p1","label":null,"version":null}}}`},
		{catalog.Values{"privacy": "zdr"}, `{"settings":{"privacy":{"zdr":true,"no_training":null,"regions":null}}}`},
		// --thinking '' is a null, which clears the variant's own level.
		{catalog.Values{"thinking": ""}, `{"settings":{"thinking":null}}`},
		{catalog.Values{"model": "small-2", "thinking": ""}, `{"settings":{"model":"small-2","thinking":null}}`},
		{catalog.Values{"thinking": "high"}, `{"settings":{"thinking":"high"}}`},
	} {
		tc.values["op"], tc.values["name"] = "support.reply", "concise"
		req, err := set.Prepare(tc.values)
		if err != nil {
			t.Fatalf("%v: %v", tc.values, err)
		}
		if req.Method != "PATCH" || req.Path != "/admin/v1/operations/support.reply/variants/concise" {
			t.Errorf("%v: %s %s", tc.values, req.Method, req.Path)
		}
		if got := variantBody(t, req); !reflect.DeepEqual(got, jsonValue(t, tc.body)) {
			t.Errorf("%v: body %v, want %s", tc.values, got, tc.body)
		}
	}
	req, err := set.Prepare(catalog.Values{"op": "support.reply", "name": "concise", "weight": 10, "dry-run": true})
	if err != nil || req.Query.Get("dry_run") != "true" || req.Header[core.HeaderReason] != "" {
		t.Errorf("set --weight 10 --dry-run: %+v, %v; want dry_run=true and no note", req, err)
	}
	_, err = set.Prepare(catalog.Values{"op": "support.reply", "name": "concise"})
	if err == nil || !strings.Contains(err.Error(), "--weight") || !strings.Contains(err.Error(), "--model") || !strings.Contains(err.Error(), "--prompt") {
		t.Errorf("set with no flag: %v, want an error naming --weight and the settings flags", err)
	}
}

func TestVariantRmBuild(t *testing.T) {
	req, err := variantCommand(t, "rm").Prepare(catalog.Values{"op": "support.reply", "name": "concise"})
	if err != nil || req.Method != "DELETE" || req.Path != "/admin/v1/operations/support.reply/variants/concise" || req.Body != nil {
		t.Fatalf("rm: %+v, %v", req, err)
	}
	if req.Header[core.HeaderReason] != "" {
		t.Errorf("rm note %q, want none", req.Header[core.HeaderReason])
	}
}

func TestVariantListPrint(t *testing.T) {
	list := variantCommand(t, "list")
	req, err := list.Prepare(catalog.Values{"op": "support.reply"})
	if err != nil || req.Method != "GET" || req.Path != "/admin/v1/objects/operation/support.reply" {
		t.Fatalf("list: %+v, %v", req, err)
	}
	for _, tc := range []struct {
		spec string
		rows [][]string
	}{
		{`{"group":"support","type":"chat","settings":{"model":"small-1"},"variants":[{"name":"default","weight":90},` +
			`{"name":"concise","weight":10,"settings":{"model":"small-2"}}]}`,
			[][]string{{"default", "90", "90%", "small-1"}, {"concise", "10", "10%", "small-2"}}},
		{`{"group":"support","type":"chat","variants":[{"name":"a","weight":1},{"name":"b","weight":2,"settings":{"model":"small-2"}}]}`,
			[][]string{{"a", "1", "33.3%", "-"}, {"b", "2", "66.7%", "small-2"}}},
		{`{"group":"support","type":"chat","settings":{"model":"small-1"}}`, [][]string{{"default", "100", "100%", "small-1"}}},
		{`{"group":"support","type":"chat","variants":[{"name":"default","weight":100},{"name":"concise","weight":0}]}`,
			[][]string{{"default", "100", "100%", "-"}, {"concise", "0", "0%", "-"}}},
	} {
		var out bytes.Buffer
		body := `{"project":"demo","kind":"operation","name":"support.reply","version":3,"spec":` + tc.spec + `}`
		if err := list.Print(&out, []byte(body)); err != nil {
			t.Fatalf("%s: %v", tc.spec, err)
		}
		lines := strings.Split(strings.TrimRight(out.String(), "\n"), "\n")
		var rows [][]string
		for _, l := range lines[1:] {
			rows = append(rows, strings.Fields(l))
		}
		if !reflect.DeepEqual(strings.Fields(lines[0]), []string{"NAME", "WEIGHT", "SHARE", "MODEL"}) || !reflect.DeepEqual(rows, tc.rows) {
			t.Errorf("%s printed:\n%s\nwant rows %v", tc.spec, out.String(), tc.rows)
		}
	}
}

func TestVariantToolNames(t *testing.T) {
	for word, write := range map[string]bool{"add": true, "set": true, "rm": true, "list": false} {
		c := variantCommand(t, word)
		if got := catalog.ToolName(c); got != "variant_"+word || c.CLIOnly || c.Write != write {
			t.Errorf("variant %s: tool %q, CLIOnly %v, Write %v; want tool variant_%s, served over MCP, Write %v",
				word, got, c.CLIOnly, c.Write, word, write)
		}
	}
}

func TestVariantCLI(t *testing.T) {
	srv := servertest.Start(t)
	srv.RegisterSlice(t, fakevendor.Start(t), nil)
	ctx := context.Background()
	variants := func() []core.Variant {
		t.Helper()
		obj, err := srv.Store.GetObject(ctx, "demo", core.KindOperation, "support.reply")
		if err != nil {
			t.Fatal(err)
		}
		var spec core.OperationSpec
		if err := json.Unmarshal(obj.Spec, &spec); err != nil {
			t.Fatal(err)
		}
		return spec.Variants
	}

	srv.MustCLI(t, "variant", "add", "support.reply", "concise", "--model", "small-1")
	out, errOut, code := srv.CLI(t, "variant", "set", "support.reply", "concise", "--weight", "10", "--dry-run")
	if code != 0 || !strings.HasPrefix(out, "dry run: operation support.reply would be version ") || strings.Count(out, "\n") != 1 {
		t.Fatalf("variant set --dry-run: exit %d\nstdout: %s\nstderr: %s", code, out, errOut)
	}
	want := []core.Variant{{Name: "default", Weight: 100}, {Name: "concise", Settings: core.Settings{Model: "small-1"}}}
	if got := variants(); !reflect.DeepEqual(got, want) {
		t.Fatalf("after the dry run: %+v, want %+v", got, want)
	}

	var obj core.Object
	if err := json.Unmarshal([]byte(srv.MustCLI(t, "variant", "list", "support.reply", "--json")), &obj); err != nil {
		t.Fatal(err)
	}
	var spec core.OperationSpec
	if err := json.Unmarshal(obj.Spec, &spec); err != nil || !reflect.DeepEqual(spec.Variants, want) {
		t.Fatalf("variant list --json: %s, %v; want the variants %+v", obj.Spec, err, want)
	}

	srv.MustCLI(t, "variant", "set", "support.reply", "concise", "--weight", "10")
	chs, err := srv.Store.ListChanges(ctx, "demo", core.KindOperation, "support.reply", 0, 1)
	if err != nil || len(chs) != 1 || chs[0].Reason != "" {
		t.Fatalf("the newest change: %+v, %v; want no note", chs, err)
	}
	list := srv.MustCLI(t, "variant", "list", "support.reply")
	if !strings.Contains(list, "concise") || !strings.Contains(list, "9.1%") || !strings.Contains(list, "90.9%") {
		t.Fatalf("variant list:\n%s\nwant default at 90.9%% and concise at 9.1%%", list)
	}

	srv.MustCLI(t, "variant", "rm", "support.reply", "concise")
	if got := variants(); !reflect.DeepEqual(got, []core.Variant{{Name: "default", Weight: 100}}) {
		t.Fatalf("after variant rm: %+v", got)
	}
}
