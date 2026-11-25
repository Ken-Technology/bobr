// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package modelcat

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
)

// guardOffer is an offer of "<provider>/<provider_model>" at p.
func guardOffer(key string, p core.Price) core.Offer {
	provider, model, _ := strings.Cut(key, "/")
	return core.Offer{Provider: provider, ProviderModel: model, Price: p}
}

// sizedBatch is a batch of m models and o offers.
func sizedBatch(m, o int) core.SourceBatch {
	var b core.SourceBatch
	for i := range m {
		b.Models = append(b.Models, core.CatalogModel{ID: fmt.Sprintf("acme/swift-%d", i)})
	}
	for i := range o {
		b.Offers = append(b.Offers, core.Offer{Provider: "demo-a", ProviderModel: fmt.Sprintf("swift-%d", i)})
	}
	return b
}

// lastGood is a last good run with id and its counts of models and offers.
func lastGood(id int64, models, offers int) core.CatalogRun {
	return core.CatalogRun{ID: id, Source: "demo", Status: "ok", Counts: map[string]int{"models": models, "offers": offers}}
}

// wantProblems fails the test when got is not want, in order.
func wantProblems(t *testing.T, name string, got, want []guardProblem) {
	t.Helper()
	if !slices.Equal(got, want) {
		t.Errorf("%s:\n got %q\nwant %q", name, got, want)
	}
}

func TestGuardShrink(t *testing.T) {
	empty := []guardProblem{{"size", "the batch is empty: it has no models and no offers"}}
	for _, c := range []struct {
		name string
		in   guardInput
		want []guardProblem
	}{
		{"empty", guardInput{Source: "demo", LastOK: lastGood(40, 4, 8)}, empty},
		{"empty on a first run", guardInput{Source: "demo"}, empty},
		{"both shrank", guardInput{Source: "demo", Batch: sizedBatch(2, 4), LastOK: lastGood(40, 4, 8)},
			[]guardProblem{{"size", "the source shrank from 4 to 2 models and from 8 to 4 offers, below 80% of its last good run 40"}}},
		// 3 is below 3.2; 7 is not below 6.4.
		{"models only", guardInput{Source: "demo", Batch: sizedBatch(3, 7), LastOK: lastGood(40, 4, 8)},
			[]guardProblem{{"size", "the source shrank from 4 to 3 models, below 80% of its last good run 40"}}},
		{"offers only", guardInput{Source: "demo", Batch: sizedBatch(4, 6), LastOK: lastGood(41, 4, 8)},
			[]guardProblem{{"size", "the source shrank from 8 to 6 offers, below 80% of its last good run 41"}}},
		{"exactly 80%", guardInput{Source: "demo", Batch: sizedBatch(4, 8), LastOK: lastGood(40, 5, 10)}, nil},
		{"grown", guardInput{Source: "demo", Batch: sizedBatch(4, 8), LastOK: lastGood(40, 2, 4)}, nil},
		{"no last good run", guardInput{Source: "demo", Batch: sizedBatch(1, 1), LastOK: core.CatalogRun{Counts: map[string]int{"models": 4, "offers": 8}}}, nil},
		{"a last good count of 0", guardInput{Source: "litellm", Batch: sizedBatch(0, 8), LastOK: lastGood(40, 0, 8)}, nil},
		{"no counts", guardInput{Source: "demo", Batch: sizedBatch(1, 1), LastOK: core.CatalogRun{ID: 40}}, nil},
	} {
		wantProblems(t, c.name, guardShrink(c.in), c.want)
	}
}

// churnDiff is a diff that creates created models (and as many offers), leaves out gone models (and as many
// offers), and changes changed subjects, the first of them on two fields.
func churnDiff(created, gone, changed int) core.CatalogDiff {
	var d core.CatalogDiff
	for i := range created {
		d.Changes = append(d.Changes,
			core.CatalogChange{Subject: fmt.Sprintf("model:acme/new-%d", i), Field: "*"},
			core.CatalogChange{Subject: fmt.Sprintf("offer:demo-a/new-%d", i), Field: "*"})
	}
	for i := range gone {
		d.Missing = append(d.Missing, fmt.Sprintf("model:acme/old-%d", i), fmt.Sprintf("offer:demo-a/old-%d", i))
	}
	for i := range changed {
		subject := fmt.Sprintf("offer:demo-a/swift-%d", i)
		if i%2 == 1 {
			subject = fmt.Sprintf("model:acme/swift-%d", i)
		}
		d.Changes = append(d.Changes, core.CatalogChange{Subject: subject, Field: "price.input"})
		if i == 0 {
			d.Changes = append(d.Changes, core.CatalogChange{Subject: subject, Field: "price.output"})
		}
	}
	return d
}

