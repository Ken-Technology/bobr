// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package modelcat

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/config"
	"github.com/Ken-Technology/bobr/internal/core"
)

// retireOn is the day acme/swift-2's offer at demo-a retires in the fixture: 20 days after now.
const retireOn = "2026-12-10"

// retireEnv is project demo on a fresh database with the retirement fixture: identities acme/swift-1 to
// acme/swift-3 (family acme/swift) with offers at demo-a and demo-b, demo-a/swift-2 retiring on retireOn;
// vendors fake-a (demo-a) and fake-b (demo-b); model swift-2 (acme/swift-2) on fake-a then fake-b, named by
// operation support.pinned, variant support.reply/b, override pin-acme, group support, the project's defaults and
// family swift; and fake-a listing swift-2 and swift-3.
func retireEnv(t *testing.T) *dbEnv {
	t.Helper()
	e := newDBEnv(t, config.Config{})
	retireBatch(t, e, []core.CatalogModel{
		retireIdentity("acme/swift-1", "acme/swift", "2026-01-15", "ga"),
		retireIdentity("acme/swift-2", "acme/swift", "2026-06-01", "ga"),
		retireIdentity("acme/swift-3", "acme/swift", "2026-11-20", "ga"),
	}, []core.Offer{
		retireOffer("demo-a", "swift-1", "acme/swift-1", ""),
		retireOffer("demo-b", "swift-1", "acme/swift-1", ""),
		retireOffer("demo-a", "swift-2", "acme/swift-2", retireOn),
		retireOffer("demo-b", "swift-2", "acme/swift-2", ""),
		retireOffer("demo-a", "swift-3", "acme/swift-3", ""),
		retireOffer("demo-b", "swift-3", "acme/swift-3", ""),
	})
	for _, o := range []struct {
		kind       core.Kind
		name, spec string
	}{
		{core.KindVendor, "fake-a", `{"adapter":"openai","base_url":"http://127.0.0.1:9/v1","catalog":{"provider":"demo-a"}}`},
		{core.KindVendor, "fake-b", `{"adapter":"openai","base_url":"http://127.0.0.1:9/v1","catalog":{"provider":"demo-b"}}`},
		{core.KindVendor, "fake-c", `{"adapter":"openai","base_url":"http://127.0.0.1:9/v1","catalog":{"provider":"demo-c"}}`},
		{core.KindModel, "swift-2", retireModelSpec("acme/swift-2", "swift-2")},
		{core.KindGroup, "support", `{"settings":{"model":"swift-2"}}`},
		{core.KindOperation, "support.pinned", `{"group":"support","type":"chat","settings":{"model":"swift-2"}}`},
		{core.KindOperation, "support.reply", `{"group":"support","type":"chat",
			"variants":[{"name":"a","weight":50},{"name":"b","weight":50,"settings":{"model":"swift-2"}}]}`},
		{core.KindOverride, "pin-acme", `{"tenant":"acme","settings":{"model":"swift-2"}}`},
		{core.KindSettings, "project", `{"defaults":{"model":"swift-2"}}`},
		{core.KindFamily, "swift", `{"catalog_family":"acme/swift","current":"swift-2"}`},
	} {
		retirePut(t, e, o.kind, o.name, o.spec)
	}
	retireListings(t, e, "fake-a", map[string]string{"swift-2": "acme/swift-2", "swift-3": "acme/swift-3"})
	return e
}

func retireIdentity(id, family, released, status string) core.CatalogModel {
	lab, name, _ := strings.Cut(id, "/")
	return core.CatalogModel{ID: id, Lab: lab, Name: name, Family: family, ReleaseDate: released, Status: status,
		InputModalities: []string{"text"}, OutputModalities: []string{"text"}, Source: "file"}
}

