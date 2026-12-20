// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package refs_test

import (
	"encoding/json"
	"maps"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/refs"
)

// everyRole is a project with a field of every role: each settings block level, a variant, picks, prompts with a
// label, budgets and rate limits with every scope, a family, judges, a suite, an experiment and an alert.
func everyRole() refs.Objects {
	return refs.Objects{
		core.KindModel: {
			"small-1": json.RawMessage(`{"types":["chat"],"route":[{"vendors":[{"vendor":"fake-a","vendor_model":"a-1"}]},` +
				`{"vendors":[{"vendor":"fake-b","vendor_model":"b-1","rate_limit":"entry-cap"}]}]}`),
			"large-1": json.RawMessage(`{"types":["chat"],"route":[{"vendors":[{"vendor":"fake-a","vendor_model":"a-2"}]}]}`),
		},
		core.KindFamily: {"swift": json.RawMessage(`{"catalog_family":"acme/swift","current":"small-1"}`)},
		core.KindSettings: {"project": json.RawMessage(`{"defaults":{"model":"small-1","vendors":["fake-a"],` +
			`"prompt":{"name":"support-reply","label":"production"},"picks":{"models":[{"model":"large-1"}]}},"admin_only":["support"]}`)},
		core.KindGroup: {"support": json.RawMessage(`{"settings":{"model":"swift","prompt":{"name":"support-reply"}}}`)},
		core.KindOperation: {"support.reply": json.RawMessage(`{"group":"support","type":"chat","budget_model":"large-1",` +
			`"settings":{"vendors":["fake-b"]},` +
			`"variants":[{"name":"a","weight":1},{"name":"b","weight":1,"settings":{"model":"large-1","picks":{"models":[{"model":"small-1"}]}}}]}`)},
		core.KindOverride: {
			"t0": json.RawMessage(`{"tenant":"t0","operation":"support.reply","settings":{"model":"small-1"}}`),
			"t1": json.RawMessage(`{"tenant":"t1","group":"support","settings":{"max_tokens":10}}`),
		},
		core.KindExperiment: {"reply-ab": json.RawMessage(`{"operation":"support.reply","control":"a","primary":{"metric":"cost_per_call"}}`)},
		core.KindBudget: {
			"team-cap": json.RawMessage(`{"match":{"model":["small-1"],"group":["support"],"operation":["support.reply"]},` +
				`"exclude":{"model":["swift"]},"limit":10,"switch_to":"large-1","exempt":[{"models":["small-1"],"until":"2099-01-01T00:00:00Z"}]}`),
			"vendor-cap": json.RawMessage(`{"match":{"vendor":["fake-a"]},"exclude":{"vendor":["fake-b"],"group":["support"]},"limit":10}`),
		},
		core.KindRateLimit: {"reply-rpm": json.RawMessage(`{"match":{"model":["small-1"],"group":["support"],"operation":["support.reply"]},` +
			`"exclude":{"model":["large-1"]},"rpm":5}`)},
		core.KindJudge: {
			"helpful": json.RawMessage(`{"rubric":"helpful","kind":"classify","model":"small-1"}`),
			"panel":   json.RawMessage(`{"rubric":"helpful","kind":"classify","panel":["small-1","large-1"]}`),
		},
		core.KindSuite: {"reply-gold": json.RawMessage(`{"operation":"support.reply","dataset":"support-gold",` +
			`"scorers":[{"name":"helpful","type":"judge","judge":"helpful"}]}`)},
		core.KindAlert: {"errors": json.RawMessage(`{"measure":"error_rate","window":"5m","condition":{"op":">","value":0.5},"notify":["hook"]}`)},
	}
}

// at reads the value at an RFC 6901 pointer of spec; ok is false when the pointer leads nowhere.
func at(t *testing.T, spec json.RawMessage, path string) (any, bool) {
	t.Helper()
	var node any
	if err := json.Unmarshal(spec, &node); err != nil {
		t.Fatal(err)
	}
	for _, tok := range strings.Split(path[1:], "/") {
		tok = strings.NewReplacer("~1", "/", "~0", "~").Replace(tok)
		switch n := node.(type) {
		case map[string]any:
			v, ok := n[tok]
			if !ok {
				return nil, false
			}
			node = v
		case []any:
			i, err := strconv.Atoi(tok)
			if err != nil || i < 0 || i >= len(n) {
				return nil, false
			}
			node = n[i]
		default:
			return nil, false
		}
	}
	return node, true
}

