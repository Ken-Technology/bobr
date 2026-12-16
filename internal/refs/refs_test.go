// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package refs_test

import (
	"encoding/json"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/refs"
)

func TestRewriteAndRemove(t *testing.T) {
	for _, tc := range []struct {
		name, spec, path string
		value            any
		remove           bool
		want, err        string
	}{
		{"set a key", `{"settings":{"model":"small-1","thinking":"low"}}`, "/settings/model", "large-1", false,
			`{"settings":{"model":"large-1","thinking":"low"}}`, ""},
		{"create missing objects", `{"group":"support","type":"chat"}`, "/settings/model", "large-1", false,
			`{"group":"support","settings":{"model":"large-1"},"type":"chat"}`, ""},
		{"an array element", `{"match":{"model":["small-1","embed-1"]}}`, "/match/model/1", "large-1", false,
			`{"match":{"model":["small-1","large-1"]}}`, ""},
		{"append", `{"match":{"model":["small-1"]}}`, "/match/model/-", "large-1", false,
			`{"match":{"model":["small-1","large-1"]}}`, ""},
		{"remove an element", `{"panel":["small-1","large-1"]}`, "/panel/0", nil, true, `{"panel":["large-1"]}`, ""},
		{"remove a key", `{"settings":{"model":"small-1","thinking":"low"}}`, "/settings/thinking", nil, true,
			`{"settings":{"model":"small-1"}}`, ""},
		{"remove a missing key", `{"settings":{"model":"small-1"}}`, "/variants/0/settings", nil, true,
			`{"settings":{"model":"small-1"}}`, ""},
		{"numbers keep their text", `{"limit":10.50,"match":{"model":["small-1"]}}`, "/match/model/0", "large-1", false,
			`{"limit":10.50,"match":{"model":["large-1"]}}`, ""},
		{"escaped tokens", `{"a/b":{"c~d":1}}`, "/a~1b/c~0d", 2, false, `{"a/b":{"c~d":2}}`, ""},
		{"an empty spec", ``, "/budget_model", "large-1", false, `{"budget_model":"large-1"}`, ""},
		{"html characters stay", `{"condition":{"op":">"},"notify":["hook"]}`, "/notify/0", "a&b", false,
			`{"condition":{"op":">"},"notify":["a&b"]}`, ""},
		{"a leading zero", `{"panel":["small-1","large-1"]}`, "/panel/01", "embed-1", false, "", "pointer /panel/01: no element 01"},
		{"index out of range", `{"panel":["small-1"]}`, "/panel/3", "large-1", false, "", "pointer /panel/3: no element 3"},
		{"remove past the end", `{"panel":["small-1"]}`, "/panel/1", nil, true, "", "pointer /panel/1: no element 1"},
		{"append inside a list", `{"panel":[{"m":1}]}`, "/panel/-/m", 2, false, "", "pointer /panel/-/m: no element -"},
		{"through a string", `{"group":"support"}`, "/group/name", "x", false, "",
			`pointer /group/name: "name" is inside a value that is not an object or a list`},
		{"the whole spec", `{}`, "", "large-1", false, "", `pointer "" must start with /`},
		{"not a pointer", `{}`, "settings/model", "large-1", false, "", `pointer "settings/model" must start with /`},
	} {
		var got json.RawMessage
		var err error
		if tc.remove {
			got, err = refs.Remove(json.RawMessage(tc.spec), tc.path)
		} else {
			got, err = refs.Rewrite(json.RawMessage(tc.spec), tc.path, tc.value)
		}
		switch {
		case tc.err != "" && (err == nil || err.Error() != tc.err):
			t.Errorf("%s: err %v, want %q", tc.name, err, tc.err)
		case tc.err == "" && (err != nil || string(got) != tc.want):
			t.Errorf("%s: %s %v, want %s", tc.name, got, err, tc.want)
		}
	}
}

