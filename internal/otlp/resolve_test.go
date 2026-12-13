// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package otlp

import (
	"context"
	"encoding/binary"
	"fmt"
	"log/slog"
	"maps"
	"math"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"google.golang.org/protobuf/proto"

	"github.com/Ken-Technology/bobr/internal/core"
	coltracepb "github.com/Ken-Technology/bobr/third_party/opentelemetry-proto/gen/collector/trace/v1"
	commonpb "github.com/Ken-Technology/bobr/third_party/opentelemetry-proto/gen/common/v1"
	resourcepb "github.com/Ken-Technology/bobr/third_party/opentelemetry-proto/gen/resource/v1"
	tracepb "github.com/Ken-Technology/bobr/third_party/opentelemetry-proto/gen/trace/v1"
)

// testClock is a clock a test sets.
type testClock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *testClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

func (c *testClock) set(t time.Time) {
	c.mu.Lock()
	c.t = t
	c.mu.Unlock()
}

// rowStore is a store with no database: it keeps the rows ingest hands it and ignores the counts.
type rowStore struct {
	core.Store
	mu   sync.Mutex
	rows []core.CallRow
}

func (s *rowStore) InsertCalls(_ context.Context, rows []core.CallRow) (int64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.rows = append(s.rows, rows...)
	return int64(len(rows)), nil
}

func (s *rowStore) AddIngestStats(context.Context, string, time.Time, map[string]int64) error {
	return nil
}

// PutSpans takes every span (task 41): this store keeps no trace.
func (s *rowStore) PutSpans(_ context.Context, spans []core.SpanRecord, _ func(*core.SpanRecord)) (int, error) {
	return len(spans), nil
}

// SpanCounts and SensitiveSpans answer no stored span (task 43): this store keeps no trace.
func (s *rowStore) SpanCounts(context.Context, string, []string) (map[string]int, error) {
	return map[string]int{}, nil
}

func (s *rowStore) SensitiveSpans(context.Context, string, [][2]string) (map[[2]string]bool, error) {
	return map[[2]string]bool{}, nil
}

// CaptureOffTraces answers no trace: this store keeps no span.
func (s *rowStore) CaptureOffTraces(context.Context, string, []string) (map[string]bool, error) {
	return map[string]bool{}, nil
}

// ApplyCaptureOff changes nothing: this store keeps no span and no text.
func (s *rowStore) ApplyCaptureOff(context.Context, string, []string, func(*core.SpanRecord)) (int, int64, error) {
	return 0, 0, nil
}

// fixedSnapshot is a registry that answers the same snapshot for every project.
type fixedSnapshot struct{ snap *core.Snapshot }

func (r fixedSnapshot) Snapshot(string) (*core.Snapshot, error) { return r.snap, nil }

// vendorSnap has vendors fake-a (openai), fake-b (anthropic) and gw-x (openai, otel_provider azure.ai.openai),
// and model chat-large routed fake-a as vendor-large-2025, then fake-b as claude-ish-9.
func vendorSnap() *core.Snapshot {
	return &core.Snapshot{
		Project: "demo",
		Vendors: map[string]core.VendorSpec{
			"fake-a": {Adapter: "openai"},
			"fake-b": {Adapter: "anthropic"},
			"gw-x":   {Adapter: "openai", OTelProvider: "azure.ai.openai"},
		},
		Models: map[string]core.ModelSpec{
			"chat-large": {Price: core.Price{Input: 1, Output: 2}, Route: []core.Tier{
				{Vendors: []core.RouteVendor{{Vendor: "fake-a", VendorModel: "vendor-large-2025"}}},
				{Vendors: []core.RouteVendor{{Vendor: "fake-b", VendorModel: "claude-ish-9"}}},
			}},
		},
	}
}

// resolveSpan maps a span of attrs for project and resolves it, as the engine does before ledger.Normalize.
func resolveSpan(in *Ingester, snap *core.Snapshot, project string, attrs Attrs) core.CallRow {
	s := testSpan(attrs)
	_, f := classify(s)
	m := mapSpan(s, f)
	row := buildRow(project, m)
	in.resolve(snap, m, &row)
	return row
}

