// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package catalog

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
)

func TestModelReplaceCommand(t *testing.T) {
	c, rest, ok := Find([]string{"model", "replace"})
	if !ok || len(rest) != 0 || !c.Write || ToolName(c) != "model_replace" || c.Usage() != "model replace <from>" {
		t.Fatalf("model replace: ok %v, write %v, tool %s, usage %q", ok, c.Write, ToolName(c), c.Usage())
	}
	id := "operation/support.reply#/settings/model"
	req, err := c.Prepare(Values{"from": "small-1, small-2", "with": "large-1", "only": []string{id}, "thinking": []string{id + "=high"},
		"catalog": "acme/large-1", "vendor-model": []string{"fake-c=c-large-1"}, "reason": "demo"})
	if err != nil {
		t.Fatal(err)
	}
	body, _ := json.Marshal(req.Body)
	want := `{"create":{"catalog":"acme/large-1","vendor_models":{"fake-c":"c-large-1"}},"from":["small-1","small-2"],` +
		`"refs":["operation/support.reply#/settings/model"],"thinking":{"operation/support.reply#/settings/model":"high"},"to":"large-1"}`
	if req.Method != "POST" || req.Path != "/admin/v1/models/replace" || string(body) != want {
		t.Fatalf("request %s %s %s", req.Method, req.Path, body)
	}
	req, err = c.Prepare(Values{"from": "small-1", "with": "large-1", "dry-run": true, "reason": "demo"})
	if body, _ := json.Marshal(req.Body); err != nil || string(body) != `{"from":["small-1"],"to":"large-1"}` || req.Query.Get("dry_run") != "true" {
		t.Fatalf("minimal: %s %v", body, err)
	}
	for _, tc := range []struct {
		v    Values
		want string
	}{
		{Values{"from": "small-1", "reason": "demo"}, "--with is required"},
		{Values{"from": " , ", "with": "large-1", "reason": "demo"}, "<from> names no model"},
		{Values{"from": "small-1", "with": "large-1", "thinking": []string{"high"}, "reason": "demo"}, `--thinking "high": want <place id>=<level>`},
		{Values{"from": "small-1", "with": "large-1", "vendor-model": []string{"fake-a"}, "reason": "demo"}, `--vendor-model "fake-a": want vendor=id`},
	} {
		if _, err := c.Prepare(tc.v); err == nil || err.Error() != tc.want {
			t.Errorf("%v: %v, want %q", tc.v, err, tc.want)
		}
	}
}

