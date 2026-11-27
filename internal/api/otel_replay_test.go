// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/fakevendor"
	"github.com/Ken-Technology/bobr/internal/otel/oteltest"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
)

const replayChat = `{"model":"small-1","messages":[{"role":"user","content":"Say hi"}]}`

func TestOtelReplayRoute(t *testing.T) {
	srv := servertest.Start(t)
	srv.RegisterSlice(t, fakevendor.Start(t), fakevendor.Start(t))
	live, again := oteltest.Start(t), oteltest.Start(t)
	srv.MustCLI(t, "otel", "exporter", "set", "local", "--endpoint", live.URL, "--sample", "1", "--reason", "test")
	var traces []string
	for range 3 {
		resp, body := srv.Do(t, "POST", "/v1/chat/completions", replayChat, core.HeaderOperation, "support.reply")
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("call: %d %s", resp.StatusCode, body)
		}
		traces = append(traces, strings.ReplaceAll(resp.Header.Get(core.HeaderCallID), "-", ""))
	}
	// The live path has sent all three, so nothing it sends later can reach the second receiver.
	live.Wait(t, 6, 10*time.Second)

	var res core.ReplayResult
	out, errOut, code := srv.CLI(t, "otel", "replay", "local", "--since", "5m", "--dry-run", "--json")
	if err := json.Unmarshal([]byte(out), &res); code != 0 || err != nil || res.Calls != 3 || res.Spans != 6 || !res.DryRun {
		t.Fatalf("dry run: exit %d, %+v, %v, stderr %q", code, res, err, errOut)
	}
	if out := srv.MustCLI(t, "otel", "replay", "local", "--since", "5m", "--dry-run"); !strings.HasPrefix(out, "3 calls (6 spans) from ") ||
		!strings.HasSuffix(out, " would go to local\n") {
		t.Errorf("dry run text: %q", out)
	}

	srv.MustCLI(t, "otel", "exporter", "set", "local", "--endpoint", again.URL, "--sample", "1", "--reason", "test")
	out, errOut, code = srv.CLI(t, "otel", "replay", "local", "--since", "5m", "--json")
	res = core.ReplayResult{}
	if err := json.Unmarshal([]byte(out), &res); code != 0 || err != nil || res.Exporter != "local" || res.DryRun || res.Since.IsZero() {
		t.Fatalf("replay: exit %d, %+v, %v, stderr %q", code, res, err, errOut)
	}
	again.Wait(t, 6, 10*time.Second)
	time.Sleep(100 * time.Millisecond) // anything more would come with these
	if n := len(again.Spans()); n != 6 {
		t.Errorf("the second receiver got %d spans, want 6", n)
	}
	for _, id := range traces {
		spans := again.Trace(id)
		if len(spans) != 2 || spans[0].Kind != "SERVER" || spans[1].Kind != "CLIENT" || spans[1].ParentSpanID != spans[0].SpanID {
			t.Errorf("trace %s: %+v", id, spans)
		}
		if _, ok := spans[0].Attrs["bobr.overhead_ms"]; ok {
			t.Errorf("trace %s: the replayed call span has bobr.overhead_ms", id)
		}
	}
}

