// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package modelcat

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"slices"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/config"
	"github.com/Ken-Technology/bobr/internal/core"
)

// driftEnv is a dbEnv whose project demo has the vendors fake-a and fake-b.
func driftEnv(t *testing.T) *dbEnv {
	t.Helper()
	e := newDBEnv(t, config.Config{})
	for _, v := range []string{"fake-a", "fake-b"} {
		if _, _, err := e.st.Put(context.Background(), core.PutObject{Project: "demo", Kind: core.KindVendor, Name: v,
			Spec: json.RawMessage(`{"adapter":"openai","base_url":"http://127.0.0.1:9/v1"}`), Reason: "test", Actor: "admin",
			ActorKind: "key"}); err != nil {
			t.Fatal(err)
		}
	}
	return e
}

// driftPutModel writes model name with spec, a new version each time, and refreshes demo's snapshot.
func driftPutModel(t *testing.T, e *dbEnv, name, spec string) {
	t.Helper()
	ctx := context.Background()
	if _, _, err := e.st.Put(ctx, core.PutObject{Project: "demo", Kind: core.KindModel, Name: name, Spec: json.RawMessage(spec),
		Reason: "test", Actor: "admin", ActorKind: "key"}); err != nil {
		t.Fatal(err)
	}
	if err := e.s.registry.Refresh(ctx, "demo"); err != nil {
		t.Fatal(err)
	}
}

// driftSwift3 is swift-3 on fake-a at input and output USD per million tokens.
func driftSwift3(input, output string) string {
	return `{"types":["chat"],"price":{"input":` + input + `,"output":` + output + `},
		"route":[{"vendors":[{"vendor":"fake-a","vendor_model":"swift-3-v"}]}]}`
}

// driftCalls writes n production rows of support.reply on vendor and model at version, each of 12 input and 5
// output tokens with a reported cost, an hour before the env's clock.
func driftCalls(t *testing.T, e *dbEnv, vendor, model string, version int64, n int, reported float64) {
	t.Helper()
	at := e.clock.Now().Add(-time.Hour)
	rows := make([]core.CallRow, n)
	for i := range rows {
		id := core.NewID()
		cost := reported
		rows[i] = core.CallRow{ID: id, CallID: id, Attempt: 1, Project: "demo", StartedAt: at, Operation: "support.reply",
			Group: "support", Variant: "default", Type: core.TypeChat, Model: model, ModelVersion: version, Vendor: vendor,
			VendorModel: model + "-v", Status: "ok", Usage: core.Usage{InputTokens: 12, OutputTokens: 5, VendorCostUSD: &cost},
			CostSource: core.CostVendorReported, CostUSD: cost, Trusted: true, Source: core.SourceGateway, Payer: core.PayerOperator}
	}
	if _, err := e.st.InsertCalls(context.Background(), rows); err != nil {
		t.Fatal(err)
	}
}

func driftReport(t *testing.T, e *dbEnv, days int) DriftReport {
	t.Helper()
	rep, err := e.s.Drift(context.Background(), "demo", days)
	if err != nil {
		t.Fatal(err)
	}
	return rep
}

func driftNear(a, b float64) bool { return math.Abs(a-b) < 1e-9 }

func TestDriftRatioAtTheRowsVersion(t *testing.T) {
	e := driftEnv(t)
	driftPutModel(t, e, "swift-3", driftSwift3("3", "12"))   // version 1
	driftPutModel(t, e, "swift-3", driftSwift3("2.4", "12")) // version 2
	driftCalls(t, e, "fake-a", "swift-3", 2, 10, 0.0001776)

	rep := driftReport(t, e, 7)
	if len(rep.Rows) != 1 || rep.Days != 7 || rep.UnpricedCalls != 0 || rep.Note != "" {
		t.Fatalf("report %+v, want one row", rep)
	}
	r := rep.Rows[0]
	if r.Vendor != "fake-a" || r.Model != "swift-3" || r.ModelVersion != 2 || r.Calls != 10 || !driftNear(r.Ratio, 2) ||
		!driftNear(r.ListUSD, 0.000888) || !driftNear(r.ReportedUSD, 0.001776) || !r.Drifting {
		t.Fatalf("row %+v, want version 2, ratio 2.0, list 0.000888, drifting", r)
	}

	// The same rows at version 1 are priced at version 1's input 3: 120 * 3 + 50 * 12 per million.
	driftCalls(t, e, "fake-a", "swift-3", 1, 10, 0.0001776)
	rep = driftReport(t, e, 7)
	if len(rep.Rows) != 2 {
		t.Fatalf("report %+v, want a row per version", rep)
	}
	r = rep.Rows[0]
	if r.ModelVersion != 1 || r.Calls != 10 || !driftNear(r.ListUSD, 0.00096) || !driftNear(r.Ratio, 1.85) || !r.Drifting {
		t.Fatalf("version 1 row %+v, want list 0.00096 and ratio 1.85", r)
	}
	if rep.Rows[1].ModelVersion != 2 || !driftNear(rep.Rows[1].ListUSD, 0.000888) {
		t.Fatalf("version 2 row %+v", rep.Rows[1])
	}
}

