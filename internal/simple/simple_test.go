// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package simple_test

import (
	"context"
	"errors"
	"log/slog"
	"math"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/simple"
)

func snapshot() *core.Snapshot {
	return &core.Snapshot{
		Project:  "demo",
		Settings: core.SettingsSpec{Defaults: core.Settings{MaxTokens: 100, Thinking: core.ThinkingHigh}},
		Vendors: map[string]core.VendorSpec{
			"fake-a": {Adapter: "openai", BaseURL: "http://a/v1", KeyRef: "fake-a", KeyHeader: "api-key",
				Headers: map[string]string{"X-Team": "blue"}, MaxTokensField: "max_completion_tokens"},
			"fake-b": {Adapter: "anthropic", BaseURL: "http://b", KeyRef: "fake-b"},
			"fake-c": {Adapter: "openai", BaseURL: "http://c/v1"},
		},
		Models: map[string]core.ModelSpec{
			"small-1": {Types: []core.OperationType{core.TypeChat}, Route: []core.Tier{
				{Vendors: []core.RouteVendor{{Vendor: "fake-a"}}},
				{Vendors: []core.RouteVendor{{Vendor: "fake-b", VendorModel: "b-small"}}},
			}},
			"bare": {Types: []core.OperationType{core.TypeChat}},
		},
		ModelVersion: map[string]int64{"small-1": 3},
		Groups:       map[string]core.GroupSpec{"support": {Settings: core.Settings{Model: "small-1", MaxTokens: 200}}},
		Operations: map[string]core.OperationSpec{
			"support.reply": {Group: "support", Type: core.TypeChat, Settings: core.Settings{Thinking: core.ThinkingLow}},
			"support.ab": {Group: "support", Type: core.TypeChat, Variants: []core.Variant{
				{Name: "a", Weight: 50, Settings: core.Settings{MaxTokens: 300}}, {Name: "b", Weight: 50}}},
			"loose.any":       {Group: "loose", Type: core.TypeChat},
			"support.ghost":   {Group: "support", Type: core.TypeChat, Settings: core.Settings{Model: "ghost"}},
			"support.b-first": {Group: "support", Type: core.TypeChat, Settings: core.Settings{Vendors: []string{"fake-b", "fake-a"}}},
			"support.stray":   {Group: "support", Type: core.TypeChat, Settings: core.Settings{Vendors: []string{"fake-c"}}},
			"docs.embed":      {Group: "support", Type: core.TypeEmbedding},
		},
	}
}

func resolve(t *testing.T, op, model string) (*core.Resolved, error) {
	t.Helper()
	return simple.Resolver{}.Resolve(context.Background(), snapshot(), core.ResolveInput{Project: "demo", Operation: op, RequestedModel: model, Type: core.TypeChat})
}

func TestResolve(t *testing.T) {
	r, err := resolve(t, "support.reply", "")
	if err != nil {
		t.Fatal(err)
	}
	if r.ModelName != "small-1" || r.Settings.MaxTokens != 200 || r.Settings.Thinking != core.ThinkingLow || r.Variant != core.DefaultVariant ||
		r.Group != "support" || r.Type != core.TypeChat || r.ModelVersion != 3 || r.ConfigHash != "" || r.Operation != "support.reply" {
		t.Fatalf("resolved = %+v", r)
	}
	want := map[string]core.VendorEndpoint{
		"fake-a": {Adapter: "openai", BaseURL: "http://a/v1", KeyHeader: "api-key", MaxTokensField: "max_completion_tokens"},
		"fake-b": {Adapter: "anthropic", BaseURL: "http://b"},
	}
	if !reflect.DeepEqual(r.Vendors, want) {
		t.Fatalf("vendors = %+v", r.Vendors)
	}

	if r, err = resolve(t, "support.ab", ""); err != nil || r.Variant != "a" || r.Settings.MaxTokens != 300 {
		t.Fatalf("variants: %+v %v", r, err)
	}
	// No model on the operation or its (unregistered) group: the request's model.
	if r, err = resolve(t, "loose.any", "small-1"); err != nil || r.ModelName != "small-1" || r.Settings.MaxTokens != 100 || r.Group != "loose" {
		t.Fatalf("requested model: %+v %v", r, err)
	}
	if _, err = resolve(t, "support.nope", ""); !errors.Is(err, core.ErrNotFound) || err.Error() != "operation support.nope is not registered" {
		t.Fatalf("unknown operation: %v", err)
	}
	if _, err = resolve(t, "", "small-1"); !errors.Is(err, core.ErrInvalid) || err.Error() != "name the operation in the X-Bobr-Operation header" {
		t.Fatalf("no operation: %v", err)
	}
	if _, err = resolve(t, "support.ghost", ""); !errors.Is(err, core.ErrNotFound) || err.Error() != "model ghost is not registered" {
		t.Fatalf("unknown model: %v", err)
	}
	if _, err = resolve(t, "loose.any", ""); !errors.Is(err, core.ErrNotFound) {
		t.Fatalf("no model at all: %v", err)
	}
	// The route's type must be the operation's.
	if _, err = resolve(t, "docs.embed", ""); !errors.Is(err, core.ErrInvalid) || err.Error() != "operation docs.embed is an embedding operation, not chat" {
		t.Fatalf("type mismatch: %v", err)
	}
}

