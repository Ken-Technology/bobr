// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package cli_test

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
)

// bobr traces export writes one OTLP JSON line per trace in the window, then the count on standard error.
func TestTracesExportCommand(t *testing.T) {
	srv := servertest.Start(t)
	ctx := context.Background()
	var spans []core.SpanRecord
	for i := 1; i <= 4; i++ {
		ago := time.Duration(i) * time.Minute
		if i == 4 {
			ago = 2 * time.Hour // before --since 1h
		}
		start := time.Now().UTC().Add(-ago).Truncate(time.Millisecond)
		spans = append(spans, core.SpanRecord{ID: fmt.Sprintf("0190a000-0000-7000-8000-%012x", i), Project: "demo",
			TraceID: fmt.Sprintf("%031x%x", 0, i), SpanID: fmt.Sprintf("%016x", i), Name: "invoke_agent support-bot",
			Type: core.SpanTypeAgent, Kind: "internal", StartedAt: start, EndedAt: start.Add(time.Second), LatencyMS: 1000,
			Status: core.SpanStatusOK, Level: core.SpanLevelDefault, Service: "support-bot", ReceivedAt: start})
	}
	if _, err := srv.Store.PutSpans(ctx, spans, nil); err != nil {
		t.Fatal(err)
	}
	for deadline := time.Now().Add(20 * time.Second); ; time.Sleep(50 * time.Millisecond) {
		if _, err := srv.Store.RefreshTraces(ctx, 1000); err != nil {
			t.Fatal(err)
		}
		if list, _, err := srv.Store.ListTraces(ctx, "demo", core.TraceFilter{}); err == nil && len(list) == 4 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("no summaries after 20 seconds")
		}
	}

	out, errOut, code := srv.CLI(t, "traces", "export", "--since", "1h", "--content", "none")
	lines := strings.Split(strings.TrimSuffix(out, "\n"), "\n")
	if code != 0 || errOut != "exported 3 traces\n" || len(lines) != 3 {
		t.Fatalf("exit %d, stderr %q, stdout:\n%s", code, errOut, out)
	}
	seen := map[string]bool{}
	for _, line := range lines {
		var req struct {
			ResourceSpans []struct {
				ScopeSpans []struct {
					Spans []struct {
						TraceID string `json:"traceId"`
					} `json:"spans"`
				} `json:"scopeSpans"`
			} `json:"resourceSpans"`
		}
		if err := json.Unmarshal([]byte(line), &req); err != nil || len(req.ResourceSpans) != 1 || strings.Contains(line, "\n") {
			t.Fatalf("%v: %s", err, line)
		}
		seen[req.ResourceSpans[0].ScopeSpans[0].Spans[0].TraceID] = true
	}
	if len(seen) != 3 || seen[spans[3].TraceID] {
		t.Fatalf("the traces exported: %v", seen)
	}

	if _, errOut, code := srv.CLI(t, "traces", "export", "--content", "all"); code != 2 || !strings.Contains(errOut, "--content takes none, ref or full") {
		t.Fatalf("--content all: exit %d, %s", code, errOut)
	}
	if _, errOut, code := srv.CLI(t, "traces", "export", "--where", "colour:red"); code == 0 || !strings.Contains(errOut, "colour") {
		t.Fatalf("--where colour:red: exit %d, %s", code, errOut)
	}
}
