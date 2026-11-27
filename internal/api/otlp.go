// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"io"
	"math"
	"mime"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"

	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/encoding/protowire"
	"google.golang.org/protobuf/proto"

	"github.com/Ken-Technology/bobr/internal/core"
	coltracepb "github.com/Ken-Technology/bobr/third_party/opentelemetry-proto/gen/collector/trace/v1"
)

// OTLP ingest, POST /otlp/v1/traces. The route checks the transport (type, encoding, size) and writes the
// answer; the ingest part (internal/otlp) reads the spans.

const (
	otlpMaxBody     = 8 << 20  // as sent
	otlpMaxInflated = 64 << 20 // after gunzip
	// otlpInFlight is how many requests the process reads, unzips and ingests at once. One can hold a few
	// hundred MiB while its spans are decoded, and the gateway's calls share the process's memory.
	otlpInFlight = 2
	// otlpWait is how long a request waits for its turn before it is answered 503 with Retry-After: 1,
	// which OTLP exporters retry.
	otlpWait = time.Second
)

// otlpTraces takes OTLP spans from an app that skips the gateway and turns model calls into ledger rows.
// It answers an OTLP ExportTraceServiceResponse, or on an error an OTLP google.rpc.Status, in the
// encoding of the request.
func (a *API) otlpTraces(w http.ResponseWriter, r *http.Request) {
	isJSON := false
	switch mt, _, err := mime.ParseMediaType(r.Header.Get("Content-Type")); {
	case err == nil && mt == "application/x-protobuf":
	case err == nil && mt == "application/json":
		isJSON = true
	default:
		otlpError(w, true, http.StatusUnsupportedMediaType, "Content-Type must be application/x-protobuf or application/json", 0)
		return
	}
	gzipped := false
	switch strings.ToLower(strings.TrimSpace(r.Header.Get("Content-Encoding"))) { // content codings ignore case
	case "", "identity":
	case "gzip":
		gzipped = true
	default:
		otlpError(w, isJSON, http.StatusUnsupportedMediaType, "Content-Encoding must be gzip or none", 0)
		return
	}

	if r.ContentLength > otlpMaxBody {
		otlpError(w, isJSON, http.StatusRequestEntityTooLarge, "the body is larger than 8 MiB", 0)
		return
	}

	// The body is read only once the request has its turn, so the requests waiting for one hold no body. It
	// must arrive within bodyTimeout, so a slow client cannot keep the turn. The deadline is set before the
	// wait, so net/http's own read of a refused body is bounded too. It ends with the read, as readCallBody's
	// does (net/http also clears it when a body ends): left on the connection, it would cancel the ingest.
	rc := http.NewResponseController(w)
	_ = rc.SetReadDeadline(time.Now().Add(bodyTimeout))
	ctx, cancel := context.WithTimeout(r.Context(), otlpWait)
	err := a.otlp.Acquire(ctx, 1)
	cancel()
	if err != nil {
		p := principal(r)
		a.p.Log.Debug("otlp: refused, the server is ingesting other spans", "project", p.Project, "key", p.Name)
		otlpError(w, isJSON, http.StatusServiceUnavailable, "the server is ingesting other spans; retry", time.Second)
		return
	}
	defer a.otlp.Release(1)
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, otlpMaxBody))
	if err != nil {
		var tooLarge *http.MaxBytesError
		switch {
		case errors.As(err, &tooLarge):
			otlpError(w, isJSON, http.StatusRequestEntityTooLarge, "the body is larger than 8 MiB", 0)
		case errors.Is(err, os.ErrDeadlineExceeded):
			otlpError(w, isJSON, http.StatusBadRequest, "the body did not arrive within 60 seconds", 0)
		default:
			otlpError(w, isJSON, http.StatusBadRequest, "the body could not be read", 0)
		}
		return
	}
	_ = rc.SetReadDeadline(time.Time{})
	if gzipped {
		zr, err := gzip.NewReader(bytes.NewReader(body))
		if err != nil {
			otlpError(w, isJSON, http.StatusBadRequest, "the body is not gzip: "+err.Error(), 0)
			return
		}
		body, err = io.ReadAll(io.LimitReader(zr, otlpMaxInflated+1))
		if err != nil {
			otlpError(w, isJSON, http.StatusBadRequest, "the body is not gzip: "+err.Error(), 0)
			return
		}
		if len(body) > otlpMaxInflated {
			otlpError(w, isJSON, http.StatusRequestEntityTooLarge, "the body is larger than 64 MiB after gunzip", 0)
			return
		}
	}

	p := principal(r)
	out := a.ingester().Ingest(r.Context(), core.IngestInput{Project: p.Project, Caller: p.Name, JSON: isJSON, Body: body})
	if out.Status != 0 && out.Status != http.StatusOK {
		otlpError(w, isJSON, out.Status, out.Message, out.RetryAfter)
		return
	}
	resp := &coltracepb.ExportTraceServiceResponse{}
	if out.RejectedSpans > 0 {
		resp.PartialSuccess = &coltracepb.ExportTracePartialSuccess{RejectedSpans: out.RejectedSpans, ErrorMessage: out.Message}
	}
	var b []byte
	if isJSON {
		b, err = protojson.Marshal(resp)
	} else {
		b, err = proto.Marshal(resp)
	}
	if err != nil {
		otlpError(w, isJSON, http.StatusInternalServerError, "the answer could not be encoded", 0)
		return
	}
	otlpWrite(w, isJSON, http.StatusOK, b)
}

// otlpError writes the OTLP error body, a google.rpc.Status (code, message), as protobuf or as JSON, and
// Retry-After when retryAfter is above 0: its whole seconds rounded up, at least 1.
func otlpError(w http.ResponseWriter, isJSON bool, status int, message string, retryAfter time.Duration) {
	code := int32(13) // INTERNAL
	switch status {
	case http.StatusBadRequest, http.StatusRequestEntityTooLarge, http.StatusUnsupportedMediaType:
		code = 3 // INVALID_ARGUMENT
	case http.StatusTooManyRequests:
		code = 8 // RESOURCE_EXHAUSTED
	case http.StatusNotFound:
		code = 5 // NOT_FOUND
	case http.StatusServiceUnavailable:
		code = 14 // UNAVAILABLE
	}
	if retryAfter > 0 {
		w.Header().Set("Retry-After", strconv.Itoa(max(1, int(math.Ceil(retryAfter.Seconds())))))
	}
	var b []byte
	if isJSON {
		b, _ = json.Marshal(struct {
			Code    int32  `json:"code"`
			Message string `json:"message"`
		}{code, message})
	} else {
		b = protowire.AppendTag(b, 1, protowire.VarintType)
		b = protowire.AppendVarint(b, uint64(code))
		b = protowire.AppendTag(b, 2, protowire.BytesType)
		b = protowire.AppendString(b, message)
	}
	otlpWrite(w, isJSON, status, b)
}

func otlpWrite(w http.ResponseWriter, isJSON bool, status int, b []byte) {
	if isJSON {
		w.Header().Set("Content-Type", "application/json")
	} else {
		w.Header().Set("Content-Type", "application/x-protobuf")
	}
	w.Header().Set("Content-Length", strconv.Itoa(len(b)))
	w.WriteHeader(status)
	_, _ = w.Write(b)
}