// The operation's vendor order becomes the route the call runs on: those vendors, one per tier, each with
// the model's own entry. The router walks it without reading the snapshot's model.
func TestResolveVendorOrder(t *testing.T) {
	snap := snapshot()
	r, err := simple.Resolver{}.Resolve(context.Background(), snap, core.ResolveInput{Operation: "support.b-first", Type: core.TypeChat})
	if err != nil {
		t.Fatal(err)
	}
	want := []core.Tier{
		{Vendors: []core.RouteVendor{{Vendor: "fake-b", VendorModel: "b-small"}}},
		{Vendors: []core.RouteVendor{{Vendor: "fake-a"}}},
	}
	if !reflect.DeepEqual(r.Model.Route, want) {
		t.Fatalf("effective route = %+v", r.Model.Route)
	}
	if got := snap.Models["small-1"].Route[0].Vendors[0].Vendor; got != "fake-a" {
		t.Fatalf("the snapshot's own route changed: first vendor %s", got)
	}
	var sent []core.Target
	err = simple.Router{Gate: simple.Gate{}}.Do(context.Background(), snap, r, core.RouteHints{},
		func(_ context.Context, tg core.Target) core.Attempt {
			sent = append(sent, tg)
			return core.Attempt{Target: tg}
		},
		func(core.Attempt) {})
	if err != nil || len(sent) != 1 || sent[0].Vendor != "fake-b" || sent[0].VendorModel != "b-small" || sent[0].Adapter != "anthropic" {
		t.Fatalf("router sent %+v, err %v", sent, err)
	}

	_, err = simple.Resolver{}.Resolve(context.Background(), snap, core.ResolveInput{Operation: "support.stray", Type: core.TypeChat})
	if !errors.Is(err, core.ErrInvalid) || err.Error() != "operation support.stray: vendors names fake-c, which is not in the route of model small-1" {
		t.Fatalf("a vendor outside the route: %v", err)
	}
}

func TestMerge(t *testing.T) {
	t1, t2, off := 0.1, 0.7, false
	got := simple.Merge(core.Settings{Model: "a", MaxTokens: 10, Temperature: &t1}, core.Settings{Thinking: core.ThinkingLow, Temperature: &t2, Capture: &off})
	if got.Model != "a" || got.MaxTokens != 10 || *got.Temperature != 0.7 || got.Thinking != core.ThinkingLow || *got.Capture {
		t.Fatalf("merged = %+v", got)
	}
	// Vendors: a level that sets them replaces them; a level that changes the model without setting them drops them.
	base := core.Settings{Model: "a", Vendors: []string{"x", "y"}}
	for _, c := range []struct {
		over core.Settings
		want []string
	}{
		{core.Settings{MaxTokens: 5}, []string{"x", "y"}},
		{core.Settings{Model: "a"}, []string{"x", "y"}},
		{core.Settings{Vendors: []string{"y"}}, []string{"y"}},
		{core.Settings{Model: "b"}, nil},
		{core.Settings{Model: "b", Vendors: []string{"z"}}, []string{"z"}},
	} {
		if got := simple.Merge(base, c.over).Vendors; !slices.Equal(got, c.want) {
			t.Errorf("Merge(%+v).Vendors = %v, want %v", c.over, got, c.want)
		}
	}
}

// gate records each done call and can refuse.
type gate struct {
	refuse *core.VendorError
	done   []core.Usage
	errs   []*core.VendorError
}