func retireOffer(provider, providerModel, identity, retiresAt string) core.Offer {
	return core.Offer{Provider: provider, ProviderModel: providerModel, ModelID: identity, LinkedBy: "file",
		Price: core.Price{Input: 2, Output: 8, SourceURL: "https://example.com/acme/catalog"}, Status: "ga", RetiresAt: retiresAt}
}

// retireModelSpec is a chat model on fake-a then fake-b, both sending vendorModel; catalog "" leaves it out.
func retireModelSpec(catalog, vendorModel string) string {
	spec := map[string]any{"types": []string{"chat"}, "price": map[string]any{"input": 2, "output": 8},
		"route": []any{
			map[string]any{"vendors": []any{map[string]any{"vendor": "fake-a", "vendor_model": vendorModel}}},
			map[string]any{"vendors": []any{map[string]any{"vendor": "fake-b", "vendor_model": vendorModel}}},
		}}
	if catalog != "" {
		spec["catalog"] = catalog
	}
	b, _ := json.Marshal(spec)
	return string(b)
}

// retireBatch writes identities and offers as one run of a test source.
func retireBatch(t *testing.T, e *dbEnv, models []core.CatalogModel, offers []core.Offer) {
	t.Helper()
	ctx := context.Background()
	run, err := e.st.StartRun(ctx, "retire-test", "", now)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.st.ApplyBatch(ctx, run, core.SourceBatch{Models: models, Offers: offers}, nil); err != nil {
		t.Fatal(err)
	}
}

// retirePut writes one object of project demo and refreshes the registry.
func retirePut(t *testing.T, e *dbEnv, kind core.Kind, name, spec string) {
	t.Helper()
	ctx := context.Background()
	if _, _, err := e.st.Put(ctx, core.PutObject{Project: "demo", Kind: kind, Name: name, Spec: json.RawMessage(spec),
		Reason: "test", Actor: "admin", ActorKind: "key"}); err != nil {
		t.Fatalf("put %s %s: %v", kind, name, err)
	}
	if err := e.s.registry.Refresh(ctx, "demo"); err != nil {
		t.Fatal(err)
	}
}

// retireListings stores what vendor lists now: vendor model to identity.
func retireListings(t *testing.T, e *dbEnv, vendor string, ids map[string]string) {
	t.Helper()
	var ls []core.Listing
	for id, identity := range ids {
		ls = append(ls, core.Listing{VendorModel: id, ModelID: identity, MatchedBy: "offer"})
	}
	if _, err := e.st.PutListings(context.Background(), "demo", vendor, ls, now); err != nil {
		t.Fatal(err)
	}
}

// retireCall is one ok ledger row of project demo, at before now, on model and operation, costing cost.
func retireCall(model, op string, before time.Duration, cost float64) core.CallRow {
	id := core.NewID()
	return core.CallRow{ID: id, CallID: id, Attempt: 1, Project: "demo", StartedAt: now.Add(-before), Operation: op, Group: "support",
		Variant: "default", Type: core.TypeChat, Model: model, Vendor: "fake-a", VendorModel: model, Status: "ok", CostUSD: cost,
		CostSource: core.CostPriceTable, CacheStatus: "off", Trusted: true, Source: "gateway"}
}

func retireInsert(t *testing.T, e *dbEnv, rows ...core.CallRow) {
	t.Helper()
	if _, err := e.st.InsertCalls(context.Background(), rows); err != nil {
		t.Fatal(err)
	}
}

func retiring(t *testing.T, e *dbEnv, within int) Retiring {
	t.Helper()
	ans, err := e.s.Retiring(context.Background(), "demo", within)
	if err != nil {
		t.Fatal(err)
	}
	return ans
}

// retireFind is the model of ans named name, nil when it is not listed.
func retireFind(ans Retiring, name string) *RetiringModel {
	for i := range ans.Models {
		if ans.Models[i].Model == name {
			return &ans.Models[i]
		}
	}
	return nil
}

func retireNear(a, b float64) bool { return math.Abs(a-b) < 1e-9 }

