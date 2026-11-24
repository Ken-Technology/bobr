// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package otel

import (
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"google.golang.org/protobuf/proto"

	"github.com/Ken-Technology/bobr/internal/core"
	coltracepb "github.com/Ken-Technology/bobr/third_party/opentelemetry-proto/gen/collector/trace/v1"
	tracepb "github.com/Ken-Technology/bobr/third_party/opentelemetry-proto/gen/trace/v1"
)

// maxAnswerRead is the most of an exporter's answer read before the connection is closed.
const maxAnswerRead = 64 << 10

// export sends one batch to one exporter as an OTLP ExportTraceServiceRequest: protobuf (or encodeJSON for
// http/json), gzipped, POSTed to spec.Endpoint with headers, Content-Type application/x-protobuf (or
// application/json), Content-Encoding gzip and User-Agent bobr/<version>. It answers the HTTP status (0 when
// no answer came), the answer's Retry-After (seconds or an HTTP date; 0 when absent or unreadable), and,
// unless 2xx, an error whose text never holds the URL or a header.
func (e *Exporter) export(ctx context.Context, spec core.ExporterSpec, headers map[string]string, batch *tracepb.ResourceSpans) (status int, retryAfter time.Duration, err error) {
	req := &coltracepb.ExportTraceServiceRequest{ResourceSpans: []*tracepb.ResourceSpans{batch}}
	contentType := "application/x-protobuf"
	var body []byte
	if spec.Protocol == core.ProtocolJSON {
		contentType = "application/json"
		body, err = encodeJSON(req)
	} else {
		body, err = proto.Marshal(req)
	}
	if err != nil {
		return 0, 0, err
	}
	var zipped bytes.Buffer
	zw := gzip.NewWriter(&zipped)
	_, _ = zw.Write(body)
	_ = zw.Close()
	hr, err := http.NewRequestWithContext(ctx, http.MethodPost, spec.Endpoint, &zipped)
	if err != nil {
		return 0, 0, errors.New("the exporter's endpoint is not a URL bobr can send to")
	}
	for k, v := range headers {
		hr.Header.Set(k, v)
	}
	hr.Header.Set("Content-Type", contentType)
	hr.Header.Set("Content-Encoding", "gzip")
	hr.Header.Set("User-Agent", "bobr/"+e.d.Version)
	resp, err := e.d.Client.Do(hr)
	if err != nil {
		var ue *url.Error
		if errors.As(err, &ue) {
			err = ue.Err // *url.Error prints the URL
		}
		return 0, 0, err
	}
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, maxAnswerRead))
	_ = resp.Body.Close()
	retryAfter = parseRetryAfter(resp.Header.Get("Retry-After"), e.d.Clock.Now())
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return resp.StatusCode, retryAfter, fmt.Errorf("the exporter answered %d", resp.StatusCode)
	}
	return resp.StatusCode, retryAfter, nil
}

// parseRetryAfter reads a Retry-After value: seconds, or an HTTP date after now. 0 when absent or unreadable.
func parseRetryAfter(v string, now time.Time) time.Duration {
	v = strings.TrimSpace(v)
	if v == "" {
		return 0
	}
	if s, err := strconv.ParseInt(v, 10, 64); err == nil {
		if s < 0 {
			return 0
		}
		return time.Duration(s) * time.Second
	}
	if t, err := http.ParseTime(v); err == nil && t.After(now) {
		return t.Sub(now)
	}
	return 0
}
