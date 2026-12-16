// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package modelcat

import (
	"cmp"
	"context"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
)

// factsLimitsRule sets project demo's upstream rules: price changes auto, limits changes rule ("": unset, so ask).
func factsLimitsRule(t *testing.T, e *dbEnv, rule string) {
	t.Helper()
	limits := ""
	if rule != "" {
		limits = `,"limits_change":"` + rule + `"`
	}
	factsPut(t, e, core.KindSettings, "project", `{"catalog":{"upstream":{"price_change":"auto"`+limits+`}}}`)
}

// factsLimitsItems is project demo's limits_change items, the most recently updated first.
func factsLimitsItems(t *testing.T, e *dbEnv) []core.InboxItem {
	t.Helper()
	items, err := e.st.ListInboxItems(context.Background(), core.InboxQuery{Project: "demo", Kinds: []string{core.InboxLimitsChange}})
	if err != nil {
		t.Fatal(err)
	}
	return items
}

// factsDemo is demo-v3 with each old -> new replacement made everywhere; n > 0 adds a comment line, so the same
// catalog is fetched anew.
func factsDemo(t *testing.T, n int, oldNew ...string) []byte {
	t.Helper()
	data := strings.NewReplacer(oldNew...).Replace(string(demoFile(t, "demo-v3.yaml")))
	if n > 0 {
		data += fmt.Sprintf("# fetched again, %d\n", n)
	}
	return []byte(data)
}

// factsWide is demo-v3 with every offer's context window at 200000.
var factsWide = []string{"context_window: 128000", "context_window: 200000"}

// factsNoTools is demo-v3 with demo-a's swift-3 no longer listing tool use: the first capabilities line after
// acme/swift-3's id is demo-a's offer.
func factsNoTools(t *testing.T) []byte {
	t.Helper()
	const id = "  - id: acme/swift-3"
	head, rest, ok := strings.Cut(string(demoFile(t, "demo-v3.yaml")), id)
	if !ok {
		t.Fatal("demo-v3.yaml has no acme/swift-3")
	}
	return []byte(head + id + strings.Replace(rest, "tools: true", "tools: false", 1))
}

// factsSwift3Tools is factsSwift3 with tool use and structured output, as a move builds swift-3 from demo-v3.
func factsSwift3Tools(price string) string {
	return strings.Replace(factsSwift3(price), `"capabilities":{`, `"capabilities":{"tools":true,"json_schema":true,`, 1)
}

// A wider context window under auto is written as before and listed as applied automatically, with the write's
// change id and Undo. Its key is the fingerprint of the changes: after a person puts the old window back, the same
// change seen again is not applied twice.
func TestFactsLimitsAuto(t *testing.T) {
	e := factsEnv(t) // limits on auto
	ctx := context.Background()
	factsPut(t, e, core.KindModel, "swift-3", factsSwift3(factsCatalogPrice))
	factsRunOK(t, e)
	factsWriteFile(t, e, factsDemo(t, 0, factsWide...))
	factsRunOK(t, e)

	m, v := factsModel(t, e, "swift-3")
	if v != 2 || m.Capabilities.ContextWindow != 200000 || m.Capabilities.MaxOutputTokens != 8192 {
		t.Fatalf("swift-3 version %d with %+v, want version 2 at 200000", v, m.Capabilities)
	}
	changes, err := e.st.ListChanges(ctx, "demo", core.KindModel, "swift-3", 0, 1)
	if err != nil || len(changes) != 1 || changes[0].Reason != "catalog facts from "+factsSourceURL+": context window 128000 -> 200000" {
		t.Fatalf("swift-3's changes %+v %v", changes, err)
	}
	items := factsLimitsItems(t, e)
	if len(items) != 1 {
		t.Fatalf("limits items %+v, want one", items)
	}
	it := items[0]
	if it.ID != "limits_change:swift-3:efeaba7ba50e" || it.State != core.InboxAutoApplied || it.Vendor != "fake-a" ||
		it.Model != "swift-3" || it.Subject != (core.InboxRef{Kind: "model", Name: "swift-3"}) ||
		it.Title != "fake-a raised the context window of swift-3 from 128,000 to 200,000 tokens." ||
		!reflect.DeepEqual(it.Actions, []string{core.InboxActUndo}) ||
		!reflect.DeepEqual(it.Changes, []core.InboxChange{{Field: "context_window", Before: "128000", After: "200000"}}) ||
		!reflect.DeepEqual(it.ChangeIDs, []int64{changes[0].ID}) {
		t.Fatalf("item %+v", it)
	}

	factsPut(t, e, core.KindModel, "swift-3", factsSwift3(factsCatalogPrice)) // a person puts 128000 back: version 3
	factsWriteFile(t, e, factsDemo(t, 1, factsWide...))
	factsRunOK(t, e)
	if m, v := factsModel(t, e, "swift-3"); v != 3 || m.Capabilities.ContextWindow != 128000 {
		t.Errorf("swift-3 version %d at %d, want version 3 at 128000: a stored change is not applied twice", v, m.Capabilities.ContextWindow)
	}
	if items := factsLimitsItems(t, e); len(items) != 1 {
		t.Errorf("limits items %+v, want the one", items)
	}
}