// fixture is one project: every kind of field that can name small-1, support, fake-a or support.reply.
func fixture() refs.Objects {
	objs := refs.Objects{}
	add := func(kind core.Kind, name, spec string) {
		if objs[kind] == nil {
			objs[kind] = map[string]json.RawMessage{}
		}
		objs[kind][name] = json.RawMessage(spec)
	}
	add(core.KindVendor, "fake-a", `{"adapter":"openai","base_url":"http://127.0.0.1:9/v1"}`)
	add(core.KindModel, "small-1", `{"types":["chat"],"route":[{"vendors":[{"vendor":"fake-a","vendor_model":"a-1"}]}]}`)
	add(core.KindModel, "large-1", `{"types":["chat"],"route":[{"vendors":[{"vendor":"fake-a","vendor_model":"a-2"}]}]}`)
	add(core.KindSettings, "project", `{"defaults":{"model":"small-1"}}`)
	add(core.KindGroup, "support", `{"settings":{"model":"small-1","vendors":["fake-a"]}}`)
	add(core.KindGroup, "billing", `{}`)
	add(core.KindOperation, "support.reply", `{"group":"support","type":"chat","budget_model":"small-1","settings":{"model":"large-1"},`+
		`"variants":[{"name":"a","weight":50},{"name":"b","weight":50,"settings":{"model":"small-1"}}]}`)
	add(core.KindOperation, "support.classify", `{"group":"support","type":"chat"}`)
	add(core.KindOperation, "search.embed", `{"group":"billing","type":"chat"}`)
	add(core.KindBudget, "team-cap", `{"match":{"model":["large-1","small-1"]},"limit":10}`)
	add(core.KindFamily, "swift", `{"catalog_family":"acme/swift","current":"small-1"}`)
	add(core.KindOverride, "t0", `{"tenant":"t0","operation":"support.reply","settings":{"model":"small-1"}}`)
	return objs
}

func TestFindModel(t *testing.T) {
	got := refs.Find(fixture(), core.KindModel, "small-1")
	want := []core.Reference{
		{ID: "budget/team-cap#/match/model/1", Kind: core.KindBudget, Name: "team-cap", Path: "/match/model/1", Field: "match models", Role: "budget_match"},
		{ID: "family/swift#/current", Kind: core.KindFamily, Name: "swift", Path: "/current", Field: "current model", Role: "family_current"},
		{ID: "group/support#/settings/model", Kind: core.KindGroup, Name: "support", Path: "/settings/model", Field: "model", Role: "model",
			Follows: []string{"operation/support.classify"}},
		{ID: "operation/support.reply#/budget_model", Kind: core.KindOperation, Name: "support.reply", Path: "/budget_model", Field: "budget model", Role: "budget_model"},
		{ID: "operation/support.reply#/variants/1/settings/model", Kind: core.KindOperation, Name: "support.reply",
			Path: "/variants/1/settings/model", Field: "variant b model", Role: "model"},
		{ID: "override/t0#/settings/model", Kind: core.KindOverride, Name: "t0", Path: "/settings/model", Field: "model", Role: "model"},
		{ID: "settings/project#/defaults/model", Kind: core.KindSettings, Name: "project", Path: "/defaults/model", Field: "default model", Role: "model",
			Follows: []string{"operation/search.embed"}},
	}
	if !slices.EqualFunc(got, want, func(a, b core.Reference) bool {
		return a.ID == b.ID && a.Kind == b.Kind && a.Name == b.Name && a.Path == b.Path && a.Field == b.Field && a.Role == b.Role &&
			slices.Equal(a.Follows, b.Follows)
	}) {
		t.Fatalf("Find(model, small-1):\n got %+v\nwant %+v", got, want)
	}
}

