// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package otlp_test

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"net/http"
	"os"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"google.golang.org/protobuf/proto"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/fakevendor"
	"github.com/Ken-Technology/bobr/internal/otlp"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
	"github.com/Ken-Technology/bobr/internal/simple"
	coltracepb "github.com/Ken-Technology/bobr/third_party/opentelemetry-proto/gen/collector/trace/v1"
	commonpb "github.com/Ken-Technology/bobr/third_party/opentelemetry-proto/gen/common/v1"
	resourcepb "github.com/Ken-Technology/bobr/third_party/opentelemetry-proto/gen/resource/v1"
	tracepb "github.com/Ken-Technology/bobr/third_party/opentelemetry-proto/gen/trace/v1"
)

// fixedClock is the ingester's clock in these tests.
type fixedClock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *fixedClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

func (c *fixedClock) set(t time.Time) {
	c.mu.Lock()
	c.t = t
	c.mu.Unlock()
}

// spanStart is the start of the fixture's model call, 2026-01-01T00:00:00Z.
var spanStart = time.Unix(0, 1767225600000000000).UTC()

// slice starts bobr with acceptance step 2 registered: small-1 at 1 and 2 USD per million tokens.
func slice(t *testing.T) *servertest.Server {
	t.Helper()
	srv := servertest.Start(t)
	srv.RegisterSlice(t, fakevendor.Start(t), nil)
	return srv
}

// refresh makes the registry's snapshot of the project current after a write.
func refresh(t *testing.T, srv *servertest.Server) {
	t.Helper()
	if err := srv.Parts.Registry.Refresh(context.Background(), srv.Project); err != nil {
		t.Fatal(err)
	}
}

// newIngester is an ingester on the server's store and registry with a clock ten minutes after the fixture.
func newIngester(srv *servertest.Server, st core.Store, o otlp.Options) (*otlp.Ingester, *fixedClock) {
	clk := &fixedClock{t: spanStart.Add(10 * time.Minute)}
	return otlp.New(st, srv.Parts.Registry, srv.Parts.Capturer, clk, slog.New(slog.DiscardHandler), o), clk
}

