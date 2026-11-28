// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api_test

import (
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/Ken-Technology/bobr/internal/api"
	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/fakevendor"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
)

// TestMetricsRoute is acceptance step 21: after one call on support.reply, GET /metrics with a read key
// answers the Prometheus text format with the call counted, the gateway overhead, the ledger writer's
// counters and the runtime basics. No key is 401 and a call key 403.
func TestMetricsRoute(t *testing.T) {
	srv := servertest.Start(t)
	srv.RegisterSlice(t, fakevendor.Start(t), nil)
	resp, body := srv.Do(t, "POST", "/v1/chat/completions", `{"messages":[{"role":"user","content":"Say hi"}],"model":"small-1"}`,
		"X-Bobr-Operation", "support.reply")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("call: %d %s", resp.StatusCode, body)
	}
	reader, _ := rolesNewKey(t, srv, "reader", core.RoleRead)
	caller, _ := rolesNewKey(t, srv, "caller", core.RoleCall)

	resp, body = srv.Do(t, "GET", "/metrics", "", rolesAs(reader)...)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /metrics: %d %s", resp.StatusCode, body)
	}
	if ct := resp.Header.Get("Content-Type"); !strings.HasPrefix(ct, "text/plain; version=0.0.4") {
		t.Errorf("Content-Type = %q", ct)
	}
	text := string(body)
	for _, want := range []string{
		"# TYPE bobr_calls_total counter\n",
		`bobr_calls_total{project="demo",operation="support.reply",status="ok"} 1` + "\n",
		`bobr_attempts_total{project="demo",error_kind="",model="small-1",status="ok",vendor="fake-a"} 1` + "\n",
		`bobr_tokens_total{project="demo",kind="input",vendor="fake-a"} 12` + "\n",
		"# TYPE bobr_gateway_overhead_seconds histogram\n",
		`bobr_gateway_overhead_seconds_bucket{project="demo",le="+Inf"} 1` + "\n",
		`bobr_call_duration_seconds_count{project="demo"} 1` + "\n",
		"\nbobr_ledger_recorded_total ",
		"\nbobr_ledger_lost_total 0\n",
		"\ngo_goroutines ",
		"\nprocess_start_time_seconds ",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("GET /metrics has no %q:\n%s", want, text)
		}
	}

	resp, body = srv.Do(t, "GET", "/metrics", "", "Authorization", "")
	wantError(t, resp, body, http.StatusUnauthorized, "unauthorized", "")
	resp, body = srv.Do(t, "GET", "/metrics", "", rolesAs(caller)...)
	wantError(t, resp, body, http.StatusForbidden, "forbidden", "")
}

// fakeSource is a core.MetricsSource that answers its samples.
type fakeSource []core.Metric

func (s fakeSource) Metrics() []core.Metric { return s }

// TestMetricsOtherProject: a key sees its own project's samples and those with no project label, never
// another project's.
func TestMetricsOtherProject(t *testing.T) {
	sample := func(project string, v float64) core.Metric {
		m := core.Metric{Name: "bobr_test_samples_total", Help: "Samples", Type: "counter", Value: v}
		if project != "" {
			m.Labels = map[string]string{"project": project}
		}
		return m
	}
	srv := servertest.Start(t, func(p *api.Parts) {
		p.Metrics = append(p.Metrics, fakeSource{sample("demo", 1), sample("other", 2), sample("", 3)})
	})
	reader, _ := rolesNewKey(t, srv, "reader", core.RoleRead)
	resp, body := srv.Do(t, "GET", "/metrics", "", rolesAs(reader)...)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /metrics: %d %s", resp.StatusCode, body)
	}
	text := string(body)
	for _, want := range []string{"\nbobr_test_samples_total{project=\"demo\"} 1\n", "\nbobr_test_samples_total 3\n"} {
		if !strings.Contains(text, want) {
			t.Errorf("GET /metrics has no %q:\n%s", want, text)
		}
	}
	if strings.Contains(text, `project="other"`) {
		t.Errorf("GET /metrics shows another project's samples:\n%s", text)
	}
}

// TestMetricsLedgerCounters: the ledger writer's counters for the whole instance go only to the keys of the catalog
// admin project, here demo, the oldest project. A read key of another project sees the same counters for its own
// project's rows alone, and nothing of demo's.
func TestMetricsLedgerCounters(t *testing.T) {
	srv := servertest.Start(t, func(p *api.Parts) { p.BootstrapToken = "tok" })
	other := otherProjectKey(t, srv)
	srv.RegisterSlice(t, fakevendor.Start(t), nil)
	srv.Env["BOBR_KEY"] = other
	srv.RegisterSlice(t, fakevendor.Start(t), nil)
	srv.Env["BOBR_KEY"] = srv.AdminKey
	for _, key := range []string{srv.AdminKey, other} {
		resp, body := srv.Do(t, "POST", "/v1/chat/completions", `{"messages":[{"role":"user","content":"Say hi"}],"model":"small-1"}`,
			"Authorization", "Bearer "+key, "X-Bobr-Operation", "support.reply")
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("call: %d %s", resp.StatusCode, body)
		}
	}
	demoReader, _ := rolesNewKey(t, srv, "reader", core.RoleRead)
	resp, body := srv.Do(t, "POST", "/admin/v1/keys", `{"name":"reader","role":"read"}`, "Authorization", "Bearer "+other,
		core.HeaderReason, "test")
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("read key of other: %d %s", resp.StatusCode, body)
	}
	otherReader, _ := decode(t, body)["key"].(string)

	scrape := func(key string) (string, []string) {
		t.Helper()
		resp, body := srv.Do(t, "GET", "/metrics", "", rolesAs(key)...)
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("GET /metrics: %d %s", resp.StatusCode, body)
		}
		var ledger []string
		for _, line := range strings.Split(string(body), "\n") {
			if strings.HasPrefix(line, "bobr_ledger_") {
				ledger = append(ledger, line)
			}
		}
		return string(body), ledger
	}

	text, ledger := scrape(otherReader)
	for _, want := range []string{`bobr_ledger_recorded_total{project="other"} 1`, `bobr_ledger_written_total{project="other"} 1`} {
		if !slices.Contains(ledger, want) {
			t.Errorf("other's key: GET /metrics has no %q:\n%s", want, text)
		}
	}
	for _, line := range ledger {
		if !strings.Contains(line, `{project="other"}`) {
			t.Errorf("other's key sees ledger rows that are not other's: %q", line)
		}
	}
	if strings.Contains(text, `project="demo"`) {
		t.Errorf("other's key sees demo's samples:\n%s", text)
	}

	text, ledger = scrape(demoReader)
	for _, want := range []string{"bobr_ledger_recorded_total 2", "bobr_ledger_written_total 2", "bobr_ledger_lost_total 0"} {
		if !slices.Contains(ledger, want) {
			t.Errorf("demo's key: GET /metrics has no %q, the whole instance's:\n%s", want, text)
		}
	}
	for _, line := range ledger {
		if strings.Contains(line, "{") {
			t.Errorf("demo's key sees a project's ledger series next to the instance's: %q", line)
		}
	}
	if !strings.Contains(text, `bobr_calls_total{project="demo",operation="support.reply",status="ok"} 1`) || strings.Contains(text, `project="other"`) {
		t.Errorf("demo's key: the per-project metrics changed:\n%s", text)
	}
}
