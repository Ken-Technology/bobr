// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package otel_test

import (
	"bytes"
	"compress/gzip"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"google.golang.org/protobuf/proto"

	"github.com/Ken-Technology/bobr/internal/api"
	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/fakevendor"
	"github.com/Ken-Technology/bobr/internal/gate"
	"github.com/Ken-Technology/bobr/internal/otel"
	"github.com/Ken-Technology/bobr/internal/otel/oteltest"
	"github.com/Ken-Technology/bobr/internal/otlp"
	"github.com/Ken-Technology/bobr/internal/route"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
	coltracepb "github.com/Ken-Technology/bobr/third_party/opentelemetry-proto/gen/collector/trace/v1"
	commonpb "github.com/Ken-Technology/bobr/third_party/opentelemetry-proto/gen/common/v1"
)

type commonKV = commonpb.KeyValue

// The observability acceptance, spec section 7 steps 1 to 21, as one test on one server and one database. The
// Docker run of the spec has a real OpenTelemetry Collector and two bobr containers; here the trace backend is an
// oteltest receiver behind a proxy that keeps what bobr sent, the apps' spans are the fixtures posted directly,
// and the second container is a second in-process server on the same database.

// fastJobs runs every observability job each second, the floor, so export health, rollups, alerts and health
// move within the test's waits instead of once a minute.
func fastJobs(p *api.Parts) {
	for i := range p.Jobs {
		if strings.HasPrefix(p.Jobs[i].Name, "observability.") {
			p.Jobs[i].Every = time.Second
		}
	}
}

// shortCoolDown gives the process a gate whose open circuit lets a trial through after one second instead of 30,
// so step 20's good calls wait about a second for the circuits its failed calls opened, and no step waits longer
// than 30 seconds (requirement 5). The router is the route engine on that gate alone: it leaves out the session
// pin, pool, hold and budget wrappers, which no step uses.
func shortCoolDown(p *api.Parts) {
	p.Gate = gate.New(p.Clock, p.Log, gate.Options{CoolDown: time.Second})
	p.Router = route.New(p.Gate)
}

// startSecond starts the second bobr process: same database, same master key, fastJobs and shortCoolDown.
func startSecond(t *testing.T, srv *servertest.Server) *servertest.Server {
	t.Helper()
	return srv.Second(t, fastJobs, shortCoolDown)
}

// chat sends one chat request to the OpenAI route of srv with key, on the operation (none when ""), with the
// header name, value pairs. It does not wait for the ledger first, so its time is the call's own.
func chat(t *testing.T, srv *servertest.Server, key, op string, body string, header ...string) (*http.Response, []byte) {
	t.Helper()
	req, err := http.NewRequest("POST", srv.URL+"/v1/chat/completions", strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+key)
	req.Header.Set("Content-Type", "application/json")
	if op != "" {
		req.Header.Set(core.HeaderOperation, op)
	}
	for i := 0; i+1 < len(header); i += 2 {
		req.Header.Set(header[i], header[i+1])
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("chat on %s: %v", op, err)
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("chat on %s: read: %v", op, err)
	}
	return resp, b
}

// cli runs the CLI in-process as key: it sets srv.Env["BOBR_KEY"] for the run and puts it back. stderr is logged
// when the exit code is not 0; with --json an error is on stdout.
func cli(t *testing.T, srv *servertest.Server, key string, args ...string) (stdout string, code int) {
	t.Helper()
	old := srv.Env["BOBR_KEY"]
	srv.Env["BOBR_KEY"] = key
	defer func() { srv.Env["BOBR_KEY"] = old }()
	out, errOut, code := srv.CLI(t, args...)
	if code != 0 {
		t.Logf("bobr %s: exit %d\nstderr: %s", strings.Join(args, " "), code, errOut)
	}
	return out, code
}

// mustCLI is cli that fails the test unless the exit code is 0.
func mustCLI(t *testing.T, srv *servertest.Server, key string, args ...string) string {
	t.Helper()
	out, code := cli(t, srv, key, args...)
	if code != 0 {
		t.Fatalf("bobr %s: exit %d: %s", strings.Join(args, " "), code, out)
	}
	return out
}

// waitFor polls ok every 50 ms until it holds, and fails t with what when d passes first.
func waitFor(t *testing.T, d time.Duration, what string, ok func() bool) {
	t.Helper()
	for deadline := time.Now().Add(d); !ok(); time.Sleep(50 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("after %s: %s", d, what)
		}
	}
}

func decodeJSON(t *testing.T, what, s string, v any) {
	t.Helper()
	if err := json.Unmarshal([]byte(s), v); err != nil {
		t.Fatalf("%s: %v: %s", what, err, s)
	}
}

// sentBody is one export bobr sent to the backend, as sent and unzipped.
type sentBody struct {
	raw, plain            []byte
	contentType, encoding string
}

// backend is the trace backend bobr exports to: oteltest receivers, each behind a proxy that keeps every body
// as bobr sent it. Closing the proxy is the backend going down: bobr's exports then meet connection refused.
type backend struct {
	mu     sync.Mutex
	bodies []sentBody
	rcvs   []*oteltest.Receiver
	proxy  *httptest.Server // the proxy up now; nil after down
}

// up starts a new receiver and its proxy and returns the traces URL to export to.
func (b *backend) up(t *testing.T) string {
	t.Helper()
	rcv := oteltest.Start(t)
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		raw, err := io.ReadAll(req.Body)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		plain := raw
		if req.Header.Get("Content-Encoding") == "gzip" {
			zr, err := gzip.NewReader(bytes.NewReader(raw))
			if err == nil {
				plain, err = io.ReadAll(zr)
			}
			if err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
		}
		fwd, err := http.NewRequestWithContext(req.Context(), http.MethodPost, rcv.URL, bytes.NewReader(raw))
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadGateway)
			return
		}
		fwd.Header = req.Header.Clone()
		resp, err := http.DefaultClient.Do(fwd)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadGateway)
			return
		}
		_ = resp.Body.Close()
		if resp.StatusCode/100 == 2 {
			b.mu.Lock()
			b.bodies = append(b.bodies, sentBody{raw: raw, plain: plain, contentType: req.Header.Get("Content-Type"),
				encoding: req.Header.Get("Content-Encoding")})
			b.mu.Unlock()
		}
		w.WriteHeader(resp.StatusCode)
	}))
	t.Cleanup(proxy.Close)
	b.mu.Lock()
	b.rcvs = append(b.rcvs, rcv)
	b.proxy = proxy
	b.mu.Unlock()
	return proxy.URL + "/v1/traces"
}

// down closes the proxy up now: its port refuses connections from then on.
func (b *backend) down() {
	b.mu.Lock()
	p := b.proxy
	b.proxy = nil
	b.mu.Unlock()
	p.Close()
}

// current is the receiver behind the proxy up now, or the last one.
func (b *backend) current() *oteltest.Receiver {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.rcvs[len(b.rcvs)-1]
}

func (b *backend) sent() []sentBody {
	b.mu.Lock()
	defer b.mu.Unlock()
	return slices.Clone(b.bodies)
}

// spans returns every span the receivers got, each once: a span sent again (a retry after a slow answer, a
// replay) counts once.
func (b *backend) spans() []oteltest.Span {
	b.mu.Lock()
	rcvs := slices.Clone(b.rcvs)
	b.mu.Unlock()
	seen := map[string]bool{}
	var out []oteltest.Span
	for _, r := range rcvs {
		for _, s := range r.Spans() {
			if k := s.TraceID + "/" + s.SpanID; !seen[k] {
				seen[k] = true
				out = append(out, s)
			}
		}
	}
	return out
}

// trace returns the spans of one trace the receivers got, each once.
func (b *backend) trace(traceID string) []oteltest.Span {
	var out []oteltest.Span
	for _, s := range b.spans() {
		if s.TraceID == traceID {
			out = append(out, s)
		}
	}
	return out
}

// wait returns the spans of one trace once there are n, sending what srv's exporter holds first; it fails t when
// they do not come within 10 seconds.
func (b *backend) wait(t *testing.T, srv *servertest.Server, traceID string, n int) []oteltest.Span {
	t.Helper()
	flushNow(t, srv)
	waitFor(t, 10*time.Second, fmt.Sprintf("trace %s: fewer than %d spans", traceID, n), func() bool { return len(b.trace(traceID)) >= n })
	time.Sleep(50 * time.Millisecond) // anything more of the trace comes with these
	return b.trace(traceID)
}