func TestPrintReplace(t *testing.T) {
	body := `{"compare":{"from":[{"name":"small-1","exists":true,"price_input":1,"price_output":2,"context_window":128000,
		"thinking_levels":["low","medium","high"],"vendors":["fake-a","fake-b"]}],
	  "to":{"name":"large-1","exists":true,"price_input":3,"price_output":15,"context_window":0,"thinking_levels":["medium","high"],"vendors":["fake-a"]}},
	 "refs":[{"id":"budget/team-cap#/match/model/0","field":"match models","action":"add","ticked":true},
	  {"id":"operation/support.reply#/settings/model","field":"model","action":"swap","ticked":true,"thinking":"low","new_thinking":"medium",
	   "thinking_note":"low is not a level of large-1: it will use medium"},
	  {"id":"override/t0#/settings/model","field":"model","action":"swap","ticked":false}],
	 "created":null,"change_set":{"id":0},"changes":[{"id":0},{"id":0}],
	 "warnings":[{"name":"replace","ok":false,"message":"family swift follows acme/swift: the catalog may move its current model again","advisory":true},
	  {"name":"store-check","ok":false,"message":"an example store warning"}]}`
	want := []string{
		"dry run: replacing small-1 with large-1 would change 2 objects; nothing was written",
		"small-1: 1/2 USD per million tokens in/out; context 128000; thinking low, medium, high; vendors fake-a, fake-b",
		"large-1: 3/15 USD per million tokens in/out; context unknown; thinking medium, high; vendors fake-a",
		"PLACE FIELD CHANGE THINKING",
		"budget/team-cap#/match/model/0 match models add",
		"operation/support.reply#/settings/model model swap low -> medium",
		"override/t0#/settings/model model skipped",
		"note: operation/support.reply#/settings/model: low is not a level of large-1: it will use medium",
		"warn: family swift follows acme/swift: the catalog may move its current model again",
		"warn: store-check: an example store warning",
	}
	wantLines(t, body, want)

	// An apply in one set; the model it adds; a problem the preview names.
	wantLines(t, `{"compare":{"from":[{"name":"small-1","exists":true,"price_input":1,"price_output":2,"thinking_levels":[],"vendors":["fake-a"]}],
	  "to":{"name":"small-3","exists":false,"price_input":1,"price_output":2,"thinking_levels":[],"vendors":["fake-a"]}},
	 "refs":[{"id":"budget/team-cap#/match/model/0","field":"match models","action":"add","ticked":true}],
	 "created":{"kind":"model","name":"small-3"},"change_set":{"id":12},"changes":[{"id":51},{"id":52}]}`, []string{
		"replaced small-1 with small-3: 2 objects changed in change set 12",
		"small-1: 1/2 USD per million tokens in/out; context unknown; thinking none; vendors fake-a",
		"small-3: 1/2 USD per million tokens in/out; context unknown; thinking none; vendors fake-a; added as a copy of small-1",
		"PLACE FIELD CHANGE THINKING",
		"budget/team-cap#/match/model/0 match models add",
	})
	wantLines(t, `{"compare":{"from":[{"name":"small-1","exists":true,"vendors":["fake-a"]}],"to":{"name":"large-1","exists":true,"vendors":["fake-a"]}},
	 "refs":[{"id":"operation/support.classify#/settings/model","field":"model","action":"swap","ticked":true,
	   "problem":"large-1 is routed to none of the vendors this setting orders: fake-b"}],
	 "created":null,"change_set":null,"changes":[],
	 "refusal":"operation/support.classify#/settings/model: large-1 is routed to none of the vendors this setting orders: fake-b"}`, []string{
		"replacing small-1 with large-1 is refused: 1 place cannot take large-1; leave it out with --only",
		"small-1: 0/0 USD per million tokens in/out; context unknown; thinking none; vendors fake-a",
		"large-1: 0/0 USD per million tokens in/out; context unknown; thinking none; vendors fake-a",
		"PLACE FIELD CHANGE THINKING",
		"operation/support.classify#/settings/model model swap",
		"problem: operation/support.classify#/settings/model: large-1 is routed to none of the vendors this setting orders: fake-b",
	})
	// A refusal no ticked place explains: an operation left out that blocks, or the store's own check.
	wantLines(t, `{"compare":{"from":[{"name":"small-1","exists":true,"vendors":["fake-a","fake-b"]}],"to":{"name":"large-1","exists":true,"vendors":["fake-a"]}},
	 "refs":[{"id":"group/support#/settings/model","field":"model","action":"swap","ticked":true},
	  {"id":"operation/agents.plan#/settings/model","field":"model, from group support","action":"set","ticked":false,
	   "problem":"it takes its model from group support, which moves to large-1, and large-1 is routed to none of the vendors it orders: fake-b; leave group support out, or change its vendor order first"}],
	 "created":null,"change_set":null,"changes":[],
	 "refusal":"operation/agents.plan#/settings/model: it takes its model from group support, which moves to large-1, and large-1 is routed to none of the vendors it orders: fake-b; leave group support out, or change its vendor order first"}`, []string{
		"replacing small-1 with large-1 is refused: operation/agents.plan#/settings/model: it takes its model from group support, which moves to large-1, and large-1 is routed to none of the vendors it orders: fake-b; leave group support out, or change its vendor order first",
		"small-1: 0/0 USD per million tokens in/out; context unknown; thinking none; vendors fake-a, fake-b",
		"large-1: 0/0 USD per million tokens in/out; context unknown; thinking none; vendors fake-a",
		"PLACE FIELD CHANGE THINKING",
		"group/support#/settings/model model swap",
		"operation/agents.plan#/settings/model model, from group support skipped",
		"problem: operation/agents.plan#/settings/model: it takes its model from group support, which moves to large-1, and large-1 is routed to none of the vendors it orders: fake-b; leave group support out, or change its vendor order first",
	})
	wantLines(t, `{"compare":{"from":[{"name":"small-1","exists":true}],"to":{"name":"large-1","exists":true}},
	 "refs":[{"id":"operation/support.reply#/settings/model","field":"model","action":"swap","ticked":true}],
	 "created":null,"change_set":null,"changes":[{"id":7}]}`, []string{
		"replaced small-1 with large-1: 1 object changed (change 7)",
		"small-1: 0/0 USD per million tokens in/out; context unknown; thinking none; vendors none",
		"large-1: 0/0 USD per million tokens in/out; context unknown; thinking none; vendors none",
		"PLACE FIELD CHANGE THINKING",
		"operation/support.reply#/settings/model model swap",
	})
	// A model priced on its route reads each rate as a range across the route's prices, and its vendors by tier.
	wantLines(t, `{"compare":{"from":[{"name":"small-1","exists":true,"price_input":1,"price_output":2,"prices":[{"input":1,"output":2}],
		"vendors":["fake-a"],"tiers":[["fake-a"]]}],
	  "to":{"name":"mid-1","exists":true,"price_input":0.1113,"price_output":0.4451,
		"prices":[{"input":0.1113,"output":0.4451},{"input":0.2,"output":0.8}],"vendors":["fake-a","fake-b","fake-c"],"tiers":[["fake-a","fake-b"],["fake-c"]]}},
	 "refs":[],"created":null,"change_set":null,"changes":[]}`, []string{
		"replacing small-1 with mid-1 changes nothing",
		"small-1: 1/2 USD per million tokens in/out; context unknown; thinking none; vendors fake-a",
		"mid-1: 0.1113-0.2/0.4451-0.8 USD per million tokens in/out; context unknown; thinking none; vendors fake-a, fake-b -> fake-c",
		"PLACE FIELD CHANGE THINKING",
	})
}

// wantLines prints body with printReplace and compares each line's words with want's: columns are padded.
func wantLines(t *testing.T, body string, want []string) {
	t.Helper()
	var b strings.Builder
	if err := printReplace(&b, []byte(body)); err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimRight(b.String(), "\n"), "\n")
	if len(lines) != len(want) {
		t.Fatalf("got %d lines, want %d:\n%s", len(lines), len(want), b.String())
	}
	for i := range want {
		if !slices.Equal(strings.Fields(lines[i]), strings.Fields(want[i])) {
			t.Errorf("line %d: %q, want %q", i+1, lines[i], want[i])
		}
	}
}
