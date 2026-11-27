// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Package otel builds an OpenTelemetry trace for each call through bobr and sends it to the project's
// exporters over OTLP/HTTP.
package otel

import (
	"context"
	"crypto/rand"
	"fmt"
	"log/slog"
	"maps"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/secretbox"
	commonpb "github.com/Ken-Technology/bobr/third_party/opentelemetry-proto/gen/common/v1"
	resourcepb "github.com/Ken-Technology/bobr/third_party/opentelemetry-proto/gen/resource/v1"
	tracepb "github.com/Ken-Technology/bobr/third_party/opentelemetry-proto/gen/trace/v1"
)

// Snapshots is where the exporter reads a project's settings, vendors and sealed secrets. *registry.Memory is one.
// Stale is true while the held snapshot may miss a change (a reload failed): the exporter then sends no text.
type Snapshots interface {
	Snapshot(project string) (*core.Snapshot, error)
	Stale(project string) bool
}

// CaptureReader reads a call's capture; *capture.Writer is one. Task 06 uses it for full content.
type CaptureReader interface {
	Read(ctx context.Context, project, callID string) (request, response []byte, truncated bool, err error)
	Flush(ctx context.Context) error
}

// Deps is everything the exporter uses. Later tasks read it through Exporter.d; add a field rather than change one.
type Deps struct {
	Store     core.Store
	Snapshots Snapshots
	Box       core.SecretBox
	Client    *http.Client  // the shared outbound client
	Captures  CaptureReader // nil: full content sends no text
	Clock     core.Clock
	Log       *slog.Logger
	PublicURL string // BOBR_PUBLIC_URL; "" makes a capture reference a path
	Version   string // bobr's version: service.version and the scope version
	Instance  string // this process: service.instance.id
}

// Exporter is the span export part. It implements core.SpanExporter.
type Exporter struct {
	d Deps
	q *queue // exporter.go: the live queue
}

var _ core.SpanExporter = (*Exporter)(nil)

// New builds the exporter. It starts no goroutine: the job that calls Flush does the sending.
func New(d Deps) *Exporter {
	e := &Exporter{d: d}
	e.q = newQueue(e)
	return e
}

// target is one exporter of a project, with what sending to it needs.
type target struct {
	Name       string
	Spec       core.ExporterSpec
	Headers    map[string]string // from the headers_ref secret; nil for none
	HeadersErr error             // the headers secret is missing or does not parse: names the secret, never its value
}

// targets returns the project's exporters, sorted by name. Disabled ones are left out unless all is set.
// The error is the snapshot's; a bad headers secret is the target's HeadersErr, so it stops only that exporter
// (Flush logs it at Warn and skips the exporter).
func (e *Exporter) targets(project string, all bool) ([]target, *core.Snapshot, error) {
	snap, err := e.d.Snapshots.Snapshot(project)
	if err != nil {
		return nil, nil, err
	}
	obs := snap.Settings.Observability
	if obs == nil {
		return nil, snap, nil
	}
	var out []target
	for _, name := range slices.Sorted(maps.Keys(obs.Exporters)) {
		spec := obs.Exporters[name]
		if spec.Disabled && !all {
			continue
		}
		t := target{Name: name, Spec: spec}
		if spec.HeadersRef != "" {
			t.Headers, t.HeadersErr = e.headers(project, snap, spec.HeadersRef)
		}
		out = append(out, t)
	}
	return out, snap, nil
}

// headers opens the secret name and reads it as k=v,k=v: each item splits on its first =, both sides trimmed,
// and the value is percent-decoded with url.PathUnescape, as the OTel SDKs read OTEL_EXPORTER_OTLP_HEADERS.
// A + stays a + (QueryUnescape would turn it into a space and break base64 tokens).
func (e *Exporter) headers(project string, snap *core.Snapshot, name string) (map[string]string, error) {
	sealed, ok := snap.Secrets[name]
	if !ok {
		return nil, fmt.Errorf("secret %s does not exist", name)
	}
	plain, err := e.d.Box.Open(sealed, secretbox.SecretAAD(project, name))
	if err != nil {
		return nil, fmt.Errorf("secret %s cannot be opened", name)
	}
	h := map[string]string{}
	for _, item := range strings.Split(string(plain), ",") {
		k, v, ok := strings.Cut(item, "=")
		k = strings.TrimSpace(k)
		v, err := url.PathUnescape(strings.TrimSpace(v))
		if !ok || k == "" || err != nil {
			return nil, fmt.Errorf("secret %s is not k=v,k=v", name)
		}
		h[k] = v
	}
	return h, nil
}