func TestRetiringNamesEveryReference(t *testing.T) {
	e := retireEnv(t)
	var rows []core.CallRow
	for i := range 5 {
		rows = append(rows, retireCall("swift-2", "support.pinned", time.Duration(i+1)*time.Hour, 0.00008))
	}
	for i := range 20 {
		rows = append(rows, retireCall("swift-2", "support.reply", time.Duration(i+1)*time.Minute, 0.00008500))
	}
	rows = append(rows,
		retireCall("swift-2", "support.pinned", 31*24*time.Hour, 1), // older than 30 days
		retireCall("small-1", "support.reply", time.Hour, 1),        // another model
	)
	retireInsert(t, e, rows...)

	ans := retiring(t, e, 90)
	if ans.WithinDays != 90 || len(ans.Models) != 1 {
		t.Fatalf("answer %+v, want swift-2 only", ans)
	}
	m := ans.Models[0]
	if m.Model != "swift-2" || m.Catalog != "acme/swift-2" || m.RetiresAt != retireOn || m.DaysLeft != 20 ||
		m.Source != "offer demo-a/swift-2" {
		t.Errorf("model %+v", m)
	}
	if m.Calls != 25 || !retireNear(m.SpendUSD, 5*0.00008+20*0.000085) {
		t.Errorf("calls %d, spend %v; want 25 and the 30 days' rows", m.Calls, m.SpendUSD)
	}
	pinnedCalls, pinnedSpend := int64(5), 5*0.00008
	want := []RetiringRef{
		{Kind: "operation", Name: "support.pinned", Calls: &pinnedCalls, SpendUSD: &pinnedSpend},
		{Kind: "variant", Name: "support.reply/b"},
		{Kind: "override", Name: "pin-acme"},
		{Kind: "group", Name: "support"},
		{Kind: "settings", Name: "project"},
		{Kind: "family", Name: "swift"},
	}
	if len(m.NamedBy) != len(want) {
		t.Fatalf("named_by %+v, want %d refs", m.NamedBy, len(want))
	}
	for i, ref := range m.NamedBy {
		w := want[i]
		if ref.Kind != w.Kind || ref.Name != w.Name || (ref.Calls == nil) != (w.Calls == nil) ||
			ref.Calls != nil && (*ref.Calls != *w.Calls || !retireNear(*ref.SpendUSD, *w.SpendUSD)) {
			t.Errorf("named_by[%d] = %+v, want %+v", i, ref, w)
		}
	}
	data, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	var keys map[string]any
	if err := json.Unmarshal(data, &keys); err != nil {
		t.Fatal(err)
	}
	for _, k := range []string{"model", "catalog", "retires_at", "days_left", "source", "named_by", "calls", "spend_usd", "successor"} {
		if _, ok := keys[k]; !ok {
			t.Errorf("JSON %s lacks %s", data, k)
		}
	}
}