// With limits on ask, or unset, a wider context window writes nothing and opens one item with Apply limits; the
// same change fetched again stores nothing more.
func TestFactsLimitsAsk(t *testing.T) {
	for _, rule := range []string{"ask", ""} {
		t.Run(cmp.Or(rule, "unset"), func(t *testing.T) {
			e := factsEnv(t)
			factsLimitsRule(t, e, rule)
			factsPut(t, e, core.KindModel, "swift-3", factsSwift3(factsCatalogPrice))
			factsRunOK(t, e)
			for n := range 2 {
				factsWriteFile(t, e, factsDemo(t, n, factsWide...))
				factsRunOK(t, e)
			}
			if m, v := factsModel(t, e, "swift-3"); v != 1 || m.Capabilities.ContextWindow != 128000 {
				t.Fatalf("swift-3 version %d at %d, want version 1 at 128000 until a person applies it", v, m.Capabilities.ContextWindow)
			}
			items := factsLimitsItems(t, e)
			if len(items) != 1 {
				t.Fatalf("limits items %+v, want one", items)
			}
			it := items[0]
			if it.ID != "limits_change:swift-3:efeaba7ba50e" || it.State != core.InboxOpen || len(it.ChangeIDs) != 0 ||
				it.Title != "fake-a raised the context window of swift-3 from 128,000 to 200,000 tokens." ||
				!reflect.DeepEqual(it.Actions, []string{core.InboxActApplyLimits, core.InboxActDismiss}) {
				t.Errorf("item %+v", it)
			}
		})
	}
}

// Both limits changed make one item, its title naming both.
func TestFactsLimitsBoth(t *testing.T) {
	e := factsEnv(t)
	factsLimitsRule(t, e, "ask")
	factsPut(t, e, core.KindModel, "swift-3", factsSwift3(factsCatalogPrice))
	factsRunOK(t, e)
	factsWriteFile(t, e, factsDemo(t, 0, "context_window: 128000", "context_window: 200000", "max_output: 8192", "max_output: 4096"))
	factsRunOK(t, e)
	items := factsLimitsItems(t, e)
	if len(items) != 1 {
		t.Fatalf("limits items %+v, want one", items)
	}
	want := []core.InboxChange{{Field: "context_window", Before: "128000", After: "200000"}, {Field: "max_output_tokens", Before: "8192", After: "4096"}}
	if it := items[0]; !reflect.DeepEqual(it.Changes, want) ||
		it.Title != "fake-a raised the context window of swift-3 from 128,000 to 200,000 tokens and lowered its max output from 8,192 to 4,096 tokens." {
		t.Errorf("item %+v", it)
	}
}

// With limits on ignore, neither a wider context window nor a feature change writes or stores anything.
func TestFactsLimitsIgnore(t *testing.T) {
	e := factsEnv(t)
	factsLimitsRule(t, e, "ignore")
	factsPut(t, e, core.KindModel, "swift-3", factsSwift3Tools(factsCatalogPrice))
	factsRunOK(t, e)
	factsWriteFile(t, e, factsDemo(t, 0, factsWide...))
	factsRunOK(t, e)
	factsWriteFile(t, e, factsNoTools(t)) // the window back at 128000, demo-a's tool use gone
	factsRunOK(t, e)
	if m, v := factsModel(t, e, "swift-3"); v != 1 || m.Capabilities.ContextWindow != 128000 || !m.Capabilities.Tools {
		t.Errorf("swift-3 version %d with %+v, want version 1 unchanged", v, m.Capabilities)
	}
	if items := factsLimitsItems(t, e); len(items) != 0 {
		t.Errorf("limits items %+v, want none", items)
	}
}

