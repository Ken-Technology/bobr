// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package modelcat

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/config"
	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/modelcat/seed"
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
		t.Errorf("%s:\n got %+v\nwant %+v", name, got, want)
	}
}

func TestGuardShrink(t *testing.T) {
	empty := []guardProblem{{Subject: "size", Text: "the batch is empty: it has no models and no offers"}}
	for _, c := range []struct {
		name string
		in   guardInput
		want []guardProblem
	}{
		{"empty", guardInput{Source: "demo", LastOK: lastGood(40, 4, 8)}, empty},
		{"empty on a first run", guardInput{Source: "demo"}, empty},
		{"both shrank", guardInput{Source: "demo", Batch: sizedBatch(2, 4), LastOK: lastGood(40, 4, 8)},
			[]guardProblem{{Subject: "size", Text: "the source shrank from 4 to 2 models and from 8 to 4 offers, below 80% of its last good run 40"}}},
		// 3 is below 3.2; 7 is not below 6.4.
		{"models only", guardInput{Source: "demo", Batch: sizedBatch(3, 7), LastOK: lastGood(40, 4, 8)},
			[]guardProblem{{Subject: "size", Text: "the source shrank from 4 to 3 models, below 80% of its last good run 40"}}},
		{"offers only", guardInput{Source: "demo", Batch: sizedBatch(4, 6), LastOK: lastGood(41, 4, 8)},
			[]guardProblem{{Subject: "size", Text: "the source shrank from 8 to 6 offers, below 80% of its last good run 41"}}},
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
	created := guardProblem{Subject: "churn created", Text: "the run would create 11 models, more than 10 in one run of a public source"}
	gone := guardProblem{Subject: "churn gone", Text: "the run would leave out 11 models its last good run had, more than 10 in one run of a public source"}
	changed := guardProblem{Subject: "churn changed", Text: "the run would change 16 models and offers, more than 15 in one run of a public source"}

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
	// A source stamps each price's as_of with the day of its run: 40 offers whose as_of alone moved changed nothing.
	asOf := churnDiff(0, 0, 15)
	for i := range 40 {
		asOf.Changes = append(asOf.Changes, core.CatalogChange{Subject: fmt.Sprintf("offer:demo-b/swift-%d", i), Field: "price.as_of"})
	}
	// The cap on changes is 1% of the batch's offers when that is more than 15: 30 for 3,000 offers.
	big := func(changed int) guardInput {
		in := public(churnDiff(0, 0, changed))
		in.Batch = sizedBatch(0, 3000)
		return in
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
		{"as_of alone", public(asOf), nil},
		{"30 changed of 3,000 offers", big(30), nil},
		{"31 changed of 3,000 offers", big(31), []guardProblem{{Subject: "churn changed",
			Text: "the run would change 31 models and offers, more than 30 in one run of a public source"}}},
		{"16 changed of 1,599 offers", func() guardInput { in := public(churnDiff(0, 0, 16)); in.Batch = sizedBatch(0, 1599); return in }(),
			[]guardProblem{changed}},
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
	p := core.Price{Input: 1, CacheRead: 2, CacheWrite: 3, CacheWriteLong: 4, Reasoning: 5, Output: 6, AudioInput: 7, ImageInput: 8,
		AudioOutput: 9, ImageOutput: 10, PerUnit: 11}
	var fields []string
	for i, c := range priceClasses {
		fields = append(fields, c.Field)
		if got := c.Get(p); got != float64(i+1) {
			t.Errorf("class %s reads %v, want %v", c.Field, got, i+1)
		}
	}
	if want := []string{"input", "cache_read", "cache_write", "cache_write_long", "reasoning", "output", "audio_input", "image_input",
		"audio_output", "image_output"}; !slices.Equal(fields, want) {
		t.Errorf("price classes %v, want %v", fields, want)
	}
}

func TestGuardPrice(t *testing.T) {
	stored := map[string]core.Offer{
		"demo-a/swift-3": guardOffer("demo-a/swift-3", core.Price{Input: 2.4, Output: 12}),
		"demo-b/swift-3": guardOffer("demo-b/swift-3", core.Price{Input: 900, Output: 12}),
		"demo-b/swift-4": guardOffer("demo-b/swift-4", core.Price{Input: 1200, Output: 12}),
	}
	// The source has had a good run, so a stored price it would replace is its own last good value.
	in := func(offers ...core.Offer) guardInput {
		return guardInput{Source: "demo", Kind: "file", Batch: core.SourceBatch{Offers: offers}, Stored: stored, LastOK: lastGood(40, 2, 4)}
	}
	at := func(key string, input, output float64) core.Offer {
		return guardOffer(key, core.Price{Input: input, Output: output})
	}
	attach := in(at("demo-a/swift-3", 2400, 12))
	attach.Batch.AttachOnly = true

	// A source's first good run: the stored prices it replaces are the seed's (or another source's that ranks no
	// higher), never its own, so they are no base for a jump. models.dev over the seed, 5x up and down.
	firstRun := func(offers ...core.Offer) guardInput {
		in := in(offers...)
		in.Source, in.Kind, in.Public, in.LastOK = "modelsdev", "modelsdev", true, core.CatalogRun{}
		return in
	}
	// Stored offers with a link: one a catalog file made, one models.dev made.
	linked := func(key, by string, input float64) core.Offer {
		o := guardOffer(key, core.Price{Input: input, Output: 12})
		o.ModelID, o.LinkedBy = "acme/swift-3", by
		return o
	}
	ranked := func(storedBy string, input float64) guardInput {
		in := in(linked("demo-a/swift-3", "modelsdev", input))
		in.Source, in.Kind, in.Public = "modelsdev", "modelsdev", true
		in.Stored = map[string]core.Offer{"demo-a/swift-3": linked("demo-a/swift-3", storedBy, 2.4)}
		return in
	}

	for _, c := range []struct {
		name string
		in   guardInput
		want []guardProblem
	}{
		{"jump and outside", in(at("demo-a/swift-3", 2400, 12)), []guardProblem{{Subject: "offer:demo-a/swift-3 price.input",
			Text: "offer demo-a/swift-3 price.input would change from 2.4 to 2400: more than 3x, and outside 0.001 to 1000 USD per million tokens"}}},
		{"jump up", in(at("demo-a/swift-3", 9, 12)), []guardProblem{{Subject: "offer:demo-a/swift-3 price.input",
			Text: "offer demo-a/swift-3 price.input would change from 2.4 to 9: more than 3x"}}},
		{"jump down, below a third", in(at("demo-a/swift-3", 0.7, 12)), []guardProblem{{Subject: "offer:demo-a/swift-3 price.input",
			Text: "offer demo-a/swift-3 price.input would change from 2.4 to 0.7: more than 3x"}}},
		{"within 3x", in(at("demo-a/swift-3", 7, 12)), nil},
		{"unchanged", in(at("demo-a/swift-3", 2.4, 12)), nil},
		{"outside, with a stored value", in(at("demo-b/swift-3", 1200, 12)), []guardProblem{{Subject: "offer:demo-b/swift-3 price.input",
			Text: "offer demo-b/swift-3 price.input would change from 900 to 1200: outside 0.001 to 1000 USD per million tokens"}}},
		{"a new offer outside", in(at("demo-a/swift-9", 2400, 12)), []guardProblem{{Subject: "offer:demo-a/swift-9 price.input",
			Text: "offer demo-a/swift-9 price.input would be 2400: outside 0.001 to 1000 USD per million tokens"}}},
		{"a new offer below the floor", in(at("demo-a/swift-9", 0.0005, 12)), []guardProblem{{Subject: "offer:demo-a/swift-9 price.input",
			Text: "offer demo-a/swift-9 price.input would be 0.0005: outside 0.001 to 1000 USD per million tokens"}}},
		{"a class at 0 is not priced", in(at("demo-a/swift-3", 0, 12)), nil},
		{"per_unit is not a token price", in(guardOffer("demo-a/swift-9", core.Price{PerUnit: 5000})), nil},
		// A price a person accepted outside the range does not trip every run after.
		{"an accepted price outside, unchanged", in(at("demo-b/swift-4", 1200, 12)), nil},
		{"attach-only", attach, nil},
		{"a first run, 5x up", firstRun(at("demo-a/swift-3", 12, 12)), nil},
		{"a first run, 5x down", firstRun(at("demo-a/swift-3", 0.48, 12)), nil},
		{"a first run still checks the range", firstRun(at("demo-a/swift-3", 2400, 12)), []guardProblem{{Subject: "offer:demo-a/swift-3 price.input",
			Text: "offer demo-a/swift-3 price.input would change from 2.4 to 2400: outside 0.001 to 1000 USD per million tokens"}}},
		// A catalog file's link outranks models.dev's, so the write keeps the file's price: nothing to check.
		{"the stored link outranks the batch's", ranked("file", 2400), nil},
		{"the same rank", ranked("modelsdev", 9), []guardProblem{{Subject: "offer:demo-a/swift-3 price.input",
			Text: "offer demo-a/swift-3 price.input would change from 2.4 to 9: more than 3x"}}},
		{"audio and image prices", in(guardOffer("demo-a/swift-3", core.Price{Input: 2.4, Output: 12, AudioInput: 2000, ImageOutput: 0.0001})),
			[]guardProblem{
				{Subject: "offer:demo-a/swift-3 price.audio_input",
					Text: "offer demo-a/swift-3 price.audio_input would be 2000: outside 0.001 to 1000 USD per million tokens"},
				{Subject: "offer:demo-a/swift-3 price.image_output",
					Text: "offer demo-a/swift-3 price.image_output would be 0.0001: outside 0.001 to 1000 USD per million tokens"}}},
		{"two classes, in class order", in(at("demo-a/swift-3", 2400, 40)), []guardProblem{
			{Subject: "offer:demo-a/swift-3 price.input",
				Text: "offer demo-a/swift-3 price.input would change from 2.4 to 2400: more than 3x, and outside 0.001 to 1000 USD per million tokens"},
			{Subject: "offer:demo-a/swift-3 price.output", Text: "offer demo-a/swift-3 price.output would change from 12 to 40: more than 3x"}}},
		{"offers in batch order", in(at("demo-a/swift-9", 2400, 12), guardOffer("demo-a/swift-3", core.Price{Input: 2.4, CacheRead: 5000, Output: 12})),
			[]guardProblem{
				{Subject: "offer:demo-a/swift-9 price.input", Text: "offer demo-a/swift-9 price.input would be 2400: outside 0.001 to 1000 USD per million tokens"},
				{Subject: "offer:demo-a/swift-3 price.cache_read",
					Text: "offer demo-a/swift-3 price.cache_read would be 5000: outside 0.001 to 1000 USD per million tokens"}}},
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
	// models.dev's price of an offer a catalog file linked: the file's link outranks, so the write keeps its price.
	outranked := func(p core.Price) guardInput {
		in := writes(p)
		in.Source, in.Kind, in.Public = "modelsdev", "modelsdev", true
		o := in.Batch.Offers[0]
		o.ModelID, o.LinkedBy = "acme/swift-3", "modelsdev"
		in.Batch.Offers[0] = o
		s := stored["demo-a/swift-3"]
		s.ModelID, s.LinkedBy = "acme/swift-3", "file"
		in.Stored = map[string]core.Offer{"demo-a/swift-3": s}
		return in
	}
	subject := "offer:demo-a/swift-3 disagree"
	const kept = "; the stored price is kept"

	for _, c := range []struct {
		name string
		in   guardInput
		want []guardProblem
	}{
		// An attach-only source writes no price: a disagreement opens its item and does not stop the run.
		{"attach-only, 25% off", attach(core.Price{Input: 3, Output: 12}), []guardProblem{{Subject: subject,
			Text: "offer demo-a/swift-3: litellm's price differs from the stored one by more than 25% on input (3 against 2.4)" + kept, Warn: true}}},
		{"attach-only, about 21% off", attach(core.Price{Input: 2.9, Output: 12}), nil},
		{"attach-only, lower", attach(core.Price{Input: 1.5}), []guardProblem{{Subject: subject,
			Text: "offer demo-a/swift-3: litellm's price differs from the stored one by more than 25% on input (1.5 against 2.4)" + kept, Warn: true}}},
		{"attach-only, 40% off a stored models.dev price", attach(core.Price{Input: 3.36, Output: 12}), []guardProblem{{Subject: subject,
			Text: "offer demo-a/swift-3: litellm's price differs from the stored one by more than 25% on input (3.36 against 2.4)" + kept, Warn: true}}},
		{"the same source URL", writes(core.Price{Input: 3, Output: 12, SourceURL: fileURL}), nil},
		{"another source URL", writes(core.Price{Input: 3, Output: 12, SourceURL: "https://example.com/other"}), []guardProblem{{Subject: subject,
			Text: "offer demo-a/swift-3: demo's price differs from the stored one by more than 25% on input (3 against 2.4)"}}},
		{"the stored link outranks the batch's", outranked(core.Price{Input: 3, Output: 12, SourceURL: "https://models.dev/api.json"}),
			[]guardProblem{{Subject: subject,
				Text: "offer demo-a/swift-3: modelsdev's price differs from the stored one by more than 25% on input (3 against 2.4)" + kept, Warn: true}}},
		{"two classes, one problem", attach(core.Price{Input: 3, Output: 20}), []guardProblem{{Subject: subject,
			Text: "offer demo-a/swift-3: litellm's price differs from the stored one by more than 25% on input (3 against 2.4) and output (20 against 12)" + kept,
			Warn: true}}},
		{"a class at 0 on either side", attach(core.Price{Input: 0, CacheRead: 9, Output: 12}), nil},
		{"no stored offer", guardInput{Source: "litellm", Stored: stored, Batch: core.SourceBatch{AttachOnly: true,
			Offers: []core.Offer{guardOffer("demo-a/swift-9", core.Price{Input: 300})}}}, nil},
	} {
		wantProblems(t, c.name, guardDisagree(c.in), c.want)
	}
}

// OpenRouter's batch writes its own offers' prices, so the price guards check them as written prices; an offer a
// catalog file linked keeps its price, and a disagreement there only warns.
func TestGuardsListingPrice(t *testing.T) {
	stored := map[string]core.Offer{
		"openrouter/acme/small-1": {Provider: "openrouter", ProviderModel: "acme/small-1", ModelID: "acme/small-1", LinkedBy: "modelsdev",
			Price: core.Price{Input: 1, Output: 4, SourceURL: "https://example.com/models.json"}},
		"openrouter/acme/large-1": {Provider: "openrouter", ProviderModel: "acme/large-1", ModelID: "acme/large-1", LinkedBy: "file",
			Price: core.Price{Input: 5, Output: 20}},
	}
	in := func(key string, p core.Price) guardInput {
		return guardInput{Source: "openrouter", Kind: "openrouter", Public: true, Stored: stored, LastOK: lastGood(7, 0, 2),
			Batch: core.SourceBatch{AttachOnly: true, PriceProvider: "openrouter", Offers: []core.Offer{guardOffer(key, p)}}}
	}
	wantProblems(t, "disagree, own offer", guardDisagree(in("openrouter/acme/small-1", core.Price{Input: 1.5, Output: 4})),
		[]guardProblem{{Subject: "offer:openrouter/acme/small-1 disagree",
			Text: "offer openrouter/acme/small-1: openrouter's price differs from the stored one by more than 25% on input (1.5 against 1)"}})
	wantProblems(t, "disagree, file-linked offer", guardDisagree(in("openrouter/acme/large-1", core.Price{Input: 9, Output: 20})),
		[]guardProblem{{Subject: "offer:openrouter/acme/large-1 disagree",
			Text: "offer openrouter/acme/large-1: openrouter's price differs from the stored one by more than 25% on input (9 against 5); the stored price is kept",
			Warn: true}})
	wantProblems(t, "jump, own offer", guardPrice(in("openrouter/acme/small-1", core.Price{Input: 4.5, Output: 4})),
		[]guardProblem{{Subject: "offer:openrouter/acme/small-1 price.input",
			Text: "offer openrouter/acme/small-1 price.input would change from 1 to 4.5: more than 3x"}})
	wantProblems(t, "jump, file-linked offer", guardPrice(in("openrouter/acme/large-1", core.Price{Input: 50, Output: 20})), nil)
	plain := in("openrouter/acme/small-1", core.Price{Input: 4.5, Output: 4})
	plain.Batch.PriceProvider = ""
	wantProblems(t, "jump, a batch that prices nothing", guardPrice(plain), nil)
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
	held := "offer demo-a/swift-3 price.input would change from 2.4 to 24: more than 3x"
	data, _ = json.Marshal(map[string]any{"run_id": 42, "source": "demo", "held": []string{held}})
	want = "Catalog source demo held 1 price: run 42 wrote the rest of its batch, and each held offer keeps its stored price.\n" +
		"- " + held + "\n" +
		"Each held price is an open guard item (bobr catalog review list). Accepting one, as admin in the catalog admin project, writes that price."
	if got := renderGuarded(core.Notice{Type: "catalog.guarded", Subject: "source:demo", Data: data}); got != want {
		t.Errorf("held text:\n%s\nwant:\n%s", got, want)
	}
	data, _ = json.Marshal(map[string]any{"run_id": 43, "source": "demo", "problems": []string{price}, "refused": 1, "written": 1})
	if got := renderGuarded(core.Notice{Type: "catalog.guarded", Subject: "source:demo", Data: data}); !strings.Contains(got,
		"\nThe price guards refused the one offer price this run writes, so they hold the whole run.\n") {
		t.Errorf("share text:\n%s", got)
	}
	for _, bad := range []string{`not json`, `{"run_id": "x"}`, `{"problems": 3}`, `{}`, ``} {
		if got := renderGuarded(core.Notice{Type: "catalog.guarded", Subject: "source:demo", Data: json.RawMessage(bad)}); got != "catalog.guarded: source:demo" {
			t.Errorf("data %q: text %q, want the plain text", bad, got)
		}
	}
}

// A Warn problem opens its guard item, and the run still writes and ends ok, with no catalog.guarded notice.
func TestRunnerGuardWarning(t *testing.T) {
	withSteps(t)
	registerGuard(10, "test", func(guardInput) []guardProblem {
		return []guardProblem{{Subject: "offer:demo-a/swift-2 disagree", Text: "a price differs; the stored price is kept", Warn: true}}
	})
	e := newDBEnv(t, config.Config{})
	rr, err := e.s.Run(context.Background(), "demo", "", RunOptions{})
	if err != nil || rr.Run.Status != "ok" || rr.Run.Error != "" {
		t.Fatalf("run with a warning: %+v %v, want ok", rr.Run, err)
	}
	if n := e.count(t, "catalog_models", ""); n != 2 {
		t.Errorf("the run wrote %d models, want 2", n)
	}
	if n := e.count(t, "review_items", "kind = 'guard' AND status = 'open' AND project = '' AND subject = 'demo:offer:demo-a/swift-2 disagree'"); n != 1 {
		t.Errorf("%d open guard items for the warning, want 1", n)
	}
	if n := e.count(t, "notices", "type = 'catalog.guarded'"); n != 0 {
		t.Errorf("%d catalog.guarded notices, want none", n)
	}
	if st, _ := e.st.GetSourceState(context.Background(), "demo"); st.LastOKRun != rr.Run.ID {
		t.Errorf("state %+v, want run %d as the last good run", st, rr.Run.ID)
	}
}

// toServer sends every request to one test server, keeping its path, so a public source keeps its built-in location.
type toServer struct{ u *url.URL }

func (s toServer) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	r.URL.Scheme, r.URL.Host, r.Host = s.u.Scheme, s.u.Host, s.u.Host
	return http.DefaultTransport.RoundTrip(r)
}

// laterModelsDev is the seed's models.dev file with the input price of n offers LiteLLM also prices moved up 5x, as
// models.dev may be some days after a release.
func laterModelsDev(t *testing.T, n int) []byte {
	t.Helper()
	md, err := seedGunzip("modelsdev.json.gz", seed.ModelsDev)
	if err != nil {
		t.Fatal(err)
	}
	ll, err := seedGunzip("litellm.json.gz", seed.LiteLLM)
	if err != nil {
		t.Fatal(err)
	}
	llb, err := liteLLMSource{}.Parse(ll)
	if err != nil {
		t.Fatal(err)
	}
	priced := map[string]bool{}
	for _, o := range llb.Offers {
		if o.Price.Input > 0 {
			priced[o.Provider+"/"+o.ProviderModel] = true
		}
	}
	dec := json.NewDecoder(bytes.NewReader(md))
	dec.UseNumber() // the numbers keep their text: a limit of 1000000 stays an integer
	var file map[string]any
	if err := dec.Decode(&file); err != nil {
		t.Fatal(err)
	}
	moved := 0
	for _, p := range slices.Sorted(maps.Keys(file)) {
		provider, _ := file[p].(map[string]any)
		models, _ := provider["models"].(map[string]any)
		for _, k := range slices.Sorted(maps.Keys(models)) {
			m, _ := models[k].(map[string]any)
			cost, _ := m["cost"].(map[string]any)
			v, err := json.Number(fmt.Sprint(cost["input"])).Float64()
			if moved == n || err != nil || v < 0.01 || v > 100 || !priced[p+"/"+k] {
				continue
			}
			cost["input"] = json.Number(guardNum(v * 5))
			moved++
		}
	}
	if moved < n {
		t.Fatalf("only %d models.dev offers LiteLLM also prices, want %d", moved, n)
	}
	out, err := json.Marshal(file)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// Acceptance step 19 on a seeded install, without the network: the seed loads, then models.dev and LiteLLM run
// from their built-in locations and end ok, and again a day later. LiteLLM's disagreements open guard items.
func TestLiveSourcesAfterSeed(t *testing.T) {
	e := newDBEnv(t, config.Config{})
	ctx := context.Background()
	if err := e.s.Seed(ctx, nil); err != nil {
		t.Fatal(err)
	}
	later := laterModelsDev(t, 20)
	ll, err := seedGunzip("litellm.json.gz", seed.LiteLLM)
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/api.json":
			w.Write(later)
		case strings.HasSuffix(r.URL.Path, "/model_prices_and_context_window.json"):
			w.Write(ll)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	u, _ := url.Parse(srv.URL)
	e.s.client = &http.Client{Transport: toServer{u}}

	for day := range 2 {
		for _, source := range []string{"modelsdev", "litellm"} {
			rr, err := e.s.Run(ctx, source, "", RunOptions{})
			if err != nil || rr.Run.Status != "ok" {
				t.Fatalf("day %d, %s over the seed: %+v %v, want ok", day+1, source, rr.Run, err)
			}
		}
		e.clock.Add(24 * time.Hour)
	}
	if n := e.count(t, "review_items", "kind = 'guard' AND status = 'open' AND subject LIKE 'litellm:offer:% disagree'"); n == 0 {
		t.Error("no guard item for LiteLLM's disagreements with the moved prices")
	}
	if n := e.count(t, "notices", "type = 'catalog.guarded'"); n != 0 {
		t.Errorf("%d catalog.guarded notices, want none", n)
	}
	infos, err := e.s.Sources(ctx, "demo")
	if err != nil {
		t.Fatal(err)
	}
	for _, in := range infos {
		if want := map[string]string{"seed": "ok", "modelsdev": "ok", "litellm": "ok", "openrouter": ""}[in.Name]; want != in.LastStatus {
			t.Errorf("source %s: last status %q, want %q", in.Name, in.LastStatus, want)
		}
	}
}