func fixture(t *testing.T) []byte {
	t.Helper()
	b, err := os.ReadFile("../../examples/otel/fixtures/genai-chat.json")
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// otelRows lists the project's rows of source otel.
func otelRows(t *testing.T, srv *servertest.Server) []core.CallRow {
	t.Helper()
	rows, _, err := srv.Store.ListCalls(context.Background(), srv.Project, core.CallFilter{Source: core.SourceOTel, Limit: 500})
	if err != nil {
		t.Fatal(err)
	}
	return rows
}

func stats(t *testing.T, srv *servertest.Server, day time.Time) map[string]int64 {
	t.Helper()
	got, err := srv.Store.IngestStats(context.Background(), srv.Project, day)
	if err != nil {
		t.Fatal(err)
	}
	return got
}

func wantStats(t *testing.T, step string, got map[string]int64, want map[string]int64) {
	t.Helper()
	for _, o := range core.SpanOutcomes { // the trace store's counts (task 41) are checked in spans_keep_test.go
		delete(got, o)
	}
	if len(got) != len(want) {
		t.Errorf("%s: counts %v, want %v", step, got, want)
		return
	}
	for k, n := range want {
		if got[k] != n {
			t.Errorf("%s: counts %v, want %v", step, got, want)
			return
		}
	}
}

func attr(key, v string) *commonpb.KeyValue {
	return &commonpb.KeyValue{Key: key, Value: &commonpb.AnyValue{Value: &commonpb.AnyValue_StringValue{StringValue: v}}}
}

func intAttr(key string, n int64) *commonpb.KeyValue {
	return &commonpb.KeyValue{Key: key, Value: &commonpb.AnyValue{Value: &commonpb.AnyValue_IntValue{IntValue: n}}}
}

// chatSpan is the i-th gen_ai chat span of a test trace, with extra attributes after its own.
func chatSpan(i int, extra ...*commonpb.KeyValue) *tracepb.Span {
	trace := bytes.Repeat([]byte{0x5b}, 16)
	id := make([]byte, 8)
	binary.BigEndian.PutUint64(id, uint64(i+1))
	start := uint64(spanStart.UnixNano()) + uint64(i)*uint64(time.Millisecond)
	return &tracepb.Span{TraceId: trace, SpanId: id, Name: "chat small-1", Kind: tracepb.Span_SPAN_KIND_CLIENT,
		StartTimeUnixNano: start, EndTimeUnixNano: start + uint64(300*time.Millisecond),
		Attributes: append([]*commonpb.KeyValue{attr("gen_ai.operation.name", "chat"), attr("gen_ai.request.model", "small-1"),
			intAttr("gen_ai.usage.input_tokens", 100), intAttr("gen_ai.usage.output_tokens", 10)}, extra...)}
}

// export is spans as one protobuf export of service shop-api.
func export(t *testing.T, sps ...*tracepb.Span) []byte {
	t.Helper()
	b, err := proto.Marshal(&coltracepb.ExportTraceServiceRequest{ResourceSpans: []*tracepb.ResourceSpans{{
		Resource:   &resourcepb.Resource{Attributes: []*commonpb.KeyValue{attr("service.name", "shop-api")}},
		ScopeSpans: []*tracepb.ScopeSpans{{Spans: sps}},
	}}})
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func ingest(in *otlp.Ingester, srv *servertest.Server, body []byte, json bool) core.IngestOutput {
	return in.Ingest(context.Background(), core.IngestInput{Project: srv.Project, Caller: "app-1", JSON: json, Body: body})
}

// The fixture's model call becomes one row with every field of the span; its agent span is skipped; a
// second post adds nothing; the route takes the same export as gzip protobuf.
func TestIngestGenAIChat(t *testing.T) {
	srv := slice(t)
	srv.MustCLI(t, "price", "set", "small-1", "--cache-read", "0.1", "--cache-write", "1.25")
	refresh(t, srv)
	in, clk := newIngester(srv, srv.Store, otlp.Options{})

	out := ingest(in, srv, fixture(t), true)
	if out.Status != http.StatusOK || out.RejectedSpans != 0 || out.Message != "" || out.RetryAfter != 0 {
		t.Fatalf("first post: %+v", out)
	}
	srv.Settle(t) // has_capture reads true once the capture is stored
	rows := otelRows(t, srv)
	if len(rows) != 1 {
		t.Fatalf("%d rows, want 1", len(rows))
	}
	r := rows[0]
	u := r.Usage
	if r.Operation != "shop-api.chat" || r.Model != "small-1" || r.Vendor != "fake-a" || r.VendorModel != "small-1" ||
		u.InputTokens != 300 || u.CacheReadTokens != 800 || u.CacheWriteTokens != 100 || u.ReasoningTokens != 0 ||
		u.OutputTokens != 50 || u.VendorCostUSD == nil || *u.VendorCostUSD != 0.0021 || r.Status != "ok" ||
		r.FinishReason != "stop" || r.SessionID != "conv-0001" || r.UnitKey != "user-0042" {
		t.Errorf("row fields: %+v, vendor cost %v", r, u.VendorCostUSD)
	}
	if r.CostSource != core.CostPriceTable || math.Abs(r.CostUSD-0.000605) > 1e-12 {
		t.Errorf("cost %v %s, want 0.000605 price_table", r.CostUSD, r.CostSource)
	}
	if r.Trusted || r.Source != core.SourceOTel || r.Caller != "app-1" || r.TraceID != "5b8efff798038103d269b633813fc60c" ||
		r.ParentSpanID != "eee19b7ec3c1b173" || r.ExternalID != "otel:5b8efff798038103d269b633813fc60c:eee19b7ec3c1b174" ||
		r.ErrorMessage != "" || r.ErrorKind != "" || r.Group != core.UnsortedGroup || r.Attempt != 1 || r.ID != r.CallID ||
		!r.StartedAt.Equal(spanStart) || r.LatencyMS != 1200 || !r.HasCapture {
		t.Errorf("row: %+v", r)
	}
	wantStats(t, "first post", stats(t, srv, clk.Now()), map[string]int64{"accepted": 1, "skipped_not_model": 1})

	if out := ingest(in, srv, fixture(t), true); out.Status != http.StatusOK || out.RejectedSpans != 0 {
		t.Fatalf("second post: %+v", out)
	}
	if n := len(otelRows(t, srv)); n != 1 {
		t.Fatalf("second post: %d rows, want 1", n)
	}
	wantStats(t, "second post", stats(t, srv, clk.Now()), map[string]int64{"accepted": 1, "skipped_not_model": 2, "duplicate": 1})

	// The same export as gzip protobuf through the route, on the server's own ingester.
	req, err := otlp.DecodeJSON(fixture(t))
	if err != nil {
		t.Fatal(err)
	}
	pb, err := proto.Marshal(req)
	if err != nil {
		t.Fatal(err)
	}
	var zipped bytes.Buffer
	zw := gzip.NewWriter(&zipped)
	_, _ = zw.Write(pb)
	_ = zw.Close()
	resp, body := srv.Do(t, "POST", "/otlp/v1/traces", zipped.String(),
		"Content-Type", "application/x-protobuf", "Content-Encoding", "gzip")
	var answer coltracepb.ExportTraceServiceResponse
	if resp.StatusCode != http.StatusOK || resp.Header.Get("Content-Type") != "application/x-protobuf" ||
		proto.Unmarshal(body, &answer) != nil || answer.GetPartialSuccess() != nil {
		t.Fatalf("route, gzip protobuf: %d %q %x", resp.StatusCode, resp.Header.Get("Content-Type"), body)
	}
	if n := len(otelRows(t, srv)); n != 1 {
		t.Fatalf("route: %d rows, want 1", n)
	}
	if got := stats(t, srv, time.Now()); got["duplicate"] < 1 {
		t.Errorf("route: today's counts %v, want a duplicate", got)
	}
}

// Spans of calls bobr's gateway already recorded add no row: bobr.call_id, the public URL's host, a gateway host.
func TestIngestLoopGuard(t *testing.T) {
	srv := slice(t)
	resp, body := srv.Do(t, "PATCH", "/admin/v1/objects/settings/project",
		`{"patch":{"observability":{"ingest":{"gateway_hosts":["gw.internal.example"]}}}}`, core.HeaderReason, "test")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("settings: %d %s", resp.StatusCode, body)
	}
	refresh(t, srv)
	in, clk := newIngester(srv, srv.Store, otlp.Options{PublicURL: "https://bobr.example.com"})
	out := ingest(in, srv, export(t,
		chatSpan(0, attr("bobr.call_id", "0195f3a0-0000-7000-8000-000000000001")),
		chatSpan(1, attr("server.address", "bobr.example.com:443")),
		chatSpan(2, attr("server.address", "GW.internal.example")),
	), false)
	if out.Status != http.StatusOK || out.RejectedSpans != 0 {
		t.Fatalf("post: %+v", out)
	}
	if n := len(otelRows(t, srv)); n != 0 {
		t.Fatalf("%d rows, want none", n)
	}
	wantStats(t, "loop guard", stats(t, srv, clk.Now()), map[string]int64{"skipped_gateway": 3})
}

// The span count and the per-minute limit refuse the whole request; past 512 attributes a span's are not read.
func TestIngestLimits(t *testing.T) {
	srv := slice(t)
	in, clk := newIngester(srv, srv.Store, otlp.Options{})

	many := make([]*tracepb.Span, 10001)
	for i := range many {
		many[i] = &tracepb.Span{Name: "x"}
	}
	out := ingest(in, srv, export(t, many...), false)
	if out.Status != http.StatusBadRequest ||
		out.Message != "a request holds at most 10,000 spans; this one holds 10001; send smaller batches" {
		t.Fatalf("10,001 spans: %+v", out)
	}
	wantStats(t, "10,001 spans", stats(t, srv, clk.Now()), map[string]int64{"rejected_limit": 10001})

	resp, body := srv.Do(t, "PATCH", "/admin/v1/objects/settings/project",
		`{"patch":{"observability":{"ingest":{"max_spans_per_minute":5}}}}`, core.HeaderReason, "test")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("settings: %d %s", resp.StatusCode, body)
	}
	refresh(t, srv)
	if out := ingest(in, srv, export(t, chatSpan(0), chatSpan(1), chatSpan(2)), false); out.Status != http.StatusOK {
		t.Fatalf("3 spans: %+v", out)
	}
	out = ingest(in, srv, export(t, chatSpan(3), chatSpan(4), chatSpan(5)), false)
	if out.Status != http.StatusTooManyRequests || out.RetryAfter <= 0 ||
		out.Message != "this project sent more than 5 spans this minute; retry after the minute" {
		t.Fatalf("3 more spans: %+v", out)
	}
	if n := len(otelRows(t, srv)); n != 3 {
		t.Fatalf("%d rows, want 3", n)
	}
	wantStats(t, "minute limit", stats(t, srv, clk.Now()), map[string]int64{"rejected_limit": 10004, "accepted": 3})

	// The next minute: one span whose 600th attribute is its conversation id.
	clk.set(clk.Now().Add(time.Minute))
	var extra []*commonpb.KeyValue
	for i := 4; i < 599; i++ { // chatSpan has 4 attributes of its own
		extra = append(extra, attr(fmt.Sprintf("app.filler.%03d", i), "x"))
	}
	extra = append(extra, attr("gen_ai.conversation.id", "conv-late"))
	sp := chatSpan(9, extra...)
	if len(sp.Attributes) != 600 {
		t.Fatalf("%d attributes", len(sp.Attributes))
	}
	if out := ingest(in, srv, export(t, sp), false); out.Status != http.StatusOK || out.RejectedSpans != 0 {
		t.Fatalf("600 attributes: %+v", out)
	}
	for _, r := range otelRows(t, srv) {
		if r.ExternalID == fmt.Sprintf("otel:%x:%016x", bytes.Repeat([]byte{0x5b}, 16), 10) && r.SessionID != "" {
			t.Fatalf("the 600th attribute was read: session %q", r.SessionID)
		}
	}
	if n := len(otelRows(t, srv)); n != 4 {
		t.Fatalf("%d rows, want 4", n)
	}
}