// A limit that returns to an amount after another was applied in between is a new change, not a repeat: A -> B ->
// A -> B under auto writes each move, one auto_applied item per write, the last under a key of its own; under ask
// the model stays at A and the one item for B waits.
func TestFactsLimitsReturn(t *testing.T) {
	steps := func(t *testing.T, e *dbEnv) {
		t.Helper()
		factsPut(t, e, core.KindModel, "swift-3", factsSwift3(factsCatalogPrice))
		factsRunOK(t, e) // demo-v3: A, the model's window
		for _, data := range [][]byte{factsDemo(t, 0, factsWide...), factsDemo(t, 1), factsDemo(t, 2, factsWide...)} {
			factsWriteFile(t, e, data) // B, A, B
			factsRunOK(t, e)
		}
	}
	t.Run("auto", func(t *testing.T) {
		e := factsEnv(t) // auto
		steps(t, e)
		m, v := factsModel(t, e, "swift-3")
		if v != 4 || m.Capabilities.ContextWindow != 200000 {
			t.Fatalf("swift-3 version %d at %d, want version 4 at 200000: each move written", v, m.Capabilities.ContextWindow)
		}
		changes, err := e.st.ListChanges(context.Background(), "demo", core.KindModel, "swift-3", 0, 10)
		if err != nil {
			t.Fatal(err)
		}
		writes := map[int64]bool{}
		for _, c := range changes {
			writes[c.ID] = true
		}
		items := factsLimitsItems(t, e) // newest first
		slices.Reverse(items)
		if len(items) != 3 {
			t.Fatalf("limits items %+v, want 3, one per write", items)
		}
		ids, keys := map[int64]bool{}, map[string]bool{}
		for i, want := range [][2]string{{"128000", "200000"}, {"200000", "128000"}, {"128000", "200000"}} {
			it := items[i]
			if it.State != core.InboxAutoApplied || len(it.ChangeIDs) != 1 || !writes[it.ChangeIDs[0]] ||
				!reflect.DeepEqual(it.Changes, []core.InboxChange{{Field: "context_window", Before: want[0], After: want[1]}}) ||
				!reflect.DeepEqual(it.Actions, []string{core.InboxActUndo}) {
				t.Errorf("item %d %+v, want auto_applied %s -> %s with one change id of the model's writes and an undo", i, it, want[0], want[1])
			}
			ids[it.ChangeIDs[0]], keys[it.ID] = true, true
		}
		if len(ids) != 3 || len(keys) != 3 || items[0].ID != "limits_change:swift-3:efeaba7ba50e" {
			t.Errorf("items %+v, want 3 keys and 3 change ids, the first the change's own key", items)
		}
	})
	t.Run("ask", func(t *testing.T) {
		e := factsEnv(t)
		factsLimitsRule(t, e, "ask")
		steps(t, e)
		if m, v := factsModel(t, e, "swift-3"); v != 1 || m.Capabilities.ContextWindow != 128000 {
			t.Fatalf("swift-3 version %d at %d, want version 1 at 128000: ask writes nothing", v, m.Capabilities.ContextWindow)
		}
		items := factsLimitsItems(t, e)
		if len(items) != 1 || items[0].ID != "limits_change:swift-3:efeaba7ba50e" || items[0].State != core.InboxOpen ||
			!reflect.DeepEqual(items[0].Changes, []core.InboxChange{{Field: "context_window", Before: "128000", After: "200000"}}) {
			t.Errorf("limits items %+v, want the one open item for 200000", items)
		}
	})
}