func TestRetiringReadsRouteOffersAndIdentity(t *testing.T) {
	e := retireEnv(t)
	// demo-c is no route vendor's provider: its offer retiring in 5 days does not count.
	retireBatch(t, e, nil, []core.Offer{retireOffer("demo-c", "swift-2", "acme/swift-2", "2026-11-25")})
	ans := retiring(t, e, 90)
	if m := retireFind(ans, "swift-2"); m == nil || m.DaysLeft != 20 || m.Source != "offer demo-a/swift-2" {
		t.Fatalf("swift-2 %+v, want the demo-a offer's date", m)
	}

	// demo-b's offer now retires earlier: it wins and the source names it.
	retireBatch(t, e, nil, []core.Offer{retireOffer("demo-b", "swift-2", "acme/swift-2", "2026-12-05")})
	// An identity with its own retire date and no offer at all.
	quill := retireIdentity("acme/quill-1", "acme/quill", "2026-02-01", "ga")
	quill.Facts = json.RawMessage(`{"retires_at":"2026-12-01"}`)
	retireBatch(t, e, []core.CatalogModel{quill}, nil)
	retirePut(t, e, core.KindModel, "quill-1", retireModelSpec("acme/quill-1", "quill-1"))
	// A model with no catalog, routed to the id fake-a's listing matched to acme/swift-2.
	retirePut(t, e, core.KindModel, "swift-2-raw", retireModelSpec("", "swift-2"))
	// A model whose identity has no date.
	retirePut(t, e, core.KindModel, "swift-3", retireModelSpec("acme/swift-3", "swift-3"))

	ans = retiring(t, e, 90)
	if m := retireFind(ans, "swift-2"); m == nil || m.DaysLeft != 15 || m.RetiresAt != "2026-12-05" || m.Source != "offer demo-b/swift-2" {
		t.Errorf("swift-2 %+v, want the earlier demo-b date", m)
	}
	if m := retireFind(ans, "quill-1"); m == nil || m.DaysLeft != 11 || m.Catalog != "acme/quill-1" || m.Source != "identity acme/quill-1" {
		t.Errorf("quill-1 %+v, want the identity's own date", m)
	}
	if m := retireFind(ans, "swift-2-raw"); m == nil || m.Catalog != "acme/swift-2" || m.DaysLeft != 15 {
		t.Errorf("swift-2-raw %+v, want it listed through its listing's identity", m)
	}
	if m := retireFind(ans, "swift-3"); m != nil {
		t.Errorf("swift-3 %+v listed, want it left out: no date", m)
	}
	var order []string
	for _, m := range ans.Models {
		order = append(order, m.Model)
	}
	if want := []string{"quill-1", "swift-2", "swift-2-raw"}; !reflect.DeepEqual(order, want) {
		t.Errorf("order %v, want %v: soonest first, then by name", order, want)
	}
}

func TestRetiringWindow(t *testing.T) {
	e := retireEnv(t)
	quill := retireIdentity("acme/quill-1", "acme/quill", "2026-02-01", "ga")
	quill.Facts = json.RawMessage(`{"retires_at":"2026-11-17"}`)
	retireBatch(t, e, []core.CatalogModel{quill}, nil)
	retirePut(t, e, core.KindModel, "quill-1", retireModelSpec("acme/quill-1", "quill-1"))

	ans := retiring(t, e, 10)
	if ans.WithinDays != 10 || len(ans.Models) != 1 || ans.Models[0].Model != "quill-1" || ans.Models[0].DaysLeft != -3 {
		t.Fatalf("within 10: %+v, want quill-1 only, 3 days past", ans)
	}
	if ans := retiring(t, e, 20); len(ans.Models) != 2 {
		t.Errorf("within 20: %+v, want both", ans)
	}
	for _, bad := range []int{0, -1, 3651} {
		if _, err := e.s.Retiring(context.Background(), "demo", bad); !errors.Is(err, core.ErrInvalid) {
			t.Errorf("within %d: %v, want invalid", bad, err)
		}
	}
}

// retireEstimator answers every estimate with delta, or as unknown with why, and keeps what it was asked.
type retireEstimator struct {
	delta float64
	why   string
	asked []core.EstimateQuery
}

func (f *retireEstimator) Estimate(_ context.Context, q core.EstimateQuery) (core.Estimate, error) {
	f.asked = append(f.asked, q)
	if f.why != "" {
		return core.Estimate{From: q.From, To: q.To, Unknown: f.why}, nil
	}
	d := f.delta
	return core.Estimate{From: q.From, To: q.To, DeltaMonthlyUSD: &d}, nil
}

