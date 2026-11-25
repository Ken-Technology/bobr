// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api_test

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"math"
	"net/http"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/encoding/protowire"
	"google.golang.org/protobuf/proto"

	"github.com/Ken-Technology/bobr/internal/api"
	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/fakevendor"
	"github.com/Ken-Technology/bobr/internal/otlp"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
	coltracepb "github.com/Ken-Technology/bobr/third_party/opentelemetry-proto/gen/collector/trace/v1"
)

// otlpStatus reads an OTLP error body, a google.rpc.Status, written as protobuf.
func otlpStatus(t *testing.T, b []byte) (code int64, message string) {
	t.Helper()
	for len(b) > 0 {
		num, typ, n := protowire.ConsumeTag(b)
		if n < 0 {
			t.Fatalf("not a google.rpc.Status: %x", b)
		}
		b = b[n:]
		switch {
		case num == 1 && typ == protowire.VarintType:
			v, n := protowire.ConsumeVarint(b)
			if n < 0 {
				t.Fatalf("bad code: %x", b)
			}
			code, b = int64(v), b[n:]
		case num == 2 && typ == protowire.BytesType:
			v, n := protowire.ConsumeString(b)
			if n < 0 {
				t.Fatalf("bad message: %x", b)
			}
			message, b = v, b[n:]
		default:
			n := protowire.ConsumeFieldValue(num, typ, b)
			if n < 0 {
				t.Fatalf("bad field %d: %x", num, b)
			}
			b = b[n:]
		}
	}
	return code, message
}