// A feature an offer stops listing is never written, even with limits on auto: it opens an item with Apply limits.
func TestFactsFeatureAsks(t *testing.T) {
	e := factsEnv(t) // limits on auto
	factsPut(t, e, core.KindModel, "swift-3", factsSwift3Tools(factsCatalogPrice))
	factsRunOK(t, e)
	factsWriteFile(t, e, factsNoTools(t))
	factsRunOK(t, e)
	if m, v := factsModel(t, e, "swift-3"); v != 1 || !m.Capabilities.Tools {
		t.Fatalf("swift-3 version %d with %+v, want version 1 with tool use still on", v, m.Capabilities)
	}
	items := factsLimitsItems(t, e)
	if len(items) != 1 {
		t.Fatalf("limits items %+v, want one", items)
	}
	it := items[0]
	if it.ID != "limits_change:swift-3:a601296524b3" || it.State != core.InboxOpen || it.Vendor != "fake-a" ||
		it.Title != "fake-a no longer lists tool use for swift-3." ||
		!reflect.DeepEqual(it.Actions, []string{core.InboxActApplyLimits, core.InboxActDismiss}) ||
		!reflect.DeepEqual(it.Changes, []core.InboxChange{{Field: "tools", Before: "true", After: "false"}}) {
		t.Errorf("item %+v", it)
	}
}

// A feature that differs from the offers asks only when the run changed it: a model with no tool use whose offers
// list it, unchanged, opens nothing.
func TestFactsFeatureOnlyWhenChanged(t *testing.T) {
	e := factsEnv(t)
	factsPut(t, e, core.KindModel, "swift-3", factsSwift3(factsCatalogPrice)) // no tool use, the offers list it
	factsRunOK(t, e)
	factsWriteFile(t, e, factsDemo(t, 1))
	factsRunOK(t, e)
	if items := factsLimitsItems(t, e); len(items) != 0 {
		t.Errorf("limits items %+v, want none: no run changed a feature", items)
	}
}

// A feature that returns after a person applied the change in between asks again, under a key of its own: tool use
// off (applied), on (applied), then off again opens a new item.
func TestFactsFeatureReturns(t *testing.T) {
	e := factsEnv(t)
	noTools := strings.Replace(factsSwift3Tools(factsCatalogPrice), `"tools":true`, `"tools":false`, 1)
	factsPut(t, e, core.KindModel, "swift-3", factsSwift3Tools(factsCatalogPrice))
	factsRunOK(t, e)
	factsWriteFile(t, e, factsNoTools(t))
	factsRunOK(t, e)
	first := factsLimitsItems(t, e)
	if len(first) != 1 || first[0].State != core.InboxOpen {
		t.Fatalf("limits items %+v, want one open", first)
	}
	factsPut(t, e, core.KindModel, "swift-3", noTools) // a person applies it
	factsMove(t, e, first[0].ID, core.InboxOpen, core.InboxApplied)

	factsWriteFile(t, e, factsDemo(t, 1)) // tool use back
	factsRunOK(t, e)
	items := factsLimitsItems(t, e)
	if len(items) != 2 || items[0].State != core.InboxOpen || items[0].Title != "fake-a now lists tool use for swift-3." {
		t.Fatalf("limits items %+v, want a new open item for tool use back", items)
	}
	factsPut(t, e, core.KindModel, "swift-3", factsSwift3Tools(factsCatalogPrice))
	factsMove(t, e, items[0].ID, core.InboxOpen, core.InboxApplied)

	factsWriteFile(t, e, factsNoTools(t)) // tool use gone again
	factsRunOK(t, e)
	items = factsLimitsItems(t, e)
	if len(items) != 3 || items[0].State != core.InboxOpen || items[0].ID == first[0].ID ||
		!reflect.DeepEqual(items[0].Changes, first[0].Changes) || items[2].ID != first[0].ID || items[2].State != core.InboxApplied {
		t.Errorf("limits items %+v, want a new open item for tool use gone again and the first still applied", items)
	}
}