func TestRetiringSuccessor(t *testing.T) {
	e := retireEnv(t)
	est := &retireEstimator{delta: 0.0012}
	e.s.Estimator = est
	retireBatch(t, e, []core.CatalogModel{
		retireIdentity("acme/swift-4", "acme/swift", "2026-11-21", "preview"), // a preview
		retireIdentity("acme/swift-5", "acme/swift", "2026-11-22", "ga"),      // no route vendor lists it
		retireIdentity("acme/swift-6", "acme/swift", "2026-11-23", "ga"),      // its listing is gone
	}, nil)
	retireListings(t, e, "fake-a", map[string]string{"swift-2": "acme/swift-2", "swift-3": "acme/swift-3",
		"swift-4": "acme/swift-4", "swift-6": "acme/swift-6"})
	retireListings(t, e, "fake-c", map[string]string{"swift-5": "acme/swift-5"})
	if ok, err := e.st.MarkGone(context.Background(), "demo", "fake-a", "swift-6", "ledger", now); err != nil || !ok {
		t.Fatalf("mark swift-6 gone: %v %v", ok, err)
	}

	m := retireFind(retiring(t, e, 90), "swift-2")
	if m == nil || m.Successor == nil {
		t.Fatalf("swift-2 %+v, want a successor", m)
	}
	want := RetiringSuccessor{Identity: "acme/swift-3", Unknown: "no model of this project is acme/swift-3 yet", Rule: "newest"}
	if !reflect.DeepEqual(*m.Successor, want) {
		t.Errorf("successor without a model %+v, want %+v", *m.Successor, want)
	}
	if len(est.asked) != 0 {
		t.Errorf("estimates asked %+v with no model to move to", est.asked)
	}

	retirePut(t, e, core.KindModel, "swift-3", retireModelSpec("acme/swift-3", "swift-3"))
	m = retireFind(retiring(t, e, 90), "swift-2")
	if m == nil || m.Successor == nil || m.Successor.Identity != "acme/swift-3" || m.Successor.Model != "swift-3" ||
		m.Successor.DeltaMonthlyUSD == nil || *m.Successor.DeltaMonthlyUSD != 0.0012 || m.Successor.Unknown != "" {
		t.Fatalf("successor with a model %+v", m.Successor)
	}
	if len(est.asked) != 1 || est.asked[0].Project != "demo" || est.asked[0].From != "swift-2" || est.asked[0].To != "swift-3" {
		t.Errorf("estimates asked %+v, want one from swift-2 to swift-3", est.asked)
	}

	est.why = "monthly change unknown: no calls in 30 days"
	m = retireFind(retiring(t, e, 90), "swift-2")
	if m == nil || m.Successor == nil || m.Successor.DeltaMonthlyUSD != nil || m.Successor.Unknown != est.why {
		t.Errorf("unknown change: %+v, want null and the estimate's reason", m.Successor)
	}

	// An identity whose family has no newer member: no successor.
	quill := retireIdentity("acme/quill-1", "acme/quill", "2026-02-01", "ga")
	quill.Facts = json.RawMessage(`{"retires_at":"2026-12-01"}`)
	retireBatch(t, e, []core.CatalogModel{quill}, nil)
	retirePut(t, e, core.KindModel, "quill-1", retireModelSpec("acme/quill-1", "quill-1"))
	if m := retireFind(retiring(t, e, 90), "quill-1"); m == nil || m.Successor != nil {
		t.Errorf("quill-1 %+v, want listed with successor null", m)
	}
	data, _ := json.Marshal(retireFind(retiring(t, e, 90), "quill-1"))
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(data, &raw); err != nil || string(raw["successor"]) != "null" {
		t.Errorf("JSON %s, want successor null", data)
	}
}

// retireSuccessor is swift-2's successor in project demo's retirement map; the test fails when there is none.
func retireSuccessor(t *testing.T, e *dbEnv) RetiringSuccessor {
	t.Helper()
	m := retireFind(retiring(t, e, 90), "swift-2")
	if m == nil || m.Successor == nil {
		t.Fatalf("swift-2 %+v, want a successor", m)
	}
	return *m.Successor
}

