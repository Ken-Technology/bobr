// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api_test

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/otel/oteltest"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
)

// The trace the export route tests post: one app span, a minute ago, and its summary.
const (
	exportTrace = "9af7651916cd43dd8448eb211c80319c"
	exportSpan  = "d000000000000001"
)

func postExportTrace(t *testing.T) *servertest.Server {
	t.Helper()
	srv := servertest.Start(t)
	postOTLP(t, srv, otlpExport(otlpStep(exportTrace, exportSpan, false)))
	for deadline := time.Now().Add(20 * time.Second); ; time.Sleep(50 * time.Millisecond) {
		if _, err := srv.Store.RefreshTraces(t.Context(), 1000); err != nil {
			t.Fatal(err)
		}
		if list, _, _ := srv.Store.ListTraces(t.Context(), srv.Project, core.TraceFilter{}); len(list) == 1 {
			return srv
		}
		if time.Now().After(deadline) {
			t.Fatal("no summary after 20 seconds")
		}
	}
}

func TestGetTraceOTLP(t *testing.T) {
	srv := postExportTrace(t)
	keys := rolesKeys(t, srv)
	read := "Bearer " + keys[core.RoleRead]
	resp, body := srv.Do(t, "GET", "/admin/v1/traces/"+exportTrace+"/otlp", "", "Authorization", read)
	if resp.StatusCode != http.StatusOK || resp.Header.Get("Content-Type") != "application/json" {
		t.Fatalf("%d %s %s", resp.StatusCode, resp.Header.Get("Content-Type"), body)
	}
	var req struct {
		ResourceSpans []struct {
			ScopeSpans []struct {
				Spans []struct {
					TraceID string `json:"traceId"`
					SpanID  string `json:"spanId"`
				} `json:"spans"`
			} `json:"scopeSpans"`
		} `json:"resourceSpans"`
	}
	if err := json.Unmarshal(body, &req); err != nil || len(req.ResourceSpans) != 1 {
		t.Fatalf("%v %s", err, body)
	}
	if s := req.ResourceSpans[0].ScopeSpans[0].Spans[0]; s.TraceID != exportTrace || s.SpanID != exportSpan {
		t.Fatalf("ids %s/%s, want hex %s/%s", s.TraceID, s.SpanID, exportTrace, exportSpan)
	}
	resp, body = srv.Do(t, "GET", "/admin/v1/traces/"+exportTrace+"/otlp?content=all", "", "Authorization", read)
	wantError(t, resp, body, http.StatusBadRequest, "invalid", "content must be none, ref or full")
	resp, body = srv.Do(t, "GET", "/admin/v1/traces/1af7651916cd43dd8448eb211c80319c/otlp", "", "Authorization", read)
	wantError(t, resp, body, http.StatusNotFound, "not_found", "trace 1af7651916cd43dd8448eb211c80319c does not exist")
	resp, body = srv.Do(t, "GET", "/admin/v1/traces/"+strings.ToUpper(exportTrace)+"/otlp", "", "Authorization", read)
	wantError(t, resp, body, http.StatusBadRequest, "invalid", "trace_id must be 32 lowercase hex characters, not all zeros")
}

func TestSendTracesRoute(t *testing.T) {
	srv := postExportTrace(t)
	keys := rolesKeys(t, srv)
	rcv := oteltest.Start(t)
	srv.MustCLI(t, "otel", "exporter", "set", "local", "--endpoint", rcv.URL, "--reason", "test")
	srv.MustCLI(t, "otel", "exporter", "set", "off", "--endpoint", rcv.URL, "--disable", "--reason", "test")
	since := time.Now().UTC().Add(-time.Hour).Format(time.RFC3339)
	send := func(key, body string) (*http.Response, []byte) {
		return srv.Do(t, "POST", "/admin/v1/traces/send", body, "Authorization", "Bearer "+key)
	}
	admin := keys[core.RoleAdmin]

	resp, body := send(keys[core.RoleChange], `{"exporter":"local","since":"`+since+`"}`)
	wantError(t, resp, body, http.StatusForbidden, "forbidden", "")
	resp, body = send(admin, `{"exporter":"local","since":"2026-01-01T00:00:00Z","until":"2026-02-02T00:00:00Z"}`)
	wantError(t, resp, body, http.StatusBadRequest, "invalid", "a send covers at most 31 days; this window is 32.0 days")
	resp, body = send(admin, `{"exporter":"local"}`)
	wantError(t, resp, body, http.StatusBadRequest, "invalid", "since is required")
	resp, body = send(admin, `{"since":"`+since+`"}`)
	wantError(t, resp, body, http.StatusBadRequest, "invalid", "exporter is required")
	resp, body = send(admin, `{"exporter":"nope","since":"`+since+`"}`)
	wantError(t, resp, body, http.StatusNotFound, "not_found", `exporter "nope" does not exist`)
	resp, body = send(admin, `{"exporter":"off","since":"`+since+`"}`)
	wantError(t, resp, body, http.StatusBadRequest, "invalid", `exporter "off" is disabled; enable it with bobr otel exporter set first`)
	resp, body = send(admin, `{"exporter":"local","since":"`+since+`","where":"colour:red"}`)
	wantError(t, resp, body, http.StatusBadRequest, "invalid", "")

	resp, body = send(admin, `{"exporter":"local","since":"`+since+`","where":"trace_id:`+exportTrace+`","dry_run":true}`)
	if resp.StatusCode != http.StatusOK || decode(t, body)["traces"] != 1.0 || decode(t, body)["spans"] != 1.0 || len(rcv.Requests()) != 0 {
		t.Fatalf("dry run: %d %s, %d requests", resp.StatusCode, body, len(rcv.Requests()))
	}
	resp, body = send(admin, `{"exporter":"local","since":"`+since+`","where":"trace_id:`+exportTrace+`"}`)
	if resp.StatusCode != http.StatusAccepted || decode(t, body)["exporter"] != "local" || decode(t, body)["dry_run"] != false {
		t.Fatalf("send: %d %s", resp.StatusCode, body)
	}
	spans := rcv.Wait(t, 1, 10*time.Second)
	if spans[0].TraceID != exportTrace || spans[0].SpanID != exportSpan || spans[0].Resource["service.name"] != "shop-agent" {
		t.Fatalf("the receiver got %+v", spans[0])
	}
}