func TestFactsLimitsTitle(t *testing.T) {
	cw, mo := factsLimitsOf[0], factsLimitsOf[1]
	for _, c := range []struct {
		vendor  string
		changed []factsLimitChange
		want    string
	}{
		{"fake-a", []factsLimitChange{{cw, 128000, 200000}}, "fake-a raised the context window of small-1 from 128,000 to 200,000 tokens."},
		{"fake-a", []factsLimitChange{{cw, 128000, 200000}, {mo, 8192, 4096}},
			"fake-a raised the context window of small-1 from 128,000 to 200,000 tokens and lowered its max output from 8,192 to 4,096 tokens."},
		{"fake-a", []factsLimitChange{{cw, 0, 200000}}, "fake-a set the context window of small-1 to 200,000 tokens."},
		{"", []factsLimitChange{{cw, 128000, 200000}}, "The catalog raised the context window of small-1 from 128,000 to 200,000 tokens."},
		{"fake-b", []factsLimitChange{{mo, 8192, 4096}}, "fake-b lowered the max output of small-1 from 8,192 to 4,096 tokens."},
	} {
		if got := factsLimitsTitle(c.vendor, "small-1", c.changed); got != c.want {
			t.Errorf("title %q, want %q", got, c.want)
		}
	}
	for _, c := range []struct {
		gone, added []string
		want        string
	}{
		{[]string{"tool use"}, nil, "fake-a no longer lists tool use for small-1."},
		{nil, []string{"structured output"}, "fake-a now lists structured output for small-1."},
		{[]string{"tool use"}, []string{"structured output"}, "fake-a no longer lists tool use and now lists structured output for small-1."},
		{[]string{"tool use", "structured output"}, nil, "fake-a no longer lists tool use and structured output for small-1."},
	} {
		if got := factsFeaturesTitle("fake-a", "small-1", c.gone, c.added); got != c.want {
			t.Errorf("title %q, want %q", got, c.want)
		}
	}
}

func TestFormatTokens(t *testing.T) {
	for n, want := range map[int]string{512: "512", 8192: "8,192", 200000: "200,000", 1000000: "1,000,000"} {
		if got := formatTokens(n); got != want {
			t.Errorf("formatTokens(%d) = %q, want %q", n, got, want)
		}
	}
}

// factsSwift3Offer is demo-v3 with old replaced by new once in demo-a's swift-3 offer, the first offer after
// acme/swift-3's id.
func factsSwift3Offer(t *testing.T, old, new string) []byte {
	t.Helper()
	const id = "  - id: acme/swift-3"
	head, rest, ok := strings.Cut(string(demoFile(t, "demo-v3.yaml")), id)
	if !ok {
		t.Fatal("demo-v3.yaml has no acme/swift-3")
	}
	return []byte(head + id + strings.Replace(rest, old, new, 1))
}

// A feature item names only the features the run changed: a model a person keeps without tool use, whose offers
// list it, is not asked about tool use when the run changes structured output.
func TestFactsFeatureNamesOnlyWhatChanged(t *testing.T) {
	e := factsEnv(t)
	factsPut(t, e, core.KindModel, "swift-3",
		strings.Replace(factsSwift3(factsCatalogPrice), `"capabilities":{`, `"capabilities":{"json_schema":true,`, 1))
	factsRunOK(t, e)
	factsWriteFile(t, e, factsSwift3Offer(t, "json_schema: true", "json_schema: false"))
	factsRunOK(t, e)
	items := factsLimitsItems(t, e)
	if len(items) != 1 {
		t.Fatalf("limits items %+v, want one", items)
	}
	if it := items[0]; it.Title != "fake-a no longer lists structured output for swift-3." ||
		!reflect.DeepEqual(it.Changes, []core.InboxChange{{Field: "json_schema", Before: "true", After: "false"}}) {
		t.Errorf("item %+v, want structured output alone", it)
	}
}

// A limit the model had none of reads as none, not 0: its before is empty.
func TestFactsLimitsFromNone(t *testing.T) {
	e := factsEnv(t)
	factsLimitsRule(t, e, "ask")
	factsPut(t, e, core.KindModel, "swift-3", strings.Replace(factsSwift3(factsCatalogPrice), `,"max_output_tokens":8192`, ``, 1))
	factsRunOK(t, e)
	items := factsLimitsItems(t, e)
	if len(items) != 1 {
		t.Fatalf("limits items %+v, want one", items)
	}
	if it := items[0]; it.Title != "fake-a set the max output of swift-3 to 8,192 tokens." ||
		!reflect.DeepEqual(it.Changes, []core.InboxChange{{Field: "max_output_tokens", Before: "", After: "8192"}}) {
		t.Errorf("item %+v", it)
	}
}