// TestEveryPointerNamesTheTarget checks, for every reference Find gives in a project with a field of every role,
// that its pointer leads to the target's name in the holder's own spec, and that Rewrite at that pointer moves the
// reference to the new name: the contract the replace and rename tasks build on.
func TestEveryPointerNamesTheTarget(t *testing.T) {
	objs := everyRole()
	for kind, specs := range objs {
		for name, spec := range specs {
			if _, err := core.DecodeSpec(kind, spec); err != nil {
				t.Fatalf("fixture %s %s does not decode: %v", kind, name, err)
			}
		}
	}
	targets := map[core.Kind][]string{
		core.KindModel: {"small-1", "large-1"}, core.KindFamily: {"swift"}, core.KindVendor: {"fake-a", "fake-b"},
		core.KindRateLimit: {"entry-cap"}, core.KindGroup: {"support"}, core.KindOperation: {"support.reply"},
		core.KindPrompt: {"support-reply"}, core.KindPromptLabels: {"support-reply"}, core.KindRubric: {"helpful"},
		core.KindJudge: {"helpful"}, "dataset": {"support-gold"}, core.KindSettings: {"project"},
	}
	roles := map[string]bool{}
	for kind, names := range targets {
		for _, name := range names {
			for _, r := range refs.Find(objs, kind, name) {
				roles[r.Role] = true
				if r.ID != core.ReferenceID(r.Kind, r.Name, r.Path) {
					t.Errorf("%s: id is not %s", r.ID, core.ReferenceID(r.Kind, r.Name, r.Path))
				}
				spec := objs[r.Kind][r.Name]
				v, ok := at(t, spec, r.Path)
				want := name
				switch {
				case r.Role == "alert_channel": // a channel of the settings object, not its name
					want = "hook"
				case strings.HasSuffix(r.Path, "/prompt/label"): // the label of the prompt the labels object belongs to
					want = "production"
					if n, _ := at(t, spec, strings.TrimSuffix(r.Path, "label")+"name"); n != name {
						t.Errorf("Find(%s, %s): %s sits beside prompt %v", kind, name, r.ID, n)
					}
				}
				if !ok || v != want {
					t.Errorf("Find(%s, %s): %s leads to %v (found %v), want %q", kind, name, r.ID, v, ok, want)
					continue
				}
				if r.Role == "alert_channel" || strings.HasSuffix(r.Path, "/prompt/label") {
					continue
				}
				// Rewrite at the pointer: the spec still decodes, and the field now names the new name instead.
				moved, err := refs.Rewrite(spec, r.Path, name+"-x")
				if err != nil {
					t.Fatalf("Rewrite %s: %v", r.ID, err)
				}
				if _, err := core.DecodeSpec(r.Kind, moved); err != nil {
					t.Errorf("Rewrite %s: the spec no longer decodes: %v", r.ID, err)
					continue
				}
				after := maps.Clone(objs)
				after[r.Kind] = maps.Clone(objs[r.Kind])
				after[r.Kind][r.Name] = moved
				ids := func(name string) []string {
					var out []string
					for _, got := range refs.Find(after, kind, name) {
						out = append(out, got.ID)
					}
					return out
				}
				if slices.Contains(ids(name), r.ID) || !slices.Contains(ids(name+"-x"), r.ID) {
					t.Errorf("Rewrite %s to %s-x: Find(%s) = %q, Find(%s-x) = %q", r.ID, name, name, ids(name), name, ids(name+"-x"))
				}
			}
		}
	}
	// Every role of the table, and no other: the replace and rename tasks decide on these codes.
	want := []string{"admin_only", "alert_channel", "budget_exclude", "budget_exempt", "budget_match", "budget_model",
		"budget_switch_to", "experiment_operation", "family_current", "group", "judge_model", "judge_rubric", "model",
		"override_group", "override_operation", "pick", "prompt_binding", "rate_limit_exclude", "rate_limit_match", "route",
		"route_rate_limit", "suite_dataset", "suite_judge", "suite_operation", "vendor_order"}
	if got := slices.Sorted(maps.Keys(roles)); !slices.Equal(got, want) {
		t.Fatalf("roles %q, want %q", got, want)
	}
}
