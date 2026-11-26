// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api_test

import (
	"context"
	"encoding/json"
	"math"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/fakevendor"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
)

// The agent run of examples/traces/agent-run.json plus one gateway call made inside it (fake-a answers 429, fake-b
// answers): the summary job writes the summary of acceptance step 2, its cost the sum of the trace's rows.
func TestSummaryAgentRun(t *testing.T) {
	srv := servertest.Start(t)
	// The two jobs, locked (not per process); the server runs them, so the summary below comes from the job.
	every := map[string]time.Duration{"observability.traces": 5 * time.Second, "observability.traces_retention": time.Hour}
	for _, j := range srv.Parts.Jobs {
		if want, ok := every[j.Name]; ok {
			if j.Every != want || j.PerProcess || j.Run == nil {
				t.Errorf("job %s: every %v, per process %v", j.Name, j.Every, j.PerProcess)
			}
			delete(every, j.Name)
		}
	}
	if len(every) != 0 {
		t.Fatalf("jobs not wired: %v", every)
	}

	fakeA, fakeB := fakevendor.Start(t), fakevendor.Start(t)
	srv.RegisterSlice(t, fakeA, fakeB)
	srv.MustCLI(t, "vendor", "key", "set", "fake-b", "--value", "sk-fake-b")
	fakeB.Key = "sk-fake-b"
	// Spans kept 3650 days, as postAgentRun does: the server's clock is the real one, and the fixture's spans start on
	// 2026-01-01.
	if resp, body := srv.Do(t, "PATCH", "/admin/v1/objects/settings/project",
		`{"patch":{"observability":{"ingest":{"gateway_hosts":["bobr.test"]},"traces":{"keep_days":3650}}}}`, core.HeaderReason, "test"); resp.StatusCode != http.StatusOK {
		t.Fatalf("settings: %d %s", resp.StatusCode, body)
	}
	run, err := os.ReadFile("../../examples/traces/agent-run.json")
	if err != nil {
		t.Fatal(err)
	}
	if resp, body := srv.Do(t, "POST", "/otlp/v1/traces", string(run)); resp.StatusCode != http.StatusOK {
		t.Fatalf("post: %d %s", resp.StatusCode, body)
	}
	fakeA.Script(fakevendor.Reply{Status: 429})
	resp, body := srv.Do(t, "POST", "/v1/chat/completions", `{"model":"small-1","messages":[{"role":"user","content":"Say hi"}]}`,
		core.HeaderOperation, "support.reply", core.HeaderSession, "sess-42",
		core.HeaderTraceParent, "00-"+agentTrace+"-00f067aa0ba90205-01")
	if resp.StatusCode != http.StatusOK || resp.Header.Get(core.HeaderFellBack) != "true" {
		t.Fatalf("chat: %d %v %s", resp.StatusCode, resp.Header, body)
	}

	// Wait for the job: the gateway call's rows mark the trace again, so its last refresh counts them.
	var got *core.TraceSummary
	for deadline := time.Now().Add(20 * time.Second); ; {
		got, err = srv.Store.GetTrace(context.Background(), "demo", agentTrace)
		if err == nil && got.Calls == 2 && got.Spans == 6 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("no summary of 6 spans and 2 calls after 20 seconds: %+v %v", got, err)
		}
		time.Sleep(100 * time.Millisecond)
	}
	if got.Name != "invoke_agent support-bot" || got.Status != "error" || got.Errors != 1 || got.RootSpanID != "b7ad6b7169203331" ||
		got.SessionID != "sess-42" || got.Stale {
		t.Fatalf("summary %+v", got)
	}
	resp, body = srv.Do(t, "GET", "/admin/v1/calls?trace_id="+agentTrace, "")
	var calls struct {
		Calls []struct {
			CostUSD float64 `json:"cost_usd"`
		} `json:"calls"`
	}
	if err := json.Unmarshal(body, &calls); err != nil || resp.StatusCode != http.StatusOK || len(calls.Calls) != 3 {
		t.Fatalf("calls: %d %s", resp.StatusCode, body)
	}
	sum := 0.0
	for _, c := range calls.Calls {
		sum += c.CostUSD
	}
	if sum <= 0 || math.Abs(got.CostUSD-sum) > 1e-9 {
		t.Fatalf("cost %.12f, rows %.12f", got.CostUSD, sum)
	}
}

// bobr traces settings writes observability.traces through the settings object's audited write.
func TestTracesSettingsCLI(t *testing.T) {
	srv := servertest.Start(t)
	srv.MustCLI(t, "traces", "settings", "--sample", "0.25", "--reason", "test")
	obj, err := srv.Store.GetObject(context.Background(), "demo", core.KindSettings, "project")
	if err != nil {
		t.Fatal(err)
	}
	var spec core.SettingsSpec
	if err := json.Unmarshal(obj.Spec, &spec); err != nil {
		t.Fatal(err)
	}
	if ts := core.EffectiveTraces(spec.Observability); *ts.Sample != 0.25 || ts.Disabled || ts.KeepDays != 90 {
		t.Fatalf("traces settings %+v from %s", ts, obj.Spec)
	}
	changes, err := srv.Store.ListChanges(context.Background(), "demo", core.KindSettings, "project", 0, 50)
	if err != nil || len(changes) != 1 || changes[0].Reason != "test" {
		t.Fatalf("changes %+v %v", changes, err)
	}

	_, stderr, code := srv.CLI(t, "traces", "settings", "--sample", "2", "--reason", "test")
	if code == 0 || !strings.Contains(stderr, "observability.traces.sample") || !strings.Contains(stderr, "must be from 0 to 1") {
		t.Fatalf("--sample 2: exit %d, %s", code, stderr)
	}
	srv.MustCLI(t, "traces", "settings", "--disable", "--reason", "test")
	srv.MustCLI(t, "traces", "settings", "--enable", "--keep-days", "7", "--reason", "test")
	obj, _ = srv.Store.GetObject(context.Background(), "demo", core.KindSettings, "project")
	spec = core.SettingsSpec{}
	if err := json.Unmarshal(obj.Spec, &spec); err != nil || spec.Observability.Traces.KeepDays != 7 ||
		strings.Contains(string(obj.Spec), "disabled") {
		t.Fatalf("settings %s %v", obj.Spec, err)
	}
}