// A span the engine cannot read is rejected by itself, and named; the rest of the request is stored.
func TestIngestInvalidSpan(t *testing.T) {
	srv := slice(t)
	in, clk := newIngester(srv, srv.Store, otlp.Options{})
	bad := chatSpan(0)
	bad.TraceId = bad.TraceId[:8]
	out := ingest(in, srv, export(t, bad, chatSpan(1)), false)
	if out.Status != http.StatusOK || out.RejectedSpans != 1 || !strings.HasPrefix(out.Message, "span 0:") ||
		!strings.Contains(out.Message, "trace id") {
		t.Fatalf("post: %+v", out)
	}
	if rows := otelRows(t, srv); len(rows) != 1 || !strings.HasSuffix(rows[0].ExternalID, ":0000000000000002") {
		t.Fatalf("rows: %+v", rows)
	}
	wantStats(t, "invalid span", stats(t, srv, clk.Now()), map[string]int64{"rejected_invalid": 1, "accepted": 1})

	// A row the ledger refuses is rejected the same way: a start more than 24 hours ahead of the clock.
	clk.set(spanStart.Add(-48 * time.Hour))
	out = ingest(in, srv, export(t, chatSpan(5)), false)
	if out.Status != http.StatusOK || out.RejectedSpans != 1 || out.Message != "span 0: started_at is more than 24 hours after the server's clock" {
		t.Fatalf("future span: %+v", out)
	}
}