func (g *gate) Allow(core.Target) (func(core.Usage, *core.VendorError), *core.VendorError) {
	if g.refuse != nil {
		return nil, g.refuse
	}
	return func(u core.Usage, err *core.VendorError) { g.done, g.errs = append(g.done, u), append(g.errs, err) }, nil
}

func TestRouter(t *testing.T) {
	snap := snapshot()
	res, err := simple.Resolver{}.Resolve(context.Background(), snap, core.ResolveInput{Operation: "support.reply"})
	if err != nil {
		t.Fatal(err)
	}
	usage := core.Usage{InputTokens: 12, OutputTokens: 5}
	run := func(g *gate, fail *core.VendorError) (error, []core.Target, []core.Attempt) {
		var sent []core.Target
		var reported []core.Attempt
		err := simple.Router{Gate: g}.Do(context.Background(), snap, res, core.RouteHints{SessionID: "s-1"},
			func(_ context.Context, tg core.Target) core.Attempt {
				sent = append(sent, tg)
				return core.Attempt{Target: tg, Usage: usage, Err: fail}
			},
			func(a core.Attempt) { reported = append(reported, a) })
		return err, sent, reported
	}

	g := &gate{}
	err, sent, reported := run(g, nil)
	if err != nil {
		t.Fatalf("success returned %v", err)
	}
	want := core.Target{Project: "demo", Model: "small-1", Vendor: "fake-a", Adapter: "openai", BaseURL: "http://a/v1",
		KeyHeader: "api-key", Headers: map[string]string{"X-Team": "blue"}, MaxTokensField: "max_completion_tokens",
		VendorModel: "small-1", Route: core.RouteVendor{Vendor: "fake-a"}}
	if len(sent) != 1 || !reflect.DeepEqual(sent[0], want) || len(reported) != 1 {
		t.Fatalf("sent %+v, reported %d", sent, len(reported))
	}
	if len(g.done) != 1 || !reflect.DeepEqual(g.done[0], usage) || g.errs[0] != nil {
		t.Fatalf("done calls = %+v %+v", g.done, g.errs)
	}

	fail := &core.VendorError{Kind: core.ErrServer, HTTPStatus: 500}
	g = &gate{}
	err, sent, reported = run(g, fail)
	if err != error(fail) || len(sent) != 1 || len(reported) != 1 || len(g.errs) != 1 || g.errs[0] != fail {
		t.Fatalf("failure: err %v, sent %d, reported %d, done errs %v", err, len(sent), len(reported), g.errs)
	}

	refusal := &core.VendorError{Kind: core.ErrCircuitOpen, RetryAfter: 3 * time.Second}
	err, sent, reported = run(&gate{refuse: refusal}, nil)
	if err != error(refusal) || len(sent) != 0 || len(reported) != 1 || reported[0].Err != refusal ||
		reported[0].Err.RetryAfter != 3*time.Second || !reflect.DeepEqual(reported[0].Target, want) {
		t.Fatalf("refused: err %v, sent %d, reported %+v", err, len(sent), reported)
	}

	// A model with no route, and a route to a vendor the snapshot lacks, wrap ErrInvalid.
	bare := &core.Resolved{ModelName: "bare", Model: snap.Models["bare"]}
	if err := (simple.Router{Gate: simple.Gate{}}).Do(context.Background(), snap, bare, core.RouteHints{}, nil, nil); !errors.Is(err, core.ErrInvalid) {
		t.Fatalf("no route: %v", err)
	}
	ghost := &core.Resolved{ModelName: "g", Model: core.ModelSpec{Route: []core.Tier{{Vendors: []core.RouteVendor{{Vendor: "gone"}}}}}}
	if err := (simple.Router{Gate: simple.Gate{}}).Do(context.Background(), snap, ghost, core.RouteHints{}, nil, nil); !errors.Is(err, core.ErrInvalid) {
		t.Fatalf("missing vendor: %v", err)
	}
}