// chatAttrs is a gen_ai chat span of service shop-api for a model id and a provider name.
func chatAttrs(model, provider string) Attrs {
	a := Attrs{"service.name": "shop-api", "gen_ai.operation.name": "chat", "gen_ai.request.model": model}
	if provider != "" {
		a["gen_ai.provider.name"] = provider
	}
	return a
}

func testIngester(st core.Store, snap *core.Snapshot, clk core.Clock) *Ingester {
	return New(st, fixedSnapshot{snap}, nil, clk, slog.New(slog.DiscardHandler), Options{})
}

// post sends one protobuf export of service shop-api with one span per attribute set (each value a string)
// and returns the rows the store took.
func post(t *testing.T, in *Ingester, st *rowStore, attrSets ...map[string]string) []core.CallRow {
	t.Helper()
	start := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	var sps []*tracepb.Span
	for i, attrs := range attrSets {
		id := make([]byte, 8)
		binary.BigEndian.PutUint64(id, uint64(i+1))
		sp := &tracepb.Span{TraceId: []byte("0123456789abcdef"), SpanId: id, Name: "chat",
			StartTimeUnixNano: uint64(start.UnixNano()), EndTimeUnixNano: uint64(start.Add(time.Second).UnixNano())}
		for _, k := range slices.Sorted(maps.Keys(attrs)) {
			sp.Attributes = append(sp.Attributes, &commonpb.KeyValue{Key: k,
				Value: &commonpb.AnyValue{Value: &commonpb.AnyValue_StringValue{StringValue: attrs[k]}}})
		}
		sps = append(sps, sp)
	}
	body, err := proto.Marshal(&coltracepb.ExportTraceServiceRequest{ResourceSpans: []*tracepb.ResourceSpans{{
		Resource: &resourcepb.Resource{Attributes: []*commonpb.KeyValue{{Key: "service.name",
			Value: &commonpb.AnyValue{Value: &commonpb.AnyValue_StringValue{StringValue: "shop-api"}}}}},
		ScopeSpans: []*tracepb.ScopeSpans{{Spans: sps}},
	}}})
	if err != nil {
		t.Fatal(err)
	}
	before := len(st.rows)
	out := in.Ingest(context.Background(), core.IngestInput{Project: "demo", Caller: "app-1", Body: body})
	if out.Status != http.StatusOK || out.RejectedSpans != 0 {
		t.Fatalf("post: %+v", out)
	}
	return st.rows[before:]
}

// A provider name means the vendors named so, the vendors with that otel_provider, and the vendors with no
// otel_provider whose adapter has that name; case does not matter, and "openai.chat" also means "openai".
func TestVendorsFor(t *testing.T) {
	snap := vendorSnap()
	for _, c := range []struct {
		provider string
		want     []string
	}{
		{"openai", []string{"fake-a"}}, // gw-x has an otel_provider, so its adapter is not compared
		{"OpenAI.chat", []string{"fake-a"}},
		{"Anthropic", []string{"fake-b"}},
		{"azure.ai.openai", []string{"gw-x"}},
		{"fake-b", []string{"fake-b"}},
		{"mystery", nil},
		{"", nil},
	} {
		if got := vendorsFor(snap, c.provider); !slices.Equal(got, c.want) {
			t.Errorf("vendorsFor(%q) = %v, want %v", c.provider, got, c.want)
		}
	}
	// Two vendors with one adapter both answer, sorted by name.
	snap.Vendors["fake-c"] = core.VendorSpec{Adapter: "openai"}
	if got := vendorsFor(snap, "openai"); !slices.Equal(got, []string{"fake-a", "fake-c"}) {
		t.Errorf("two openai vendors: %v", got)
	}
}