// The message names the lowest span index, whichever pass rejected it: span 0's row is refused by the ledger in
// the second pass, after span 1 failed the first pass's check.
func TestIngestLowestRejectionNamed(t *testing.T) {
	bad := chatSpan(1)
	bad.TraceId = bad.TraceId[:8]
	refused := chatSpan(0, intAttr("gen_ai.usage.cache_read.input_tokens", -5))
	out := memIngest(memIngester(&memStore{}, &core.Snapshot{}), export(t, refused, bad))
	if out.Status != http.StatusOK || out.RejectedSpans != 2 || out.Message != "span 0: usage.cache_read_tokens must be >= 0" {
		t.Fatalf("post: %+v", out)
	}
}

// slowStore is a store whose InsertCalls holds until its context ends.
type slowStore struct {
	core.Store
}

func (slowStore) InsertCalls(ctx context.Context, _ []core.CallRow) (int64, error) {
	<-ctx.Done()
	return 0, ctx.Err()
}

// A database that does not take the rows in time answers 503, so the app's exporter retries; nothing is counted.
func TestIngestDatabaseDown(t *testing.T) {
	srv := slice(t)
	in, clk := newIngester(srv, slowStore{srv.Store}, otlp.Options{InsertTimeout: 50 * time.Millisecond})
	started := time.Now()
	out := ingest(in, srv, fixture(t), true)
	if out.Status != http.StatusServiceUnavailable || out.Message != "the database did not take the spans in time; retry" {
		t.Fatalf("post: %+v", out)
	}
	if took := time.Since(started); took > 5*time.Second {
		t.Fatalf("took %v", took)
	}
	wantStats(t, "database down", stats(t, srv, clk.Now()), map[string]int64{})
	if m := in.Metrics(); len(m) != 0 {
		t.Fatalf("metrics: %+v", m)
	}
}