// prepare returns the spans the exporter sends for one call, or nil when it does not keep the call:
// keep (sampler.go), then sensitiveNow, then BuildSpans, then applyContent (content.go), then applyLegacy
// (legacy.go) when spec.Legacy.
func (e *Exporter) prepare(ctx context.Context, project string, spec core.ExporterSpec, end core.CallEnd, snap *core.Snapshot) []*tracepb.Span {
	if !keep(spec, end) {
		return nil
	}
	in := SpanInput{}
	if snap != nil {
		in.Vendors = snap.Vendors
	}
	end = sensitiveNow(end, snap, e.d.Snapshots.Stale(project))
	spans := BuildSpans(end, in)
	if spans == nil {
		return nil
	}
	applyContent(ctx, spec.Content, end, spans, e.d.PublicURL, e.d.Captures)
	if spec.Legacy {
		applyLegacy(spans)
	}
	return spans
}

// sensitiveNow returns end with its rows copied, each marked sensitive when the snapshot holds its operation
// sensitive now, and every one while the snapshot is stale. A call resolved before an admin marked its operation
// sensitive, or while this process could not load that change, then sends no text, no reference and no status
// description, as the call of a sensitive operation does.
func sensitiveNow(end core.CallEnd, snap *core.Snapshot, stale bool) core.CallEnd {
	end.Rows = slices.Clone(end.Rows)
	for i, r := range end.Rows {
		if stale || snap != nil && snap.Operations[r.Operation].Sensitive {
			end.Rows[i].Sensitive = true
		}
	}
	return end
}

// batchFor wraps spans in one ResourceSpans with the resource (service.name, service.version,
// service.instance.id, bobr.project) and the scope "bobr".
func (e *Exporter) batchFor(project string, spec core.ExporterSpec, spans []*tracepb.Span) *tracepb.ResourceSpans {
	service := spec.ServiceName
	if service == "" {
		service = "bobr"
	}
	var res attrs
	res.str(AttrServiceName, service)
	res.str(AttrServiceVersion, e.d.Version)
	res.str(AttrServiceInstanceID, e.d.Instance)
	res.str("bobr.project", project)
	return &tracepb.ResourceSpans{
		Resource: &resourcepb.Resource{Attributes: res},
		ScopeSpans: []*tracepb.ScopeSpans{{
			Scope: &commonpb.InstrumentationScope{Name: "bobr", Version: e.d.Version},
			Spans: spans,
		}},
	}
}

// Test sends one span named bobr.test to the exporter and reports the answer. It works on a disabled
// exporter too. No such exporter: an error wrapping core.ErrNotFound, "exporter %q does not exist".
func (e *Exporter) Test(ctx context.Context, project, exporter string) (core.ExportTest, error) {
	ts, _, err := e.targets(project, true)
	if err != nil {
		return core.ExportTest{}, err
	}
	i := slices.IndexFunc(ts, func(t target) bool { return t.Name == exporter })
	if i < 0 {
		return core.ExportTest{}, core.Errorf(core.ErrNotFound, "exporter %q does not exist", exporter)
	}
	t := ts[i]
	res := core.ExportTest{Exporter: exporter}
	if t.HeadersErr != nil {
		res.Message = t.HeadersErr.Error()
		return res, nil
	}
	traceID, spanID := make([]byte, 16), make([]byte, 8)
	_, _ = rand.Read(traceID)
	_, _ = rand.Read(spanID)
	now := nanos(e.d.Clock.Now())
	var a attrs
	a.str("bobr.project", project)
	a.flag("bobr.test", true)
	span := &tracepb.Span{TraceId: traceID, SpanId: spanID, Name: "bobr.test", Kind: tracepb.Span_SPAN_KIND_INTERNAL,
		StartTimeUnixNano: now, EndTimeUnixNano: now, Attributes: a}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	status, _, err := e.export(ctx, t.Spec, t.Headers, e.batchFor(project, t.Spec, []*tracepb.Span{span}))
	res.Status, res.OK = status, err == nil
	switch {
	case err == nil:
	case status != 0:
		res.Message = fmt.Sprintf("the exporter answered %d %s", status, http.StatusText(status))
	default:
		res.Message = err.Error()
	}
	return res, nil
}

// Replay exports a window of stored calls again to one exporter (replay.go).
func (e *Exporter) Replay(ctx context.Context, project string, in core.ReplayInput) (core.ReplayResult, error) {
	return e.replay(ctx, project, in)
}
