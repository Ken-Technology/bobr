// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package traces_test

import (
	"bytes"
	"cmp"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/api"
	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/fakevendor"
	"github.com/Ken-Technology/bobr/internal/otel"
	"github.com/Ken-Technology/bobr/internal/otel/oteltest"
	"github.com/Ken-Technology/bobr/internal/otlp"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
	"github.com/Ken-Technology/bobr/internal/traces"
	commonpb "github.com/Ken-Technology/bobr/third_party/opentelemetry-proto/gen/common/v1"
)

// The trace acceptance (observability task 59), steps 1 to 24, as one test on one server and one database. The
// Docker run has a real OpenTelemetry Collector, two bobr containers and the app in a browser; here the trace backend
// is an oteltest receiver behind a proxy that keeps every body bobr sent, the apps' spans are the fixtures under
// examples/traces posted by a copy of examples/traces/post, and the second container is a second in-process server
// on the same database.

// The trace and span ids of examples/traces/agent-run.json.
const (
	T  = "0af7651916cd43dd8448eb211c80319c"
	S1 = "b7ad6b7169203331" // invoke_agent support-bot
	S2 = "00f067aa0ba90201" // chat, a model call with usage: an otel row
	S3 = "00f067aa0ba90202" // execute_tool lookup_order
	S4 = "00f067aa0ba90203" // retrieval
	S5 = "00f067aa0ba90204" // execute_tool refund, failed
	S6 = "00f067aa0ba90205" // chat to bobr: the gateway call's parent
)

const chatBody = `{"model":"small-1","messages":[{"role":"user","content":"Say hi"}]}`

// fastJobs runs every observability job each second, the floor, so summaries, rollups and alerts move within the
// test's waits instead of once a minute.
func fastJobs(p *api.Parts) {
	for i := range p.Jobs {
		if strings.HasPrefix(p.Jobs[i].Name, "observability.") {
			p.Jobs[i].Every = time.Second
		}
	}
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

// sameJSON reports whether a and b are the same JSON value once decoded.
func sameJSON(a, b any) bool {
	norm := func(v any) any {
		raw, ok := v.(string)
		if !ok {
			var err error
			b, err := json.Marshal(v)
			if err != nil {
				return nil
			}
			raw = string(b)
		}
		var out any
		if json.Unmarshal([]byte(raw), &out) != nil {
			return raw
		}
		return out
	}
	return reflect.DeepEqual(norm(a), norm(b))
}

// basic is the Authorization a Langfuse SDK sends: Basic auth with any public key and the bobr key as the password.
func basic(key string) string {
	return "Basic " + base64.StdEncoding.EncodeToString([]byte("pk-any:"+key))
}

// postOpts are the poster's flags: the key it sends, --shift, --path and --basic.
type postOpts struct {
	Key   string        // the call key; "" sends no Authorization
	Shift time.Duration // the first span starts this long before now
	Path  string        // default /otlp/v1/traces
	Basic bool          // Basic pk-any:<key> instead of Bearer <key>
}

// postFixture is the poster examples/traces/post, copied (a main package cannot be imported; this package has
// a post of its own, so it is named postFixture): it reads an OTLP JSON
// file under examples/traces, moves every time in it so its first span starts now, or opts.Shift earlier, and
// posts it.
func postFixture(t *testing.T, srv *servertest.Server, file string, opts postOpts) (*http.Response, []byte) {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("..", "..", "examples", "traces", file))
	if err != nil {
		t.Fatal(err)
	}
	body, err := shiftTimes(raw, time.Now().Add(-opts.Shift))
	if err != nil {
		t.Fatalf("%s: %v", file, err)
	}
	auth := ""
	switch {
	case opts.Key != "" && opts.Basic:
		auth = basic(opts.Key)
	case opts.Key != "":
		auth = "Bearer " + opts.Key
	}
	return srv.Do(t, "POST", cmp.Or(opts.Path, "/otlp/v1/traces"), string(body), "Authorization", auth)
}

// mustPost is post that fails t unless the answer is 200.
func mustPost(t *testing.T, srv *servertest.Server, file string, opts postOpts) {
	t.Helper()
	if resp, body := postFixture(t, srv, file, opts); resp.StatusCode != http.StatusOK {
		t.Fatalf("post %s: %d %s", file, resp.StatusCode, body)
	}
}

// stamp is one time of an OTLP JSON body: the object that holds it, its key and its nanoseconds.
type stamp struct {
	obj map[string]any
	key string
	ns  int64
}

// shiftTimes moves every time of an OTLP JSON body by the same amount, so the earliest start is start.
// A time keeps its form: a string stays a string, a number a number.
func shiftTimes(raw []byte, start time.Time) ([]byte, error) {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var doc any
	if err := dec.Decode(&doc); err != nil {
		return nil, err
	}
	var stamps []stamp
	if err := collect(doc, &stamps); err != nil {
		return nil, err
	}
	var by int64 // the earliest start moves the most forward
	found := false
	for _, s := range stamps {
		if d := start.UnixNano() - s.ns; s.key == "startTimeUnixNano" && (!found || d > by) {
			by, found = d, true
		}
	}
	for _, s := range stamps {
		v := strconv.FormatInt(s.ns+by, 10)
		if _, isString := s.obj[s.key].(string); isString {
			s.obj[s.key] = v
		} else {
			s.obj[s.key] = json.Number(v)
		}
	}
	return json.Marshal(doc)
}

// collect adds every startTimeUnixNano, endTimeUnixNano and timeUnixNano of v to stamps.
func collect(v any, stamps *[]stamp) error {
	switch x := v.(type) {
	case map[string]any:
		for k, e := range x {
			if k != "startTimeUnixNano" && k != "endTimeUnixNano" && k != "timeUnixNano" {
				if err := collect(e, stamps); err != nil {
					return err
				}
				continue
			}
			ns, err := strconv.ParseInt(fmt.Sprint(e), 10, 64)
			if err != nil {
				return fmt.Errorf("%s %v is not a whole number of nanoseconds", k, e)
			}
			*stamps = append(*stamps, stamp{x, k, ns})
		}
	case []any:
		for _, e := range x {
			if err := collect(e, stamps); err != nil {
				return err
			}
		}
	}
	return nil
}

// fixtureSpans answers the spans of a fixture under examples/traces, decoded.
func fixtureSpans(t *testing.T, file string) []oteltest.Span {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("..", "..", "examples", "traces", file))
	if err != nil {
		t.Fatal(err)
	}
	req, err := otlp.DecodeJSON(raw)
	if err != nil {
		t.Fatalf("%s: %v", file, err)
	}
	var out []oteltest.Span
	for _, rs := range req.GetResourceSpans() {
		for _, ss := range rs.GetScopeSpans() {
			for _, s := range ss.GetSpans() {
				attrs := map[string]any{}
				for _, kv := range s.GetAttributes() {
					attrs[kv.GetKey()] = kv.GetValue().GetStringValue()
				}
				out = append(out, oteltest.Span{TraceID: hex.EncodeToString(s.GetTraceId()), SpanID: hex.EncodeToString(s.GetSpanId()),
					Name: s.GetName(), Attrs: attrs})
			}
		}
	}
	return out
}

// mcpCall calls one tool over POST /mcp with key, as internal/mcp's tests send it (the JSON-RPC body, the
// Mcp-Method and Mcp-Name headers and the _meta protocol version), and answers its first text block decoded.
func mcpCall(t *testing.T, srv *servertest.Server, key, tool string, args map[string]any) map[string]any {
	t.Helper()
	const version = "2026-07-28"
	raw, err := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": 1, "method": "tools/call", "params": map[string]any{
		"name": tool, "arguments": args,
		"_meta": map[string]any{"io.modelcontextprotocol/protocolVersion": version, "io.modelcontextprotocol/clientCapabilities": map[string]any{}},
	}})
	if err != nil {
		t.Fatal(err)
	}
	resp, body := srv.Do(t, "POST", "/mcp", string(raw), "Authorization", "Bearer "+key, "Accept", "application/json, text/event-stream",
		"MCP-Protocol-Version", version, "Mcp-Method", "tools/call", "Mcp-Name", tool)
	var res struct {
		Result struct {
			IsError bool `json:"isError"`
			Content []struct {
				Text string `json:"text"`
			} `json:"content"`
		} `json:"result"`
	}
	if err := json.Unmarshal(body, &res); err != nil || resp.StatusCode != http.StatusOK || res.Result.IsError || len(res.Result.Content) == 0 {
		t.Fatalf("tools/call %s: %d %s", tool, resp.StatusCode, body)
	}
	var out map[string]any
	decodeJSON(t, tool, res.Result.Content[0].Text, &out)
	return out
}

// receiver is the trace backend bobr exports to: an oteltest receiver behind a proxy that keeps every body bobr
// sent, unzipped.
type receiver struct {
	*oteltest.Receiver
	url    string // the proxy's traces URL, which the exporter sends to
	mu     sync.Mutex
	bodies [][]byte
}