// An Index answers what Find answers, and decodes each spec once: after its first Find, a change to the raw objects
// does not reach it, while Find reads them again.
func TestIndex(t *testing.T) {
	objs := fixture()
	x := refs.NewIndex(objs)
	for _, q := range []struct {
		kind core.Kind
		name string
	}{
		{core.KindModel, "small-1"}, {core.KindModel, "large-1"}, {core.KindVendor, "fake-a"}, {core.KindGroup, "support"},
		{core.KindOperation, "support.reply"}, {core.KindFamily, "swift"},
	} {
		if got, want := x.Find(q.kind, q.name), refs.Find(objs, q.kind, q.name); !reflect.DeepEqual(got, want) {
			t.Errorf("Index.Find(%s, %s) = %+v, want %+v", q.kind, q.name, got, want)
		}
	}
	// The group support no longer names small-1 in the raw objects; the index decoded it already.
	objs[core.KindGroup]["support"] = json.RawMessage(`{}`)
	names := func(rs []core.Reference) []string {
		var out []string
		for _, r := range rs {
			out = append(out, r.ID)
		}
		return out
	}
	if got := names(x.Find(core.KindModel, "small-1")); !slices.Contains(got, "group/support#/settings/model") {
		t.Fatalf("the index read the raw spec again: %v", got)
	}
	if got := names(refs.Find(objs, core.KindModel, "small-1")); slices.ContainsFunc(got, func(id string) bool { return strings.HasPrefix(id, "group/support#") }) {
		t.Fatalf("Find kept an old decode: %v", got)
	}
}

func TestFindOtherKinds(t *testing.T) {
	objs := fixture()
	ids := func(kind core.Kind, name string) []string {
		var out []string
		for _, r := range refs.Find(objs, kind, name) {
			out = append(out, r.ID+" "+r.Role)
		}
		return out
	}
	for _, tc := range []struct {
		kind core.Kind
		name string
		want []string
	}{
		{core.KindVendor, "fake-a", []string{"group/support#/settings/vendors/0 vendor_order",
			"model/large-1#/route/0/vendors/0/vendor route", "model/small-1#/route/0/vendors/0/vendor route"}},
		{core.KindGroup, "support", []string{"operation/support.classify#/group group", "operation/support.reply#/group group"}},
		{core.KindOperation, "support.reply", []string{"override/t0#/operation override_operation"}},
		{core.KindFamily, "swift", nil},
		{core.KindBudget, "team-cap", nil},
	} {
		if got := ids(tc.kind, tc.name); !slices.Equal(got, tc.want) {
			t.Errorf("Find(%s, %s) = %q, want %q", tc.kind, tc.name, got, tc.want)
		}
	}
}

