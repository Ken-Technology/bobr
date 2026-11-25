// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package catalog_test

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/Ken-Technology/bobr/internal/catalog"
	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/fakevendor"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
)

func TestAbStopBuild(t *testing.T) {
	for _, tc := range []struct {
		words  []string
		values catalog.Values
		path   string
		body   string // the JSON body; "" for none
	}{
		{[]string{"ab", "stop"}, catalog.Values{"name": "exp1"}, "/admin/v1/experiments/exp1/stop", ""},
		{[]string{"ab", "conclude"}, catalog.Values{"name": "exp1", "ship": "default"}, "/admin/v1/experiments/exp1/conclude", `{"ship":"default"}`},
	} {
		c, rest, ok := catalog.Find(tc.words)
		if !ok || len(rest) != 0 {
			t.Fatalf("%v: not found", tc.words)
		}
		req, err := c.Prepare(tc.values)
		if err != nil {
			t.Fatalf("%v: %v", tc.words, err)
		}
		body := ""
		if req.Body != nil {
			b, _ := json.Marshal(req.Body)
			body = string(b)
		}
		if req.Method != "POST" || req.Path != tc.path || body != tc.body || req.Header[core.HeaderReason] == "" {
			t.Errorf("%v: %s %s %s %v, want POST %s %s with a reason", tc.words, req.Method, req.Path, body, req.Header, tc.path, tc.body)
		}
	}
	conclude, _, _ := catalog.Find([]string{"ab", "conclude"})
	if _, err := conclude.Prepare(catalog.Values{"name": "exp1"}); err == nil || !strings.Contains(err.Error(), "--ship") {
		t.Errorf("ab conclude without --ship: %v, want a usage error naming --ship", err)
	}
}

func TestAbLifecycleToolNames(t *testing.T) {
	for words, tool := range map[string]string{"ab stop": "ab_stop", "ab conclude": "ab_conclude"} {
		c, _, ok := catalog.Find(strings.Fields(words))
		if !ok || catalog.ToolName(c) != tool || !c.Write || c.NeedsReason || c.CLIOnly {
			t.Errorf("%s: found %v, tool %s, Write %v, NeedsReason %v, CLIOnly %v; want tool %s, a write that needs no reason, on MCP",
				words, ok, catalog.ToolName(c), c.Write, c.NeedsReason, c.CLIOnly, tool)
		}
	}
}

func TestAbStopConcludeCLI(t *testing.T) {
	srv := servertest.Start(t)
	srv.RegisterSlice(t, fakevendor.Start(t), fakevendor.Start(t))
	for _, o := range []struct{ path, spec string }{
		{"operation/support.reply", `{"group":"support","type":"chat","settings":{"model":"small-1"},` +
			`"variants":[{"name":"default","weight":90},{"name":"concise","weight":10}]}`},
		{"experiment/exp1", `{"operation":"support.reply","primary":{"metric":"cost_per_call"}}`},
	} {
		if resp, body := srv.Do(t, "PUT", "/admin/v1/objects/"+o.path, `{"spec":`+o.spec+`}`, core.HeaderReason, "test"); resp.StatusCode != 200 {
			t.Fatalf("put %s: %d %s", o.path, resp.StatusCode, body)
		}
	}
	srv.MustCLI(t, "ab", "start", "exp1")

	resp, body := srv.Do(t, "POST", "/admin/v1/keys", `{"name":"reader","role":"read"}`, core.HeaderReason, "test")
	var key struct {
		Key string `json:"key"`
	}
	if err := json.Unmarshal(body, &key); err != nil || resp.StatusCode != 201 {
		t.Fatalf("create the read key: %d %s", resp.StatusCode, body)
	}
	admin := srv.Env["BOBR_KEY"]
	srv.Env["BOBR_KEY"] = key.Key
	if _, stderr, code := srv.CLI(t, "ab", "stop", "exp1"); code != 5 || !strings.Contains(stderr, "forbidden") {
		t.Fatalf("ab stop with a read key: exit %d, stderr %q; want exit 5 and forbidden (403)", code, stderr)
	}
	srv.Env["BOBR_KEY"] = admin

	if out := srv.MustCLI(t, "ab", "stop", "exp1"); !strings.HasPrefix(out, "experiment exp1 is now version ") {
		t.Fatalf("ab stop printed %q", out)
	}
	out := srv.MustCLI(t, "ab", "conclude", "exp1", "--ship", "default", "--reason", "done")
	if !strings.Contains(out, "operation support.reply is now version ") || !strings.Contains(out, "experiment exp1 is now version ") {
		t.Fatalf("ab conclude printed %q", out)
	}
	var obj struct {
		Spec core.ExperimentSpec `json:"spec"`
	}
	if err := json.Unmarshal([]byte(srv.MustCLI(t, "get", "experiment", "exp1", "--json")), &obj); err != nil {
		t.Fatal(err)
	}
	if obj.Spec.State != core.ExperimentConcluded || obj.Spec.Shipped != "default" {
		t.Fatalf("get experiment exp1: %+v, want concluded with default shipped", obj.Spec)
	}
}