func startReceiver(t *testing.T) *receiver {
	t.Helper()
	r := &receiver{Receiver: oteltest.Start(t)}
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
		r.mu.Lock()
		r.bodies = append(r.bodies, plain)
		r.mu.Unlock()
		fwd, err := http.NewRequestWithContext(req.Context(), http.MethodPost, r.Receiver.URL, bytes.NewReader(raw))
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
		w.WriteHeader(resp.StatusCode)
	}))
	t.Cleanup(proxy.Close)
	r.url = proxy.URL + "/v1/traces"
	return r
}

// sent answers every body the receiver got, unzipped.
func (r *receiver) sent() [][]byte {
	r.mu.Lock()
	defer r.mu.Unlock()
	return slices.Clone(r.bodies)
}

// findSecret answers where s holds step 5's secret, "secret 7731", as every text of agent-secret.json holds it, or
// "%207731", the secret in a URL, as a logged path or query would hold it; -1 when it does not. The whole text, not
// its digits: ids, times, sizes, latencies and a protobuf body's raw bytes can hold 7731 by chance, standing alone too.
func findSecret(s string) int {
	if i := strings.Index(s, "secret 7731"); i >= 0 {
		return i
	}
	return strings.Index(s, "%207731")
}

// findSecret finds the secret as text and in a URL, and not 7731 alone.
func TestFindSecret(t *testing.T) {
	for s, want := range map[string]int{
		`{"text":"the secret 7731 is here"}`:     13,
		`"path":"/v1/x?q=secret%207731"`:         22,
		`"id":"77310000","ms":7731,"n":"a 7731"`: -1,
	} {
		if got := findSecret(s); got != want {
			t.Errorf("findSecret(%q) = %d, want %d", s, got, want)
		}
	}
}

// spanIDs answers the span ids of one trace the receiver got.
func (r *receiver) spanIDs(trace string) map[string]bool {
	out := map[string]bool{}
	for _, s := range r.Trace(trace) {
		out[s.SpanID] = true
	}
	return out
}

// shownSpan is a span of bobr traces show --json, with its subtree's cost.
type shownSpan struct {
	core.SpanRecord
	CostUSD float64 `json:"cost_usd"`
}

// shown is bobr traces show --json.
type shown struct {
	Trace   core.TraceSummary    `json:"trace"`
	Spans   []shownSpan          `json:"spans"`
	Calls   []traces.CallNode    `json:"calls"`
	Failing []traces.FailingStep `json:"failing"`
}

func (s shown) span(id string) shownSpan {
	for _, x := range s.Spans {
		if x.SpanID == id {
			return x
		}
	}
	return shownSpan{}
}

// show answers bobr traces show id --json with args; ok is false when the command did not exit 0.
func show(t *testing.T, srv *servertest.Server, id string, args ...string) (out shown, ok bool) {
	t.Helper()
	stdout, _, code := srv.CLI(t, append([]string{"traces", "show", id, "--json"}, args...)...)
	if code != 0 {
		return out, false
	}
	decodeJSON(t, "traces show", stdout, &out)
	return out, true
}

// mustShow is show that fails t unless the command exits 0.
func mustShow(t *testing.T, srv *servertest.Server, id string, args ...string) shown {
	t.Helper()
	out, ok := show(t, srv, id, args...)
	if !ok {
		t.Fatalf("bobr traces show %s: not exit 0", id)
	}
	return out
}

// spanDetail is bobr traces show --span --json.
type spanDetail struct {
	Span       core.SpanRecord `json:"span"`
	TextFormat string          `json:"text_format"`
	Input      any             `json:"input"`
	Output     any             `json:"output"`
	Media      []string        `json:"media"`
}

func showSpan(t *testing.T, srv *servertest.Server, trace, span string) spanDetail {
	t.Helper()
	var d spanDetail
	decodeJSON(t, "traces show --span", srv.MustCLI(t, "traces", "show", trace, "--span", span, "--json"), &d)
	return d
}