// TestFindEveryRole names one object of each kind a field can name, from a project that holds every kind of field,
// and checks each field's role, pointer and words.
func TestFindEveryRole(t *testing.T) {
	objs := refs.Objects{}
	add := func(kind core.Kind, name, spec string) {
		if objs[kind] == nil {
			objs[kind] = map[string]json.RawMessage{}
		}
		objs[kind][name] = json.RawMessage(spec)
	}
	add(core.KindModel, "small-1", `{"types":["chat"],"route":[{"vendors":[{"vendor":"fake-a","vendor_model":"a-1"}]},`+
		`{"vendors":[{"vendor":"fake-b","vendor_model":"b-1","rate_limit":"entry-cap"}]}]}`)
	add(core.KindSettings, "project", `{"defaults":{"model":"swift","vendors":["fake-b"],"prompt":{"name":"support/reply","label":"production"},`+
		`"picks":{"models":[{"model":"large-1"},{"model":"swift"}]}},"admin_only":["support","support.reply"]}`)
	add(core.KindGroup, "support", `{"settings":{"prompt":{"name":"support/reply","label":"latest"}}}`)
	add(core.KindOperation, "support.reply", `{"group":"support","type":"chat","budget_model":"swift",`+
		`"variants":[{"name":"b","weight":1,"settings":{"vendors":["fake-a"],"prompt":{"name":"support/reply"},"picks":{"models":[{"model":"swift"}]}}}]}`)
	add(core.KindOverride, "t1", `{"tenant":"t1","group":"support","settings":{"max_tokens":10}}`)
	add(core.KindExperiment, "reply-ab", `{"operation":"support.reply","primary":{"metric":"cost_per_call"},"state":"stopped",`+
		`"started_at":"2026-01-01T00:00:00Z","ended_at":"2026-01-02T00:00:00Z"}`) // a stopped one names its operation too
	add(core.KindBudget, "team-cap", `{"match":{"group":["support"],"operation":["support.reply"]},`+
		`"exclude":{"model":["swift"]},"limit":10,"switch_to":"swift","exempt":[{"models":["large-1","swift"],"until":"2099-01-01T00:00:00Z"}]}`)
	add(core.KindBudget, "vendor-cap", `{"match":{"vendor":["fake-a"]},"exclude":{"vendor":["fake-b"]},"limit":10}`)
	add(core.KindRateLimit, "reply-rpm", `{"match":{"group":["support"],"operation":["support.reply"]},"exclude":{"model":["swift"]},"rpm":5}`)
	add(core.KindJudge, "helpful", `{"rubric":"helpful","kind":"classify","panel":["large-1","swift"]}`)
	add(core.KindJudge, "single", `{"rubric":"helpful","kind":"classify","model":"swift"}`)
	add(core.KindSuite, "reply-gold", `{"operation":"support.reply","dataset":"support-gold","scorers":[{"name":"helpful","type":"judge","judge":"helpful"}]}`)
	add(core.KindAlert, "errors", `{"measure":"error_rate","window":"5m","condition":{"op":">","value":0.5},"notify":["hook","pager"]}`)
	for kind, specs := range objs {
		for name, spec := range specs {
			if _, err := core.DecodeSpec(kind, spec); err != nil {
				t.Fatalf("fixture %s %s does not decode: %v", kind, name, err)
			}
		}
	}
	add(core.KindFamily, "broken", `{"current":"small-1","catalog_family":7}`) // does not decode: names nothing

	got := func(kind core.Kind, name string) []string {
		var out []string
		for _, r := range refs.Find(objs, kind, name) {
			out = append(out, r.ID+" "+r.Role+" "+r.Field)
		}
		return out
	}
	for _, tc := range []struct {
		kind core.Kind
		name string
		want []string
	}{
		{core.KindFamily, "swift", []string{
			"budget/team-cap#/exclude/model/0 budget_exclude exclude models",
			"budget/team-cap#/exempt/0/models/1 budget_exempt exempt models",
			"budget/team-cap#/switch_to budget_switch_to switch to",
			"judge/helpful#/panel/1 judge_model panel",
			"judge/single#/model judge_model judge model",
			"operation/support.reply#/budget_model budget_model budget model",
			"operation/support.reply#/variants/0/settings/picks/models/0/model pick variant b picks",
			"rate_limit/reply-rpm#/exclude/model/0 rate_limit_exclude exclude models",
			"settings/project#/defaults/model model default model",
			"settings/project#/defaults/picks/models/1/model pick default picks",
		}},
		{core.KindVendor, "fake-b", []string{
			"budget/vendor-cap#/exclude/vendor/0 budget_exclude exclude vendors",
			"model/small-1#/route/1/vendors/0/vendor route route tier 2",
			"settings/project#/defaults/vendors/0 vendor_order default vendor order",
		}},
		{core.KindVendor, "fake-a", []string{
			"budget/vendor-cap#/match/vendor/0 budget_match match vendors",
			"model/small-1#/route/0/vendors/0/vendor route route tier 1",
			"operation/support.reply#/variants/0/settings/vendors/0 vendor_order variant b vendor order",
		}},
		{core.KindRateLimit, "entry-cap", []string{"model/small-1#/route/1/vendors/0/rate_limit route_rate_limit rate limit at fake-b, tier 2"}},
		{core.KindGroup, "support", []string{
			"budget/team-cap#/match/group/0 budget_match match groups",
			"operation/support.reply#/group group group",
			"override/t1#/group override_group group",
			"rate_limit/reply-rpm#/match/group/0 rate_limit_match match groups",
			"settings/project#/admin_only/0 admin_only admin only",
		}},
		{core.KindOperation, "support.reply", []string{
			"budget/team-cap#/match/operation/0 budget_match match operations",
			"experiment/reply-ab#/operation experiment_operation operation",
			"rate_limit/reply-rpm#/match/operation/0 rate_limit_match match operations",
			"settings/project#/admin_only/1 admin_only admin only",
			"suite/reply-gold#/operation suite_operation operation",
		}},
		{core.KindPrompt, "support/reply", []string{
			"group/support#/settings/prompt/name prompt_binding prompt",
			"operation/support.reply#/variants/0/settings/prompt/name prompt_binding variant b prompt",
			"settings/project#/defaults/prompt/name prompt_binding default prompt",
		}},
		{core.KindPromptLabels, "support/reply", []string{"settings/project#/defaults/prompt/label prompt_binding default prompt label"}},
		{core.KindRubric, "helpful", []string{"judge/helpful#/rubric judge_rubric rubric", "judge/single#/rubric judge_rubric rubric"}},
		{core.KindJudge, "helpful", []string{"suite/reply-gold#/scorers/0/judge suite_judge scorer helpful judge"}},
		{"dataset", "support-gold", []string{"suite/reply-gold#/dataset suite_dataset dataset"}},
		{core.KindSettings, "project", []string{
			"alert/errors#/notify/0 alert_channel notify channel hook",
			"alert/errors#/notify/1 alert_channel notify channel pager",
		}},
		{core.KindModel, "small-1", nil}, // only the family that does not decode names it
		{core.KindModel, "large-1", []string{
			"budget/team-cap#/exempt/0/models/0 budget_exempt exempt models",
			"judge/helpful#/panel/0 judge_model panel",
			"settings/project#/defaults/picks/models/0/model pick default picks",
		}},
	} {
		if g := got(tc.kind, tc.name); !slices.Equal(g, tc.want) {
			t.Errorf("Find(%s, %s):\n got %q\nwant %q", tc.kind, tc.name, g, tc.want)
		}
	}
}

