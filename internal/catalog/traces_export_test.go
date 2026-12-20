// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package catalog_test

import (
	"bytes"
	"context"
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/catalog"
	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/otel/oteltest"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
)

// bobr traces send and bobr traces delete over the API: the send dry run's line, the one-trace delete's line, the
// filter dry run's --json, and the usage errors of a delete that names neither a trace nor a filter, or both.
func TestTracesSendAndDeleteCommands(t *testing.T) {
	srv := servertest.Start(t)
	ctx := context.Background()
	const kept, gone = "0af7651916cd43dd8448eb211c80319c", "1af7651916cd43dd8448eb211c80319c"
	if _, err := srv.Store.PutSpans(ctx, []core.SpanRecord{listSpan(kept, 1, core.SpanStatusOK, 10*time.Minute),
		listSpan(gone, 2, core.SpanStatusOK, 5*time.Minute)}, nil); err != nil {
		t.Fatal(err)
	}
	for deadline := time.Now().Add(20 * time.Second); ; time.Sleep(50 * time.Millisecond) {
		if _, err := srv.Store.RefreshTraces(ctx, 1000); err != nil {
			t.Fatal(err)
		}
		if list, _, err := srv.Store.ListTraces(ctx, "demo", core.TraceFilter{}); err == nil && len(list) == 2 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("no summaries after 20 seconds")
		}
	}
	rcv := oteltest.Start(t)
	srv.MustCLI(t, "otel", "exporter", "set", "local", "--endpoint", rcv.URL, "--reason", "test")

	out := srv.MustCLI(t, "traces", "send", "local", "--since", "1h", "--dry-run")
	if !strings.HasPrefix(out, "2 traces (2 spans) from ") || !strings.HasSuffix(out, " would go to local\n") {
		t.Fatalf("send dry run: %q", out)
	}

	out = srv.MustCLI(t, "traces", "delete", gone, "--reason", "r")
	if out != "deleted trace "+gone+": 1 spans, 0 comments, 0 scores, 0 captures\n" {
		t.Fatalf("delete: %q", out)
	}

	out = srv.MustCLI(t, "traces", "delete", "--where", "user:user-7", "--since", "1h", "--dry-run", "--reason", "r", "--json")
	var compact bytes.Buffer
	if err := json.Compact(&compact, []byte(out)); err != nil || compact.String() != `{"traces":1}` {
		t.Fatalf("filter dry run --json: %v %q", err, out)
	}
	out = srv.MustCLI(t, "traces", "delete", "--where", "user:user-7", "--since", "1h", "--dry-run", "--reason", "r")
	if out != "1 traces would be deleted\n" {
		t.Fatalf("filter dry run: %q", out)
	}

	for args, want := range map[string]string{
		"--reason r":                             "name a trace id, or --where and --since",
		"--where user:user-7 --reason r":         "name a trace id, or --where and --since",
		kept + " --since 1h --reason r":          "name a trace id or a filter, not both",
		kept + " --where user:user-7 --reason r": "name a trace id or a filter, not both",
	} {
		_, errOut, code := srv.CLI(t, append([]string{"traces", "delete"}, strings.Fields(args)...)...)
		if code != 2 || !strings.Contains(errOut, want) {
			t.Errorf("traces delete %s: exit %d, %s; want exit 2 and %q", args, code, errOut, want)
		}
	}
	if list, _, err := srv.Store.ListTraces(ctx, "demo", core.TraceFilter{}); err != nil || len(list) != 1 || list[0].TraceID != kept {
		t.Fatalf("after the deletes: %v %+v", err, list)
	}
}

// traces delete names its trace trace-id, as traces show and traces graph do, so an MCP caller passes the same
// argument to all three.
func TestTracesDeleteTraceID(t *testing.T) {
	for _, path := range [][]string{{"traces", "show"}, {"traces", "graph"}, {"traces", "delete"}} {
		cmd, _, ok := catalog.Find(path)
		if !ok || !slices.ContainsFunc(cmd.AllArgs(), func(a catalog.Arg) bool { return a.Positional && a.Name == "trace-id" }) {
			t.Errorf("bobr %s: found %v; want a positional trace-id", strings.Join(path, " "), ok)
		}
	}
	cmd, _, _ := catalog.Find([]string{"traces", "delete"})
	req, err := cmd.Prepare(catalog.Values{"trace-id": showTrace, "reason": "r"})
	if err != nil || req.Method != "DELETE" || req.Path != "/admin/v1/traces/"+showTrace {
		t.Fatalf("traces delete with trace-id: %v %s %s", err, req.Method, req.Path)
	}
}
