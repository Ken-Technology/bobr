// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package catalog

import (
	"bytes"
	"testing"
)

func TestRefsCommand(t *testing.T) {
	c, rest, ok := Find([]string{"refs"})
	if !ok || len(rest) != 0 || c.Write || ToolName(c) != "refs" || c.Usage() != "refs <kind> <name>" {
		t.Fatalf("refs: ok %v, write %v, tool %s, usage %q", ok, c.Write, ToolName(c), c.Usage())
	}
	req, err := c.Prepare(Values{"kind": "prompt", "name": "support/reply"})
	if err != nil || req.Method != "GET" || req.Path != "/admin/v1/objects/prompt/support%2Freply/references" {
		t.Fatalf("request %s %s %v", req.Method, req.Path, err)
	}
	// The settings object needs no name; a kind must be an object kind.
	if req, err := c.Prepare(Values{"kind": "settings"}); err != nil || req.Path != "/admin/v1/objects/settings/project/references" {
		t.Fatalf("settings: %s %v", req.Path, err)
	}
	if _, err := c.Prepare(Values{"kind": "widget", "name": "x"}); err == nil {
		t.Fatal("kind widget: no error")
	}

	var out bytes.Buffer
	body := []byte(`{"references":[{"id":"group/support#/settings/model","kind":"group","name":"support","path":"/settings/model",` +
		`"field":"model","role":"model","follows":["operation/support.classify"]},` +
		`{"id":"operation/support.reply#/budget_model","kind":"operation","name":"support.reply","path":"/budget_model","field":"budget model","role":"budget_model"}]}`)
	if err := c.PrintArgs(&out, Values{"kind": "model", "name": "small-1"}, body); err != nil {
		t.Fatal(err)
	}
	want := "OBJECT                   FIELD         ID\n" +
		"group support            model         group/support#/settings/model\n" +
		"operation support.reply  budget model  operation/support.reply#/budget_model\n" +
		"follow group support's model: operation support.classify\n"
	if out.String() != want {
		t.Fatalf("printed:\n%s\nwant:\n%s", out.String(), want)
	}
	out.Reset()
	if err := c.PrintArgs(&out, Values{"kind": "model", "name": "small-1"}, []byte(`{"references":[]}`)); err != nil ||
		out.String() != "nothing names model small-1\n" {
		t.Fatalf("empty: %q %v", out.String(), err)
	}
}