func TestDriftUsesTheRouteVendorPrice(t *testing.T) {
	e := driftEnv(t)
	driftPutModel(t, e, "swift-3", `{"types":["chat"],"price":{"input":2.4,"output":12},"route":[{"vendors":[
		{"vendor":"fake-a","vendor_model":"swift-3-v","price":{"input":1.2,"output":6}},
		{"vendor":"fake-b","vendor_model":"swift-3-v"}]}]}`)
	driftCalls(t, e, "fake-a", "swift-3", 1, 10, 0.0001776)
	driftCalls(t, e, "fake-b", "swift-3", 1, 10, 0.0001776)

	rep := driftReport(t, e, 7)
	if len(rep.Rows) != 2 {
		t.Fatalf("report %+v, want a row per vendor", rep)
	}
	// fake-a's own price replaces the model's: 120 * 1.2 + 50 * 6 per million is 0.000444.
	if r := rep.Rows[0]; r.Vendor != "fake-a" || !driftNear(r.ListUSD, 0.000444) || !driftNear(r.Ratio, 4) {
		t.Errorf("fake-a row %+v, want list 0.000444 and ratio 4", r)
	}
	if r := rep.Rows[1]; r.Vendor != "fake-b" || !driftNear(r.ListUSD, 0.000888) || !driftNear(r.Ratio, 2) {
		t.Errorf("fake-b row %+v, want the model's price: list 0.000888 and ratio 2", r)
	}
}

// Drift reads sync calls: a vendor listed first on its batch lane prices them at its sync entry.
func TestDriftUsesTheSyncEntry(t *testing.T) {
	e := driftEnv(t)
	driftPutModel(t, e, "swift-3", `{"types":["chat"],"price":{"input":2.4,"output":12},"route":[{"vendors":[
		{"vendor":"fake-a","vendor_model":"swift-3-v","lane":"batch","price":{"input":1.2,"output":6}},
		{"vendor":"fake-a","vendor_model":"swift-3-v"},
		{"vendor":"fake-b","vendor_model":"swift-3-v","lane":"batch","price":{"input":1.2,"output":6}}]}]}`)
	driftCalls(t, e, "fake-a", "swift-3", 1, 10, 0.0000888)
	driftCalls(t, e, "fake-b", "swift-3", 1, 10, 0.0000444)

	rep := driftReport(t, e, 7)
	if len(rep.Rows) != 2 {
		t.Fatalf("report %+v, want a row per vendor", rep)
	}
	// fake-a's sync entry has the model's price: 120 * 2.4 + 50 * 12 per million is 0.000888.
	if r := rep.Rows[0]; r.Vendor != "fake-a" || !driftNear(r.ListUSD, 0.000888) || !driftNear(r.Ratio, 1) || r.Drifting {
		t.Errorf("fake-a row %+v, want its sync price: list 0.000888 and ratio 1", r)
	}
	// fake-b has no sync entry: its first entry prices it.
	if r := rep.Rows[1]; r.Vendor != "fake-b" || !driftNear(r.ListUSD, 0.000444) || !driftNear(r.Ratio, 1) {
		t.Errorf("fake-b row %+v, want its only entry's price: list 0.000444 and ratio 1", r)
	}
}

func TestDriftNeedsTenCalls(t *testing.T) {
	e := driftEnv(t)
	driftPutModel(t, e, "swift-3", driftSwift3("2.4", "12"))
	driftCalls(t, e, "fake-a", "swift-3", 1, 9, 0.0001776)   // ratio 2.0 over 9 calls
	driftCalls(t, e, "fake-b", "swift-3", 1, 10, 0.00009324) // ratio 1.05 over 10 calls
	driftCalls(t, e, "fake-c", "swift-3", 1, 10, 0.00007548) // ratio 0.85 over 10 calls
	driftCalls(t, e, "fake-d", "swift-3", 1, 10, 0.0000999)  // ratio 1.125 over 10 calls

	rep := driftReport(t, e, 7)
	want := []struct {
		vendor   string
		calls    int64
		ratio    float64
		drifting bool
	}{
		{"fake-a", 9, 2, false},
		{"fake-b", 10, 1.05, false},
		{"fake-c", 10, 0.85, true},
		{"fake-d", 10, 1.125, true},
	}
	if len(rep.Rows) != len(want) {
		t.Fatalf("report %+v, want %d rows", rep, len(want))
	}
	for i, w := range want {
		r := rep.Rows[i]
		if r.Vendor != w.vendor || r.Calls != w.calls || !driftNear(r.Ratio, w.ratio) || r.Drifting != w.drifting {
			t.Errorf("row %d: %+v, want %s over %d calls at %v, drifting %v", i, r, w.vendor, w.calls, w.ratio, w.drifting)
		}
	}
}