func TestPricer(t *testing.T) {
	model := core.ModelSpec{Price: core.Price{Input: 1, CacheRead: 0.1, Output: 2}}
	u := core.Usage{InputTokens: 1_000_000, CacheReadTokens: 1_000_000, ReasoningTokens: 500_000, OutputTokens: 500_000}
	usd, src := simple.Pricer{}.Cost(model, core.RouteVendor{}, u)
	if math.Abs(usd-3.1) > 1e-9 || src != core.CostPriceTable {
		t.Fatalf("cost = %v %s", usd, src)
	}
	usd, src = simple.Pricer{}.Cost(model, core.RouteVendor{Price: &core.Price{Input: 10}}, core.Usage{InputTokens: 1000})
	if math.Abs(usd-0.01) > 1e-12 || src != core.CostPriceTable {
		t.Fatalf("route vendor price: %v %s", usd, src)
	}
	if usd, src = (simple.Pricer{}).Cost(model, core.RouteVendor{}, core.Usage{}); usd != 0 || src != core.CostNone {
		t.Fatalf("zero usage: %v %s", usd, src)
	}
	if usd, src = (simple.Pricer{}).Cost(core.ModelSpec{}, core.RouteVendor{}, u); usd != 0 || src != core.CostNone {
		t.Fatalf("no price: %v %s", usd, src)
	}
	reasoning := core.ModelSpec{Price: core.Price{Output: 2, Reasoning: 4}}
	if usd, _ = (simple.Pricer{}).Cost(reasoning, core.RouteVendor{}, core.Usage{ReasoningTokens: 1_000_000}); usd != 4 {
		t.Fatalf("reasoning price: %v", usd)
	}
}

// A cache price of 0 is never free: reads and writes bill at the input price, long writes at the write
// price, and the cost is then an estimate.
func TestPricerCachePrices(t *testing.T) {
	m := func(p core.Price) core.ModelSpec { return core.ModelSpec{Price: p} }
	cases := []struct {
		name  string
		price core.Price
		usage core.Usage
		usd   float64
		src   core.CostSource
	}{
		{"no cache prices", core.Price{Input: 1, Output: 2},
			core.Usage{InputTokens: 1e6, CacheReadTokens: 1e6, CacheWriteTokens: 1e6, CacheWriteLongTokens: 1e6}, 4, core.CostEstimate},
		{"every cache price", core.Price{Input: 1, CacheRead: 0.1, CacheWrite: 1.25, CacheWriteLong: 2, Output: 2},
			core.Usage{InputTokens: 1e6, CacheReadTokens: 1e6, CacheWriteTokens: 1e6, CacheWriteLongTokens: 1e6}, 4.35, core.CostPriceTable},
		{"long write falls to the write price", core.Price{Input: 1, CacheWrite: 1.25},
			core.Usage{CacheWriteLongTokens: 1e6}, 1.25, core.CostEstimate},
		{"no cached tokens, no estimate", core.Price{Input: 1, Output: 2}, core.Usage{InputTokens: 1e6, OutputTokens: 1e6}, 3, core.CostPriceTable},
	}
	for _, c := range cases {
		usd, src := simple.Pricer{}.Cost(m(c.price), core.RouteVendor{}, c.usage)
		if math.Abs(usd-c.usd) > 1e-9 || src != c.src {
			t.Errorf("%s: %v %s, want %v %s", c.name, usd, src, c.usd, c.src)
		}
	}
}

func TestSmallParts(t *testing.T) {
	done, refused := simple.Gate{}.Allow(core.Target{})
	if refused != nil || done == nil {
		t.Fatal("simple.Gate refused")
	}
	done(core.Usage{InputTokens: 1}, &core.VendorError{})
	if got := (simple.Thinking{}).Map(core.Capabilities{}, core.ThinkingMax); got != core.ThinkingMax {
		t.Fatalf("thinking = %s", got)
	}
	if (simple.Capturer{}).Capture(context.Background(), core.CallRow{}, []byte("{}"), []byte("{}")) {
		t.Fatal("simple.Capturer stored a capture")
	}
	st := &failingStore{}
	l := simple.NewLedger(st, slog.New(slog.DiscardHandler))
	l.Record(core.CallRow{CallID: "c1", Attempt: 1})
	if st.calls != 1 || l.Close(context.Background()) != nil {
		t.Fatalf("ledger: %d inserts", st.calls)
	}
}

// failingStore is a core.Store whose InsertCalls fails; the ledger must only log it.
type failingStore struct {
	core.Store
	calls int
}

func (s *failingStore) InsertCalls(ctx context.Context, rows []core.CallRow) (int64, error) {
	s.calls++
	if _, ok := ctx.Deadline(); !ok || len(rows) != 1 {
		return 0, errors.New("want one row and a deadline")
	}
	return 0, errors.New("database down")
}