// A span of a sensitive operation stores no error message, and the span's status message is in no column.
func TestIngestSensitiveOperation(t *testing.T) {
	srv := slice(t)
	srv.MustCLI(t, "op", "add", "support.secret", "--group", "support", "--model", "small-1", "--sensitive")
	refresh(t, srv)
	in, _ := newIngester(srv, srv.Store, otlp.Options{})
	sp := chatSpan(0)
	sp.Attributes = []*commonpb.KeyValue{attr("bobr.operation", "support.secret"), attr("bobr.model", "small-1"),
		intAttr("bobr.usage.input_tokens", 10), attr("bobr.error_kind", "rate_limit")}
	const secret = "secret 7731"
	sp.Status = &tracepb.Status{Code: tracepb.Status_STATUS_CODE_ERROR, Message: secret}
	if out := ingest(in, srv, export(t, sp), false); out.Status != http.StatusOK || out.RejectedSpans != 0 {
		t.Fatalf("post: %+v", out)
	}
	rows := otelRows(t, srv)
	if len(rows) != 1 {
		t.Fatalf("%d rows", len(rows))
	}
	r := rows[0]
	if !r.Sensitive || r.ErrorMessage != "" || r.Status != "error" || r.ErrorKind != core.ErrRateLimit ||
		r.Operation != "support.secret" || r.Group != "support" {
		t.Fatalf("row: %+v", r)
	}
	var text string
	if err := srv.Store.Pool().QueryRow(context.Background(),
		`SELECT to_jsonb(c)::text FROM calls c WHERE project = $1 AND id = $2`, srv.Project, r.ID).Scan(&text); err != nil {
		t.Fatal(err)
	}
	// The whole message, not its digits: the row holds UUIDs and times, and one of them can hold 7731.
	if strings.Contains(text, secret) {
		t.Fatalf("the status message is in the row: %s", text)
	}
}