func TestDriftUnpricedVersions(t *testing.T) {
	e := driftEnv(t)
	driftPutModel(t, e, "swift-3", driftSwift3("2.4", "12"))
	driftPutModel(t, e, "plain-1", `{"types":["chat"],"route":[{"vendors":[{"vendor":"fake-a","vendor_model":"plain-1-v"}]}]}`)
	driftCalls(t, e, "fake-a", "swift-3", 1, 10, 0.0001776)
	driftCalls(t, e, "fake-a", "plain-1", 1, 3, 0.0001) // a version with no price
	driftCalls(t, e, "fake-a", "ghost-1", 1, 2, 0.0001) // a model never written
	driftCalls(t, e, "fake-a", "swift-3", 7, 4, 0.0001) // a version never written
	driftCalls(t, e, "fake-a", "swift-3", 0, 1, 0.0001) // no version

	rep := driftReport(t, e, 7)
	if rep.UnpricedCalls != 3+2+4+1 || len(rep.Rows) != 1 || rep.Rows[0].Model != "swift-3" || rep.Rows[0].ModelVersion != 1 ||
		rep.Note != "" {
		t.Fatalf("report %+v, want 10 unpriced calls and only swift-3 version 1's row", rep)
	}

	// With only unpriced calls, the note says so.
	e = driftEnv(t)
	driftCalls(t, e, "fake-a", "ghost-1", 1, 2, 0.0001)
	rep = driftReport(t, e, 7)
	if rep.UnpricedCalls != 2 || rep.Rows == nil || len(rep.Rows) != 0 ||
		rep.Note != "the calls with a reported cost in the last 7 days ran on model versions with no price bobr can find" {
		t.Fatalf("report %+v", rep)
	}
}

// driftBadVersionStore answers version 1 of every object as a spec that does not decode.
type driftBadVersionStore struct{ core.Store }

func (d driftBadVersionStore) GetObjectVersions(ctx context.Context, project string, kind core.Kind,
	refs []core.ObjectVersionRef) ([]core.Change, error) {
	changes, err := d.Store.GetObjectVersions(ctx, project, kind, refs)
	for i := range changes {
		if changes[i].Version == 1 {
			changes[i].After = json.RawMessage(`{"route":"not a list"}`)
		}
	}
	return changes, err
}

// An old model version that no longer decodes is unpriced; the report still answers.
func TestDriftSkipsAVersionThatDoesNotDecode(t *testing.T) {
	e := driftEnv(t)
	driftPutModel(t, e, "swift-3", driftSwift3("1.2", "6"))
	driftPutModel(t, e, "swift-3", driftSwift3("2.4", "12"))
	e.s.store = driftBadVersionStore{Store: e.st}
	driftCalls(t, e, "fake-a", "swift-3", 1, 4, 0.0001776)
	driftCalls(t, e, "fake-a", "swift-3", 2, 10, 0.0001776)

	rep := driftReport(t, e, 7)
	if rep.UnpricedCalls != 4 || len(rep.Rows) != 1 || rep.Rows[0].ModelVersion != 2 || !driftNear(rep.Rows[0].Ratio, 2) {
		t.Fatalf("report %+v, want version 1's 4 calls unpriced and version 2's row at ratio 2", rep)
	}
}

func TestDriftSaysSoWithoutRows(t *testing.T) {
	e := driftEnv(t)
	driftPutModel(t, e, "swift-3", driftSwift3("2.4", "12"))
	// A row with no reported cost is not read.
	id := core.NewID()
	if _, err := e.st.InsertCalls(context.Background(), []core.CallRow{{ID: id, CallID: id, Attempt: 1, Project: "demo",
		StartedAt: now.Add(-time.Hour), Operation: "support.reply", Group: "support", Variant: "default", Type: core.TypeChat,
		Model: "swift-3", ModelVersion: 1, Vendor: "fake-a", VendorModel: "swift-3-v", Status: "ok",
		Usage: core.Usage{InputTokens: 12, OutputTokens: 5}, CostSource: core.CostPriceTable, CostUSD: 0.0000888, Trusted: true,
		Source: core.SourceGateway, Payer: core.PayerOperator}}); err != nil {
		t.Fatal(err)
	}
	rep := driftReport(t, e, 30)
	if rep.Rows == nil || len(rep.Rows) != 0 || rep.Days != 30 || rep.UnpricedCalls != 0 ||
		rep.Note != "no vendor reported a cost in the last 30 days; drift needs a vendor that reports the cost of each call" {
		t.Fatalf("report %+v", rep)
	}
	body, err := json.Marshal(rep)
	if err != nil || string(body) != `{"days":30,"rows":[],"unpriced_calls":0,"note":"no vendor reported a cost in the last 30 days; drift needs a vendor that reports the cost of each call"}` {
		t.Errorf("json %s %v", body, err)
	}

	for _, days := range []int{0, -1, 91} {
		if _, err := e.s.Drift(context.Background(), "demo", days); !errors.Is(err, core.ErrInvalid) {
			t.Errorf("days %d: %v, want invalid", days, err)
		}
	}
}