// A vendor model id becomes the bobr model whose route names it for the span's vendor; else the raw id made
// a name, with the vendor the provider means.
func TestResolveModel(t *testing.T) {
	snap := vendorSnap()
	in := testIngester(nil, snap, &testClock{t: time.Now()})
	for _, c := range []struct {
		raw, provider              string
		model, vendor, vendorModel string
	}{
		{"vendor-large-2025", "openai", "chat-large", "fake-a", "vendor-large-2025"},
		{"claude-ish-9", "anthropic", "chat-large", "fake-b", "claude-ish-9"},
		{"vendor-large-2025", "anthropic", "vendor-large-2025", "fake-b", "vendor-large-2025"}, // no entry for fake-b
		{"chat-large", "", "chat-large", "", "chat-large"},
		{"unknown@v1", "mystery", "unknown-v1", "mystery", "unknown@v1"},
		{"", "openai", "", "fake-a", ""},
	} {
		r := resolveSpan(in, snap, "demo", chatAttrs(c.raw, c.provider))
		if r.Model != c.model || r.Vendor != c.vendor || r.VendorModel != c.vendorModel {
			t.Errorf("%q from %q: model %q vendor %q vendor model %q, want %q %q %q",
				c.raw, c.provider, r.Model, r.Vendor, r.VendorModel, c.model, c.vendor, c.vendorModel)
		}
	}
	// With no provider, any vendor's entry names the model.
	if m, v, ok := modelFor(snap, "claude-ish-9", nil); !ok || m != "chat-large" || v != "fake-b" {
		t.Errorf("modelFor any vendor: %q %q %v", m, v, ok)
	}
	// Two models with an entry for one vendor model: the first by name.
	for _, name := range []string{"chat-a", "chat-z"} {
		snap.Models[name] = core.ModelSpec{Route: []core.Tier{{Vendors: []core.RouteVendor{{Vendor: "fake-b", VendorModel: "claude-ish-9"}}}}}
	}
	for range 20 {
		if m, _, _ := modelFor(snap, "claude-ish-9", []string{"fake-b"}); m != "chat-a" {
			t.Fatalf("two models: %q, want chat-a", m)
		}
	}

	// A model id longer than the ledger keeps, or with a control character, is clipped, not refused.
	st := &rowStore{}
	in = testIngester(st, snap, &testClock{t: time.Date(2026, 1, 1, 0, 10, 0, 0, time.UTC)})
	long := strings.Repeat("m", 300) + "\x01"
	rows := post(t, in, st, map[string]string{"gen_ai.operation.name": "chat", "gen_ai.request.model": long})
	if len(rows) != 1 || rows[0].VendorModel != strings.Repeat("m", maxText) || rows[0].Model != strings.Repeat("m", 128) {
		t.Errorf("a long model id: %+v", rows)
	}
}

// A route entry's own price prices the row of its vendor model: the row names bobr's vendor, and the
// reported cost stays in vendor_cost_usd without setting the cost.
func TestResolveRoutePrice(t *testing.T) {
	snap := vendorSnap()
	snap.Models["small-1"] = core.ModelSpec{Price: core.Price{Input: 1, Output: 2}, Route: []core.Tier{
		{Vendors: []core.RouteVendor{{Vendor: "fake-a", VendorModel: "vendor-small-7", Price: &core.Price{Input: 3}}}},
		{Vendors: []core.RouteVendor{{Vendor: "fake-b", VendorModel: "small-1"}}},
	}}
	st := &rowStore{}
	in := testIngester(st, snap, &testClock{t: time.Date(2026, 1, 1, 0, 10, 0, 0, time.UTC)})
	rows := post(t, in, st, map[string]string{"gen_ai.operation.name": "chat", "gen_ai.provider.name": "openai",
		"gen_ai.request.model": "vendor-small-7", "gen_ai.usage.input_tokens": "1000", "gen_ai.usage.cost": "0.0021"})
	if len(rows) != 1 {
		t.Fatalf("%d rows", len(rows))
	}
	r := rows[0]
	if r.Model != "small-1" || r.Vendor != "fake-a" || r.VendorModel != "vendor-small-7" {
		t.Errorf("model %q vendor %q vendor model %q", r.Model, r.Vendor, r.VendorModel)
	}
	if math.Abs(r.CostUSD-0.003) > 1e-12 || r.CostSource != core.CostPriceTable {
		t.Errorf("cost %v %s, want 0.003 price_table", r.CostUSD, r.CostSource)
	}
	if r.Usage.VendorCostUSD == nil || *r.Usage.VendorCostUSD != 0.0021 {
		t.Errorf("vendor cost %v, want 0.0021", r.Usage.VendorCostUSD)
	}
}

