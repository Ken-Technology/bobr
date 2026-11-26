// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package otel_test

import (
	"bytes"
	"compress/gzip"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/fakevendor"
	"github.com/Ken-Technology/bobr/internal/otel/oteltest"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
)

// bodies sits in front of a receiver: it keeps every export's body, unzipped, and passes the export on.
type bodies struct {
	URL string

	mu  sync.Mutex
	all [][]byte
}

func recordBodies(t *testing.T, rcv *oteltest.Receiver) *bodies {
	t.Helper()
	b := &bodies{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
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
		b.mu.Lock()
		b.all = append(b.all, plain)
		b.mu.Unlock()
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
		w.WriteHeader(resp.StatusCode)
	}))
	t.Cleanup(srv.Close)
	b.URL = srv.URL + "/v1/traces"
	return b
}

// holding returns how many bodies hold s.
func (b *bodies) holding(s string) int {
	b.mu.Lock()
	defer b.mu.Unlock()
	n := 0
	for _, body := range b.all {
		if bytes.Contains(body, []byte(s)) {
			n++
		}
	}
	return n
}

func (b *bodies) count() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return len(b.all)
}

// ask makes a chat call on the operation with one user message and returns its trace id.
func ask(t *testing.T, srv *servertest.Server, operation, message string) string {
	t.Helper()
	body, _ := json.Marshal(map[string]any{"model": "small-1", "messages": []map[string]string{{"role": "user", "content": message}}})
	resp, out := srv.Do(t, "POST", "/v1/chat/completions", string(body), core.HeaderOperation, operation)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("call on %s: %d %s", operation, resp.StatusCode, out)
	}
	return resp.Header.Get(core.HeaderTraceID)
}

// TestAcceptanceSensitive is acceptance step 6: a sensitive call's text, and its vendor's error message, reach no
// span, through a protobuf and a JSON exporter in full mode.
func TestAcceptanceSensitive(t *testing.T) {
	const secret = "acceptance secret 7731"
	srv, fakeA := exportSlice(t)
	rcv := oteltest.Start(t)
	pb, js := recordBodies(t, rcv), recordBodies(t, rcv)
	srv.MustCLI(t, "otel", "exporter", "set", "local", "--endpoint", pb.URL, "--content", "full", "--reason", "test")
	srv.MustCLI(t, "otel", "exporter", "set", "local-json", "--endpoint", js.URL, "--protocol", "http/json", "--content", "full", "--reason", "test")
	srv.MustCLI(t, "op", "add", "support.secret", "--group", "support", "--sensitive", "--reason", "test")

	trace := ask(t, srv, "support.secret", secret)
	// The vendor refuses the next request, quoting it in its error message.
	fakeA.Script(fakevendor.Reply{Status: http.StatusBadRequest,
		Body: `{"error":{"message":"bad request: ` + secret + `","type":"invalid_request_error"}}`})
	body, _ := json.Marshal(map[string]any{"model": "small-1", "messages": []map[string]string{{"role": "user", "content": secret}}})
	resp, out := srv.Do(t, "POST", "/v1/chat/completions", string(body), core.HeaderOperation, "support.secret")
	if resp.StatusCode == http.StatusOK {
		t.Fatalf("the scripted refusal answered 200: %s", out)
	}
	refused := resp.Header.Get(core.HeaderTraceID)
	flushNow(t, srv)

	for _, tr := range []string{trace, refused} {
		spans := waitTrace(t, rcv, tr, 4) // two spans per exporter
		for _, s := range spans {
			for k := range s.Attrs {
				if strings.Contains(k, "messages") || strings.Contains(k, "system_instructions") {
					t.Errorf("trace %s span %s has %s", tr, s.Name, k)
				}
			}
			if s.StatusMessage != "" {
				t.Errorf("trace %s span %s has status message %q", tr, s.Name, s.StatusMessage)
			}
		}
	}
	// The whole text, not its digits: a body carries ids and times as text (a UUID attribute, a JSON span's
	// startTimeUnixNano), and one of them held 7731 in 2 of 284 runs.
	if n := pb.holding(secret) + js.holding(secret); n != 0 || pb.count() == 0 || js.count() == 0 {
		t.Errorf("%d of %d bodies hold %q", n, pb.count()+js.count(), secret)
	}

	// The same text through an operation that is not sensitive reaches both bodies: the check above can fail.
	ask(t, srv, "support.reply", secret)
	flushNow(t, srv)
	if pb.holding(secret) == 0 || js.holding(secret) == 0 {
		t.Errorf("a call that is not sensitive: protobuf %d, JSON %d bodies hold its text", pb.holding(secret), js.holding(secret))
	}
}

