// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package otel

import (
	"bytes"
	"context"
	"crypto/rand"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/otel/oteltest"
	"github.com/Ken-Technology/bobr/internal/secretbox"
)

// fakeSnaps holds a snapshot per project.
type fakeSnaps map[string]*core.Snapshot

func (f fakeSnaps) Snapshot(project string) (*core.Snapshot, error) {
	if s, ok := f[project]; ok {
		return s, nil
	}
	return nil, core.Errorf(core.ErrNotFound, "project %s does not exist", project)
}

type fixedClock struct{}

func (fixedClock) Now() time.Time { return t0 }

// syncBuffer is a log sink the exporter writes from one goroutine and the test reads from another.
type syncBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *syncBuffer) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}

// newTestExporter builds an exporter on project demo with these exporters, the vendors of testVendors and these
// secrets, sealed.
func newTestExporter(t *testing.T, exporters map[string]core.ExporterSpec, secrets map[string]string) (*Exporter, fakeSnaps, *syncBuffer) {
	t.Helper()
	key := make([]byte, 32)
	_, _ = rand.Read(key)
	box, err := secretbox.New(key, secretbox.PurposeSecrets)
	if err != nil {
		t.Fatal(err)
	}
	snap := &core.Snapshot{Project: "demo", Vendors: testVendors, Secrets: map[string][]byte{},
		Settings: core.SettingsSpec{Observability: &core.ObservabilitySettings{Exporters: exporters}}}
	for name, v := range secrets {
		if snap.Secrets[name], err = box.Seal([]byte(v), secretbox.SecretAAD("demo", name)); err != nil {
			t.Fatal(err)
		}
	}
	snaps := fakeSnaps{"demo": snap, "quiet": {Project: "quiet"}}
	log := &syncBuffer{}
	e := New(Deps{Snapshots: snaps, Box: box, Client: &http.Client{}, Clock: fixedClock{},
		Log: slog.New(slog.NewTextHandler(log, nil)), Version: "1.2.3", Instance: "inst-1"})
	return e, snaps, log
}

func flush(t *testing.T, e *Exporter) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := e.Flush(ctx); err != nil {
		t.Fatalf("Flush: %v", err)
	}
}

func TestExportProtobufGzip(t *testing.T) {
	plain, named := oteltest.Start(t), oteltest.Start(t)
	e, _, _ := newTestExporter(t, map[string]core.ExporterSpec{
		"local": {Endpoint: plain.URL, HeadersRef: "otel-headers"},
		"named": {Endpoint: named.URL, ServiceName: "svc-a"},
	}, map[string]string{"otel-headers": "k=v,x-team=a%20b,auth=Basic a+b/c=="})
	e.CallEnded(okEnd())
	flush(t, e)

	reqs := plain.Requests()
	if len(reqs) != 1 {
		t.Fatalf("%d requests, want 1", len(reqs))
	}
	r := reqs[0]
	if r.ContentType != "application/x-protobuf" || !r.Gzip || r.Spans != 2 || r.Header.Get("Content-Encoding") != "gzip" ||
		r.Header.Get("User-Agent") != "bobr/1.2.3" {
		t.Errorf("request %q gzip %v spans %d headers %v", r.ContentType, r.Gzip, r.Spans, r.Header)
	}
	// A + stays a + (base64 tokens hold it), as OTEL_EXPORTER_OTLP_HEADERS reads it.
	if r.Header.Get("K") != "v" || r.Header.Get("X-Team") != "a b" || r.Header.Get("Auth") != "Basic a+b/c==" {
		t.Errorf("headers from the secret: k %q, x-team %q, auth %q", r.Header.Get("K"), r.Header.Get("X-Team"), r.Header.Get("Auth"))
	}
	spans := plain.Spans()
	if len(spans) != 2 || spans[0].Scope != "bobr" || spans[0].TraceID != testTrace || spans[1].ParentSpanID != spans[0].SpanID {
		t.Fatalf("spans %+v", spans)
	}
	wantAttrs(t, "resource", spans[0].Resource, map[string]any{"service.name": "bobr", "service.version": "1.2.3",
		"service.instance.id": "inst-1", "bobr.project": "demo"})
	if got := named.Wait(t, 2, time.Second); got[0].Resource["service.name"] != "svc-a" || named.Requests()[0].Header.Get("X-Team") != "" {
		t.Errorf("named exporter: resource %v", got[0].Resource)
	}
}