// observability.ingest.operation_attributes replaces the attributes that name the operation.
func TestOperationAttributes(t *testing.T) {
	snap := vendorSnap()
	in := testIngester(nil, snap, &testClock{t: time.Now()})
	both := chatAttrs("small-1", "")
	both["app.feature"], both["bobr.operation"] = "Checkout Summary", "x.y"

	snap.Settings.Observability = &core.ObservabilitySettings{Ingest: core.IngestSettings{OperationAttributes: []string{"app.feature"}}}
	if r := resolveSpan(in, snap, "demo", both); r.Operation != "checkout-summary" {
		t.Errorf("with the setting: %q", r.Operation)
	}
	if r := resolveSpan(in, snap, "demo", chatAttrs("small-1", "")); r.Operation != "shop-api.chat" {
		t.Errorf("with the setting, no attribute: %q", r.Operation)
	}
	snap.Settings.Observability = nil
	if r := resolveSpan(in, snap, "demo", both); r.Operation != "x.y" {
		t.Errorf("without the setting: %q", r.Operation)
	}
	snap.Settings.Observability = &core.ObservabilitySettings{} // an empty list is the built-in list
	if r := resolveSpan(in, snap, "demo", both); r.Operation != "x.y" {
		t.Errorf("an empty list: %q", r.Operation)
	}
	if r := resolveSpan(in, snap, "demo", chatAttrs("small-1", "")); r.Operation != "shop-api.chat" {
		t.Errorf("with neither attribute: %q", r.Operation)
	}
}

// A project gets 1,000 new operation names a UTC day; past them a span is unsorted.overflow. A name seen
// today is still admitted, a registered operation is never counted, each project and each ingester has
// its own count, and the next UTC day admits again.
func TestNewOperationCap(t *testing.T) {
	snap := vendorSnap()
	snap.Operations = map[string]core.OperationSpec{"shop.known": {Group: "support"}}
	clk := &testClock{t: time.Date(2026, 11, 24, 23, 0, 0, 0, time.UTC)}
	in := testIngester(nil, snap, clk)
	op := func(project, name string) string {
		return resolveSpan(in, snap, project, Attrs{"bobr.operation": name}).Operation
	}
	for range 3 {
		if got := op("demo", "shop.known"); got != "shop.known" {
			t.Fatalf("a registered operation: %q", got)
		}
	}
	for i := range maxNewOperations {
		name := fmt.Sprintf("new.op-%04d", i)
		if got := op("demo", name); got != name {
			t.Fatalf("name %d: %q", i, got)
		}
	}
	if got := op("demo", "new.op-1000"); got != overflowOperation {
		t.Fatalf("the 1,001st name: %q, want %s", got, overflowOperation)
	}
	if got := op("demo", "new.op-0007"); got != "new.op-0007" {
		t.Errorf("a name seen today: %q", got)
	}
	if got := op("demo", "shop.known"); got != "shop.known" {
		t.Errorf("a registered operation past the cap: %q", got)
	}
	for i := range maxNewOperations {
		if got := op("other", fmt.Sprintf("other.op-%04d", i)); got == overflowOperation {
			t.Fatalf("another project's name %d is overflow", i)
		}
	}
	if got := op("other", "other.op-1000"); got != overflowOperation {
		t.Errorf("another project's 1,001st name: %q", got)
	}
	// Another ingester in the same process counts by itself.
	second := testIngester(nil, snap, clk)
	if got := resolveSpan(second, snap, "demo", Attrs{"bobr.operation": "new.op-1000"}).Operation; got != "new.op-1000" {
		t.Errorf("a second ingester: %q", got)
	}
	clk.set(time.Date(2026, 11, 25, 0, 0, 1, 0, time.UTC))
	if got := op("demo", "new.op-1000"); got != "new.op-1000" {
		t.Errorf("the next UTC day: %q", got)
	}

	// A span the ledger refuses (it starts more than a day after the clock) uses up no name.
	early := testIngester(nil, snap, &testClock{t: time.Date(2025, 12, 1, 0, 0, 0, 0, time.UTC)})
	if got := resolveSpan(early, snap, "demo", Attrs{"bobr.operation": "refused.op"}).Operation; got != "refused.op" {
		t.Errorf("a refused span: %q", got)
	}
	if n := len(opsFor(early).seen["demo"]); n != 0 {
		t.Errorf("a refused span used up %d names", n)
	}
}