func TestGuardChurn(t *testing.T) {
	public := func(d core.CatalogDiff) guardInput {
		return guardInput{Source: "modelsdev", Kind: "modelsdev", Public: true, Diff: d, LastOK: lastGood(40, 100, 200)}
	}
	created := guardProblem{"churn created", "the run would create 11 models, more than 10 in one run of a public source"}
	gone := guardProblem{"churn gone", "the run would leave out 11 models its last good run had, more than 10 in one run of a public source"}
	changed := guardProblem{"churn changed", "the run would change 16 models and offers, more than 15 in one run of a public source"}

	notPublic := public(churnDiff(11, 11, 16))
	notPublic.Kind, notPublic.Public = "file", false
	firstRun := public(churnDiff(11, 11, 16))
	firstRun.LastOK = core.CatalogRun{}

	// Two changed fields of one subject count once: 15 subjects, each on two fields, are 15.
	twice := churnDiff(0, 0, 0)
	for i := range 15 {
		for _, f := range []string{"price.input", "price.output"} {
			twice.Changes = append(twice.Changes, core.CatalogChange{Subject: fmt.Sprintf("offer:demo-b/swift-%d", i), Field: f})
		}
	}

	for _, c := range []struct {
		name string
		in   guardInput
		want []guardProblem
	}{
		{"11 created", public(churnDiff(11, 0, 0)), []guardProblem{created}},
		{"at every cap", public(churnDiff(10, 10, 15)), nil},
		{"11 gone", public(churnDiff(0, 11, 0)), []guardProblem{gone}},
		{"16 changed", public(churnDiff(0, 0, 16)), []guardProblem{changed}},
		{"15 subjects on two fields", public(twice), nil},
		{"all three, in order", public(churnDiff(11, 11, 16)), []guardProblem{created, gone, changed}},
		{"not public", notPublic, nil},
		{"no last good run", firstRun, nil},
	} {
		wantProblems(t, c.name, guardChurn(c.in), c.want)
	}
}

func TestGuardNum(t *testing.T) {
	for x, want := range map[float64]string{2.4: "2.4", 2400: "2400", 0.001: "0.001", 1000: "1000", 0.0005: "0.0005", 1e-7: "0.0000001",
		1e21: "1000000000000000000000", 12: "12"} {
		if got := guardNum(x); got != want {
			t.Errorf("guardNum(%v) = %q, want %q", x, got, want)
		}
	}
}

func TestPriceClasses(t *testing.T) {
	p := core.Price{Input: 1, CacheRead: 2, CacheWrite: 3, CacheWriteLong: 4, Reasoning: 5, Output: 6, PerUnit: 7}
	var fields []string
	for i, c := range priceClasses {
		fields = append(fields, c.Field)
		if got := c.Get(p); got != float64(i+1) {
			t.Errorf("class %s reads %v, want %v", c.Field, got, i+1)
		}
	}
	if want := []string{"input", "cache_read", "cache_write", "cache_write_long", "reasoning", "output"}; !slices.Equal(fields, want) {
		t.Errorf("price classes %v, want %v", fields, want)
	}
}