// holding returns how many unzipped bodies hold s.
func (b *backend) holding(s string) int {
	n := 0
	for _, body := range b.sent() {
		if bytes.Contains(body.plain, []byte(s)) {
			n++
		}
	}
	return n
}

// noText checks step 6's rule on a sensitive call's spans: no attribute whose name holds messages, no status
// description, and no body the receivers got holds the call's text. The whole text, not its digits: a body carries
// ids and times as text (a UUID attribute, a JSON span's startTimeUnixNano), and one of them can hold 7731.
func noText(t *testing.T, be *backend, text string, spans []oteltest.Span) {
	t.Helper()
	for _, s := range spans {
		for k := range s.Attrs {
			if strings.Contains(k, "messages") {
				t.Errorf("span %s has %s", s.Name, k)
			}
		}
		if s.StatusMessage != "" {
			t.Errorf("span %s has the status description %q", s.Name, s.StatusMessage)
		}
	}
	if n := be.holding(text); n != 0 {
		t.Errorf("%d bodies hold %q", n, text)
	}
}

// listRows pages bobr calls list --json with args to the end.
func listRows(t *testing.T, srv *servertest.Server, args ...string) []core.CallRow {
	t.Helper()
	var all []core.CallRow
	for cursor := ""; ; {
		a := append([]string{"calls", "list", "--json", "--limit", "500"}, args...)
		if cursor != "" {
			a = append(a, "--cursor", cursor)
		}
		var page struct {
			Calls      []core.CallRow `json:"calls"`
			NextCursor string         `json:"next_cursor"`
		}
		decodeJSON(t, "calls list", srv.MustCLI(t, a...), &page)
		all = append(all, page.Calls...)
		if page.NextCursor == "" {
			return all
		}
		cursor = page.NextCursor
	}
}

func query(t *testing.T, srv *servertest.Server, args ...string) core.QueryResult {
	t.Helper()
	var res core.QueryResult
	decodeJSON(t, "query", srv.MustCLI(t, append(args, "--json")...), &res)
	return res
}

func otelStatus(t *testing.T, srv *servertest.Server) core.OtelStatus {
	t.Helper()
	var st core.OtelStatus
	decodeJSON(t, "otel status", srv.MustCLI(t, "otel", "status", "--json"), &st)
	return st
}

// val returns a query value, NaN for null.
func val(v *float64) float64 {
	if v == nil {
		return math.NaN()
	}
	return *v
}

// rowsText writes query rows as text, values and not pointers, to compare two answers.
func rowsText(rows []core.QueryRow) string {
	var b strings.Builder
	for _, r := range rows {
		fmt.Fprint(&b, r.Keys)
		for _, vs := range [][]*float64{r.Values, r.Previous, r.Delta} {
			for _, v := range vs {
				fmt.Fprintf(&b, " %v", val(v))
			}
			b.WriteString(";")
		}
		b.WriteString("\n")
	}
	return b.String()
}

// fixtureSpan returns the trace id and the attributes of the span of a fixture whose name is name.
func fixtureSpan(t *testing.T, file, name string) map[string]any {
	t.Helper()
	export, err := otlp.DecodeJSON(fixture(t, file))
	if err != nil {
		t.Fatalf("%s: %v", file, err)
	}
	for _, rs := range export.GetResourceSpans() {
		for _, ss := range rs.GetScopeSpans() {
			for _, s := range ss.GetSpans() {
				if s.GetName() != name {
					continue
				}
				attrs := map[string]any{"trace_id": hex.EncodeToString(s.GetTraceId())}
				for _, kv := range s.GetAttributes() {
					switch v := kv.GetValue(); {
					case v.GetStringValue() != "":
						attrs[kv.GetKey()] = v.GetStringValue()
					case v.GetIntValue() != 0:
						attrs[kv.GetKey()] = v.GetIntValue()
					case v.GetDoubleValue() != 0:
						attrs[kv.GetKey()] = v.GetDoubleValue()
					}
				}
				return attrs
			}
		}
	}
	t.Fatalf("%s has no span %s", file, name)
	return nil
}

func fixture(t *testing.T, file string) []byte {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("..", "..", "examples", "otel", "fixtures", file))
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// ingest posts one body to POST /otlp/v1/traces with key.
func ingest(t *testing.T, srv *servertest.Server, key string, body []byte, header ...string) (*http.Response, []byte) {
	t.Helper()
	h := append([]string{"Authorization", "Bearer " + key, "Content-Type", "application/json"}, header...)
	return srv.Do(t, "POST", "/otlp/v1/traces", string(body), h...)
}

// metricSample returns the value of the first sample of name whose labels hold want, in any order.
func metricSample(text, name string, want map[string]string) (float64, bool) {
	for _, line := range strings.Split(text, "\n") {
		if !strings.HasPrefix(line, name+"{") {
			continue
		}
		end := strings.LastIndex(line, "}")
		if end < 0 {
			continue
		}
		labels := map[string]string{}
		for _, pair := range strings.Split(line[len(name)+1:end], ",") {
			k, v, ok := strings.Cut(pair, "=")
			if ok {
				labels[k], _ = strconv.Unquote(v)
			}
		}
		match := true
		for k, v := range want {
			match = match && labels[k] == v
		}
		if !match {
			continue
		}
		v, err := strconv.ParseFloat(strings.TrimSpace(line[end+1:]), 64)
		return v, err == nil
	}
	return 0, false
}