// A registered operation takes the registry's group whatever bobr.group says; an unknown one takes bobr.group
// when it is a valid name, else unsorted; unsorted.overflow is in unsorted. Ingest writes nothing to the registry.
func TestGroupRule(t *testing.T) {
	snap := vendorSnap()
	snap.Groups = map[string]core.GroupSpec{"support": {}}
	snap.Operations = map[string]core.OperationSpec{"shop-api.chat": {Group: "support"}}
	st := &rowStore{}
	in := testIngester(st, snap, &testClock{t: time.Date(2026, 1, 1, 0, 10, 0, 0, time.UTC)})
	span := func(op, group string) map[string]string {
		return map[string]string{"bobr.operation": op, "bobr.group": group, "bobr.model": "small-1",
			"bobr.usage.input_tokens": "10"}
	}
	rows := post(t, in, st, span("shop-api.chat", "other"), span("shop-api.refund", "billing"),
		span("shop-api.lookup", "Not Valid!"))
	for i, want := range [][2]string{{"shop-api.chat", "support"}, {"shop-api.refund", "billing"}, {"shop-api.lookup", core.UnsortedGroup}} {
		if rows[i].Operation != want[0] || rows[i].Group != want[1] {
			t.Errorf("row %d: operation %q group %q, want %q %q", i, rows[i].Operation, rows[i].Group, want[0], want[1])
		}
	}
	for i := range maxNewOperations {
		opsFor(in).admit("demo", fmt.Sprintf("filler.op-%04d", i), in.clock.Now())
	}
	rows = post(t, in, st, span("shop-api.late", "billing"))
	if rows[0].Operation != overflowOperation || rows[0].Group != core.UnsortedGroup {
		t.Errorf("overflow: operation %q group %q", rows[0].Operation, rows[0].Group)
	}
	if len(snap.Operations) != 1 || len(snap.Groups) != 1 {
		t.Errorf("the snapshot changed: %v %v", snap.Operations, snap.Groups)
	}
}

// A span is sensitive when its operation is, or when the snapshot skipped an object that may have made it so.
func TestResolveSensitive(t *testing.T) {
	snap := vendorSnap()
	snap.Operations = map[string]core.OperationSpec{"shop.secret": {Group: "support", Sensitive: true}, "shop.open": {}}
	in := testIngester(nil, snap, &testClock{t: time.Now()})
	row := func(name string) core.CallRow { return resolveSpan(in, snap, "demo", Attrs{"bobr.operation": name}) }
	if !row("shop.secret").Sensitive || row("shop.open").Sensitive {
		t.Fatal("sensitive operation")
	}
	snap.SkippedNames = map[core.Kind][]string{core.KindOperation: {"shop.unread"}}
	if r := row("shop.unread"); !r.Sensitive || r.Group != "" {
		t.Errorf("a skipped operation: %+v", r)
	}
	if row("shop.open").Sensitive {
		t.Error("another operation while one is skipped")
	}
	snap.SkippedNames = map[core.Kind][]string{core.KindSettings: {"project"}}
	if !row("shop.open").Sensitive {
		t.Error("skipped settings")
	}

	// The empty snapshot the engine uses when the registry could not be read, or another project's: every
	// call may be sensitive.
	snap.SkippedNames = nil
	if !resolveSpan(in, &core.Snapshot{}, "demo", Attrs{"bobr.operation": "shop.open"}).Sensitive {
		t.Error("an unreadable registry")
	}
	if !resolveSpan(in, snap, "other", Attrs{"bobr.operation": "shop.open"}).Sensitive {
		t.Error("another project's snapshot")
	}
}