// TestRetiringSuccessorUsesTheOffersSuccessor: the successor the retiring offer names wins over a newer served
// member, and a named successor no route vendor serves falls back to the newest one.
func TestRetiringSuccessorUsesTheOffersSuccessor(t *testing.T) {
	e := retireEnv(t)
	named := retireOffer("demo-a", "swift-2", "acme/swift-2", retireOn)
	named.Successor = "acme/swift-3"
	retireBatch(t, e, []core.CatalogModel{retireIdentity("acme/swift-4", "acme/swift", "2026-11-22", "ga")},
		[]core.Offer{named, retireOffer("demo-a", "swift-4", "acme/swift-4", "")})
	retireListings(t, e, "fake-a", map[string]string{"swift-2": "acme/swift-2", "swift-3": "acme/swift-3", "swift-4": "acme/swift-4"})
	retirePut(t, e, core.KindModel, "swift-3", retireModelSpec("acme/swift-3", "swift-3"))

	if got := retireSuccessor(t, e); got.Identity != "acme/swift-3" || got.Model != "swift-3" || got.Rule != "named" {
		t.Fatalf("successor %+v, want acme/swift-3, which the retiring offer names", got)
	}

	// swift-3's listing is gone: the named successor is not served, so the newest served member is.
	if ok, err := e.st.MarkGone(context.Background(), "demo", "fake-a", "swift-3", "ledger", now); err != nil || !ok {
		t.Fatalf("mark swift-3 gone: %v %v", ok, err)
	}
	if got := retireSuccessor(t, e); got.Identity != "acme/swift-4" || got.Rule != "newest" {
		t.Fatalf("successor %+v, want acme/swift-4 by the newest rule", got)
	}
}

// TestRetiringSuccessorKeepsCapabilities: a newer served member whose offer lacks tools the model has is skipped,
// as gate 50 would hold it.
func TestRetiringSuccessorKeepsCapabilities(t *testing.T) {
	e := retireEnv(t)
	noTools := retireOffer("demo-a", "swift-4", "acme/swift-4", "")
	noTools.Capabilities = core.Capabilities{Streaming: true}
	retireBatch(t, e, []core.CatalogModel{retireIdentity("acme/swift-4", "acme/swift", "2026-11-22", "ga")},
		[]core.Offer{noTools})
	retireListings(t, e, "fake-a", map[string]string{"swift-2": "acme/swift-2", "swift-3": "acme/swift-3", "swift-4": "acme/swift-4"})
	var spec map[string]any
	if err := json.Unmarshal([]byte(retireModelSpec("acme/swift-2", "swift-2")), &spec); err != nil {
		t.Fatal(err)
	}
	spec["capabilities"] = map[string]any{"tools": true}
	withTools, _ := json.Marshal(spec)
	retirePut(t, e, core.KindModel, "swift-2", string(withTools))

	if got := retireSuccessor(t, e); got.Identity != "acme/swift-3" || got.Rule != "newest" {
		t.Fatalf("successor %+v, want acme/swift-3: acme/swift-4 lacks tools", got)
	}

	// A model added by hand declares nothing: the catalog's word that its identity has tools on its route counts.
	retirePut(t, e, core.KindModel, "swift-2", retireModelSpec("acme/swift-2", "swift-2"))
	if got := retireSuccessor(t, e); got.Identity != "acme/swift-4" {
		t.Fatalf("successor %+v, want acme/swift-4 while nothing says swift-2 has tools", got)
	}
	withToolsOffer := retireOffer("demo-a", "swift-2", "acme/swift-2", retireOn)
	withToolsOffer.Capabilities = core.Capabilities{Tools: true}
	retireBatch(t, e, nil, []core.Offer{withToolsOffer})
	if got := retireSuccessor(t, e); got.Identity != "acme/swift-3" || got.Rule != "newest" {
		t.Fatalf("successor %+v, want acme/swift-3: the catalog says acme/swift-2 has tools on demo-a", got)
	}
}
