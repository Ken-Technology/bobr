// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package simple_test

import (
	"context"
	"errors"
	"log/slog"
	"reflect"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/simple"
)

// snapshot holds what the router reads: the project, the vendors and the models.
func snapshot() *core.Snapshot {
	return &core.Snapshot{
		Project: "demo",
		Vendors: map[string]core.VendorSpec{
			"fake-a": {Adapter: "openai", BaseURL: "http://a/v1", KeyRef: "fake-a", KeyHeader: "api-key",
				Headers: map[string]string{"X-Team": "blue"}, MaxTokensField: "max_completion_tokens"},
			"fake-b": {Adapter: "anthropic", BaseURL: "http://b", KeyRef: "fake-b"},
		},
		Models: map[string]core.ModelSpec{
			"small-1": {Types: []core.OperationType{core.TypeChat}, Route: []core.Tier{
				{Vendors: []core.RouteVendor{{Vendor: "fake-a"}}},
				{Vendors: []core.RouteVendor{{Vendor: "fake-b", VendorModel: "b-small"}}},
			}},
			"bare": {Types: []core.OperationType{core.TypeChat}},
		},
		ModelVersion: map[string]int64{"small-1": 3},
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
	// What a resolver gives support.reply: model small-1 on its own route.
	res := &core.Resolved{Operation: "support.reply", Group: "support", Variant: core.DefaultVariant, Type: core.TypeChat,
		Settings: core.Settings{Model: "small-1"}, ModelName: "small-1", ModelVersion: 3, Model: snap.Models["small-1"]}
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
		VendorModel: "small-1", Route: core.RouteVendor{Vendor: "fake-a"}, VendorSpec: snap.Vendors["fake-a"]}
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

func TestSmallParts(t *testing.T) {
	done, refused := simple.Gate{}.Allow(core.Target{})
	if refused != nil || done == nil {
		t.Fatal("simple.Gate refused")
	}
	done(core.Usage{InputTokens: 1}, &core.VendorError{})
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