func TestDriftPassNotifiesOnceAWeek(t *testing.T) {
	if !slices.ContainsFunc(passes, func(p planPass) bool { return p.order == 50 && p.name == "drift" }) {
		t.Fatal("pass 50 drift is not registered")
	}
	e := driftEnv(t)
	ctx := context.Background()
	driftPutModel(t, e, "swift-3", driftSwift3("2.4", "12"))
	driftCalls(t, e, "fake-a", "swift-3", 1, 10, 0.0001776)

	notices := func() []core.Notice {
		t.Helper()
		ns, err := e.st.ListNotices(ctx, core.NoticeQuery{Project: "demo", Type: "price.drift"})
		if err != nil {
			t.Fatal(err)
		}
		return ns
	}
	pass := func() *RunResult {
		t.Helper()
		rr := &RunResult{}
		if err := driftPass(ctx, e.s, "demo", rr, RunOptions{}); err != nil {
			t.Fatal(err)
		}
		return rr
	}

	rr := pass()
	ns := notices()
	if len(ns) != 1 || len(rr.Notices) != 1 || rr.Notices[0].ID != ns[0].ID {
		t.Fatalf("notices %+v, run's %+v; want one", ns, rr.Notices)
	}
	n := ns[0]
	var d map[string]any
	if err := json.Unmarshal(n.Data, &d); err != nil {
		t.Fatal(err)
	}
	if n.Subject != "model:swift-3" || d["vendor"] != "fake-a" || d["model"] != "swift-3" || d["model_version"] != 1.0 ||
		d["days"] != 7.0 || d["calls"] != 10.0 || d["ratio"] != 2.0 || !driftNear(d["reported_usd"].(float64), 0.001776) ||
		!driftNear(d["list_usd"].(float64), 0.000888) || len(d) != 8 {
		t.Fatalf("notice %s data %s", n.Subject, n.Data)
	}
	if want := "fake-a billed swift-3 at 2.00 times its listed price over 7 days: $0.0018 reported against $0.0009 at bobr's price, over 10 calls.\n" +
		"Check fake-a's price page, then swift-3's price: bobr price history swift-3"; n.Text != want {
		t.Errorf("text %q, want %q", n.Text, want)
	}

	// The same day, and 6 days later: none.
	pass()
	e.clock.Add(6 * 24 * time.Hour)
	if rr := pass(); len(notices()) != 1 || len(rr.Notices) != 0 {
		t.Fatalf("6 days later: %+v", notices())
	}

	// 8 days after the first, with drifting rows in its 7 days: a second.
	e.clock.Add(2 * 24 * time.Hour)
	driftCalls(t, e, "fake-a", "swift-3", 1, 10, 0.0001776)
	pass()
	if ns := notices(); len(ns) != 2 || !ns[0].CreatedAt.Equal(now.Add(8*24*time.Hour)) {
		t.Fatalf("8 days later: %+v", ns)
	}

	// Another vendor of the same model gets its own; fake-a is not sent again.
	driftCalls(t, e, "fake-b", "swift-3", 1, 10, 0.0001776)
	pass()
	ns = notices()
	if len(ns) != 3 || !json.Valid(ns[0].Data) {
		t.Fatalf("another vendor: %+v", ns)
	}
	if err := json.Unmarshal(ns[0].Data, &d); err != nil || d["vendor"] != "fake-b" || ns[0].Subject != "model:swift-3" {
		t.Fatalf("another vendor: %s %s", ns[0].Subject, ns[0].Data)
	}
}

// A pass with no drifting row reads no notice and sends none.
func TestDriftPassQuietWithoutDrift(t *testing.T) {
	e := driftEnv(t)
	driftPutModel(t, e, "swift-3", driftSwift3("2.4", "12"))
	driftCalls(t, e, "fake-a", "swift-3", 1, 10, 0.0000888)
	rr := &RunResult{}
	if err := driftPass(context.Background(), e.s, "demo", rr, RunOptions{}); err != nil || len(rr.Notices) != 0 {
		t.Fatalf("pass: %v, notices %+v", err, rr.Notices)
	}
}