// A vendor's own limits_change rule wins over the project's, for the vendor whose offer gives the new value.
func TestFactsLimitsVendorRule(t *testing.T) {
	for _, c := range []struct{ project, vendor, state string }{{"auto", "ask", core.InboxOpen}, {"ignore", "auto", core.InboxAutoApplied}} {
		t.Run(c.vendor, func(t *testing.T) {
			e := factsEnv(t) // limits on auto
			if c.project != "auto" {
				factsLimitsRule(t, e, c.project)
			}
			factsPut(t, e, core.KindVendor, "fake-a", `{"adapter":"openai","base_url":"http://127.0.0.1:9/v1",`+
				`"catalog":{"provider":"demo-a","list":"off"},"upstream":{"limits_change":"`+c.vendor+`"}}`)
			factsPut(t, e, core.KindModel, "swift-3", factsSwift3(factsCatalogPrice))
			factsRunOK(t, e)
			factsWriteFile(t, e, factsDemo(t, 0, factsWide...))
			factsRunOK(t, e)
			want := 128000
			if c.vendor == "auto" {
				want = 200000
			}
			if m, _ := factsModel(t, e, "swift-3"); m.Capabilities.ContextWindow != want {
				t.Errorf("swift-3 at %d, want %d", m.Capabilities.ContextWindow, want)
			}
			if items := factsLimitsItems(t, e); len(items) != 1 || items[0].State != c.state || items[0].Vendor != "fake-a" {
				t.Errorf("limits items %+v, want one %q item of fake-a", items, c.state)
			}
		})
	}
}

// A price and a limit changed in one run: under auto both are one model write, each item holding its change id;
// with limits on ask the price alone is written and the limit waits.
func TestFactsLimitsWithPrice(t *testing.T) {
	moved := []string{"price: {input: 3, output: 12}", "price: {input: 2, output: 10}", "context_window: 128000", "context_window: 200000"}
	t.Run("auto", func(t *testing.T) {
		e := factsEnv(t)
		factsPut(t, e, core.KindModel, "swift-3", factsSwift3(factsCatalogPrice))
		factsRunOK(t, e)
		factsWriteFile(t, e, factsDemo(t, 0, moved...))
		factsRunOK(t, e)
		m, v := factsModel(t, e, "swift-3")
		if v != 2 || m.Price.Input != 2 || m.Capabilities.ContextWindow != 200000 {
			t.Fatalf("swift-3 version %d with price %+v at %d, want one write of both", v, m.Price, m.Capabilities.ContextWindow)
		}
		changes, err := e.st.ListChanges(context.Background(), "demo", core.KindModel, "swift-3", 0, 1)
		if err != nil || len(changes) != 1 {
			t.Fatalf("changes %+v %v", changes, err)
		}
		for _, it := range append(factsItems(t, e), factsLimitsItems(t, e)...) {
			if it.State != core.InboxAutoApplied || !reflect.DeepEqual(it.ChangeIDs, []int64{changes[0].ID}) {
				t.Errorf("item %+v, want auto_applied with change %d", it, changes[0].ID)
			}
		}
	})
	t.Run("limits ask", func(t *testing.T) {
		e := factsEnv(t)
		factsLimitsRule(t, e, "ask")
		factsPut(t, e, core.KindModel, "swift-3", factsSwift3(factsCatalogPrice))
		factsRunOK(t, e)
		factsWriteFile(t, e, factsDemo(t, 0, moved...))
		factsRunOK(t, e)
		m, v := factsModel(t, e, "swift-3")
		if v != 2 || m.Price.Input != 2 || m.Capabilities.ContextWindow != 128000 {
			t.Fatalf("swift-3 version %d with price %+v at %d, want the price alone written", v, m.Price, m.Capabilities.ContextWindow)
		}
		if items := factsItems(t, e); len(items) != 1 || items[0].State != core.InboxAutoApplied {
			t.Errorf("price items %+v, want one auto_applied", items)
		}
		if items := factsLimitsItems(t, e); len(items) != 1 || items[0].State != core.InboxOpen {
			t.Errorf("limits items %+v, want one open", items)
		}
	})
}