func TestExportSkips(t *testing.T) {
	on, off := oteltest.Start(t), oteltest.Start(t)
	e, snaps, _ := newTestExporter(t, map[string]core.ExporterSpec{
		"on":  {Endpoint: on.URL},
		"off": {Endpoint: off.URL, Disabled: true},
	}, nil)

	// Rows bobr took in rather than made are never exported.
	for _, src := range []string{core.SourceIngest, core.SourceImport, core.SourceOTel} {
		end := okEnd()
		end.Rows[0].Source = src
		e.CallEnded(end)
	}
	if n := len(e.q.ch); n != 0 {
		t.Fatalf("ingested rows queued %d calls", n)
	}
	// A project with no exporter queues nothing.
	quiet := okEnd()
	quiet.Project = "quiet"
	e.CallEnded(quiet)
	if n := len(e.q.ch); n != 0 {
		t.Fatalf("a project with no exporter queued %d calls", n)
	}
	// Playground and eval calls are exported; the disabled exporter gets nothing.
	for _, src := range []string{core.SourcePlayground, core.SourceEval} {
		end := okEnd()
		end.Rows[0].Source = src
		e.CallEnded(end)
	}
	flush(t, e)
	if n := len(on.Spans()); n != 4 {
		t.Errorf("the enabled exporter got %d spans, want 4", n)
	}
	if n := len(off.Requests()); n != 0 {
		t.Errorf("the disabled exporter got %d requests", n)
	}
	// A project whose only exporter is disabled queues nothing.
	snaps["demo"].Settings.Observability.Exporters = map[string]core.ExporterSpec{"off": {Endpoint: off.URL, Disabled: true}}
	e.CallEnded(okEnd())
	if n := len(e.q.ch); n != 0 {
		t.Fatalf("a project with only a disabled exporter queued %d calls", n)
	}
}

func TestQueueFullDrops(t *testing.T) {
	rcv := oteltest.Start(t)
	e, _, _ := newTestExporter(t, map[string]core.ExporterSpec{"local": {Endpoint: rcv.URL}}, nil)
	end := okEnd()
	// Measured over all 10,001 calls: one sample alone can catch a GC pause on a busy machine. A full queue that
	// waited would hang here, and the dropped count shows the last call returned without queueing.
	start := time.Now()
	for i := 0; i < queueSize+1; i++ {
		e.CallEnded(end)
	}
	each := time.Since(start) / (queueSize + 1)
	if n, d := len(e.q.ch), e.q.dropped.Load(); n != queueSize || d != 1 {
		t.Fatalf("queued %d, dropped %d; want %d and 1", n, d, queueSize)
	}
	if each >= 10*time.Millisecond {
		t.Errorf("CallEnded took %s each, want under 10ms", each)
	}
}

func TestBatchSize(t *testing.T) {
	rcv := oteltest.Start(t)
	e, _, _ := newTestExporter(t, map[string]core.ExporterSpec{"local": {Endpoint: rcv.URL}}, nil)
	for i := range 300 {
		end := okEnd()
		id := fmt.Sprintf("0195f0a8-7c3e-7000-8000-%012d", i)
		end.CallID = id
		end.Rows = []core.CallRow{okRow(id, 1), okRow(id+"-2", 2)}
		e.CallEnded(end)
	}
	flush(t, e)
	reqs := rcv.Requests()
	if len(reqs) != 2 || reqs[0].Spans != batchSpans || reqs[1].Spans != 900-batchSpans {
		t.Fatalf("%d requests: %+v; want 2 of %d and %d spans", len(reqs), reqs, batchSpans, 900-batchSpans)
	}
}

func TestExportFailureLogged(t *testing.T) {
	rcv := oteltest.Start(t)
	rcv.Answer(http.StatusServiceUnavailable)
	e, _, log := newTestExporter(t, map[string]core.ExporterSpec{"local": {Endpoint: rcv.URL}}, nil)
	e.CallEnded(okEnd())
	flush(t, e)
	if n := len(rcv.Requests()); n != 1 || len(rcv.Spans()) != 0 || len(e.q.ch) != 0 {
		t.Fatalf("%d requests, %d spans kept, %d queued", n, len(rcv.Spans()), len(e.q.ch))
	}
	line := log.String()
	host := strings.TrimPrefix(strings.TrimSuffix(rcv.URL, "/v1/traces"), "http://")
	if !strings.Contains(line, "level=WARN") || !strings.Contains(line, "exporter=local") || !strings.Contains(line, "503") ||
		strings.Contains(line, host) {
		t.Errorf("log %q: want a warning naming exporter local and 503, and not %s", line, host)
	}
	// The next flush has nothing left: the batch was dropped.
	rcv.Answer(0)
	flush(t, e)
	if n := len(rcv.Requests()); n != 1 {
		t.Errorf("%d requests after a second flush, want 1", n)
	}
}

func TestExportHeadersSecretBad(t *testing.T) {
	rcv := oteltest.Start(t)
	e, _, log := newTestExporter(t, map[string]core.ExporterSpec{
		"missing": {Endpoint: rcv.URL, HeadersRef: "nope"},
		"broken":  {Endpoint: rcv.URL, HeadersRef: "otel-headers"},
	}, map[string]string{"otel-headers": "Authorization Bearer otel-secret-456"})
	for _, c := range []struct{ name, msg string }{
		{"missing", "secret nope does not exist"},
		{"broken", "secret otel-headers is not k=v,k=v"},
	} {
		res, err := e.Test(context.Background(), "demo", c.name)
		if err != nil || res.OK || res.Status != 0 || res.Message != c.msg {
			t.Errorf("Test %s: %+v, %v; want status 0 and %q", c.name, res, err, c.msg)
		}
	}
	e.CallEnded(okEnd())
	flush(t, e)
	if n := len(rcv.Requests()); n != 0 {
		t.Errorf("%d requests with bad headers secrets", n)
	}
	if l := log.String(); !strings.Contains(l, "exporter=broken") || strings.Contains(l, "otel-secret-456") {
		t.Errorf("log %q", l)
	}
}