func TestGuardPrice(t *testing.T) {
	stored := map[string]core.Offer{
		"demo-a/swift-3": guardOffer("demo-a/swift-3", core.Price{Input: 2.4, Output: 12}),
		"demo-b/swift-3": guardOffer("demo-b/swift-3", core.Price{Input: 900, Output: 12}),
		"demo-b/swift-4": guardOffer("demo-b/swift-4", core.Price{Input: 1200, Output: 12}),
	}
	in := func(offers ...core.Offer) guardInput {
		return guardInput{Source: "demo", Kind: "file", Batch: core.SourceBatch{Offers: offers}, Stored: stored}
	}
	at := func(key string, input, output float64) core.Offer {
		return guardOffer(key, core.Price{Input: input, Output: output})
	}
	attach := in(at("demo-a/swift-3", 2400, 12))
	attach.Batch.AttachOnly = true

	for _, c := range []struct {
		name string
		in   guardInput
		want []guardProblem
	}{
		{"jump and outside", in(at("demo-a/swift-3", 2400, 12)), []guardProblem{{"offer:demo-a/swift-3 price.input",
			"offer demo-a/swift-3 price.input would change from 2.4 to 2400: more than 3x, and outside 0.001 to 1000 USD per million tokens"}}},
		{"jump up", in(at("demo-a/swift-3", 9, 12)), []guardProblem{{"offer:demo-a/swift-3 price.input",
			"offer demo-a/swift-3 price.input would change from 2.4 to 9: more than 3x"}}},
		{"jump down, below a third", in(at("demo-a/swift-3", 0.7, 12)), []guardProblem{{"offer:demo-a/swift-3 price.input",
			"offer demo-a/swift-3 price.input would change from 2.4 to 0.7: more than 3x"}}},
		{"within 3x", in(at("demo-a/swift-3", 7, 12)), nil},
		{"unchanged", in(at("demo-a/swift-3", 2.4, 12)), nil},
		{"outside, with a stored value", in(at("demo-b/swift-3", 1200, 12)), []guardProblem{{"offer:demo-b/swift-3 price.input",
			"offer demo-b/swift-3 price.input would change from 900 to 1200: outside 0.001 to 1000 USD per million tokens"}}},
		{"a new offer outside", in(at("demo-a/swift-9", 2400, 12)), []guardProblem{{"offer:demo-a/swift-9 price.input",
			"offer demo-a/swift-9 price.input would be 2400: outside 0.001 to 1000 USD per million tokens"}}},
		{"a new offer below the floor", in(at("demo-a/swift-9", 0.0005, 12)), []guardProblem{{"offer:demo-a/swift-9 price.input",
			"offer demo-a/swift-9 price.input would be 0.0005: outside 0.001 to 1000 USD per million tokens"}}},
		{"a class at 0 is not priced", in(at("demo-a/swift-3", 0, 12)), nil},
		{"per_unit is not a token price", in(guardOffer("demo-a/swift-9", core.Price{PerUnit: 5000})), nil},
		// A price a person accepted outside the range does not trip every run after.
		{"an accepted price outside, unchanged", in(at("demo-b/swift-4", 1200, 12)), nil},
		{"attach-only", attach, nil},
		{"two classes, in class order", in(at("demo-a/swift-3", 2400, 40)), []guardProblem{
			{"offer:demo-a/swift-3 price.input",
				"offer demo-a/swift-3 price.input would change from 2.4 to 2400: more than 3x, and outside 0.001 to 1000 USD per million tokens"},
			{"offer:demo-a/swift-3 price.output", "offer demo-a/swift-3 price.output would change from 12 to 40: more than 3x"}}},
		{"offers in batch order", in(at("demo-a/swift-9", 2400, 12), guardOffer("demo-a/swift-3", core.Price{Input: 2.4, CacheRead: 5000, Output: 12})),
			[]guardProblem{
				{"offer:demo-a/swift-9 price.input", "offer demo-a/swift-9 price.input would be 2400: outside 0.001 to 1000 USD per million tokens"},
				{"offer:demo-a/swift-3 price.cache_read",
					"offer demo-a/swift-3 price.cache_read would be 5000: outside 0.001 to 1000 USD per million tokens"}}},
	} {
		wantProblems(t, c.name, guardPrice(c.in), c.want)
	}
}