// TestAcceptanceFullText is acceptance step 7: full puts the call's text on its attempt span, and no secret.
func TestAcceptanceFullText(t *testing.T) {
	const headerSecret = "hdr-secret-5521"
	srv, _ := exportSlice(t)
	rcv := oteltest.Start(t)
	rec := recordBodies(t, rcv)
	srv.MustCLI(t, "secret", "set", "otel-headers", "--value", "x-otel-key="+headerSecret)
	srv.MustCLI(t, "otel", "exporter", "set", "local", "--endpoint", rec.URL, "--headers-secret", "otel-headers",
		"--content", "full", "--reason", "test")

	trace := ask(t, srv, "support.reply", "Where is order 4410?")
	flushNow(t, srv)
	_, attempts := split(t, waitTrace(t, rcv, trace, 2))
	a := attempts[0].Attrs
	in, _ := a["gen_ai.input.messages"].(string)
	outText, _ := a["gen_ai.output.messages"].(string)
	if !strings.Contains(in, `"role":"user"`) || !strings.Contains(in, "Where is order 4410?") ||
		!strings.Contains(outText, "Hello from the fake vendor.") || a["gen_ai.input.messages_ref"] != nil {
		t.Errorf("full: input %s, output %s, ref %v", in, outText, a["gen_ai.input.messages_ref"])
	}
	if reqs := rcv.Requests(); len(reqs) == 0 || reqs[0].Header.Get("X-Otel-Key") != headerSecret {
		t.Fatalf("the headers secret was not sent: %+v", reqs)
	}
	for _, s := range []string{"sk-fake-a", "sk-fake-b", headerSecret} {
		if n := rec.holding(s); n != 0 {
			t.Errorf("%d bodies hold %q", n, s)
		}
	}

	srv.MustCLI(t, "otel", "exporter", "set", "local", "--endpoint", rec.URL, "--headers-secret", "otel-headers",
		"--content", "ref", "--reason", "test")
	trace = ask(t, srv, "support.reply", "Where is order 4411?")
	flushNow(t, srv)
	_, attempts = split(t, waitTrace(t, rcv, trace, 2))
	a = attempts[0].Attrs
	if ref, _ := a["gen_ai.input.messages_ref"].(string); !strings.HasSuffix(ref, "/capture") || a["gen_ai.output.messages_ref"] == nil ||
		a["gen_ai.input.messages"] != nil || a["gen_ai.output.messages"] != nil {
		t.Errorf("ref after full: %v", a)
	}
}

// TestAcceptanceSampling is acceptance step 8: a tiny sample keeps the fallback, at most one clean call, and
// the ledger holds every call.
func TestAcceptanceSampling(t *testing.T) {
	srv, fakeA := exportSlice(t)
	rcv := oteltest.Start(t)
	srv.MustCLI(t, "otel", "exporter", "set", "local", "--endpoint", rcv.URL, "--sample", "0.0001", "--reason", "test")

	var clean []string
	for i := 0; i < 20; i++ {
		clean = append(clean, ask(t, srv, "support.reply", "Say hi"))
	}
	fakeA.Script(fakevendor.Reply{Status: http.StatusTooManyRequests})
	resp, body := srv.Do(t, "POST", "/v1/chat/completions", chatBody, core.HeaderOperation, "support.reply")
	if resp.StatusCode != http.StatusOK || resp.Header.Get(core.HeaderFellBack) != "true" {
		t.Fatalf("fallback: %d fell back %q: %s", resp.StatusCode, resp.Header.Get(core.HeaderFellBack), body)
	}
	fallback := resp.Header.Get(core.HeaderTraceID)
	flushNow(t, srv)

	if spans := waitTrace(t, rcv, fallback, 3); len(spans) != 3 {
		t.Errorf("the fallback's trace has %d spans, want 3", len(spans))
	}
	kept := 0
	for _, tr := range clean {
		if len(rcv.Trace(tr)) > 0 {
			kept++
		}
	}
	if kept > 1 {
		t.Errorf("%d of 20 clean traces were sent at sample 0.0001", kept)
	}
	for _, tr := range append(clean, fallback) {
		want := 1
		if tr == fallback {
			want = 2
		}
		if rows := callRows(t, srv, tr); len(rows) != want {
			t.Errorf("trace %s: %d rows, want %d", tr, len(rows), want)
		}
	}
}

func TestJSONProtocolEndToEnd(t *testing.T) {
	srv, _ := exportSlice(t)
	rcv := oteltest.Start(t)
	srv.MustCLI(t, "otel", "exporter", "set", "local", "--endpoint", rcv.URL, "--protocol", "http/json", "--reason", "test")

	trace := ask(t, srv, "support.reply", "Say hi")
	flushNow(t, srv)
	spans := waitTrace(t, rcv, trace, 2)
	reqs := rcv.Requests()
	if len(reqs) != 1 || reqs[0].ContentType != "application/json" || !reqs[0].Gzip || reqs[0].Spans != 2 || len(spans) != 2 {
		t.Fatalf("requests %+v, %d spans", reqs, len(spans))
	}
	if call, _ := split(t, spans); call.TraceID != trace {
		t.Errorf("trace id %s, want %s", call.TraceID, trace)
	}
}

func TestLegacyEndToEnd(t *testing.T) {
	srv, _ := exportSlice(t)
	rcv := oteltest.Start(t)
	legacy := []string{"gen_ai.system", "gen_ai.usage.prompt_tokens", "gen_ai.usage.completion_tokens"}

	srv.MustCLI(t, "otel", "exporter", "set", "local", "--endpoint", rcv.URL, "--legacy", "--reason", "test")
	trace := ask(t, srv, "support.reply", "Say hi")
	flushNow(t, srv)
	call, attempts := split(t, waitTrace(t, rcv, trace, 2))
	a := attempts[0].Attrs
	if a["gen_ai.system"] != "openai" || a["gen_ai.usage.prompt_tokens"] != int64(12) || a["gen_ai.usage.completion_tokens"] != int64(5) {
		t.Errorf("legacy: system %v, prompt %v, completion %v", a["gen_ai.system"], a["gen_ai.usage.prompt_tokens"], a["gen_ai.usage.completion_tokens"])
	}
	for _, k := range legacy {
		if call.Attrs[k] != nil {
			t.Errorf("the call span has %s", k)
		}
	}

	srv.MustCLI(t, "otel", "exporter", "set", "local", "--endpoint", rcv.URL, "--reason", "test")
	trace = ask(t, srv, "support.reply", "Say hi")
	flushNow(t, srv)
	_, attempts = split(t, waitTrace(t, rcv, trace, 2))
	for _, k := range legacy {
		if v, ok := attempts[0].Attrs[k]; ok {
			t.Errorf("without --legacy: %s = %v", k, v)
		}
	}
}