func TestFollows(t *testing.T) {
	objs := refs.Objects{
		core.KindSettings: {"project": json.RawMessage(`{"defaults":{"model":"small-1"}}`)},
		core.KindGroup: {
			"support": json.RawMessage(`{"settings":{"model":"large-1"}}`),
			"billing": json.RawMessage(`{"settings":{"thinking":"low"}}`),
		},
		core.KindOperation: {
			"support.reply":    json.RawMessage(`{"group":"support","type":"chat"}`),
			"support.classify": json.RawMessage(`{"group":"support","type":"chat","settings":{"model":"small-1"}}`),
			"search.embed":     json.RawMessage(`{"group":"billing","type":"chat"}`),
			"agents.plan":      json.RawMessage(`{"group":"unsorted","type":"chat"}`),
			"agents.tool":      json.RawMessage(`{"group":"gone","type":"chat"}`),
		},
	}
	got := refs.Find(objs, core.KindModel, "small-1")
	if len(got) != 2 || got[0].ID != "operation/support.classify#/settings/model" || got[0].Follows != nil ||
		got[1].ID != "settings/project#/defaults/model" ||
		!slices.Equal(got[1].Follows, []string{"operation/agents.plan", "operation/agents.tool", "operation/search.embed"}) {
		t.Fatalf("Find(model, small-1) = %+v", got)
	}
	got = refs.Find(objs, core.KindModel, "large-1")
	if len(got) != 1 || got[0].ID != "group/support#/settings/model" || !slices.Equal(got[0].Follows, []string{"operation/support.reply"}) {
		t.Fatalf("Find(model, large-1) = %+v", got)
	}
}

func TestFindNothing(t *testing.T) {
	if got := refs.Find(refs.Objects{}, core.KindModel, "small-1"); len(got) != 0 {
		t.Fatalf("Find on no objects = %+v", got)
	}
	if got := refs.Find(fixture(), "widget", "small-1"); len(got) != 0 {
		t.Fatalf("Find(widget) = %+v", got)
	}
}

func TestReferenceID(t *testing.T) {
	id := core.ReferenceID(core.KindPrompt, "support/reply", "/settings/prompt/name")
	if id != "prompt/support/reply#/settings/prompt/name" {
		t.Fatalf("ReferenceID = %q", id)
	}
	kind, name, path, ok := core.ParseReferenceID(id)
	if !ok || kind != core.KindPrompt || name != "support/reply" || path != "/settings/prompt/name" {
		t.Fatalf("ParseReferenceID = %s %s %s %v", kind, name, path, ok)
	}
	for _, bad := range []string{"operation/support.reply", "operation#/settings/model", "operation/x#settings"} {
		if _, _, _, ok := core.ParseReferenceID(bad); ok {
			t.Errorf("ParseReferenceID(%q) ok", bad)
		}
	}
}