func TestOtelReplayRefusals(t *testing.T) {
	srv := servertest.Start(t)
	srv.MustCLI(t, "otel", "exporter", "set", "local", "--endpoint", "http://127.0.0.1:9/v1/traces", "--reason", "test")

	if _, errOut, code := srv.CLI(t, "otel", "replay", "local", "--since", "40d"); code != 5 || !strings.Contains(errOut, "at most 31 days") {
		t.Errorf("--since 40d: exit %d, stderr %q; want 5 and the 31-day message", code, errOut)
	}
	if _, errOut, code := srv.CLI(t, "otel", "replay", "nope", "--since", "1h"); code != 5 || !strings.Contains(errOut, `exporter "nope" does not exist`) {
		t.Errorf("an unknown exporter: exit %d, stderr %q; want 5", code, errOut)
	}

	since := time.Now().Add(-time.Hour).UTC().Format(time.RFC3339)
	resp, body := srv.Do(t, "POST", "/admin/v1/otel/replay", `{"exporter":"local","since":"`+since+`","until":"`+
		time.Now().Add(-time.Hour+31*24*time.Hour+time.Minute).UTC().Format(time.RFC3339)+`"}`)
	wantError(t, resp, body, http.StatusBadRequest, "invalid", "")
	resp, body = srv.Do(t, "POST", "/admin/v1/otel/replay", `{"exporter":"nope","since":"`+since+`"}`)
	wantError(t, resp, body, http.StatusNotFound, "not_found", `exporter "nope" does not exist`)
	resp, body = srv.Do(t, "POST", "/admin/v1/otel/replay", `{"exporter":"local"}`)
	wantError(t, resp, body, http.StatusBadRequest, "invalid", "since is required")
	resp, body = srv.Do(t, "POST", "/admin/v1/otel/replay", `{"exporter":"local","since":"`+since+`","speed":2}`)
	wantError(t, resp, body, http.StatusBadRequest, "invalid", "")
	resp, body = srv.Do(t, "POST", "/admin/v1/otel/replay", `{"exporter":"local","since":"`+since+`","where":"`+strings.Repeat("a", 2049)+`"}`)
	wantError(t, resp, body, http.StatusBadRequest, "invalid", "where takes at most 2048 bytes")
	resp, body = srv.Do(t, "POST", "/admin/v1/otel/replay", `{"exporter":"local","since":"`+since+`","where":"nope:x"}`)
	if wantError(t, resp, body, http.StatusBadRequest, "invalid", ""); !strings.Contains(string(body), "unknown key nope") {
		t.Errorf("a where with an unknown key: %s", body)
	}

	var read struct {
		Key string `json:"key"`
	}
	if err := json.Unmarshal([]byte(srv.MustCLI(t, "key", "create", "reader", "--role", "read", "--json")), &read); err != nil {
		t.Fatal(err)
	}
	resp, body = srv.Do(t, "POST", "/admin/v1/otel/replay", `{"exporter":"local","since":"`+since+`","dry_run":true}`,
		"Authorization", "Bearer "+read.Key)
	wantError(t, resp, body, http.StatusForbidden, "forbidden", "")

	// A dry run on an empty window answers 200 with nothing to send.
	resp, body = srv.Do(t, "POST", "/admin/v1/otel/replay", `{"exporter":"local","since":"`+since+`","dry_run":true}`)
	if resp.StatusCode != http.StatusOK || !strings.Contains(string(body), `"calls":0`) {
		t.Errorf("an empty dry run: %d %s", resp.StatusCode, body)
	}
}

// While a replay sends to an exporter, another to the same exporter answers 409; once it ends, one starts again.
func TestOtelReplayOneAtATime(t *testing.T) {
	srv := servertest.Start(t)
	srv.RegisterSlice(t, fakevendor.Start(t), fakevendor.Start(t))
	live := oteltest.Start(t)
	srv.MustCLI(t, "otel", "exporter", "set", "local", "--endpoint", live.URL, "--sample", "1", "--reason", "test")
	if resp, body := srv.Do(t, "POST", "/v1/chat/completions", replayChat, core.HeaderOperation, "support.reply"); resp.StatusCode != http.StatusOK {
		t.Fatalf("call: %d %s", resp.StatusCode, body)
	}
	live.Wait(t, 2, 10*time.Second)

	// The backend holds each POST until the test lets it go.
	got, release := make(chan struct{}, 8), make(chan struct{})
	hold := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case got <- struct{}{}:
		default:
		}
		select {
		case <-release:
		case <-r.Context().Done():
		}
	}))
	t.Cleanup(hold.Close)
	var once sync.Once
	letGo := func() { once.Do(func() { close(release) }) }
	t.Cleanup(letGo)
	srv.MustCLI(t, "otel", "exporter", "set", "local", "--endpoint", hold.URL+"/v1/traces", "--sample", "1", "--reason", "test")

	in := `{"exporter":"local","since":"` + time.Now().Add(-5*time.Minute).UTC().Format(time.RFC3339) + `"}`
	if resp, body := srv.Do(t, "POST", "/admin/v1/otel/replay", in); resp.StatusCode != http.StatusAccepted {
		t.Fatalf("the first replay: %d %s", resp.StatusCode, body)
	}
	select {
	case <-got:
	case <-time.After(10 * time.Second):
		t.Fatal("the first replay sent nothing")
	}
	resp, body := srv.Do(t, "POST", "/admin/v1/otel/replay", in)
	wantError(t, resp, body, http.StatusConflict, "conflict", `a replay to exporter "local" is already running; wait for it to finish`)

	letGo()
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		resp, body := srv.Do(t, "POST", "/admin/v1/otel/replay", in)
		if resp.StatusCode == http.StatusAccepted {
			break
		}
		if resp.StatusCode != http.StatusConflict || time.Now().After(deadline) {
			t.Fatalf("a replay once the first ended: %d %s", resp.StatusCode, body)
		}
	}
}