func TestDeleteRoutes(t *testing.T) {
	srv := postExportTrace(t)
	keys := rolesKeys(t, srv)
	path := "/admin/v1/traces/" + exportTrace
	resp, body := srv.Do(t, "DELETE", path, "", "Authorization", "Bearer "+keys[core.RoleChange], core.HeaderReason, "test")
	wantError(t, resp, body, http.StatusForbidden, "forbidden", "")
	resp, body = srv.Do(t, "DELETE", path, "", core.HeaderReason, longNote)
	wantError(t, resp, body, http.StatusBadRequest, "invalid", tooLongNote)

	// The filter delete: the note and the dry run in the body; the note is optional.
	resp, body = srv.Do(t, "POST", "/admin/v1/traces/delete", `{"where":"user:nobody","since":"2026-01-01T00:00:00Z","dry_run":true}`)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("a filter delete dry run with no note: %d %s", resp.StatusCode, body)
	}
	resp, body = srv.Do(t, "POST", "/admin/v1/traces/delete", `{"where":"user:nobody","since":"2026-01-01T00:00:00Z","reason":"`+longNote+`","dry_run":true}`)
	wantError(t, resp, body, http.StatusBadRequest, "invalid", tooLongNote)
	// A blank header leaves the note to the body, which is checked as the header is.
	resp, body = srv.Do(t, "POST", "/admin/v1/traces/delete", `{"where":"user:nobody","since":"2026-01-01T00:00:00Z","reason":"`+longNote+`","dry_run":true}`,
		core.HeaderReason, "  ")
	wantError(t, resp, body, http.StatusBadRequest, "invalid", tooLongNote)
	since := time.Now().UTC().Add(-time.Hour).Format(time.RFC3339)
	resp, body = srv.Do(t, "POST", "/admin/v1/traces/delete", `{"where":"trace_id:`+exportTrace+`","since":"`+since+`","reason":"r","dry_run":true}`)
	if resp.StatusCode != http.StatusOK || strings.TrimSpace(string(body)) != `{"traces":1}` {
		t.Fatalf("filter dry run: %d %s", resp.StatusCode, body)
	}
	resp, body = srv.Do(t, "POST", "/admin/v1/traces/delete?dry_run=true", `{"since":"`+since+`"}`, core.HeaderReason, "r")
	wantError(t, resp, body, http.StatusBadRequest, "invalid",
		"where is required: to delete traces by age, use retention (bobr traces settings --keep-days)")
	// A window that holds nothing is refused, not run as a delete of 0 traces.
	for _, until := range []string{since, time.Now().UTC().Add(-2 * time.Hour).Format(time.RFC3339)} {
		resp, body = srv.Do(t, "POST", "/admin/v1/traces/delete", `{"where":"trace_id:`+exportTrace+`","since":"`+since+
			`","until":"`+until+`","reason":"r"}`)
		wantError(t, resp, body, http.StatusBadRequest, "invalid", "since must be before until")
	}

	resp, body = srv.Do(t, "DELETE", path+"?dry_run=true", "", core.HeaderReason, "test")
	if resp.StatusCode != http.StatusOK || strings.TrimSpace(string(body)) != `{"traces":1}` {
		t.Fatalf("dry run: %d %s", resp.StatusCode, body)
	}
	resp, body = srv.Do(t, "DELETE", path, "", core.HeaderReason, "acceptance")
	if resp.StatusCode != http.StatusOK || decode(t, body)["spans"] != 1.0 || decode(t, body)["traces"] != 1.0 {
		t.Fatalf("delete: %d %s", resp.StatusCode, body)
	}
	resp, body = srv.Do(t, "GET", path, "")
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("the deleted trace: %d %s", resp.StatusCode, body)
	}
	var audit struct {
		Changes []core.Change `json:"changes"`
	}
	if err := json.Unmarshal([]byte(srv.MustCLI(t, "audit", "list", "--kind", "trace_deletion", "--json")), &audit); err != nil ||
		len(audit.Changes) != 1 || audit.Changes[0].Reason != "acceptance" || audit.Changes[0].Name != exportTrace {
		t.Fatalf("audit list: %v %+v", err, audit.Changes)
	}
}