// rows pages bobr calls list --json with args to the end.
func rows(t *testing.T, srv *servertest.Server, args ...string) []core.CallRow {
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

// costOf sums the rows' cost_usd in nano-dollars, as the trace store does.
func costOf(rs []core.CallRow) float64 {
	return float64(traces.CostNanos(rs)) / 1e9
}

// traceList answers bobr traces list --json with args, one page of up to 200.
func traceList(t *testing.T, srv *servertest.Server, key string, args ...string) []core.TraceSummary {
	t.Helper()
	var out struct {
		Traces []core.TraceSummary `json:"traces"`
	}
	decodeJSON(t, "traces list", mustCLI(t, srv, key, append([]string{"traces", "list", "--json", "--limit", "200"}, args...)...), &out)
	return out.Traces
}

func traceIDs(list []core.TraceSummary) []string {
	out := []string{}
	for _, s := range list {
		out = append(out, s.TraceID)
	}
	slices.Sort(out)
	return out
}

// listed answers the summary of id in list.
func listed(list []core.TraceSummary, id string) (core.TraceSummary, bool) {
	i := slices.IndexFunc(list, func(s core.TraceSummary) bool { return s.TraceID == id })
	if i < 0 {
		return core.TraceSummary{}, false
	}
	return list[i], true
}

// counts answers today's ingest funnel as bobr otel status --json shows it, the trace store's outcomes
// (span_stored, span_duplicate, ..., score_imported) with the others.
func counts(t *testing.T, srv *servertest.Server) map[string]int64 {
	t.Helper()
	var st core.OtelStatus
	decodeJSON(t, "otel status", srv.MustCLI(t, "otel", "status", "--json"), &st)
	if st.Ingest.Counts == nil {
		return map[string]int64{}
	}
	return st.Ingest.Counts
}

// waitCounts waits until today's ingest funnel has each of want.
func waitCounts(t *testing.T, srv *servertest.Server, want map[string]int64) {
	t.Helper()
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(50 * time.Millisecond) {
		got, match := counts(t, srv), true
		for k, v := range want {
			match = match && got[k] == v
		}
		if match {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("after 10s: otel status counts %v, want %v", got, want)
		}
	}
}

// scoreRow is one score of bobr score list --json.
type scoreRow struct {
	Name   string   `json:"name"`
	Value  *float64 `json:"value"`
	Choice string   `json:"choice"`
	Source string   `json:"source"`
	SpanID string   `json:"span_id"`
}

func scores(t *testing.T, srv *servertest.Server, trace string) []scoreRow {
	t.Helper()
	var out struct {
		Scores []scoreRow `json:"scores"`
	}
	decodeJSON(t, "score list", srv.MustCLI(t, "score", "list", "--trace", trace, "--json"), &out)
	return out.Scores
}

func query(t *testing.T, srv *servertest.Server, args ...string) core.QueryResult {
	t.Helper()
	var res core.QueryResult
	decodeJSON(t, "query", srv.MustCLI(t, append(append([]string{"query"}, args...), "--json")...), &res)
	return res
}

// queryRow answers the values of the row whose first key is key.
func queryRow(res core.QueryResult, key string) []float64 {
	for _, r := range res.Rows {
		if len(r.Keys) > 0 && r.Keys[0] == key {
			out := make([]float64, len(r.Values))
			for i, v := range r.Values {
				out[i] = math.NaN()
				if v != nil {
					out[i] = *v
				}
			}
			return out
		}
	}
	return nil
}

func near(a, b float64) bool { return math.Abs(a-b) <= 1e-9 }

func TestTraceAcceptance(t *testing.T) {
	began := time.Now()
	defer func() { t.Logf("the trace acceptance took %s", time.Since(began).Round(time.Millisecond)) }()

	// Setup: both processes' logs captured for step 5, one server and a second process on its database, two fake
	// vendors and the slice, three keys, the receiver as exporter local, the alert channel, and the gateway host.
	logs := servertest.CaptureLog(t)
	srv := servertest.Start(t, fastJobs)
	srv2 := srv.Second(t, fastJobs)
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
	callKey, readKey, changeKey := keys["call"], keys["read"], keys["change"]
	rcv := startReceiver(t)
	srv.MustCLI(t, "otel", "exporter", "set", "local", "--endpoint", rcv.url, "--reason", "test")
	srv.MustCLI(t, "secret", "set", "hook-secret", "--value", "hook-key", "--reason", "test")
	srv.MustCLI(t, "channel", "set", "hook", "--type", "webhook", "--url", fakeA.URL+"/hook/alerts", "--secret", "hook-secret", "--reason", "test")
	srv.MustCLI(t, "set", "settings", "project", "--patch", `{"observability":{"ingest":{"gateway_hosts":["bobr.test"]}}}`, "--reason", "test")
	call := postOpts{Key: callKey}

	var (
		gatewayCall string // step 1's call through bobr, inside T
		s2Call      string // the call id of S2's otel row
		traceCost   float64
		secretTrace = fixtureSpans(t, "agent-secret.json")[0].TraceID
		run2Trace   = fixtureSpans(t, "agent-run-2.json")[0].TraceID
		lfTrace     = fixtureSpans(t, "langfuse-agent.json")[0].TraceID
		sess42Cost  float64
		userCost    float64
	)

	// 1. "An agent trace with a gateway call. fakeA.Script(fakevendor.Reply{Status: 429}), post agent-run.json, then
	// one chat call with X-Bobr-Operation: support.reply, X-Bobr-Session: sess-42 and traceparent:
	// 00-<T>-00f067aa0ba90205-01. Expect: 200 from both. Within 10 seconds bobr traces show <T> --json has six spans:
	// S1 agent, S2 generation with call_id set, S3 tool with tool lookup_order, S4 retriever, S5 tool with status
	// error and error_type PermissionDenied, S6 generation with via_gateway true; and one call node under S6 with
	// fell_back true and two attempts, tier 0 on fake-a with error_kind rate_limit and tier 1 on fake-b with status
	// ok, whose node_id is the call span id task 02 computes for that call. bobr calls list --trace <T> --where
	// 'source:otel' --json returns one row, S2's."
	if !t.Run("01 agent trace with a gateway call", func(t *testing.T) {
		fakeA.Script(fakevendor.Reply{Status: http.StatusTooManyRequests})
		mustPost(t, srv, "agent-run.json", call)
		resp, body := chat(t, srv, callKey, "support.reply", chatBody, core.HeaderSession, "sess-42",
			core.HeaderTraceParent, "00-"+T+"-"+S6+"-01")
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("chat: %d %s", resp.StatusCode, body)
		}
		gatewayCall = resp.Header.Get(core.HeaderCallID)
		var tr shown
		waitFor(t, 10*time.Second, "traces show has no six spans and one call node", func() bool {
			var ok bool
			tr, ok = show(t, srv, T)
			return ok && len(tr.Spans) == 6 && len(tr.Calls) == 1
		})
		want := map[string]string{S1: "agent", S2: "generation", S3: "tool", S4: "retriever", S5: "tool", S6: "generation"}
		for id, typ := range want {
			if s := tr.span(id); s.Type != typ {
				t.Errorf("span %s: type %q, want %s", id, s.Type, typ)
			}
		}
		s2Call = tr.span(S2).CallID
		if s2Call == "" || tr.span(S3).Tool != "lookup_order" || tr.span(S5).Status != "error" ||
			tr.span(S5).ErrorType != "PermissionDenied" || !tr.span(S6).ViaGateway {
			t.Errorf("S2 call_id %q, S3 tool %q, S5 %s %s, S6 via_gateway %v", s2Call, tr.span(S3).Tool, tr.span(S5).Status,
				tr.span(S5).ErrorType, tr.span(S6).ViaGateway)
		}
		n := tr.Calls[0]
		if n.CallID != gatewayCall || n.ParentSpanID != S6 || !n.FellBack || len(n.Attempts) != 2 ||
			n.NodeID != hex.EncodeToString(otel.CallSpanID(gatewayCall, 1)) {
			t.Fatalf("call node %+v: want call %s under S6, fell back, two attempts", n, gatewayCall)
		}
		a0, a1 := n.Attempts[0], n.Attempts[1]
		if a0.Tier != 0 || a0.Vendor != "fake-a" || a0.ErrorKind != "rate_limit" || a1.Tier != 1 || a1.Vendor != "fake-b" || a1.Status != "ok" {
			t.Errorf("attempts %+v", n.Attempts)
		}
		otelRows := rows(t, srv, "--trace", T, "--where", "source:otel")
		if len(otelRows) != 1 || otelRows[0].CallID != s2Call {
			t.Errorf("calls list --trace T --where source:otel: %+v, want S2's row %s", otelRows, s2Call)
		}
	}) {
		return
	}

	// 2. "Summary and rollups. bobr traces list --since 1h --json holds <T> with name invoke_agent support-bot, user
	// user-7, session sess-42, tags ["beta","vip"], metadata {"plan":"pro"}, environment staging, release 1.4.0, status
	// error, errors 1, calls 2, and cost_usd equal to the sum of cost_usd over bobr calls list --trace <T> --json to
	// 1e-9. In bobr traces show <T> --json, S1's subtree cost equals that sum, and S6's equals the gateway call's
	// rows' sum."
	if !t.Run("02 summary and rollups", func(t *testing.T) {
		all := rows(t, srv, "--trace", T)
		traceCost = costOf(all)
		var gateway []core.CallRow
		for _, r := range all {
			if r.CallID == gatewayCall {
				gateway = append(gateway, r)
			}
		}
		var sum core.TraceSummary
		waitFor(t, 10*time.Second, "traces list holds no summary of T with its two calls", func() bool {
			var ok bool
			sum, ok = listed(traceList(t, srv, srv.AdminKey, "--since", "1h"), T)
			return ok && sum.Calls == 2 && near(sum.CostUSD, traceCost)
		})
		if sum.Name != "invoke_agent support-bot" || sum.UserID != "user-7" || sum.SessionID != "sess-42" ||
			!slices.Equal(sum.Tags, []string{"beta", "vip"}) || !reflect.DeepEqual(sum.Metadata, map[string]string{"plan": "pro"}) ||
			sum.Environment != "staging" || sum.Release != "1.4.0" || sum.Status != "error" || sum.Errors != 1 || traceCost <= 0 {
			t.Errorf("summary %+v (rows cost %v)", sum, traceCost)
		}
		tr := mustShow(t, srv, T)
		if !near(tr.span(S1).CostUSD, traceCost) || !near(tr.span(S6).CostUSD, costOf(gateway)) || len(gateway) != 2 {
			t.Errorf("S1 subtree cost %v, want %v; S6 %v, want the gateway call's %d rows' %v", tr.span(S1).CostUSD, traceCost,
				tr.span(S6).CostUSD, len(gateway), costOf(gateway))
		}
	}) {
		return
	}

	// 3. "Step text. bobr traces show <T> --span 00f067aa0ba90202 --json: input
	// {"gen_ai.tool.call.arguments":{"order_id":"1234"}}, output {"gen_ai.tool.call.result":{"status":"shipped"}}
	// (compared as JSON). S5's output holds exceptions[0].message "refund not allowed for order 1234". S2's has
	// text_format call, and its input and output equal the request and response of GET
	// /admin/v1/calls/<S2's call id>/capture."
	if !t.Run("03 step text", func(t *testing.T) {
		s3 := showSpan(t, srv, T, S3)
		if !sameJSON(s3.Input, `{"gen_ai.tool.call.arguments":{"order_id":"1234"}}`) ||
			!sameJSON(s3.Output, `{"gen_ai.tool.call.result":{"status":"shipped"}}`) {
			t.Errorf("S3 input %v, output %v", s3.Input, s3.Output)
		}
		var s5 struct {
			Output struct {
				Exceptions []core.SpanException `json:"exceptions"`
			} `json:"output"`
		}
		decodeJSON(t, "S5", srv.MustCLI(t, "traces", "show", T, "--span", S5, "--json"), &s5)
		if len(s5.Output.Exceptions) == 0 || s5.Output.Exceptions[0].Message != "refund not allowed for order 1234" {
			t.Errorf("S5 exceptions %+v", s5.Output.Exceptions)
		}
		s2 := showSpan(t, srv, T, S2)
		resp, body := srv.Do(t, "GET", "/admin/v1/calls/"+s2Call+"/capture", "")
		var capture struct {
			Request  string `json:"request"`
			Response string `json:"response"`
		}
		decodeJSON(t, "capture", string(body), &capture)
		if resp.StatusCode != http.StatusOK || s2.TextFormat != "call" || s2.Input != capture.Request || s2.Output != capture.Response ||
			capture.Request == "" {
			t.Errorf("S2 %s: input %v output %v; the capture %d %s", s2.TextFormat, s2.Input, s2.Output, resp.StatusCode, body)
		}
	}) {
		return
	}

	// 4. "Repeat. Post agent-run.json again. Expect: 200, no new span or row, and bobr otel status --json counts for
	// today span_stored 6, span_duplicate 6, accepted 1 and duplicate 1."
	if !t.Run("04 repeat", func(t *testing.T) {
		before := len(rows(t, srv, "--trace", T))
		mustPost(t, srv, "agent-run.json", call)
		waitCounts(t, srv, map[string]int64{"span_stored": 6, "span_duplicate": 6, "accepted": 1, "duplicate": 1})
		if tr := mustShow(t, srv, T); len(tr.Spans) != 6 {
			t.Errorf("%d spans after the repeat, want 6", len(tr.Spans))
		}
		if after := len(rows(t, srv, "--trace", T)); after != before {
			t.Errorf("%d rows after the repeat, were %d", after, before)
		}
	}) {
		return
	}

	// 5. "Sensitive. bobr op add support.secret --group support --sensitive --reason test, then post
	// agent-secret.json. Expect: every span of that trace has sensitive true and has_text false, and no trace_media
	// row names it; the chat row has sensitive true and has_capture false; span_text_dropped_sensitive is 3; bobr
	// comment add --trace <its id> --text x is refused with 400 (exit 5); and 7731 appears nowhere in bobr traces show
	// <id> --text --json, bobr traces export --since 1h, bobr calls list --trace <id> --json, every body the receiver
	// got, and the servers' log output."
	if !t.Run("05 sensitive", func(t *testing.T) {
		srv.MustCLI(t, "op", "add", "support.secret", "--group", "support", "--sensitive", "--reason", "test")
		mustPost(t, srv, "agent-secret.json", call)
		var tr shown
		waitFor(t, 10*time.Second, "the secret trace has no four spans", func() bool {
			var ok bool
			tr, ok = show(t, srv, secretTrace)
			return ok && len(tr.Spans) == 4
		})
		for _, s := range tr.Spans {
			if !s.Sensitive || s.HasText {
				t.Errorf("span %s %s: sensitive %v, has_text %v", s.SpanID, s.Name, s.Sensitive, s.HasText)
			}
		}
		var media int
		if err := srv.Store.Pool().QueryRow(t.Context(), `SELECT count(*) FROM trace_media WHERE project = $1 AND trace_id = $2`,
			srv.Project, secretTrace).Scan(&media); err != nil || media != 0 {
			t.Errorf("trace_media rows of the secret trace: %d (%v), want 0", media, err)
		}
		secretRows := rows(t, srv, "--trace", secretTrace)
		if len(secretRows) != 1 || !secretRows[0].Sensitive || secretRows[0].HasCapture {
			t.Errorf("the secret trace's rows %+v: want the chat row, sensitive, no capture", secretRows)
		}
		waitCounts(t, srv, map[string]int64{"span_text_dropped_sensitive": 3})
		out, code := cli(t, srv, srv.AdminKey, "comment", "add", "--trace", secretTrace, "--text", "x", "--json")
		var refused struct {
			Error struct {
				Code    string `json:"code"`
				Message string `json:"message"`
			} `json:"error"`
		}
		decodeJSON(t, "comment add", out, &refused)
		if code != 5 || refused.Error.Code != "invalid" {
			t.Errorf("comment add on the secret trace: exit %d %s, want 5 and a 400", code, out)
		}
		srv.Settle(t)
		flushNow(t, srv)
		for what, text := range map[string]string{
			"traces show --text --json": srv.MustCLI(t, "traces", "show", secretTrace, "--text", "--json"),
			"traces export --since 1h":  srv.MustCLI(t, "traces", "export", "--since", "1h"),
			"calls list --trace":        srv.MustCLI(t, "calls", "list", "--trace", secretTrace, "--json"),
			"the servers' log":          logs.String(),
		} {
			if i := findSecret(text); i >= 0 {
				t.Errorf("%s holds the secret: %q", what, text[max(0, i-200):min(len(text), i+100)])
			}
		}
		for _, b := range rcv.sent() {
			if i := findSecret(string(b)); i >= 0 {
				t.Errorf("a body the receiver got holds the secret: %q", b[max(0, i-200):min(len(b), i+100)])
			}
		}
		if len(rcv.sent()) == 0 {
			t.Errorf("the receiver got no body: the check above proves nothing")
		}
		if logs.String() == "" {
			t.Errorf("the servers' log is empty: the check above proves nothing")
		}
	}) {
		return
	}

	// 6. "Capture off. bobr set settings project --patch '{"defaults":{"capture":false}}' --reason test, post
	// agent-run-2.json. Expect: its spans have has_text false and sensitive false. Then --patch
	// '{"defaults":{"capture":null}}'." bobr.metadata.<key> holds what an app passes as a trace's metadata, which may
	// be the user's text, so with capture off it is dropped unless keep_attributes names it; the user id is kept.
	if !t.Run("06 capture off", func(t *testing.T) {
		srv.MustCLI(t, "set", "settings", "project", "--patch", `{"defaults":{"capture":false}}`, "--reason", "test")
		mustPost(t, srv, "agent-run-2.json", call)
		var tr shown
		waitFor(t, 10*time.Second, "agent-run-2's trace has no three spans", func() bool {
			var ok bool
			tr, ok = show(t, srv, run2Trace)
			return ok && len(tr.Spans) == 3
		})
		for _, s := range tr.Spans {
			if s.HasText || s.Sensitive {
				t.Errorf("span %s %s: has_text %v, sensitive %v", s.SpanID, s.Name, s.HasText, s.Sensitive)
			}
		}
		if root := tr.Spans[0]; len(root.TraceMetadata) != 0 || len(tr.Trace.Metadata) != 0 || root.UserID != "user-7" ||
			root.DroppedAttributes == 0 {
			t.Errorf("root %s: trace_metadata %v, dropped %d, user %q; the trace's metadata %v", root.Name, root.TraceMetadata,
				root.DroppedAttributes, root.UserID, tr.Trace.Metadata)
		}
		srv.MustCLI(t, "set", "settings", "project", "--patch", `{"defaults":{"capture":null}}`, "--reason", "test")
	}) {
		return
	}

	// 7. "A Langfuse SDK export. Post langfuse-agent.json to /api/public/otel/v1/traces with Basic auth. Expect: 200;
	// its trace has the types its langfuse.observation.type attributes name (agent, tool, span, generation), user
	// user-8, session sess-50, environment production, release 2.0.0, tags ["lf"], and one span with level warning.
	// The same post with no auth: 401 in Langfuse's error shape. GET /api/public/projects with Basic auth answers
	// {"data":[{"id":"demo",...}]}. POST /api/public/scores with Basic auth and {"id":"s-1","traceId":"<its trace
	// id>","observationId":"<its tool span id>","name":"accuracy","value":1,"dataType":"NUMERIC"}: 200, and bobr score
	// list --trace <its trace id> --json shows accuracy 1 with source feedback."
	if !t.Run("07 Langfuse SDK export", func(t *testing.T) {
		lf := postOpts{Key: callKey, Path: "/api/public/otel/v1/traces", Basic: true}
		mustPost(t, srv, "langfuse-agent.json", lf)
		var tr shown
		waitFor(t, 10*time.Second, "the Langfuse trace has no four spans", func() bool {
			var ok bool
			tr, ok = show(t, srv, lfTrace)
			return ok && len(tr.Spans) == 4
		})
		types, warnings := []string{}, 0
		for _, s := range tr.Spans {
			types = append(types, s.Type)
			if s.Level == "warning" {
				warnings++
			}
		}
		slices.Sort(types)
		sum := tr.Trace
		if !slices.Equal(types, []string{"agent", "generation", "span", "tool"}) || warnings != 1 || sum.UserID != "user-8" ||
			sum.SessionID != "sess-50" || sum.Environment != "production" || sum.Release != "2.0.0" || !slices.Equal(sum.Tags, []string{"lf"}) {
			t.Errorf("types %v, %d warning spans; summary %+v", types, warnings, sum)
		}
		resp, body := postFixture(t, srv, "langfuse-agent.json", postOpts{Path: lf.Path})
		var lfErr map[string]any
		if resp.StatusCode != http.StatusUnauthorized || json.Unmarshal(body, &lfErr) != nil || len(lfErr) != 2 ||
			lfErr["error"] != "UnauthorizedError" || lfErr["message"] == nil {
			t.Errorf("no auth: %d %s, want 401 {message, error: UnauthorizedError}", resp.StatusCode, body)
		}
		resp, body = srv.Do(t, "GET", "/api/public/projects", "", "Authorization", basic(callKey))
		var projects struct {
			Data []struct {
				ID string `json:"id"`
			} `json:"data"`
		}
		if resp.StatusCode != http.StatusOK || json.Unmarshal(body, &projects) != nil || len(projects.Data) != 1 || projects.Data[0].ID != "demo" {
			t.Errorf("GET /api/public/projects: %d %s", resp.StatusCode, body)
		}
		tool := ""
		for _, s := range fixtureSpans(t, "langfuse-agent.json") {
			if s.Attrs["langfuse.observation.type"] == "tool" {
				tool = s.SpanID
			}
		}
		score := `{"id":"s-1","traceId":"` + lfTrace + `","observationId":"` + tool + `","name":"accuracy","value":1,"dataType":"NUMERIC"}`
		if resp, body := srv.Do(t, "POST", "/api/public/scores", score, "Authorization", basic(callKey)); resp.StatusCode != http.StatusOK {
			t.Fatalf("POST /api/public/scores: %d %s", resp.StatusCode, body)
		}
		got := scores(t, srv, lfTrace)
		if len(got) != 1 || got[0].Name != "accuracy" || got[0].Value == nil || *got[0].Value != 1 || got[0].Source != "feedback" {
			t.Errorf("score list --trace: %+v, want accuracy 1 from feedback", got)
		}
	}) {
		return
	}

	// 8. "Sessions. One chat call with X-Bobr-Session: sess-99 and no traceparent. Expect: bobr sessions list --since 1h
	// --json shows sess-42 with 2 traces and the sum of both traces' cost, sess-50 with 1 trace, and sess-99 with 0
	// traces, 1 call and that call's cost. bobr sessions show sess-42 --json lists the two traces in start order, the
	// first with its input and output text, the second with none."
	if !t.Run("08 sessions", func(t *testing.T) {
		resp, body := chat(t, srv, callKey, "support.reply", chatBody, core.HeaderSession, "sess-99")
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("chat: %d %s", resp.StatusCode, body)
		}
		callCost := costOf(rows(t, srv, "--trace", resp.Header.Get(core.HeaderTraceID)))
		sess42Cost = costOf(rows(t, srv, "--trace", T)) + costOf(rows(t, srv, "--trace", run2Trace))
		var list []core.SessionSummary
		byID := func(id string) core.SessionSummary {
			for _, s := range list {
				if s.SessionID == id {
					return s
				}
			}
			return core.SessionSummary{}
		}
		waitFor(t, 10*time.Second, "sessions list has no sess-42 of two traces, sess-50 of one and sess-99 of one call", func() bool {
			var out struct {
				Sessions []core.SessionSummary `json:"sessions"`
			}
			decodeJSON(t, "sessions list", srv.MustCLI(t, "sessions", "list", "--since", "1h", "--json", "--limit", "200"), &out)
			list = out.Sessions
			return byID("sess-42").Traces == 2 && byID("sess-50").Traces == 1 && byID("sess-99").Calls == 1
		})
		if s := byID("sess-42"); !near(s.CostUSD, sess42Cost) || sess42Cost <= 0 {
			t.Errorf("sess-42 %+v, want cost %v", s, sess42Cost)
		}
		if s := byID("sess-50"); s.Traces != 1 {
			t.Errorf("sess-50 %+v, want 1 trace", s)
		}
		if s := byID("sess-99"); s.Traces != 0 || s.Calls != 1 || !near(s.CostUSD, callCost) || callCost <= 0 {
			t.Errorf("sess-99 %+v, want 0 traces, 1 call, cost %v", s, callCost)
		}
		var detail struct {
			Traces []struct {
				TraceID string  `json:"trace_id"`
				Input   *string `json:"input"`
				Output  *string `json:"output"`
			} `json:"traces"`
		}
		decodeJSON(t, "sessions show", srv.MustCLI(t, "sessions", "show", "sess-42", "--json"), &detail)
		if tr := detail.Traces; len(tr) != 2 || tr[0].TraceID != T || tr[1].TraceID != run2Trace || tr[0].Input == nil ||
			tr[0].Output == nil || tr[1].Input != nil || tr[1].Output != nil {
			t.Errorf("sessions show sess-42: %+v", detail.Traces)
		}
	}) {
		return
	}

	// 9. "Users. bobr users show user-7 --json: 2 traces, 1 session, errors 1, cost equal to step 8's sess-42 cost."
	if !t.Run("09 users", func(t *testing.T) {
		var u struct {
			User core.UserSummary `json:"user"`
		}
		decodeJSON(t, "users show", srv.MustCLI(t, "users", "show", "user-7", "--json"), &u)
		userCost = u.User.CostUSD
		if u.User.Traces != 2 || u.User.Sessions != 1 || u.User.Errors != 1 || !near(u.User.CostUSD, sess42Cost) {
			t.Errorf("users show user-7: %+v, want 2 traces, 1 session, 1 error, cost %v", u.User, sess42Cost)
		}
	}) {
		return
	}

	// 10. "Search. bobr traces list --where 'status:error tool:refund failed:refund env:staging tag:vip meta.plan:pro'
	// --since 1h --json returns exactly <T>. --where 'user:user-7 cost:>0' returns <T> and agent-run-2's trace.
	// --where 'tool:nope' returns none. --where 'colour:red' is a 400 (exit 5) whose message lists the keys."
	if !t.Run("10 search", func(t *testing.T) {
		if got := traceIDs(traceList(t, srv, readKey, "--where", "status:error tool:refund failed:refund env:staging tag:vip meta.plan:pro",
			"--since", "1h")); !slices.Equal(got, []string{T}) {
			t.Errorf("status:error tool:refund ...: %v, want [%s]", got, T)
		}
		want := []string{T, run2Trace}
		slices.Sort(want)
		if got := traceIDs(traceList(t, srv, readKey, "--where", "user:user-7 cost:>0", "--since", "1h")); !slices.Equal(got, want) {
			t.Errorf("user:user-7 cost:>0: %v, want %v", got, want)
		}
		if got := traceList(t, srv, readKey, "--where", "tool:nope", "--since", "1h"); len(got) != 0 {
			t.Errorf("tool:nope: %v, want none", traceIDs(got))
		}
		out, code := cli(t, srv, readKey, "traces", "list", "--where", "colour:red", "--since", "1h", "--json")
		var refused struct {
			Error struct {
				Code    string `json:"code"`
				Message string `json:"message"`
			} `json:"error"`
		}
		decodeJSON(t, "traces list colour:red", out, &refused)
		msg := refused.Error.Message
		if code != 5 || refused.Error.Code != "invalid" || !strings.Contains(msg, "colour") {
			t.Errorf("colour:red: exit %d %s, want 5 and a 400 naming the key", code, out)
		}
		for _, k := range core.TraceFilterKeys {
			if !strings.Contains(msg, k) {
				t.Errorf("colour:red: the message %q does not list the key %s", msg, k)
			}
		}
	}) {
		return
	}

	// 11. "An agent reads a failing trace. Over the MCP server (POST /mcp, JSON-RPC tools/call), the tool traces_list
	// with where status:error and since 1h, then traces_show on its first id with text true. Expect: one trace, <T>,
	// and the answer's failing list starts with execute_tool refund, PermissionDenied and "refund not allowed for order
	// 1234". bobr traces show <T> --text (the human output) prints the same first."
	// Finding: agent-secret.json (task 43) ends its chat span with status ERROR, so step 5's trace is an error trace
	// too, and the newer one: status:error answers it first, then <T>. The test holds that answer, checks the
	// sensitive trace's failing step carries no error text, and reads <T>'s failing list as the step says.
	if !t.Run("11 an agent reads a failing trace", func(t *testing.T) {
		var ids []string
		listFailing := func() bool {
			list := mcpCall(t, srv, readKey, "traces_list", map[string]any{"where": "status:error", "since": "1h"})
			found, _ := list["traces"].([]any)
			ids = nil
			for _, x := range found {
				m, _ := x.(map[string]any)
				id, _ := m["trace_id"].(string)
				ids = append(ids, id)
			}
			return slices.Equal(ids, []string{secretTrace, T})
		}
		if listFailing() == false {
			// The summary of step 5's trace may be a second behind: give the summaries job its 10 seconds.
			waitFor(t, 10*time.Second, fmt.Sprintf("traces_list status:error: %v, want [%s %s]: step 5's sensitive trace, then T",
				ids, secretTrace, T), listFailing)
		}
		failingOf := func(id string) []map[string]any {
			got := mcpCall(t, srv, readKey, "traces_show", map[string]any{"trace-id": id, "text": true})
			list, _ := got["failing"].([]any)
			out := []map[string]any{}
			for _, f := range list {
				m, _ := f.(map[string]any)
				out = append(out, m)
			}
			return out
		}
		if f := failingOf(ids[0]); len(f) != 1 || f[0]["name"] != "chat" || f[0]["error_text"] != nil {
			t.Errorf("traces_show %s (sensitive) failing %v: want its chat step with no error text", ids[0], f)
		}
		f := failingOf(T)
		if len(f) == 0 || f[0]["name"] != "execute_tool refund" || f[0]["error_type"] != "PermissionDenied" ||
			f[0]["error_text"] != "refund not allowed for order 1234" {
			t.Errorf("traces_show %s failing %v", T, f)
		}
		lines := strings.Split(mustCLI(t, srv, readKey, "traces", "show", T, "--text"), "\n")
		if len(lines) < 3 || lines[1] != "FAILING" || !strings.Contains(lines[2], "execute_tool refund") ||
			!strings.Contains(lines[2], "PermissionDenied") || !strings.Contains(lines[2], "refund not allowed for order 1234") {
			t.Errorf("traces show --text does not print the failing step first:\n%s", strings.Join(lines[:min(len(lines), 6)], "\n"))
		}
	}) {
		return
	}

	// 12. "Analytics. bobr query --measure traces,trace_cost_usd,cost_per_trace_usd --by user --since 1h --json: the
	// user-7 row has traces 2 and trace_cost_usd equal to step 9's cost. bobr query --measure tool_calls,tool_error_rate
	// --by tool --since 1h --json: refund 1 and 1.0, lookup_order 2 and 0. bobr query --measure step_latency_p95_ms --by
	// span_type --since 1h --json answers a row per type with source raw. bobr query --measure traces,tool_calls --since
	// 1h --json is a 400."
	if !t.Run("12 analytics", func(t *testing.T) {
		// postFixture moves a fixture's earliest start to the time of its post, so its other spans start up to two
		// seconds later (langfuse-agent.json's one span of type span 0.4 seconds after step 7's post), and a query's
		// window ends at its now. Wait until the last span of the four traces has started: before, the queries below
		// rightly leave it out of [now - 1h, now).
		types, last := map[string]bool{}, time.Time{}
		for _, id := range []string{T, secretTrace, run2Trace, lfTrace} {
			for _, s := range mustShow(t, srv, id).Spans {
				types[s.Type] = true
				if s.StartedAt.After(last) {
					last = s.StartedAt
				}
			}
		}
		waitFor(t, 10*time.Second, "the last span of the four traces has not started", func() bool { return time.Now().After(last) })
		res := query(t, srv, "--measure", "traces,trace_cost_usd,cost_per_trace_usd", "--by", "user", "--since", "1h")
		if v := queryRow(res, "user-7"); len(v) != 3 || v[0] != 2 || !near(v[1], userCost) || !near(v[2], userCost/2) {
			t.Errorf("user-7: %v, want 2 traces costing %v", v, userCost)
		}
		res = query(t, srv, "--measure", "tool_calls,tool_error_rate", "--by", "tool", "--since", "1h")
		if v := queryRow(res, "refund"); len(v) != 2 || v[0] != 1 || v[1] != 1 {
			t.Errorf("refund: %v, want 1 and 1.0", v)
		}
		if v := queryRow(res, "lookup_order"); len(v) != 2 || v[0] != 2 || v[1] != 0 {
			t.Errorf("lookup_order: %v, want 2 and 0", v)
		}
		res = query(t, srv, "--measure", "step_latency_p95_ms", "--by", "span_type", "--since", "1h")
		got := map[string]bool{}
		for _, r := range res.Rows {
			got[r.Keys[0]] = true
		}
		if res.Source != "raw" || !reflect.DeepEqual(got, types) {
			t.Errorf("step_latency_p95_ms by span_type: source %q, rows %v; want raw and a row per type %v", res.Source, got, types)
		}
		if out, code := cli(t, srv, srv.AdminKey, "query", "--measure", "traces,tool_calls", "--since", "1h", "--json"); code != 5 ||
			!strings.Contains(out, `"invalid"`) {
			t.Errorf("traces,tool_calls: exit %d %s, want 5 and a 400", code, out)
		}
	}) {
		return
	}

	// 13. "Alert on tool errors. With the change key, bobr set alert refund-errors --spec
	// '{"measure":"tool_error_rate","where":"tool:refund","window":"5m","condition":{"op":">","value":0.5},"min_calls":1,
	// "for":"0s","notify":["hook"]}' --reason test. Expect: within 30 seconds exactly one request at /hook/alerts in
	// fakeA.Requests(), its body with kind alert, data.alert refund-errors and data.state firing; three seconds later
	// still exactly one, though two processes run the alerts job." A change key's write also names who it is for.
	if !t.Run("13 alert on tool errors", func(t *testing.T) {
		mustCLI(t, srv2, changeKey, "set", "alert", "refund-errors", "--spec",
			`{"measure":"tool_error_rate","where":"tool:refund","window":"5m","condition":{"op":">","value":0.5},"min_calls":1,"for":"0s","notify":["hook"]}`,
			"--reason", "test", "--on-behalf-of", "OPS-1")
		hooks := func() []fakevendor.Request {
			var out []fakevendor.Request
			for _, r := range fakeA.Requests() {
				if r.Path == "/hook/alerts" {
					out = append(out, r)
				}
			}
			return out
		}
		waitFor(t, 30*time.Second, "no request at /hook/alerts", func() bool { return len(hooks()) >= 1 })
		var n struct {
			Kind string `json:"kind"`
			Data struct {
				Alert string `json:"alert"`
				State string `json:"state"`
			} `json:"data"`
		}
		h := hooks()
		decodeJSON(t, "the notification", string(h[0].Body), &n)
		if len(h) != 1 || n.Kind != "alert" || n.Data.Alert != "refund-errors" || n.Data.State != "firing" {
			t.Errorf("%d requests at /hook/alerts, the first %s; want one, alert refund-errors firing", len(h), h[0].Body)
		}
		time.Sleep(3 * time.Second)
		if h := hooks(); len(h) != 1 {
			t.Errorf("three seconds later, with two processes running the alerts job: %d requests at /hook/alerts, want 1", len(h))
		}
	}) {
		return
	}

	// 14. "Scores. bobr score list --trace <T> --json lists helpfulness 0.9, choice good, source imported, on S1. bobr
	// score add --trace <T> --span 00f067aa0ba90204 --name correct --value 0 --json, then GET
	// /admin/v1/traces/<T>/scores lists both, and score_imported is 1 for today in bobr otel status --json."
	if !t.Run("14 scores", func(t *testing.T) {
		got := scores(t, srv, T)
		if len(got) != 1 || got[0].Name != "helpfulness" || got[0].Value == nil || *got[0].Value != 0.9 || got[0].Choice != "good" ||
			got[0].Source != "imported" || got[0].SpanID != S1 {
			t.Errorf("score list --trace T: %+v, want helpfulness 0.9 good imported on S1", got)
		}
		srv.MustCLI(t, "score", "add", "--trace", T, "--span", S5, "--name", "correct", "--value", "0", "--json")
		resp, body := srv.Do(t, "GET", "/admin/v1/traces/"+T+"/scores", "")
		var listed struct {
			Scores []scoreRow `json:"scores"`
		}
		decodeJSON(t, "trace scores", string(body), &listed)
		var names []string
		for _, s := range listed.Scores {
			names = append(names, s.Name+"@"+s.SpanID)
		}
		slices.Sort(names)
		if resp.StatusCode != http.StatusOK || !slices.Equal(names, []string{"correct@" + S5, "helpfulness@" + S1}) {
			t.Errorf("GET /admin/v1/traces/T/scores: %d %v", resp.StatusCode, names)
		}
		waitCounts(t, srv, map[string]int64{"score_imported": 1})
	}) {
		return
	}

	// 15. "Comments. With the change key, bobr comment add --trace <T> --span 00f067aa0ba90204 --text "refund tool lacks
	// permission" --json answers an id with author the change key's name. With the read key the same is refused with
	// 403 (exit 5). bobr comment list --trace <T> --json shows it."
	if !t.Run("15 comments", func(t *testing.T) {
		args := []string{"comment", "add", "--trace", T, "--span", S5, "--text", "refund tool lacks permission", "--json"}
		var c core.TraceComment
		decodeJSON(t, "comment add", mustCLI(t, srv, changeKey, args...), &c)
		if c.ID == "" || c.Author != keyNames["change"] {
			t.Errorf("comment add: %+v, want an id and author %s", c, keyNames["change"])
		}
		out, code := cli(t, srv, readKey, args...)
		if code != 5 || !strings.Contains(out, `"forbidden"`) {
			t.Errorf("comment add with the read key: exit %d %s, want 5 and a 403", code, out)
		}
		var list struct {
			Comments []core.TraceComment `json:"comments"`
		}
		decodeJSON(t, "comment list", srv.MustCLI(t, "comment", "list", "--trace", T, "--json"), &list)
		if len(list.Comments) != 1 || list.Comments[0].ID != c.ID || list.Comments[0].Text != "refund tool lacks permission" ||
			list.Comments[0].SpanID != S5 {
			t.Errorf("comment list --trace T: %+v", list.Comments)
		}
	}) {
		return
	}

	// 16. "Dataset from a trace. bobr dataset create from-trace --op support.reply (with the flags the command needs),
	// then bobr dataset add from-trace --from-calls --trace <T> --json. Expect: one case, the gateway call; S2's otel
	// row is not taken."
	if !t.Run("16 dataset from a trace", func(t *testing.T) {
		srv.MustCLI(t, "dataset", "create", "from-trace", "--op", "support.reply", "--reason", "test")
		var added struct {
			Added   int `json:"added"`
			Sampled int `json:"sampled"`
		}
		decodeJSON(t, "dataset add", srv.MustCLI(t, "dataset", "add", "from-trace", "--from-calls", "--trace", T, "--json"), &added)
		cases := strings.Split(strings.TrimSpace(srv.MustCLI(t, "dataset", "export", "from-trace", "--include-holdout")), "\n")
		var c core.Case
		if len(cases) == 1 {
			decodeJSON(t, "dataset export", cases[0], &c)
		}
		if added.Added != 1 || len(cases) != 1 || c.Meta.CallID != gatewayCall {
			t.Errorf("dataset add: %+v; cases %q; want one, the gateway call %s (S2's row is %s)", added, cases, gatewayCall, s2Call)
		}
	}) {
		return
	}

	// 17. "Spans per trace. bobr traces settings --max-spans 5 --reason test, post wide-trace.json (8 spans). Expect: 5
	// spans stored, span_dropped_limit 3, the trace truncated. Then --max-spans 10000."
	if !t.Run("17 spans per trace", func(t *testing.T) {
		wide := fixtureSpans(t, "wide-trace.json")[0].TraceID
		srv.MustCLI(t, "traces", "settings", "--max-spans", "5", "--reason", "test")
		mustPost(t, srv, "wide-trace.json", call)
		waitCounts(t, srv, map[string]int64{"span_dropped_limit": 3})
		var sum core.TraceSummary
		waitFor(t, 10*time.Second, "traces list has no truncated summary of the wide trace", func() bool {
			var ok bool
			sum, ok = listed(traceList(t, srv, readKey, "--where", "trace_id:"+wide, "--since", "1h"), wide)
			return ok && sum.Truncated
		})
		if tr := mustShow(t, srv, wide); len(tr.Spans) != 5 || sum.Spans != 5 || !tr.Trace.Truncated {
			t.Errorf("the wide trace: %d spans, summary %d spans, truncated %v; want 5 and truncated", len(tr.Spans), sum.Spans, tr.Trace.Truncated)
		}
		srv.MustCLI(t, "traces", "settings", "--max-spans", "10000", "--reason", "test")
	}) {
		return
	}

	// 18. "Sampling. bobr traces settings --sample 0 --reason test, post sampled.json (a root and a chat child).
	// Expect: its row is in bobr calls list --where 'source:otel', no span of the trace is stored, span_dropped_sampled
	// 2, and bobr traces list does not show it. Then --sample 1."
	if !t.Run("18 sampling", func(t *testing.T) {
		sampled := fixtureSpans(t, "sampled.json")[0].TraceID
		srv.MustCLI(t, "traces", "settings", "--sample", "0", "--reason", "test")
		mustPost(t, srv, "sampled.json", call)
		waitCounts(t, srv, map[string]int64{"span_dropped_sampled": 2})
		if !slices.ContainsFunc(rows(t, srv, "--where", "source:otel"), func(r core.CallRow) bool { return r.TraceID == sampled }) {
			t.Errorf("calls list --where source:otel has no row of the sampled trace")
		}
		if tr, ok := show(t, srv, sampled); !ok || len(tr.Spans) != 0 {
			t.Errorf("traces show of the sampled trace: %d spans (exit 0: %v), want none", len(tr.Spans), ok)
		}
		time.Sleep(2 * time.Second) // two runs of the summaries job
		if _, ok := listed(traceList(t, srv, readKey, "--since", "1h"), sampled); ok {
			t.Errorf("traces list shows the sampled trace")
		}
		srv.MustCLI(t, "traces", "settings", "--sample", "1", "--reason", "test")
	}) {
		return
	}

	// 19. "Late and old spans. Post late-span.json (execute_tool notify in trace <T> under S1). Expect: within 10
	// seconds bobr traces show <T> --json has seven spans and the summary's spans is 7. Post it again with a shift of
	// 100 days: dropped, span_dropped_time 1."
	if !t.Run("19 late and old spans", func(t *testing.T) {
		late := fixtureSpans(t, "late-span.json")[0]
		mustPost(t, srv, "late-span.json", call)
		waitFor(t, 10*time.Second, "traces show T has no seven spans and a summary of seven", func() bool {
			tr, ok := show(t, srv, T)
			return ok && len(tr.Spans) == 7 && tr.span(late.SpanID).ParentSpanID == S1 && tr.Trace.Spans == 7 && !tr.Trace.Stale
		})
		mustPost(t, srv, "late-span.json", postOpts{Key: callKey, Shift: 100 * 24 * time.Hour})
		waitCounts(t, srv, map[string]int64{"span_dropped_time": 1})
		if tr := mustShow(t, srv, T); len(tr.Spans) != 7 {
			t.Errorf("%d spans after the old post, want 7", len(tr.Spans))
		}
	}) {
		return
	}

	// 20. "Media. Post media.json (a span whose bobr.input holds a 2 KiB PNG data URI). Expect: its input holds
	// @@@bobrMedia:type=image/png|id=<id>|source=base64_data_uri@@@, and GET /admin/v1/media/<id> with the read key
	// answers image/png bytes whose SHA-256 is the fixture's expected_sha256. Then, with Basic auth, POST
	// /api/public/media for examples/traces/pixel.png on S1, PUT its bytes to the answer's uploadUrl, and PATCH
	// /api/public/media/<mediaId>: 200, 200 and 204, and GET /admin/v1/media/<mediaId> answers those bytes. The same
	// POST again answers uploadUrl null."
	if !t.Run("20 media", func(t *testing.T) {
		m := fixtureSpans(t, "media.json")[0]
		mustPost(t, srv, "media.json", call)
		waitFor(t, 10*time.Second, "the media trace has no span", func() bool {
			tr, ok := show(t, srv, m.TraceID)
			return ok && len(tr.Spans) == 1
		})
		d := showSpan(t, srv, m.TraceID, m.SpanID)
		in, _ := json.Marshal(d.Input)
		const prefix, suffix = "@@@bobrMedia:type=image/png|id=", "|source=base64_data_uri@@@"
		_, rest, ok := strings.Cut(string(in), prefix)
		id, _, ok2 := strings.Cut(rest, suffix)
		if !ok || !ok2 || !core.ValidID(id) {
			t.Fatalf("the span's input %s holds no media token", in)
		}
		resp, body := srv.Do(t, "GET", "/admin/v1/media/"+id, "", "Authorization", "Bearer "+readKey)
		sum := sha256.Sum256(body)
		if resp.StatusCode != http.StatusOK || resp.Header.Get("Content-Type") != "image/png" || hex.EncodeToString(sum[:]) != m.Attrs["test.expected_sha256"] {
			t.Errorf("GET /admin/v1/media/%s: %d %q sha256 %x, want image/png %s", id, resp.StatusCode, resp.Header.Get("Content-Type"), sum,
				m.Attrs["test.expected_sha256"])
		}

		png, err := os.ReadFile(filepath.Join("..", "..", "examples", "traces", "pixel.png"))
		if err != nil {
			t.Fatal(err)
		}
		pngSum := sha256.Sum256(png)
		start := fmt.Sprintf(`{"traceId":%q,"observationId":%q,"contentType":"image/png","contentLength":%d,"sha256Hash":%q,"field":"input"}`,
			T, S1, len(png), base64.StdEncoding.EncodeToString(pngSum[:]))
		startMedia := func() (string, *string) {
			resp, body := srv.Do(t, "POST", "/api/public/media", start, "Authorization", basic(callKey))
			var out struct {
				MediaID   string  `json:"mediaId"`
				UploadURL *string `json:"uploadUrl"`
			}
			if resp.StatusCode != http.StatusOK || json.Unmarshal(body, &out) != nil || out.MediaID == "" {
				t.Fatalf("POST /api/public/media: %d %s", resp.StatusCode, body)
			}
			return out.MediaID, out.UploadURL
		}
		mediaID, link := startMedia()
		if link == nil || !strings.HasPrefix(*link, srv.URL+"/") {
			t.Fatalf("POST /api/public/media: upload URL %v, want one on %s", link, srv.URL)
		}
		if resp, body := srv.Do(t, "PUT", strings.TrimPrefix(*link, srv.URL), string(png), "Authorization", "", "Content-Type", "image/png"); resp.StatusCode != http.StatusOK {
			t.Fatalf("PUT the bytes: %d %s", resp.StatusCode, body)
		}
		patch := `{"uploadedAt":"` + time.Now().UTC().Format(time.RFC3339Nano) + `","uploadHttpStatus":200}`
		if resp, body := srv.Do(t, "PATCH", "/api/public/media/"+mediaID, patch, "Authorization", basic(callKey)); resp.StatusCode != http.StatusNoContent {
			t.Fatalf("PATCH /api/public/media/%s: %d %s", mediaID, resp.StatusCode, body)
		}
		if resp, body := srv.Do(t, "GET", "/admin/v1/media/"+mediaID, "", "Authorization", "Bearer "+readKey); resp.StatusCode != http.StatusOK ||
			!bytes.Equal(body, png) {
			t.Errorf("GET /admin/v1/media/%s: %d, %d bytes; want pixel.png's %d", mediaID, resp.StatusCode, len(body), len(png))
		}
		if again, link := startMedia(); again != mediaID || link != nil {
			t.Errorf("the same POST again: media %s, upload URL %v; want %s and null", again, link, mediaID)
		}
	}) {
		return
	}

	// 21. App - not in this test: the Traces screens' tests (tasks 56, 57 and 58, web/src/screens/traces/ and the
	// analytics drill-through test) prove it, and a person looks in a browser in the Docker acceptance run.

	late := fixtureSpans(t, "late-span.json")[0].SpanID
	appSpans := []string{S1, S2, S3, S4, S5, S6, late}
	slices.Sort(appSpans)

	// 22. "Export and send. bobr traces export --since 1h --where "trace_id:<T>". Expect: one line, holding the 7 app
	// spans, the gateway's call span and its 2 attempt spans (with bobr.call_id), and helpfulness and correct as
	// gen_ai.evaluation.result events on S1 and S5. Posting that line to /otlp/v1/traces: 200 and nothing new
	// (span_duplicate up by 7, duplicate up by 1 for S2's row, skipped_gateway up by 4: the three spans with
	// bobr.call_id and S6). bobr traces send local --since 1h --where "trace_id:<T>": within 10 seconds the receiver
	// holds the 7 app spans of <T> (by span id)."
	if !t.Run("22 export and send", func(t *testing.T) {
		out := strings.TrimSuffix(srv.MustCLI(t, "traces", "export", "--since", "1h", "--where", "trace_id:"+T), "\n")
		if strings.Count(out, "\n") != 0 || out == "" {
			t.Fatalf("traces export: %d lines, want one:\n%.2000s", strings.Count(out, "\n")+1, out)
		}
		req, err := otlp.DecodeJSON([]byte(out))
		if err != nil {
			t.Fatalf("the export line is not OTLP JSON: %v", err)
		}
		var app []string
		gateway := 0
		evals := map[string]string{} // evaluation name -> span id
		for _, rs := range req.GetResourceSpans() {
			for _, ss := range rs.GetScopeSpans() {
				for _, s := range ss.GetSpans() {
					id := hex.EncodeToString(s.GetSpanId())
					if hex.EncodeToString(s.GetTraceId()) != T {
						t.Errorf("span %s of trace %x in the export of T", id, s.GetTraceId())
					}
					if slices.ContainsFunc(s.GetAttributes(), func(kv *commonpb.KeyValue) bool { return kv.GetKey() == "bobr.call_id" }) {
						gateway++
					} else {
						app = append(app, id)
					}
					for _, e := range s.GetEvents() {
						if e.GetName() != "gen_ai.evaluation.result" {
							continue
						}
						for _, kv := range e.GetAttributes() {
							if kv.GetKey() == "gen_ai.evaluation.name" {
								evals[kv.GetValue().GetStringValue()] = id
							}
						}
					}
				}
			}
		}
		slices.Sort(app)
		if !slices.Equal(app, appSpans) || gateway != 3 || !reflect.DeepEqual(evals, map[string]string{"helpfulness": S1, "correct": S5}) {
			t.Errorf("the export: app spans %v (want %v), %d spans with bobr.call_id (want 3), evaluation events %v", app, appSpans, gateway, evals)
		}

		before, rowsBefore := counts(t, srv), len(rows(t, srv, "--trace", T))
		if resp, body := srv.Do(t, "POST", "/otlp/v1/traces", out, "Authorization", "Bearer "+callKey); resp.StatusCode != http.StatusOK {
			t.Fatalf("posting the export back: %d %s", resp.StatusCode, body)
		}
		waitCounts(t, srv, map[string]int64{"span_duplicate": before["span_duplicate"] + 7, "duplicate": before["duplicate"] + 1,
			"skipped_gateway": before["skipped_gateway"] + 4, "span_stored": before["span_stored"], "accepted": before["accepted"]})
		if tr := mustShow(t, srv, T); len(tr.Spans) != 7 || len(rows(t, srv, "--trace", T)) != rowsBefore {
			t.Errorf("posting the export back added something: %d spans, %d rows (were 7 and %d)", len(tr.Spans),
				len(rows(t, srv, "--trace", T)), rowsBefore)
		}

		// Ingest never exports what it took in: before the send, the receiver holds none of the app spans.
		if got := rcv.spanIDs(T); slices.ContainsFunc(appSpans, func(id string) bool { return got[id] }) {
			t.Fatalf("before traces send, the receiver already holds app spans of T: %v", got)
		}
		srv.MustCLI(t, "traces", "send", "local", "--since", "1h", "--where", "trace_id:"+T)
		waitFor(t, 10*time.Second, "the receiver does not hold the 7 app spans of T", func() bool {
			got := rcv.spanIDs(T)
			for _, id := range appSpans {
				if !got[id] {
					return false
				}
			}
			return true
		})
	}) {
		return
	}

	// 23. "Deletion. Read bobr calls list --trace <T> --json first. bobr traces delete <T> --reason acceptance. Expect:
	// bobr traces list --where "trace_id:<T>" --json returns nothing; bobr traces show <T> --json holds no span and no
	// stored summary (stale true, spans 0), only the gateway call's node, as for any lone call; bobr calls list --trace
	// <T> --json returns the same rows as before the delete, with their costs; GET /admin/v1/calls/<the gateway call
	// id>/capture answers 404; bobr score list --trace <T> --json is empty; bobr audit list --kind trace_deletion --json
	// shows one change with reason acceptance. bobr traces delete --where 'user:user-8' --since 1h --dry-run --reason
	// test --json answers {"traces": 1} and deletes nothing."
	if !t.Run("23 deletion", func(t *testing.T) {
		before := rows(t, srv, "--trace", T)
		srv.MustCLI(t, "traces", "delete", T, "--reason", "acceptance")
		if got := traceList(t, srv, readKey, "--where", "trace_id:"+T); len(got) != 0 {
			t.Errorf("traces list --where trace_id:T after the delete: %v", traceIDs(got))
		}
		// Finding: the trace answer makes every row no stored span names a call node (task 47's CallNodes), so with S2's
		// span deleted its kept otel row is a node too: the answer holds two nodes, the gateway call's and S2's row's.
		tr := mustShow(t, srv, T)
		var nodes []string
		for _, n := range tr.Calls {
			nodes = append(nodes, n.CallID)
		}
		slices.Sort(nodes)
		want := []string{gatewayCall, s2Call}
		slices.Sort(want)
		if len(tr.Spans) != 0 || !tr.Trace.Stale || tr.Trace.Spans != 0 || !slices.Equal(nodes, want) {
			t.Errorf("traces show T after the delete: %d spans, stale %v, summary spans %d, call nodes %v; want none, true, 0, "+
				"and the gateway call %s and S2's row %s", len(tr.Spans), tr.Trace.Stale, tr.Trace.Spans, nodes, gatewayCall, s2Call)
		}
		if i := slices.IndexFunc(tr.Calls, func(n traces.CallNode) bool { return n.CallID == gatewayCall }); i < 0 ||
			len(tr.Calls[i].Attempts) != 2 || tr.Calls[i].ParentSpanID != "" {
			t.Errorf("the gateway call's node after the delete: %+v, want its two attempts and no parent span", tr.Calls)
		}
		after := rows(t, srv, "--trace", T)
		key := func(rs []core.CallRow) []string {
			var out []string
			for _, r := range rs {
				out = append(out, fmt.Sprintf("%s %.9f", r.ID, r.CostUSD))
			}
			slices.Sort(out)
			return out
		}
		if !slices.Equal(key(after), key(before)) || len(before) != 3 {
			t.Errorf("calls list --trace T after the delete %v, before %v", key(after), key(before))
		}
		if resp, body := srv.Do(t, "GET", "/admin/v1/calls/"+gatewayCall+"/capture", ""); resp.StatusCode != http.StatusNotFound {
			t.Errorf("the gateway call's capture after the delete: %d %s, want 404", resp.StatusCode, body)
		}
		if got := scores(t, srv, T); len(got) != 0 {
			t.Errorf("score list --trace T after the delete: %+v", got)
		}
		var audit struct {
			Changes []core.Change `json:"changes"`
		}
		decodeJSON(t, "audit list", srv.MustCLI(t, "audit", "list", "--kind", "trace_deletion", "--json"), &audit)
		if len(audit.Changes) != 1 || audit.Changes[0].Reason != "acceptance" {
			t.Errorf("audit list --kind trace_deletion: %+v, want one change with reason acceptance", audit.Changes)
		}
		var dry core.TraceDeletion
		decodeJSON(t, "traces delete --dry-run", srv.MustCLI(t, "traces", "delete", "--where", "user:user-8", "--since", "1h", "--dry-run",
			"--reason", "test", "--json"), &dry)
		if dry.Traces != 1 {
			t.Errorf("traces delete --where user:user-8 --dry-run: %+v, want traces 1", dry)
		}
		if got := traceIDs(traceList(t, srv, readKey, "--where", "user:user-8", "--since", "1h")); !slices.Equal(got, []string{lfTrace}) {
			t.Errorf("after the dry run, traces of user-8: %v, want [%s]", got, lfTrace)
		}
	}) {
		return
	}

	// 24. SDKs - not in this test: the shared case agent_trace proves it (make test PKG=./sdk/testcases/... runs it
	// with the reference driver; CI's SDK jobs run it with the TypeScript, C# and Python drivers).
}

// flushNow sends what the span exporter holds now instead of waiting for its one-second job.
func flushNow(t *testing.T, srv *servertest.Server) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	if err := srv.Parts.Spans.(*otel.Exporter).Flush(ctx); err != nil {
		t.Fatal(err)
	}
}