// The process counters are bobr_ingest_spans_total samples by project and outcome.
func TestIngestMetrics(t *testing.T) {
	srv := slice(t)
	in, _ := newIngester(srv, srv.Store, otlp.Options{})
	if out := ingest(in, srv, fixture(t), true); out.Status != http.StatusOK {
		t.Fatalf("post: %+v", out)
	}
	ms := in.Metrics()
	if len(ms) != len(otlp.Outcomes) {
		t.Fatalf("%d samples, want one per outcome", len(ms))
	}
	got := map[string]float64{}
	for i, m := range ms {
		if m.Name != "bobr_ingest_spans_total" || m.Type != "counter" || m.Labels["project"] != srv.Project ||
			m.Labels["outcome"] != otlp.Outcomes[i] || m.Help == "" {
			t.Fatalf("sample %d: %+v", i, m)
		}
		got[m.Labels["outcome"]] = m.Value
	}
	if got["accepted"] != 1 || got["skipped_not_model"] != 1 || got["duplicate"] != 0 {
		t.Fatalf("values: %v", got)
	}
}

// The engine's outcomes are the ones core lists for ingest_stats, in the same order.
func TestOutcomesMatchCore(t *testing.T) {
	if fmt.Sprint(otlp.Outcomes) != fmt.Sprint(core.IngestOutcomes) {
		t.Fatalf("otlp.Outcomes %v, core.IngestOutcomes %v", otlp.Outcomes, core.IngestOutcomes)
	}
}

// memStore is a store with no database: it counts the rows it takes and adds up what ingest_stats would get,
// and fails InsertCalls while fail is set.
type memStore struct {
	core.Store
	mu    sync.Mutex
	fail  bool
	rows  int64
	stats map[string]int64
}

func (s *memStore) InsertCalls(_ context.Context, rows []core.CallRow) (int64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.fail {
		return 0, errors.New("the database is down")
	}
	s.rows += int64(len(rows))
	return int64(len(rows)), nil
}

// PutSpans takes every span (task 41): this store keeps no trace.
func (s *memStore) PutSpans(_ context.Context, spans []core.SpanRecord, _ func(*core.SpanRecord)) (int, error) {
	return len(spans), nil
}

// SpanCounts and SensitiveSpans answer no stored span (task 43): this store keeps no trace.
func (s *memStore) SpanCounts(context.Context, string, []string) (map[string]int, error) {
	return map[string]int{}, nil
}

func (s *memStore) SensitiveSpans(context.Context, string, [][2]string) (map[[2]string]bool, error) {
	return map[[2]string]bool{}, nil
}

// CaptureOffTraces answers no trace: this store keeps no span.
func (s *memStore) CaptureOffTraces(context.Context, string, []string) (map[string]bool, error) {
	return map[string]bool{}, nil
}

// ApplyCaptureOff changes nothing: this store keeps no span and no text.
func (s *memStore) ApplyCaptureOff(context.Context, string, []string, func(*core.SpanRecord)) (int, int64, error) {
	return 0, 0, nil
}

func (s *memStore) AddIngestStats(_ context.Context, _ string, _ time.Time, counts map[string]int64) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.stats == nil {
		s.stats = map[string]int64{}
	}
	for o, n := range counts {
		s.stats[o] += n
	}
	return nil
}

func (s *memStore) setFail(fail bool) {
	s.mu.Lock()
	s.fail = fail
	s.mu.Unlock()
}

// snapshotOf is a registry that answers the same snapshot for every project.
type snapshotOf core.Snapshot

func (s *snapshotOf) Snapshot(string) (*core.Snapshot, error) { return (*core.Snapshot)(s), nil }

// memIngester is an ingester on st and a registry of snap, with no database.
func memIngester(st core.Store, snap *core.Snapshot) *otlp.Ingester {
	return otlp.New(st, (*snapshotOf)(snap), simple.Capturer{}, &fixedClock{t: spanStart.Add(10 * time.Minute)},
		slog.New(slog.DiscardHandler), otlp.Options{})
}

// perMinute is a snapshot whose project takes at most n spans a minute.
func perMinute(n int) *core.Snapshot {
	return &core.Snapshot{Settings: core.SettingsSpec{Observability: &core.ObservabilitySettings{
		Ingest: core.IngestSettings{MaxSpansPerMinute: n}}}}
}