func gzipped(t *testing.T, b []byte) string {
	t.Helper()
	var buf bytes.Buffer
	zw := gzip.NewWriter(&buf)
	if _, err := zw.Write(b); err != nil {
		t.Fatal(err)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.String()
}

// TestOTLPRoute is the transport of POST /otlp/v1/traces with a call key: JSON and gzip protobuf in, the
// answer in the same encoding, 415 for another type or encoding, 413 past 8 MiB sent or 64 MiB unzipped,
// the error body an OTLP google.rpc.Status, and 401 with no key or a revoked one. The row it stores is
// acceptance step 10's: no cache price on small-1, so the cache tokens bill at the input price, an estimate.
func TestOTLPRoute(t *testing.T) {
	srv := servertest.Start(t)
	srv.RegisterSlice(t, fakevendor.Start(t), nil)
	key, _ := rolesNewKey(t, srv, "shop-api", core.RoleCall)
	fixture, err := os.ReadFile("../../examples/otel/fixtures/genai-chat.json")
	if err != nil {
		t.Fatal(err)
	}
	post := func(body string, header ...string) (*http.Response, []byte) {
		t.Helper()
		return srv.Do(t, "POST", "/otlp/v1/traces", body, rolesAs(key, header...)...)
	}

	resp, body := post(string(fixture), "Content-Type", "application/json; charset=utf-8")
	var answer coltracepb.ExportTraceServiceResponse
	if resp.StatusCode != http.StatusOK || resp.Header.Get("Content-Type") != "application/json" ||
		protojson.Unmarshal(body, &answer) != nil || answer.GetPartialSuccess() != nil {
		t.Fatalf("JSON: %d %q %s", resp.StatusCode, resp.Header.Get("Content-Type"), body)
	}
	rows, _, err := srv.Store.ListCalls(context.Background(), srv.Project, core.CallFilter{Source: core.SourceOTel})
	if err != nil || len(rows) != 1 {
		t.Fatalf("rows: %d %v", len(rows), err)
	}
	r := rows[0]
	if r.Operation != "shop-api.chat" || r.Model != "small-1" || r.Usage.InputTokens != 300 || r.Usage.CacheReadTokens != 800 ||
		r.CostSource != core.CostEstimate || math.Abs(r.CostUSD-0.0013) > 1e-12 || r.Usage.VendorCostUSD == nil ||
		*r.Usage.VendorCostUSD != 0.0021 || r.Trusted || r.Caller != "shop-api" || r.TraceID != "5b8efff798038103d269b633813fc60c" {
		t.Fatalf("row: %+v", r)
	}

	req, err := otlp.DecodeJSON(fixture)
	if err != nil {
		t.Fatal(err)
	}
	pb, err := proto.Marshal(req)
	if err != nil {
		t.Fatal(err)
	}
	resp, body = post(gzipped(t, pb), "Content-Type", "application/x-protobuf", "Content-Encoding", "GZIP")
	answer.Reset()
	if resp.StatusCode != http.StatusOK || resp.Header.Get("Content-Type") != "application/x-protobuf" ||
		proto.Unmarshal(body, &answer) != nil || answer.GetPartialSuccess() != nil {
		t.Fatalf("gzip protobuf: %d %q %x", resp.StatusCode, resp.Header.Get("Content-Type"), body)
	}

	// A rejected span is named in partial_success, in the request's encoding. 8 hex characters are not an
	// OTLP id, so they read as base64: 6 bytes.
	bad := strings.Replace(string(fixture), `"spanId": "eee19b7ec3c1b174"`, `"spanId": "eee19b7e"`, 1)
	resp, body = post(bad, "Content-Type", "application/json")
	var partial struct {
		PartialSuccess struct {
			RejectedSpans string `json:"rejectedSpans"`
			ErrorMessage  string `json:"errorMessage"`
		} `json:"partialSuccess"`
	}
	if resp.StatusCode != http.StatusOK || json.Unmarshal(body, &partial) != nil || partial.PartialSuccess.RejectedSpans != "1" ||
		partial.PartialSuccess.ErrorMessage != "span 1: span id must be 8 bytes, not 6" {
		t.Fatalf("a bad span: %d %s", resp.StatusCode, body)
	}

	for name, c := range map[string]struct {
		body     string
		header   []string
		status   int
		code     int64
		message  string
		protobuf bool
	}{
		"text/plain": {string(fixture), []string{"Content-Type", "text/plain"}, http.StatusUnsupportedMediaType, 3,
			"Content-Type must be application/x-protobuf or application/json", false},
		"no type": {string(pb), []string{"Content-Type", ""}, http.StatusUnsupportedMediaType, 3,
			"Content-Type must be application/x-protobuf or application/json", false},
		"br": {string(pb), []string{"Content-Type", "application/x-protobuf", "Content-Encoding", "br"},
			http.StatusUnsupportedMediaType, 3, "Content-Encoding must be gzip or none", true},
		"9 MiB": {strings.Repeat("\x00", 9<<20), []string{"Content-Type", "application/x-protobuf"},
			http.StatusRequestEntityTooLarge, 3, "the body is larger than 8 MiB", true},
		"65 MiB unzipped": {gzipped(t, make([]byte, 65<<20)), []string{"Content-Type", "application/x-protobuf", "Content-Encoding", "gzip"},
			http.StatusRequestEntityTooLarge, 3, "the body is larger than 64 MiB after gunzip", true},
		"not gzip": {string(pb), []string{"Content-Type", "application/json", "Content-Encoding", "gzip"},
			http.StatusBadRequest, 3, "the body is not gzip: gzip: invalid header", false},
		"not an export": {`{"resourceSpans": 3}`, []string{"Content-Type", "application/json"},
			http.StatusBadRequest, 3, "", false},
	} {
		resp, body := post(c.body, c.header...)
		if resp.StatusCode != c.status {
			t.Errorf("%s: %d %q, want %d", name, resp.StatusCode, body, c.status)
			continue
		}
		var code int64
		var message string
		if c.protobuf {
			if resp.Header.Get("Content-Type") != "application/x-protobuf" {
				t.Errorf("%s: Content-Type %q", name, resp.Header.Get("Content-Type"))
			}
			code, message = otlpStatus(t, body)
		} else {
			var v struct {
				Code    int64  `json:"code"`
				Message string `json:"message"`
			}
			if err := json.Unmarshal(body, &v); err != nil || resp.Header.Get("Content-Type") != "application/json" {
				t.Errorf("%s: %q %s", name, resp.Header.Get("Content-Type"), body)
			}
			code, message = v.Code, v.Message
		}
		if code != c.code || (c.message != "" && message != c.message) || message == "" {
			t.Errorf("%s: code %d message %q, want %d %q", name, code, message, c.code, c.message)
		}
	}

	resp, body = srv.Do(t, "POST", "/otlp/v1/traces", string(fixture), "Authorization", "")
	wantError(t, resp, body, http.StatusUnauthorized, "unauthorized", "")
	gone, goneKey := rolesNewKey(t, srv, "gone", core.RoleCall)
	if resp, body := srv.Do(t, "DELETE", "/admin/v1/keys/"+goneKey.ID, "", core.HeaderReason, "test"); resp.StatusCode != http.StatusOK {
		t.Fatalf("revoke: %d %s", resp.StatusCode, body)
	}
	resp, body = srv.Do(t, "POST", "/otlp/v1/traces", string(fixture), rolesAs(gone)...)
	wantError(t, resp, body, http.StatusUnauthorized, "unauthorized", "")
}

// The OTLP error answers carry the gRPC code of their status, and Retry-After in whole seconds rounded up.
func TestOTLPErrorCodes(t *testing.T) {
	stub := &stubIngest{}
	srv := servertest.Start(t, func(p *api.Parts) { p.Ingest = stub })
	for _, c := range []struct {
		out        core.IngestOutput
		status     int
		code       int64
		retryAfter string
	}{
		{core.IngestOutput{Status: 429, RetryAfter: 1500 * time.Millisecond, Message: "slow down"}, 429, 8, "2"},
		{core.IngestOutput{Status: 429, RetryAfter: time.Nanosecond, Message: "slow down"}, 429, 8, "1"},
		{core.IngestOutput{Status: 503, Message: "retry"}, 503, 14, ""},
		{core.IngestOutput{Status: 404, Message: "OTLP ingest is not built yet"}, 404, 5, ""},
		{core.IngestOutput{Status: 500, Message: "boom"}, 500, 13, ""},
		{core.IngestOutput{Status: 400, Message: "bad"}, 400, 3, ""},
	} {
		stub.set(c.out)
		resp, body := srv.Do(t, "POST", "/otlp/v1/traces", "x", "Content-Type", "application/x-protobuf")
		code, message := otlpStatus(t, body)
		if resp.StatusCode != c.status || code != c.code || message != c.out.Message || resp.Header.Get("Retry-After") != c.retryAfter {
			t.Errorf("%+v: %d code %d %q Retry-After %q", c.out, resp.StatusCode, code, message, resp.Header.Get("Retry-After"))
		}
	}
}

// stubIngest answers what the test set.
type stubIngest struct {
	mu  sync.Mutex
	out core.IngestOutput
}

func (s *stubIngest) set(out core.IngestOutput) {
	s.mu.Lock()
	s.out = out
	s.mu.Unlock()
}

func (s *stubIngest) Ingest(context.Context, core.IngestInput) core.IngestOutput {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.out
}

// gateIngest holds the first two requests until release is closed, and answers any other at once.
type gateIngest struct {
	n       atomic.Int32
	entered chan struct{}
	release chan struct{}
}

func (g *gateIngest) Ingest(context.Context, core.IngestInput) core.IngestOutput {
	if g.n.Add(1) <= 2 {
		g.entered <- struct{}{}
		<-g.release
	}
	return core.IngestOutput{}
}

// The process unzips and ingests two requests at once: a third waits a second for its turn and is answered
// 503 with Retry-After: 1, which OTLP exporters retry.
func TestOTLPRouteInFlight(t *testing.T) {
	g := &gateIngest{entered: make(chan struct{}, 2), release: make(chan struct{})}
	srv := servertest.Start(t, func(p *api.Parts) { p.Ingest = g })
	release := sync.OnceFunc(func() { close(g.release) })
	t.Cleanup(release) // before the server stops: it waits for the held requests
	post := func() (int, error) {
		req, err := http.NewRequest("POST", srv.URL+"/otlp/v1/traces", strings.NewReader("x"))
		if err != nil {
			return 0, err
		}
		req.Header.Set("Authorization", "Bearer "+srv.AdminKey)
		req.Header.Set("Content-Type", "application/x-protobuf")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			return 0, err
		}
		resp.Body.Close()
		return resp.StatusCode, nil
	}
	held := make(chan int, 2)
	for range 2 {
		go func() {
			status, err := post()
			if err != nil {
				t.Error(err)
			}
			held <- status
		}()
	}
	for range 2 {
		select {
		case <-g.entered:
		case <-time.After(10 * time.Second):
			t.Fatal("the first two requests did not reach ingest")
		}
	}

	started := time.Now()
	resp, body := srv.Do(t, "POST", "/otlp/v1/traces", "x", "Content-Type", "application/x-protobuf")
	code, message := otlpStatus(t, body)
	if resp.StatusCode != http.StatusServiceUnavailable || code != 14 || message != "the server is ingesting other spans; retry" ||
		resp.Header.Get("Retry-After") != "1" {
		t.Fatalf("a third request: %d code %d %q Retry-After %q", resp.StatusCode, code, message, resp.Header.Get("Retry-After"))
	}
	if waited := time.Since(started); waited < 900*time.Millisecond {
		t.Errorf("answered after %v, before its second of waiting", waited)
	}

	release()
	for range 2 {
		if status := <-held; status != http.StatusOK {
			t.Errorf("a held request: %d", status)
		}
	}
	if status, err := post(); err != nil || status != http.StatusOK {
		t.Fatalf("after the two: %d %v", status, err)
	}
}