func TestObservabilityAcceptance(t *testing.T) {
	began := time.Now()
	defer func() { t.Logf("steps 1 to 21 took %s", time.Since(began).Round(time.Millisecond)) }()
	otel.ShortWaits(t) // the queue's waits in milliseconds: a backend that is down fails a batch at once

	// Setup: one server and a second process on its database, two fake vendors, the slice, three keys and the
	// trace backend.
	srv := servertest.Start(t, fastJobs, shortCoolDown)
	srv2 := startSecond(t, srv)
	fakeA, fakeB := fakevendor.Start(t), fakevendor.Start(t)
	srv.RegisterSlice(t, fakeA, fakeB)
	srv.MustCLI(t, "vendor", "key", "set", "fake-b", "--value", "sk-fake-b")
	fakeB.Key = "sk-fake-b"
	keys, keyNames := map[string]string{}, map[string]string{}
	for _, role := range []string{"call", "read", "change"} {
		var k struct {
			Key    string      `json:"key"`
			APIKey core.APIKey `json:"api_key"`
		}
		decodeJSON(t, "key create", srv.MustCLI(t, "key", "create", role, "--role", role, "--json"), &k)
		if k.Key == "" || k.APIKey.Name != role {
			t.Fatalf("key create %s: %+v", role, k)
		}
		keys[role], keyNames[role] = k.Key, k.APIKey.Name
	}
	callKey := keys["call"]
	be := &backend{}
	rcvURL := be.up(t)

	var step4Call string // the call id of step 4's fallback, for step 14
	// Step 6's sensitive user message and the trace id of its call, for step 9's replay.
	const step6Text = "acceptance secret 7731"
	var step6Trace string

	// 1. "bobr otel exporter set local --endpoint <receiver URL> --reason acceptance: exit 0, the change in bobr audit
	// list --json with that reason, and bobr otel test local --json returns "ok": true, "status": 200; a span named
	// bobr.test reaches the receiver within 10 seconds."
	if !t.Run("01 exporter", func(t *testing.T) {
		srv.MustCLI(t, "otel", "exporter", "set", "local", "--endpoint", rcvURL, "--reason", "acceptance")
		var audit struct {
			Changes []core.Change `json:"changes"`
		}
		decodeJSON(t, "audit list", srv.MustCLI(t, "audit", "list", "--json"), &audit)
		if !slices.ContainsFunc(audit.Changes, func(c core.Change) bool { return c.Kind == core.KindSettings && c.Reason == "acceptance" }) {
			t.Fatalf("no settings change with reason acceptance in %+v", audit.Changes)
		}
		var test core.ExportTest
		decodeJSON(t, "otel test", srv.MustCLI(t, "otel", "test", "local", "--json"), &test)
		if !test.OK || test.Status != 200 {
			t.Fatalf("otel test local: %+v", test)
		}
		waitFor(t, 10*time.Second, "no span named bobr.test", func() bool {
			return slices.ContainsFunc(be.spans(), func(s oteltest.Span) bool { return s.Name == "bobr.test" })
		})
	}) {
		return
	}

	// 2. "One chat request through the OpenAI route (POST /v1/chat/completions) with the call key,
	// X-Bobr-Operation: support.reply and traceparent: 00-4bf92f3577b34da6a3ce929d0e0e4736-00f067aa0ba902b7-01:
	// HTTP 200 with X-Bobr-Trace-Id: 4bf92f3577b34da6a3ce929d0e0e4736. Within 10 seconds the receiver holds two
	// spans of that trace: bobr support.reply (kind SERVER, parent 00f067aa0ba902b7, bobr.variant default,
	// bobr.attempts 1) and one CLIENT span under it named chat plus fake-a's vendor model, with gen_ai.provider.name
	// openai, gen_ai.usage.input_tokens 12, gen_ai.usage.output_tokens 5, gen_ai.usage.cost equal to the row's
	// cost_usd, bobr.tier 0, bobr.attempt 1, bobr.row_id the call id, a gen_ai.input.messages_ref ending in
	// /admin/v1/calls/<call id>/capture, and no gen_ai.input.messages. bobr calls list --trace
	// 4bf92f3577b34da6a3ce929d0e0e4736 --json returns that one row with parent_span_id 00f067aa0ba902b7, tier 0
	// and caller the call key's name."
	if !t.Run("02 a call becomes a trace", func(t *testing.T) {
		resp, body := chat(t, srv, callKey, "support.reply", chatBody, "traceparent", "00-"+stepTrace+"-"+stepParent+"-01")
		if resp.StatusCode != http.StatusOK || resp.Header.Get(core.HeaderTraceID) != stepTrace {
			t.Fatalf("%d trace %q: %s", resp.StatusCode, resp.Header.Get(core.HeaderTraceID), body)
		}
		callID := resp.Header.Get(core.HeaderCallID)
		spans := be.wait(t, srv, stepTrace, 2)
		if len(spans) != 2 {
			t.Fatalf("%d spans, want 2: %+v", len(spans), spans)
		}
		rows := callRows(t, srv, stepTrace)
		if len(rows) != 1 {
			t.Fatalf("calls list --trace: %d rows, want 1: %+v", len(rows), rows)
		}
		row := rows[0]
		if row.CallID != callID || row.ParentSpanID != stepParent || row.Tier != 0 || row.Caller != keyNames["call"] {
			t.Errorf("row %+v: want call %s, parent %s, tier 0, caller %s", row, callID, stepParent, keyNames["call"])
		}
		call, attempts := split(t, spans)
		if call.Name != "bobr support.reply" || call.Kind != "SERVER" || call.ParentSpanID != stepParent ||
			call.Attrs["bobr.variant"] != "default" || call.Attrs["bobr.attempts"] != int64(1) {
			t.Errorf("call span %+v", call)
		}
		a := attempts[0]
		ref, _ := a.Attrs["gen_ai.input.messages_ref"].(string)
		if a.Kind != "CLIENT" || a.Name != "chat "+row.VendorModel || a.Attrs["gen_ai.provider.name"] != "openai" ||
			a.Attrs["gen_ai.usage.input_tokens"] != int64(12) || a.Attrs["gen_ai.usage.output_tokens"] != int64(5) ||
			a.Attrs["gen_ai.usage.cost"] != row.CostUSD || a.Attrs["bobr.tier"] != int64(0) || a.Attrs["bobr.attempt"] != int64(1) ||
			a.Attrs["bobr.row_id"] != callID || !strings.HasSuffix(ref, "/admin/v1/calls/"+callID+"/capture") ||
			a.Attrs["gen_ai.input.messages"] != nil {
			t.Errorf("attempt span %+v (row %+v)", a, row)
		}
	}) {
		return
	}

	// 3. "The same request without traceparent: X-Bobr-Trace-Id equals X-Bobr-Call-Id without its dashes, and the
	// call span has no parent."
	if !t.Run("03 no caller trace", func(t *testing.T) {
		resp, body := chat(t, srv, callKey, "support.reply", chatBody)
		trace := strings.ReplaceAll(resp.Header.Get(core.HeaderCallID), "-", "")
		if resp.StatusCode != http.StatusOK || len(trace) != 32 || resp.Header.Get(core.HeaderTraceID) != trace {
			t.Fatalf("%d trace %q call %q: %s", resp.StatusCode, resp.Header.Get(core.HeaderTraceID), resp.Header.Get(core.HeaderCallID), body)
		}
		if call, _ := split(t, be.wait(t, srv, trace, 2)); call.ParentSpanID != "" {
			t.Errorf("call span parent %q, want none", call.ParentSpanID)
		}
	}) {
		return
	}

	// 4. "fakeA.Script(fakevendor.Reply{Status: 429}), then one call: one trace with the call span (bobr.fell_back
	// true, bobr.attempts 2, status OK) and two attempt spans: tier 0 on fake-a, status ERROR, error.type
	// rate_limit, no gen_ai.usage.*; tier 1 on fake-b, OK, gen_ai.provider.name anthropic. The gen_ai.usage.cost
	// values of the trace sum to the cost_usd of the call's ledger rows, and no gen_ai.usage.* attribute is on the
	// call span."
	if !t.Run("04 fallback", func(t *testing.T) {
		fakeA.Script(fakevendor.Reply{Status: http.StatusTooManyRequests})
		resp, body := chat(t, srv, callKey, "support.reply", chatBody)
		if resp.StatusCode != http.StatusOK || resp.Header.Get(core.HeaderFellBack) != "true" {
			t.Fatalf("%d fell back %q: %s", resp.StatusCode, resp.Header.Get(core.HeaderFellBack), body)
		}
		step4Call = resp.Header.Get(core.HeaderCallID)
		trace := resp.Header.Get(core.HeaderTraceID)
		spans := be.wait(t, srv, trace, 3)
		call, attempts := split(t, spans)
		if len(spans) != 3 || len(attempts) != 2 {
			t.Fatalf("%d spans, %d attempt spans; want 3 and 2", len(spans), len(attempts))
		}
		if call.Attrs["bobr.fell_back"] != true || call.Attrs["bobr.attempts"] != int64(2) || call.Status != "OK" || hasUsage(call.Attrs) {
			t.Errorf("call span %+v", call)
		}
		first, second := attempts[0], attempts[1]
		if first.Attrs["bobr.tier"] != int64(0) || first.Attrs["bobr.vendor"] != "fake-a" || first.Status != "ERROR" ||
			first.Attrs["error.type"] != "rate_limit" || hasUsage(first.Attrs) {
			t.Errorf("first attempt %+v", first)
		}
		if second.Attrs["bobr.tier"] != int64(1) || second.Attrs["bobr.vendor"] != "fake-b" || second.Status != "OK" ||
			second.Attrs["gen_ai.provider.name"] != "anthropic" {
			t.Errorf("second attempt %+v", second)
		}
		var spanCost, rowCost float64
		for _, s := range spans {
			c, _ := s.Attrs["gen_ai.usage.cost"].(float64)
			spanCost += c
		}
		for _, r := range callRows(t, srv, trace) {
			rowCost += r.CostUSD
		}
		if spanCost != rowCost || rowCost <= 0 {
			t.Errorf("gen_ai.usage.cost sums to %v, the rows' cost_usd to %v", spanCost, rowCost)
		}
	}) {
		return
	}

	// 5. "fakeA.Script(fakevendor.Reply{Delay: 300 * time.Millisecond}), then a streaming call ("stream": true):
	// the call span's gen_ai.response.time_to_first_chunk is at least 0.3 and the attempt span's bobr.ttft_ms at
	// least 300."
	if !t.Run("05 stream", func(t *testing.T) {
		fakeA.Script(fakevendor.Reply{Delay: 300 * time.Millisecond})
		resp, body := chat(t, srv, callKey, "support.reply", `{"model":"small-1","stream":true,"messages":[{"role":"user","content":"Say hi"}]}`)
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("%d: %s", resp.StatusCode, body)
		}
		call, attempts := split(t, be.wait(t, srv, resp.Header.Get(core.HeaderTraceID), 2))
		if ttfc, _ := call.Attrs["gen_ai.response.time_to_first_chunk"].(float64); ttfc < 0.3 {
			t.Errorf("call span time_to_first_chunk %v, want at least 0.3", call.Attrs["gen_ai.response.time_to_first_chunk"])
		}
		if ttft, _ := attempts[0].Attrs["bobr.ttft_ms"].(int64); ttft < 300 {
			t.Errorf("attempt span bobr.ttft_ms %v, want at least 300", attempts[0].Attrs["bobr.ttft_ms"])
		}
	}) {
		return
	}

	// 6. "bobr op add support.secret --group support --sensitive --reason test (add --model small-1 if the command
	// needs it), then a call on support.secret whose user message is acceptance secret 7731: no span of that call
	// has an attribute whose name holds messages or a status description, no body the receiver got holds 7731, and
	// GET /admin/v1/calls/<call id>/capture answers 404."
	if !t.Run("06 sensitive", func(t *testing.T) {
		srv.MustCLI(t, "op", "add", "support.secret", "--group", "support", "--sensitive", "--reason", "test")
		resp, body := chat(t, srv, callKey, "support.secret", `{"model":"small-1","messages":[{"role":"user","content":"`+step6Text+`"}]}`)
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("%d: %s", resp.StatusCode, body)
		}
		callID := resp.Header.Get(core.HeaderCallID)
		step6Trace = resp.Header.Get(core.HeaderTraceID)
		noText(t, be, step6Text, be.wait(t, srv, step6Trace, 2))
		if resp, body := srv.Do(t, "GET", "/admin/v1/calls/"+callID+"/capture", ""); resp.StatusCode != http.StatusNotFound {
			t.Errorf("GET the capture of the sensitive call: %d %s, want 404", resp.StatusCode, body)
		}
	}) {
		return
	}

	// 7. "bobr otel exporter set local --endpoint <receiver URL> --content full --reason test, then a call: the
	// attempt span's gen_ai.input.messages holds the user message and gen_ai.output.messages holds "Hello from the
	// fake vendor.". Set --content ref again."
	if !t.Run("07 full text", func(t *testing.T) {
		srv.MustCLI(t, "otel", "exporter", "set", "local", "--endpoint", rcvURL, "--content", "full", "--reason", "test")
		resp, body := chat(t, srv, callKey, "support.reply", `{"model":"small-1","messages":[{"role":"user","content":"Where is order 4410?"}]}`)
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("%d: %s", resp.StatusCode, body)
		}
		_, attempts := split(t, be.wait(t, srv, resp.Header.Get(core.HeaderTraceID), 2))
		in, _ := attempts[0].Attrs["gen_ai.input.messages"].(string)
		out, _ := attempts[0].Attrs["gen_ai.output.messages"].(string)
		if !strings.Contains(in, "Where is order 4410?") || !strings.Contains(out, "Hello from the fake vendor.") {
			t.Errorf("full: gen_ai.input.messages %q, gen_ai.output.messages %q", in, out)
		}
		srv.MustCLI(t, "otel", "exporter", "set", "local", "--endpoint", rcvURL, "--content", "ref", "--reason", "test")
	}) {
		return
	}

	// 8. "--sample 0.0001, then 20 clean calls and one call that falls back as in step 4, all on operation
	// support.sample so they can be counted: the fallback's trace reaches the receiver, at most one of the 20 clean
	// traces does, and the ledger holds rows for all 21 calls."
	if !t.Run("08 sampling keeps failures", func(t *testing.T) {
		srv.MustCLI(t, "otel", "exporter", "set", "local", "--endpoint", rcvURL, "--sample", "0.0001", "--reason", "test")
		var clean []string
		for range 20 {
			resp, body := chat(t, srv, callKey, "support.sample", chatBody)
			if resp.StatusCode != http.StatusOK {
				t.Fatalf("clean call: %d %s", resp.StatusCode, body)
			}
			clean = append(clean, resp.Header.Get(core.HeaderTraceID))
		}
		fakeA.Script(fakevendor.Reply{Status: http.StatusTooManyRequests})
		resp, body := chat(t, srv, callKey, "support.sample", chatBody)
		if resp.StatusCode != http.StatusOK || resp.Header.Get(core.HeaderFellBack) != "true" {
			t.Fatalf("fallback: %d fell back %q: %s", resp.StatusCode, resp.Header.Get(core.HeaderFellBack), body)
		}
		fallback := resp.Header.Get(core.HeaderTraceID)
		be.wait(t, srv, fallback, 3) // the clean calls went out before it, in its lane, if at all
		kept := 0
		for _, tr := range clean {
			if len(be.trace(tr)) > 0 {
				kept++
			}
		}
		if kept > 1 {
			t.Errorf("%d of 20 clean traces reached the receiver at sample 0.0001, want at most 1", kept)
		}
		calls := map[string]bool{}
		for _, r := range listRows(t, srv, "--op", "support.sample") {
			calls[strings.ReplaceAll(r.CallID, "-", "")] = true
		}
		for _, tr := range append(clean, fallback) {
			if !calls[tr] {
				t.Errorf("the ledger has no row of the call of trace %s", tr)
			}
		}
		if len(calls) != 21 {
			t.Errorf("the ledger holds %d calls on support.sample, want 21", len(calls))
		}
	}) {
		return
	}

	// 9. "Set --sample 1. Make 20 calls with the receiver up and keep their latencies. Close the receiver
	// (connection refused), make 20 calls: each answers 200, and the p95 of their latencies is within 50 ms of the
	// first 20's. bobr otel status --json shows local failing with a last error (poll: the health job runs each
	// second, requirement 3). Then start a new receiver, point local at it with bobr otel exporter set, and bobr
	// otel replay local --since 5m: all 20 traces of the down calls reach it (their trace ids are their call ids
	// without dashes)."
	// The spec restarts the same collector; a closed httptest server cannot start again on its port, so the
	// replay goes to a new receiver.
	if !t.Run("09 backend down", func(t *testing.T) {
		srv.MustCLI(t, "otel", "exporter", "set", "local", "--endpoint", rcvURL, "--sample", "1", "--reason", "test")
		p95 := func() (time.Duration, []string) {
			var took []time.Duration
			var traces []string
			for range 20 {
				start := time.Now()
				resp, body := chat(t, srv, callKey, "support.reply", chatBody)
				took = append(took, time.Since(start))
				if resp.StatusCode != http.StatusOK {
					t.Fatalf("call: %d %s", resp.StatusCode, body)
				}
				traces = append(traces, resp.Header.Get(core.HeaderTraceID))
				if tr := strings.ReplaceAll(resp.Header.Get(core.HeaderCallID), "-", ""); tr != traces[len(traces)-1] {
					t.Fatalf("trace id %s, want the call id without dashes %s", traces[len(traces)-1], tr)
				}
			}
			slices.Sort(took)
			return took[18], traces // the 19th of 20
		}
		up, _ := p95()
		flushNow(t, srv)
		be.down()
		down, downTraces := p95()
		// Only slower counts: observing must not add latency; a faster run is noise.
		if down > up+50*time.Millisecond {
			t.Errorf("p95 with the receiver down %s, with it up %s: want within 50 ms", down, up)
		}
		t.Logf("p95 up %s, down %s", up, down)
		flushNow(t, srv)
		var last core.ExportHealth
		waitFor(t, 10*time.Second, "otel status shows no failing local exporter", func() bool {
			for _, h := range otelStatus(t, srv).Exporters {
				if h.Exporter == "local" && h.LastError != "" && h.LastErrorAt.After(h.LastSuccessAt) {
					last = h
					return true
				}
			}
			return false
		})
		t.Logf("local failing: %s", last.LastError)

		rcvURL = be.up(t)
		srv.MustCLI(t, "otel", "exporter", "set", "local", "--endpoint", rcvURL, "--reason", "test")
		// A replay that sends answers 202 and sends in the background: a dry run first counts what it will send.
		var dry core.ReplayResult
		decodeJSON(t, "otel replay --dry-run", srv.MustCLI(t, "otel", "replay", "local", "--since", "5m", "--dry-run", "--json"), &dry)
		if dry.Calls < 20 || dry.Spans < 40 {
			t.Errorf("replay --dry-run %+v, want the 20 down calls and more", dry)
		}
		srv.MustCLI(t, "otel", "replay", "local", "--since", "5m")
		rcv := be.current()
		waitFor(t, 10*time.Second, "the down calls' traces did not reach the new receiver", func() bool {
			for _, tr := range downTraces {
				if len(rcv.Trace(tr)) < 2 {
					return false
				}
			}
			return true
		})
		// The replay sent step 6's sensitive call again, its spans rebuilt from the rows: they carry no text either.
		waitFor(t, 10*time.Second, "the replay did not send step 6's sensitive call", func() bool { return len(rcv.Trace(step6Trace)) >= 2 })
		noText(t, be, step6Text, rcv.Trace(step6Trace))

		// Observability constraint 3: no body holds a vendor key or a bobr key.
		for _, secret := range []string{"sk-fake-a", "sk-fake-b", srv.AdminKey, keys["call"], keys["read"], keys["change"]} {
			if n := be.holding(secret); n != 0 {
				t.Errorf("%d bodies hold the secret %.12s...", n, secret)
			}
		}
	}) {
		return
	}

	// 10. "POST /otlp/v1/traces with Authorization: Bearer <call key>, Content-Type: application/json and the body of
	// examples/otel/fixtures/genai-chat.json: 200 with no partialSuccess rejections, and bobr calls list --where
	// 'source:otel' --json returns one row: operation shop-api.chat, model small-1, input_tokens equal to the span's
	// input minus its cache read and cache write, cache_read_tokens the span's, cost_source estimate (small-1 has no
	// cache price, so bobr bills the cache tokens at its input price and marks the cost an estimate),
	// vendor_cost_usd the span's gen_ai.usage.cost, trusted false, caller the call key's name, and the span's
	// trace_id. The same post again adds no row, and bobr otel status --json counts one duplicate."
	if !t.Run("10 ingest OTLP JSON", func(t *testing.T) {
		body := fixture(t, "genai-chat.json")
		span := fixtureSpan(t, "genai-chat.json", "chat small-1")
		post := func() {
			resp, out := ingest(t, srv, callKey, body)
			var answer struct {
				PartialSuccess *struct {
					RejectedSpans json.Number `json:"rejectedSpans"`
				} `json:"partialSuccess"`
			}
			decodeJSON(t, "ingest answer", string(out), &answer)
			if resp.StatusCode != http.StatusOK || (answer.PartialSuccess != nil && answer.PartialSuccess.RejectedSpans != "" &&
				answer.PartialSuccess.RejectedSpans != "0") {
				t.Fatalf("ingest: %d %s", resp.StatusCode, out)
			}
		}
		post()
		rows := listRows(t, srv, "--where", "source:otel")
		if len(rows) != 1 {
			t.Fatalf("calls list --where source:otel: %d rows, want 1: %+v", len(rows), rows)
		}
		r := rows[0]
		in, read, write := span["gen_ai.usage.input_tokens"].(int64), span["gen_ai.usage.cache_read.input_tokens"].(int64),
			span["gen_ai.usage.cache_write.input_tokens"].(int64)
		if r.Operation != "shop-api.chat" || r.Model != "small-1" || r.Usage.InputTokens != in-read-write || r.Usage.CacheReadTokens != read ||
			r.CostSource != core.CostSource("estimate") || r.Usage.VendorCostUSD == nil || *r.Usage.VendorCostUSD != span["gen_ai.usage.cost"] ||
			r.Trusted || r.Caller != keyNames["call"] || r.TraceID != span["trace_id"] {
			t.Errorf("ingested row %+v (usage %+v), want it to follow the span %v", r, r.Usage, span)
		}
		before := otelStatus(t, srv).Ingest.Counts["duplicate"]
		post()
		if rows := listRows(t, srv, "--where", "source:otel"); len(rows) != 1 {
			t.Errorf("the same post again: %d rows, want 1", len(rows))
		}
		waitFor(t, 10*time.Second, "otel status counts no duplicate", func() bool {
			return otelStatus(t, srv).Ingest.Counts["duplicate"] == before+1
		})
		if before != 0 {
			t.Errorf("duplicates before the second post: %d, want 0", before)
		}
	}) {
		return
	}

	// 11. "Post each of examples/otel/fixtures/{vercel-ai,openinference,langfuse,openllmetry-legacy,bobr-sdk}.json
	// to /otlp/v1/traces with the call key: within 10 seconds one new row per file, with the tokens and cost in
	// examples/otel/fixtures/expected.json, and the Vercel AI file's outer ai.generateText span counted as
	// skipped_outer_span, not stored."
	// The spec sends these through a collector, which re-encodes them as protobuf: vercel-ai.json goes as protobuf,
	// the other four as JSON.
	if !t.Run("11 ingest five families", func(t *testing.T) {
		var expected map[string]json.RawMessage
		decodeJSON(t, "expected.json", string(fixture(t, "expected.json")), &expected)
		for _, file := range []string{"vercel-ai.json", "openinference.json", "langfuse.json", "openllmetry-legacy.json", "bobr-sdk.json"} {
			var want struct {
				Outcomes map[string]int64 `json:"outcomes"`
				Row      map[string]any   `json:"row"`
			}
			decodeJSON(t, "expected.json "+file, string(expected[file]), &want)
			body := fixture(t, file)
			header := []string{}
			if file == "vercel-ai.json" {
				export, err := otlp.DecodeJSON(body)
				if err != nil {
					t.Fatal(err)
				}
				if body, err = proto.Marshal(export); err != nil {
					t.Fatal(err)
				}
				header = []string{"Content-Type", "application/x-protobuf"}
			}
			before := otelStatus(t, srv).Ingest.Counts
			resp, out := ingest(t, srv, callKey, body, header...)
			if resp.StatusCode != http.StatusOK {
				t.Fatalf("%s: %d %q", file, resp.StatusCode, out)
			}
			export, _ := otlp.DecodeJSON(fixture(t, file))
			traceID := hex.EncodeToString(export.GetResourceSpans()[0].GetScopeSpans()[0].GetSpans()[0].GetTraceId())
			var rows []core.CallRow
			waitFor(t, 10*time.Second, file+": no row", func() bool {
				rows = callRows(t, srv, traceID)
				return len(rows) > 0
			})
			if len(rows) != 1 {
				t.Errorf("%s: %d rows, want 1", file, len(rows))
				continue
			}
			r := rows[0]
			got := map[string]any{
				"operation": r.Operation, "model": r.Model, "input_tokens": r.Usage.InputTokens, "cache_read_tokens": r.Usage.CacheReadTokens,
				"cache_write_tokens": r.Usage.CacheWriteTokens, "reasoning_tokens": r.Usage.ReasoningTokens, "output_tokens": r.Usage.OutputTokens,
				"vendor_cost_usd": r.Usage.VendorCostUSD, "cost_source": r.CostSource, "cost_usd": r.CostUSD, "finish_reason": r.FinishReason,
				"session_id": r.SessionID, "unit_key": r.UnitKey, "tenant": r.Tenant, "prompt_name": r.PromptName, "prompt_version": r.PromptVersion,
			}
			for k, w := range want.Row {
				var g any
				b, _ := json.Marshal(got[k])
				_ = json.Unmarshal(b, &g)
				if gf, ok := g.(float64); ok {
					if wf, ok := w.(float64); ok && math.Abs(gf-wf) < 1e-12 {
						continue
					}
				}
				if fmt.Sprint(g) != fmt.Sprint(w) {
					t.Errorf("%s: %s = %v, want %v", file, k, g, w)
				}
			}
			waitFor(t, 10*time.Second, file+": the ingest outcomes", func() bool {
				after := otelStatus(t, srv).Ingest.Counts
				for outcome, n := range want.Outcomes {
					if after[outcome]-before[outcome] != n {
						return false
					}
				}
				return true
			})
		}
		if rows := listRows(t, srv, "--where", "source:otel"); len(rows) != 6 {
			t.Errorf("%d rows from ingest, want 6: the outer span is not stored", len(rows))
		}
	}) {
		return
	}

	// 12. "Post every body the receiver got from bobr (bobr's own spans, protobuf as received, with its
	// Content-Encoding) to /otlp/v1/traces with the call key: each answers 200, no row is added, and the status's
	// skipped_gateway grows by the number of posted spans that carry bobr.call_id (every call and attempt span; the
	// bobr.test span carries none)."
	// And observability constraint 5: the receiver got no span of an ingested row (no relay).
	if !t.Run("12 loop guard", func(t *testing.T) {
		rowsBefore := len(listRows(t, srv))
		before := otelStatus(t, srv).Ingest.Counts["skipped_gateway"]
		var marked, test int64
		bodies := be.sent()
		for _, b := range bodies {
			var export coltracepb.ExportTraceServiceRequest
			if err := proto.Unmarshal(b.plain, &export); err != nil {
				t.Fatalf("a body bobr sent is not OTLP protobuf (%s): %v", b.contentType, err)
			}
			for _, rs := range export.GetResourceSpans() {
				for _, ss := range rs.GetScopeSpans() {
					for _, s := range ss.GetSpans() {
						if s.GetName() == "bobr.test" {
							test++
						}
						if slices.ContainsFunc(s.GetAttributes(), func(kv *commonKV) bool { return kv.GetKey() == "bobr.call_id" }) {
							marked++
						}
					}
				}
			}
			header := []string{"Content-Type", b.contentType}
			if b.encoding != "" {
				header = append(header, "Content-Encoding", b.encoding)
			}
			if resp, out := ingest(t, srv, callKey, b.raw, header...); resp.StatusCode != http.StatusOK {
				t.Fatalf("posting back a body bobr sent: %d %q", resp.StatusCode, out)
			}
		}
		if test == 0 || marked == 0 {
			t.Fatalf("%d bodies: %d spans carry bobr.call_id and %d are bobr.test; want both", len(bodies), marked, test)
		}
		if n := len(listRows(t, srv)); n != rowsBefore {
			t.Errorf("posting back bobr's own spans: %d rows, were %d", n, rowsBefore)
		}
		waitFor(t, 10*time.Second, fmt.Sprintf("skipped_gateway did not grow by %d", marked), func() bool {
			return otelStatus(t, srv).Ingest.Counts["skipped_gateway"]-before == marked
		})

		flushNow(t, srv)
		ingested := map[string]bool{}
		for _, r := range listRows(t, srv, "--where", "source:otel") {
			ingested[r.TraceID] = true
		}
		for _, s := range be.spans() {
			if ingested[s.TraceID] {
				t.Errorf("the receiver got span %s of the ingested trace %s", s.Name, s.TraceID)
			}
		}
	}) {
		return
	}

	// 13. "No key: 401. A revoked key (bobr key create, then bobr key revoke <id>): 401. A 9 MiB body: 413."
	if !t.Run("13 ingest auth and size", func(t *testing.T) {
		body := fixture(t, "genai-chat.json")
		if resp, out := srv.Do(t, "POST", "/otlp/v1/traces", string(body), "Authorization", ""); resp.StatusCode != http.StatusUnauthorized {
			t.Errorf("no key: %d %s, want 401", resp.StatusCode, out)
		}
		var gone struct {
			Key    string      `json:"key"`
			APIKey core.APIKey `json:"api_key"`
		}
		decodeJSON(t, "key create", srv.MustCLI(t, "key", "create", "gone", "--role", "call", "--json"), &gone)
		srv.MustCLI(t, "key", "revoke", gone.APIKey.ID, "--reason", "test")
		if resp, out := ingest(t, srv, gone.Key, body); resp.StatusCode != http.StatusUnauthorized {
			t.Errorf("a revoked key: %d %s, want 401", resp.StatusCode, out)
		}
		if resp, out := ingest(t, srv, callKey, bytes.Repeat([]byte{0}, 9<<20), "Content-Type", "application/x-protobuf"); resp.StatusCode != http.StatusRequestEntityTooLarge {
			t.Errorf("a 9 MiB body: %d %q, want 413", resp.StatusCode, out)
		}
	}) {
		return
	}

	// 14. "bobr query --measure calls,errors,cost_usd --by vendor --since 1h --json: per vendor, calls equals the
	// distinct call ids, errors the rows whose status is not ok, and cost_usd the sum of cost_usd to the
	// nano-dollar, all counted from bobr calls list --since 1h --json paged to the end. bobr query --measure
	// attempts --by tier --since 1h --json shows step 4's fallback in tier 1. bobr query --calls --measure
	// fallback_rate --where 'operation:support.reply' --since 1h --json equals the calls that fell back over the
	// calls, counted from the same list."
	var fakeAErrors map[string]bool // step 14's error rows on fake-a, for step 18
	if !t.Run("14 query", func(t *testing.T) {
		list := listRows(t, srv, "--since", "1h")
		type sums struct {
			calls  map[string]bool
			errors int
			cost   float64
		}
		byVendor := map[string]*sums{}
		byTier := map[string]float64{}
		fakeAErrors = map[string]bool{}
		step4Tier1 := false
		for _, r := range list {
			s := byVendor[r.Vendor]
			if s == nil {
				s = &sums{calls: map[string]bool{}}
				byVendor[r.Vendor] = s
			}
			s.calls[r.CallID] = true
			if r.Status != "ok" {
				s.errors++
				if r.Vendor == "fake-a" {
					fakeAErrors[r.ID] = true
				}
			}
			s.cost += r.CostUSD
			byTier[strconv.Itoa(r.Tier)]++
			step4Tier1 = step4Tier1 || (r.CallID == step4Call && r.Tier == 1)
		}
		res := query(t, srv, "query", "--measure", "calls,errors,cost_usd", "--by", "vendor", "--since", "1h")
		if len(res.Rows) != len(byVendor) || len(byVendor) < 2 {
			t.Fatalf("query rows %+v; the call list has %d rows on %d vendors", res.Rows, len(list), len(byVendor))
		}
		for _, r := range res.Rows {
			s := byVendor[r.Keys[0]]
			if s == nil {
				t.Fatalf("query row %v names no vendor of the call list", r.Keys)
			}
			got := fmt.Sprintf("%v %v %.9f", val(r.Values[0]), val(r.Values[1]), val(r.Values[2]))
			if want := fmt.Sprintf("%d %d %.9f", len(s.calls), s.errors, s.cost); got != want {
				t.Errorf("vendor %s: query %s, call list %s", r.Keys[0], got, want)
			}
		}

		res = query(t, srv, "query", "--measure", "attempts", "--by", "tier", "--since", "1h")
		tiers := map[string]float64{}
		for _, r := range res.Rows {
			tiers[r.Keys[0]] = val(r.Values[0])
		}
		if !step4Tier1 || tiers["1"] < 1 || fmt.Sprint(tiers) != fmt.Sprint(byTier) {
			t.Errorf("attempts by tier %v, the call list %v: want step 4's fallback in tier 1", tiers, byTier)
		}

		calls, fellBack := map[string]bool{}, map[string]bool{}
		for _, r := range list {
			if r.Operation == "support.reply" {
				calls[r.CallID] = true
				if r.FellBack && r.Status == "ok" {
					fellBack[r.CallID] = true
				}
			}
		}
		res = query(t, srv, "query", "--calls", "--measure", "fallback_rate", "--where", "operation:support.reply", "--since", "1h")
		want := float64(len(fellBack)) / float64(len(calls))
		if got := val(res.Totals.Values[0]); len(fellBack) == 0 || math.Abs(got-want) > 1e-12 {
			t.Errorf("fallback_rate %v, want %d calls that fell back over %d calls", got, len(fellBack), len(calls))
		}
	}) {
		return
	}

	// 15. "Read small-1's prices from the registry. If it has no cache-read price below its input price, set one
	// first with the foundation's price command (for example 0.1 USD per million), so the check cannot pass on 0.
	// Then fakeA.Script twice with Usage{Prompt: 1000, Completion: 10, Cached: 800} and make two calls on a new
	// operation support.cache: bobr query --measure cache_share,cache_savings_usd --where 'operation:support.cache'
	// --since 1h --json gives cache_share 0.8 and cache_savings_usd = 2 x 800 x (input price - cache read price) /
	// 1,000,000."
	if !t.Run("15 cache", func(t *testing.T) {
		price := func() core.Price {
			var m struct {
				Spec struct {
					Price core.Price `json:"price"`
				} `json:"spec"`
			}
			decodeJSON(t, "get model", srv.MustCLI(t, "get", "model", "small-1", "--json"), &m)
			return m.Spec.Price
		}
		p := price()
		if p.CacheRead <= 0 || p.CacheRead >= p.Input {
			srv.MustCLI(t, "price", "set", "small-1", "--cache-read", "0.1", "--reason", "test")
			p = price()
		}
		if p.CacheRead <= 0 || p.CacheRead >= p.Input {
			t.Fatalf("small-1's price %+v: want a cache-read price below the input price", p)
		}
		fakeA.Script(fakevendor.Reply{Usage: &fakevendor.Usage{Prompt: 1000, Completion: 10, Cached: 800}})
		fakeA.Script(fakevendor.Reply{Usage: &fakevendor.Usage{Prompt: 1000, Completion: 10, Cached: 800}})
		for range 2 {
			if resp, body := chat(t, srv, callKey, "support.cache", chatBody); resp.StatusCode != http.StatusOK {
				t.Fatalf("call on support.cache: %d %s", resp.StatusCode, body)
			}
		}
		res := query(t, srv, "query", "--measure", "cache_share,cache_savings_usd", "--where", "operation:support.cache", "--since", "1h")
		share, savings := val(res.Totals.Values[0]), val(res.Totals.Values[1])
		want := 2 * 800 * (p.Input - p.CacheRead) / 1e6
		if math.Abs(share-0.8) > 1e-12 || math.Abs(savings-want) > 1e-12 {
			t.Errorf("cache_share %v, cache_savings_usd %v; want 0.8 and %v (price %+v)", share, savings, want, p)
		}
	}) {
		return
	}

	// 16. "One call each on 12 new operations load.op01 to load.op12: bobr query --measure calls --by operation
	// --where 'operation:load.*' --limit 5 --since 1h --json returns 6 rows, the last _other with 7, and the 6 sum
	// to 12."
	if !t.Run("16 top N and Others", func(t *testing.T) {
		for i := 1; i <= 12; i++ {
			if resp, body := chat(t, srv, callKey, fmt.Sprintf("load.op%02d", i), chatBody); resp.StatusCode != http.StatusOK {
				t.Fatalf("call on load.op%02d: %d %s", i, resp.StatusCode, body)
			}
		}
		res := query(t, srv, "query", "--measure", "calls", "--by", "operation", "--where", "operation:load.*", "--limit", "5", "--since", "1h")
		sum := 0.0
		for _, r := range res.Rows {
			sum += val(r.Values[0])
		}
		if len(res.Rows) != 6 || res.Rows[5].Keys[0] != "_other" || val(res.Rows[5].Values[0]) != 7 || sum != 12 {
			t.Errorf("rows %+v: want 6, the last _other with 7, summing to 12", res.Rows)
		}
	}) {
		return
	}

	// 17. "bobr query --measure calls --by operation --since 10m --compare previous --order delta:calls --json: every
	// row has previous and delta, ordered by delta, highest first. bobr explain cost --since 10m --json gives the
	// same ranking as bobr query --measure cost_usd --by operation --since 10m --compare previous --order
	// delta:cost_usd --json."
	if !t.Run("17 compare and explain", func(t *testing.T) {
		res := query(t, srv, "query", "--measure", "calls", "--by", "operation", "--since", "10m", "--compare", "previous", "--order", "delta:calls")
		if len(res.Rows) < 2 {
			t.Fatalf("rows %+v, want one per operation", res.Rows)
		}
		for i, r := range res.Rows {
			if len(r.Previous) != 1 || len(r.Delta) != 1 || r.Previous[0] == nil || r.Delta[0] == nil {
				t.Errorf("row %v has no previous or delta: %+v", r.Keys, r)
				continue
			}
			if i > 0 && r.Keys[0] != "_other" && val(r.Delta[0]) > val(res.Rows[i-1].Delta[0]) {
				t.Errorf("row %v (delta %v) after %v (delta %v): want highest first", r.Keys, val(r.Delta[0]), res.Rows[i-1].Keys, val(res.Rows[i-1].Delta[0]))
			}
		}
		keys := func(res core.QueryResult) []string {
			var out []string
			for _, r := range res.Rows {
				out = append(out, r.Keys[0])
			}
			return out
		}
		explain := query(t, srv, "explain", "cost", "--since", "10m")
		written := query(t, srv, "query", "--measure", "cost_usd", "--by", "operation", "--since", "10m", "--compare", "previous", "--order", "delta:cost_usd")
		if len(explain.Rows) == 0 || !slices.Equal(keys(explain), keys(written)) {
			t.Errorf("explain cost ranks %v, the query %v", keys(explain), keys(written))
		}
	}) {
		return
	}

	// 18. "bobr calls list --where 'vendor:fake-a status:error' --since 1h --json: exactly the rows step 14 counted as
	// errors on fake-a (compare the sets of row ids)."
	if !t.Run("18 drill-through", func(t *testing.T) {
		got := map[string]bool{}
		for _, r := range listRows(t, srv, "--where", "vendor:fake-a status:error", "--since", "1h") {
			got[r.ID] = true
		}
		if len(fakeAErrors) == 0 || fmt.Sprint(got) != fmt.Sprint(fakeAErrors) {
			t.Errorf("drill-through rows %v, step 14's errors on fake-a %v", got, fakeAErrors)
		}
	}) {
		return
	}

	// 19. "bobr view save errs --measure error_rate --by vendor --since 24h: bobr view show errs --json holds window
	// 24h and no since; bobr query --view errs --json gives the same rows as the same query written out, and bobr
	// view list --json shows errs as personal. With the read key, bobr view save team --shared --measure calls
	// --since 1h exits 5 with a 403; with the change key it exits 0."
	if !t.Run("19 saved view", func(t *testing.T) {
		srv.MustCLI(t, "view", "save", "errs", "--measure", "error_rate", "--by", "vendor", "--since", "24h")
		var shown struct {
			Owner string         `json:"owner"`
			Query map[string]any `json:"query"`
		}
		decodeJSON(t, "view show", srv.MustCLI(t, "view", "show", "errs", "--json"), &shown)
		if _, since := shown.Query["since"]; shown.Query["window"] != "24h" || since {
			t.Errorf("view show errs: query %v, want window 24h and no since", shown.Query)
		}
		viewed := query(t, srv, "query", "--view", "errs")
		written := query(t, srv, "query", "--measure", "error_rate", "--by", "vendor", "--since", "24h")
		if len(written.Rows) == 0 || rowsText(viewed.Rows) != rowsText(written.Rows) {
			t.Errorf("query --view errs rows %s, written out %s", rowsText(viewed.Rows), rowsText(written.Rows))
		}
		var keyList []core.APIKey
		decodeJSON(t, "key list", srv.MustCLI(t, "key", "list", "--json"), &keyList)
		admin := ""
		for _, k := range keyList {
			if strings.HasPrefix(srv.AdminKey, k.Prefix) && k.Role == core.RoleAdmin {
				admin = k.Name
			}
		}
		var views struct {
			Views []core.View `json:"views"`
		}
		decodeJSON(t, "view list", srv.MustCLI(t, "view", "list", "--json"), &views)
		if !slices.ContainsFunc(views.Views, func(v core.View) bool { return v.Name == "errs" && v.Owner != "" && v.Owner == admin }) {
			t.Errorf("view list %+v: want errs owned by the admin key %q", views.Views, admin)
		}
		out, code := cli(t, srv, keys["read"], "view", "save", "team", "--shared", "--measure", "calls", "--since", "1h", "--json")
		var refused struct {
			Error struct {
				Code    string `json:"code"`
				Message string `json:"message"`
			} `json:"error"`
		}
		decodeJSON(t, "a refused view save", out, &refused)
		if code != 5 || refused.Error.Code != "forbidden" {
			t.Errorf("view save --shared with the read key: exit %d, %s; want 5 and a 403", code, out)
		}
		mustCLI(t, srv, keys["change"], "view", "save", "team", "--shared", "--measure", "calls", "--since", "1h")
	}) {
		return
	}

	// 20. "As admin: bobr secret set hook-secret --value hook-key --reason test and bobr channel set hook --type
	// webhook --url <fakeA.URL>/hook/alerts --secret hook-secret --reason test. With the change key: bobr set alert
	// support-errors --spec '{...}' --reason test. bobr set alert bad --spec '{...,"notify":["nope"]}' --reason test
	// exits 5 and its error names channel nope. fakeA.SetDefault(fakevendor.Reply{Status: 500}) and the same for
	// fakeB, then 10 calls on support.alert: within 30 seconds exactly one request at /hook/alerts in
	// fakeA.Requests(), its body a notification with kind alert and data.state firing, its X-Bobr-Signature equal
	// to sha256= and the hex HMAC-SHA256 of the body keyed with hook-key; three seconds later still exactly one,
	// though two processes run the alerts job; bobr alert status --json shows it firing. Set both defaults back with
	// fakevendor.Reply{}, make 30 good calls on support.alert (10 errors in 40): within 30 seconds one more request,
	// with data.state resolved. bobr alert mute support-errors --for 1h --reason test adds exactly one audit row for
	// the alert." A change key's write also names who it is for.
	if !t.Run("20 alert", func(t *testing.T) {
		srv.MustCLI(t, "secret", "set", "hook-secret", "--value", "hook-key", "--reason", "test")
		srv.MustCLI(t, "channel", "set", "hook", "--type", "webhook", "--url", fakeA.URL+"/hook/alerts", "--secret", "hook-secret", "--reason", "test")
		mustCLI(t, srv, keys["change"], "set", "alert", "support-errors", "--spec",
			`{"measure":"error_rate","where":"operation:support.alert","window":"5m","condition":{"op":">","value":0.5},"min_calls":5,"for":"0s","notify":["hook"]}`,
			"--reason", "test", "--on-behalf-of", "OPS-1")
		out, code := cli(t, srv, keys["change"], "set", "alert", "bad", "--spec",
			`{"measure":"error_rate","window":"5m","condition":{"op":">","value":0.5},"notify":["nope"]}`, "--reason", "test", "--on-behalf-of", "OPS-1", "--json")
		if code != 5 || !strings.Contains(out, "nope") {
			t.Errorf("an alert that notifies channel nope: exit %d, %s; want 5 naming nope", code, out)
		}

		hooks := func() []fakevendor.Request {
			var out []fakevendor.Request
			for _, r := range fakeA.Requests() {
				if r.Path == "/hook/alerts" {
					out = append(out, r)
				}
			}
			return out
		}
		notification := func(r fakevendor.Request) (kind, state string) {
			var n struct {
				Kind string `json:"kind"`
				Data struct {
					State string `json:"state"`
				} `json:"data"`
			}
			decodeJSON(t, "notification", string(r.Body), &n)
			mac := hmac.New(sha256.New, []byte("hook-key"))
			mac.Write(r.Body)
			if want := "sha256=" + hex.EncodeToString(mac.Sum(nil)); r.Header.Get(core.HeaderSignature) != want {
				t.Errorf("X-Bobr-Signature %q, want %q", r.Header.Get(core.HeaderSignature), want)
			}
			return n.Kind, n.Data.State
		}
		// Each call goes to one of the two processes in turn.
		procs := []*servertest.Server{srv, srv2}
		calls := func(n int, wantOK bool) {
			for i := range n {
				resp, body := chat(t, procs[i%2], callKey, "support.alert", chatBody)
				if (resp.StatusCode == http.StatusOK) != wantOK {
					t.Fatalf("call %d on support.alert: %d %s", i+1, resp.StatusCode, body)
				}
			}
		}

		fakeA.SetDefault(fakevendor.Reply{Status: http.StatusInternalServerError})
		fakeB.SetDefault(fakevendor.Reply{Status: http.StatusInternalServerError})
		calls(10, false)
		lastFailure := time.Now()
		waitFor(t, 30*time.Second, "no request at /hook/alerts", func() bool { return len(hooks()) >= 1 })
		if h := hooks(); len(h) != 1 {
			t.Fatalf("%d requests at /hook/alerts, want 1", len(h))
		}
		if kind, state := notification(hooks()[0]); kind != "alert" || state != "firing" {
			t.Errorf("the notification: kind %q, data.state %q; want alert and firing", kind, state)
		}
		time.Sleep(3 * time.Second)
		if h := hooks(); len(h) != 1 {
			t.Fatalf("three seconds later, with two processes running the alerts job: %d requests at /hook/alerts, want 1", len(h))
		}
		var status struct {
			Alerts []struct {
				Name   string            `json:"name"`
				States []core.AlertState `json:"states"`
			} `json:"alerts"`
		}
		decodeJSON(t, "alert status", srv.MustCLI(t, "alert", "status", "support-errors", "--json"), &status)
		if len(status.Alerts) != 1 || len(status.Alerts[0].States) != 1 || status.Alerts[0].States[0].State != "firing" {
			t.Errorf("alert status %+v, want support-errors firing", status.Alerts)
		}

		fakeA.SetDefault(fakevendor.Reply{})
		fakeB.SetDefault(fakevendor.Reply{})
		// Each process's circuit on fake-a and fake-b opened after its fifth straight failure, for the one-second
		// cool-down of shortCoolDown. The good calls wait it out, so none of them is refused.
		time.Sleep(time.Until(lastFailure.Add(1100 * time.Millisecond)))
		calls(30, true)
		waitFor(t, 30*time.Second, "no second request at /hook/alerts", func() bool { return len(hooks()) >= 2 })
		if h := hooks(); len(h) != 2 {
			t.Errorf("%d requests at /hook/alerts, want 2", len(h))
		} else if kind, state := notification(h[1]); kind != "alert" || state != "resolved" {
			t.Errorf("the second notification: kind %q, data.state %q; want alert and resolved", kind, state)
		}
		// The second process served half the calls: the ledger holds all 40, not only the first process's 20.
		var n float64
		waitFor(t, 10*time.Second, "the ledger holds fewer than the 40 calls on support.alert", func() bool {
			res := query(t, srv, "query", "--calls", "--measure", "calls", "--where", "operation:support.alert", "--since", "1h")
			n = val(res.Totals.Values[0])
			return n >= 40
		})
		if n != 40 {
			t.Errorf("the ledger holds %v calls on support.alert, want 40", n)
		}

		audit := func() int {
			var a struct {
				Changes []core.Change `json:"changes"`
			}
			decodeJSON(t, "audit list", srv.MustCLI(t, "audit", "list", "--kind", "alert", "--name", "support-errors", "--json"), &a)
			return len(a.Changes)
		}
		before := audit()
		srv.MustCLI(t, "alert", "mute", "support-errors", "--for", "1h", "--reason", "test")
		if after := audit(); after != before+1 {
			t.Errorf("alert mute: %d audit rows for the alert, were %d; want one more", after, before)
		}
	}) {
		return
	}

	// 21. "GET /metrics with the read key: 200 and the Prometheus text format, with a bobr_calls_total sample labeled
	// project="demo", operation="support.reply", status="ok" above 0, a bobr_gateway_overhead_seconds_bucket line,
	// and a bobr_otel_export_spans_total sample labeled project="demo", exporter="local", outcome="sent" (match the
	// name and the labels in any order). Without a key: 401. With the call key: 403."
	t.Run("21 metrics", func(t *testing.T) {
		resp, body := srv.Do(t, "GET", "/metrics", "", "Authorization", "Bearer "+keys["read"])
		if resp.StatusCode != http.StatusOK || !strings.HasPrefix(resp.Header.Get("Content-Type"), "text/plain; version=0.0.4") {
			t.Fatalf("GET /metrics: %d %q", resp.StatusCode, resp.Header.Get("Content-Type"))
		}
		text := string(body)
		if v, ok := metricSample(text, "bobr_calls_total", map[string]string{"project": "demo", "operation": "support.reply", "status": "ok"}); !ok || v <= 0 {
			t.Errorf("bobr_calls_total for support.reply ok: %v %v", v, ok)
		}
		if !strings.Contains(text, "\nbobr_gateway_overhead_seconds_bucket{") {
			t.Errorf("no bobr_gateway_overhead_seconds_bucket line")
		}
		if _, ok := metricSample(text, "bobr_otel_export_spans_total", map[string]string{"project": "demo", "exporter": "local", "outcome": "sent"}); !ok {
			t.Errorf("no bobr_otel_export_spans_total sample for local sent")
		}
		if resp, _ := srv.Do(t, "GET", "/metrics", "", "Authorization", ""); resp.StatusCode != http.StatusUnauthorized {
			t.Errorf("GET /metrics without a key: %d, want 401", resp.StatusCode)
		}
		if resp, _ := srv.Do(t, "GET", "/metrics", "", "Authorization", "Bearer "+callKey); resp.StatusCode != http.StatusForbidden {
			t.Errorf("GET /metrics with the call key: %d, want 403", resp.StatusCode)
		}
	})
}