func TestGuardDisagree(t *testing.T) {
	const fileURL = "https://example.com/acme/catalog"
	stored := map[string]core.Offer{"demo-a/swift-3": guardOffer("demo-a/swift-3", core.Price{Input: 2.4, Output: 12, SourceURL: fileURL})}
	attach := func(p core.Price) guardInput {
		return guardInput{Source: "litellm", Kind: "litellm", Public: true, Stored: stored,
			Batch: core.SourceBatch{AttachOnly: true, Offers: []core.Offer{guardOffer("demo-a/swift-3", p)}}}
	}
	writes := func(p core.Price) guardInput {
		return guardInput{Source: "demo", Kind: "file", Stored: stored, Batch: core.SourceBatch{Offers: []core.Offer{guardOffer("demo-a/swift-3", p)}}}
	}
	subject := "offer:demo-a/swift-3 disagree"

	for _, c := range []struct {
		name string
		in   guardInput
		want []guardProblem
	}{
		{"attach-only, 25% off", attach(core.Price{Input: 3, Output: 12}), []guardProblem{{subject,
			"offer demo-a/swift-3: litellm's price differs from the stored one by more than 25% on input (3 against 2.4)"}}},
		{"attach-only, about 21% off", attach(core.Price{Input: 2.9, Output: 12}), nil},
		{"attach-only, lower", attach(core.Price{Input: 1.5}), []guardProblem{{subject,
			"offer demo-a/swift-3: litellm's price differs from the stored one by more than 25% on input (1.5 against 2.4)"}}},
		{"the same source URL", writes(core.Price{Input: 3, Output: 12, SourceURL: fileURL}), nil},
		{"another source URL", writes(core.Price{Input: 3, Output: 12, SourceURL: "https://example.com/other"}), []guardProblem{{subject,
			"offer demo-a/swift-3: demo's price differs from the stored one by more than 25% on input (3 against 2.4)"}}},
		{"two classes, one problem", attach(core.Price{Input: 3, Output: 20}), []guardProblem{{subject,
			"offer demo-a/swift-3: litellm's price differs from the stored one by more than 25% on input (3 against 2.4) and output (20 against 12)"}}},
		{"a class at 0 on either side", attach(core.Price{Input: 0, CacheRead: 9, Output: 12}), nil},
		{"no stored offer", guardInput{Source: "litellm", Stored: stored, Batch: core.SourceBatch{AttachOnly: true,
			Offers: []core.Offer{guardOffer("demo-a/swift-9", core.Price{Input: 300})}}}, nil},
	} {
		wantProblems(t, c.name, guardDisagree(c.in), c.want)
	}
}

func TestGuardsRegistered(t *testing.T) {
	// An input that trips all four, run through the registered list as the runner runs it.
	in := guardInput{Source: "modelsdev", Kind: "modelsdev", Public: true,
		Batch: core.SourceBatch{Models: []core.CatalogModel{{ID: "acme/swift-3"}},
			Offers: []core.Offer{guardOffer("demo-a/swift-3", core.Price{Input: 2400, SourceURL: "https://example.com/models"})}},
		Diff:   churnDiff(11, 0, 0),
		LastOK: lastGood(40, 4, 8),
		Stored: map[string]core.Offer{"demo-a/swift-3": guardOffer("demo-a/swift-3", core.Price{Input: 2.4, SourceURL: "https://example.com/acme/catalog"})},
	}
	var tripped []string
	for _, g := range guards {
		if len(g.check(in)) > 0 {
			tripped = append(tripped, g.name)
		}
	}
	if want := []string{"shrink", "churn", "price", "disagree"}; !slices.Equal(tripped, want) {
		t.Fatalf("the registered guards tripped %v, want %v", tripped, want)
	}
}

func TestGuardedText(t *testing.T) {
	if texts["catalog.guarded"] == nil {
		t.Fatal("no text is registered for catalog.guarded")
	}
	shrink := "the source shrank from 4 to 2 models and from 8 to 4 offers, below 80% of its last good run 40"
	price := "offer demo-a/swift-3 price.input would change from 2.4 to 2400: more than 3x, and outside 0.001 to 1000 USD per million tokens"
	data, err := json.Marshal(map[string]any{"run_id": 41, "source": "demo", "problems": []string{shrink, price}})
	if err != nil {
		t.Fatal(err)
	}
	want := "Catalog source demo was guarded: run 41 wrote nothing, and the catalog keeps its last good data.\n" +
		"- " + shrink + "\n" +
		"- " + price + "\n" +
		"Each problem is an open guard item (bobr catalog review list). Accepting one, as admin in the catalog admin project, " +
		"runs the source again without its guards."
	if got := renderGuarded(core.Notice{Type: "catalog.guarded", Subject: "source:demo", Data: data}); got != want {
		t.Errorf("text:\n%s\nwant:\n%s", got, want)
	}
	for _, bad := range []string{`not json`, `{"run_id": "x"}`, `{"problems": 3}`, `{}`, ``} {
		if got := renderGuarded(core.Notice{Type: "catalog.guarded", Subject: "source:demo", Data: json.RawMessage(bad)}); got != "catalog.guarded: source:demo" {
			t.Errorf("data %q: text %q, want the plain text", bad, got)
		}
	}
}