func memIngest(in *otlp.Ingester, body []byte) core.IngestOutput {
	return in.Ingest(context.Background(), core.IngestInput{Project: "demo", Caller: "app-1", Body: body})
}

func chatSpans(from, n int) []*tracepb.Span {
	var sps []*tracepb.Span
	for i := range n {
		sps = append(sps, chatSpan(from+i))
	}
	return sps
}

// A request of more than 1,000,000 OTLP objects is refused before it is decoded, and its spans are counted
// rejected_limit: 2 MB of empty attribute values would decode into about 100 MB.
func TestIngestObjectLimit(t *testing.T) {
	values := make([]*commonpb.AnyValue, 100_000)
	for i := range values {
		values[i] = &commonpb.AnyValue{}
	}
	list := &commonpb.KeyValue{Key: "app.list", Value: &commonpb.AnyValue{Value: &commonpb.AnyValue_ArrayValue{
		ArrayValue: &commonpb.ArrayValue{Values: values}}}}
	var sps []*tracepb.Span
	for i := range 10 {
		sps = append(sps, chatSpan(i, list))
	}
	st := &memStore{}
	out := memIngest(memIngester(st, &core.Snapshot{}), export(t, sps...))
	if out.Status != http.StatusBadRequest ||
		!strings.HasPrefix(out.Message, "a request holds at most 1,000,000 OTLP objects") ||
		!strings.HasSuffix(out.Message, "; send smaller batches") {
		t.Fatalf("post: %+v", out)
	}
	if st.rows != 0 || len(st.stats) != 1 || st.stats["rejected_limit"] != 10 {
		t.Fatalf("%d rows, counts %v", st.rows, st.stats)
	}
}

// probeHeap is the live heap when the probe family classified a span with test.probe.
var probeHeap atomic.Uint64

// registerProbe adds, until t ends, a family that knows only spans with test.probe, and measures the live heap
// at one.
func registerProbe(t *testing.T) {
	otlp.RegisterForTest(t, otlp.Family{Name: "test_probe", Rank: 90, Classify: func(s *otlp.Span) otlp.Verdict {
		if s.Attrs["test.probe"] == "" {
			return otlp.NotMine
		}
		runtime.GC()
		var m runtime.MemStats
		runtime.ReadMemStats(&m)
		probeHeap.Store(m.HeapAlloc)
		return otlp.NotModel
	}})
}

// Ingest builds one span's attributes at a time: 512 resource attributes copied into a list of 2,000 spans
// would hold about 60 MB while the last span is read (370 MB at 10,000 spans).
func TestIngestOneSpanAtATime(t *testing.T) {
	registerProbe(t)
	res := &resourcepb.Resource{}
	for i := range 512 {
		res.Attributes = append(res.Attributes, attr(fmt.Sprintf("app.resource.%03d", i), "v"))
	}
	sps := chatSpans(0, 2000)
	for _, sp := range sps {
		sp.Attributes = nil
	}
	sps[len(sps)-1].Attributes = []*commonpb.KeyValue{attr("test.probe", "1")}
	body, err := proto.Marshal(&coltracepb.ExportTraceServiceRequest{ResourceSpans: []*tracepb.ResourceSpans{{
		Resource: res, ScopeSpans: []*tracepb.ScopeSpans{{Spans: sps}}}}})
	if err != nil {
		t.Fatal(err)
	}
	sps, res = nil, nil
	st := &memStore{}
	in := memIngester(st, &core.Snapshot{})
	runtime.GC()
	var before runtime.MemStats
	runtime.ReadMemStats(&before)
	if out := memIngest(in, body); out.Status != http.StatusOK {
		t.Fatalf("post: %+v", out)
	}
	if grown := int64(probeHeap.Load()) - int64(before.HeapAlloc); grown > 20<<20 {
		t.Fatalf("the live heap grew %d MiB by the last span", grown>>20)
	}
	if st.stats["skipped_not_model"] != 2000 {
		t.Fatalf("counts %v", st.stats)
	}
}

// A batch above the project's minute limit answers 400, not a 429 that no minute would end, and takes
// nothing from the minute.
func TestIngestBatchAboveMinuteLimit(t *testing.T) {
	st := &memStore{}
	in := memIngester(st, perMinute(5))
	out := memIngest(in, export(t, chatSpans(0, 6)...))
	if out.Status != http.StatusBadRequest || out.RetryAfter != 0 ||
		out.Message != "this project takes at most 5 spans a minute; this request holds 6; send smaller batches" {
		t.Fatalf("6 spans: %+v", out)
	}
	if out := memIngest(in, export(t, chatSpans(10, 5)...)); out.Status != http.StatusOK {
		t.Fatalf("5 spans: %+v", out)
	}
	if st.rows != 5 || st.stats["rejected_limit"] != 6 || st.stats["accepted"] != 5 {
		t.Fatalf("%d rows, counts %v", st.rows, st.stats)
	}
}

// A request the database did not take gives its spans back to the minute, so the app's retry is not refused.
func TestIngestDatabaseDownKeepsTheMinute(t *testing.T) {
	st := &memStore{fail: true}
	in := memIngester(st, perMinute(5))
	if out := memIngest(in, export(t, chatSpans(0, 3)...)); out.Status != http.StatusServiceUnavailable {
		t.Fatalf("database down: %+v", out)
	}
	st.setFail(false)
	if out := memIngest(in, export(t, chatSpans(0, 3)...)); out.Status != http.StatusOK {
		t.Fatalf("the retry: %+v", out)
	}
	if st.rows != 3 || st.stats["accepted"] != 3 || st.stats["rejected_limit"] != 0 {
		t.Fatalf("%d rows, counts %v", st.rows, st.stats)
	}
}

// hangUpStore ends the request's context once the rows are written, as an exporter that gave up does.
type hangUpStore struct {
	core.Store
	hangUp context.CancelFunc
}

func (s hangUpStore) InsertCalls(ctx context.Context, rows []core.CallRow) (int64, error) {
	n, err := s.Store.InsertCalls(ctx, rows)
	s.hangUp()
	return n, err
}

// An app that hangs up after its rows are written still has them counted in ingest_stats.
func TestIngestCountsAfterHangUp(t *testing.T) {
	srv := slice(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	in, clk := newIngester(srv, hangUpStore{srv.Store, cancel}, otlp.Options{})
	out := in.Ingest(ctx, core.IngestInput{Project: srv.Project, Caller: "app-1", JSON: true, Body: fixture(t)})
	if out.Status != http.StatusOK {
		t.Fatalf("post: %+v", out)
	}
	wantStats(t, "after the hang-up", stats(t, srv, clk.Now()), map[string]int64{"accepted": 1, "skipped_not_model": 1})
}

// flatPricer prices every attempt at 0.25 USD, source estimate, whatever its model, entry and usage.
type flatPricer struct{}

func (flatPricer) Cost(core.ModelSpec, core.RouteVendor, core.Usage) (float64, core.CostSource) {
	return 0.25, core.CostEstimate
}

// A span's row is priced by the pricer in Options, the one the server prices its own attempts with.
func TestIngestPricedByTheServersPricer(t *testing.T) {
	srv := slice(t)
	in, _ := newIngester(srv, srv.Store, otlp.Options{Pricer: flatPricer{}})
	if out := ingest(in, srv, export(t, chatSpan(0)), false); out.Status != http.StatusOK || out.RejectedSpans != 0 {
		t.Fatalf("post: %+v", out)
	}
	if rows := otelRows(t, srv); len(rows) != 1 || rows[0].Model != "small-1" || rows[0].CostUSD != 0.25 ||
		rows[0].CostSource != core.CostEstimate {
		t.Fatalf("rows %+v; want one on small-1 costing 0.25 estimate, from the server's pricer", rows)
	}
}
