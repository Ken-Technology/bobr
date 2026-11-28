// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package otlp_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/api"
	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/otlp"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
	"github.com/Ken-Technology/bobr/internal/traces"
)

// The text of spans that have no ledger row, through the ingester, the capture writer and Postgres. The unit
// cases are in span_text_internal_test.go.

const mediaTrace = "8d1e2f3041526374a5b6c7d8e9fa0b1c" // examples/traces/media.json

// textIngester is newIngester with the server's media box.
func textIngester(srv *servertest.Server) (*otlp.Ingester, *fixedClock) {
	in, clk := newIngester(srv, srv.Store, otlp.Options{})
	in.SetMediaBox(srv.Parts.TraceMedia)
	return in, clk
}

// storedSpans is the stored spans of a trace by span id.
func storedSpans(t *testing.T, srv *servertest.Server, trace string) map[string]core.SpanRecord {
	t.Helper()
	out := map[string]core.SpanRecord{}
	for _, s := range traceSpans(t, srv, trace) {
		out[s.SpanID] = s
	}
	return out
}

// mediaRows is the project's trace_media rows of a trace.
type mediaRow struct {
	id, contentType, sha256, source string
	expiresAt                       time.Time
	data                            []byte
}

func mediaRows(t *testing.T, srv *servertest.Server, project, trace string) []mediaRow {
	t.Helper()
	q := `SELECT id::text, content_type, sha256, source, expires_at, data FROM trace_media WHERE project = $1`
	args := []any{project}
	if trace != "" {
		q, args = q+` AND trace_id = $2`, append(args, trace)
	}
	rows, err := srv.Store.Pool().Query(context.Background(), q+` ORDER BY created_at`, args...)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var out []mediaRow
	for rows.Next() {
		var m mediaRow
		if err := rows.Scan(&m.id, &m.contentType, &m.sha256, &m.source, &m.expiresAt, &m.data); err != nil {
			t.Fatal(err)
		}
		out = append(out, m)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return out
}

// mediaFixture is media.json, its PNG and the PNG's SHA-256 as the fixture names it.
func mediaFixture(t *testing.T) (body, png []byte, sum string) {
	t.Helper()
	body = traceFile(t, "media.json")
	var doc struct {
		ResourceSpans []struct {
			ScopeSpans []struct {
				Spans []struct {
					Attributes []struct {
						Key   string `json:"key"`
						Value struct {
							StringValue string `json:"stringValue"`
						} `json:"value"`
					} `json:"attributes"`
				} `json:"spans"`
			} `json:"scopeSpans"`
		} `json:"resourceSpans"`
	}
	if err := json.Unmarshal(body, &doc); err != nil {
		t.Fatal(err)
	}
	var input string
	for _, a := range doc.ResourceSpans[0].ScopeSpans[0].Spans[0].Attributes {
		switch a.Key {
		case "bobr.input":
			input = a.Value.StringValue
		case "test.expected_sha256":
			sum = a.Value.StringValue
		}
	}
	var in struct {
		Image string `json:"image"`
	}
	if err := json.Unmarshal([]byte(input), &in); err != nil {
		t.Fatal(err)
	}
	png, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(in.Image, "data:image/png;base64,"))
	if got := sha256.Sum256(png); err != nil || hex.EncodeToString(got[:]) != sum || len(in.Image) < 1536 || len(in.Image) > 3072 {
		t.Fatalf("the fixture's PNG: %v, %d bytes of data URI, SHA-256 %x, want %s", err, len(in.Image), got, sum)
	}
	return body, png, sum
}

// Acceptance step 3: every span of agent-run.json with text keeps it as a capture under its own id; S2's is its
// row's capture.
func TestStepText(t *testing.T) {
	srv := gatewaySlice(t)
	in, _ := textIngester(srv)
	if out := ingest(in, srv, agentRun(t), true); out.Status != http.StatusOK || out.RejectedSpans != 0 {
		t.Fatalf("post: %+v", out)
	}
	srv.Settle(t)
	spans := storedSpans(t, srv, agentTrace)
	want := map[string][2]string{
		"b7ad6b7169203331": {`{"bobr.input":"Where is order 1234?"}`, `{"bobr.output":"Order 1234 ships today."}`},
		"00f067aa0ba90202": {`{"gen_ai.tool.call.arguments":{"order_id":"1234"}}`, `{"gen_ai.tool.call.result":{"status":"shipped"}}`},
		"00f067aa0ba90203": {`{"gen_ai.retrieval.query.text":"shipping policy"}`, `{"gen_ai.retrieval.documents":[{"id":"doc-1","score":0.82}]}`},
	}
	for id, w := range want {
		s := spans[id]
		req, res, err := readCapture(t, srv, s.ID)
		if err != nil || string(req) != w[0] || string(res) != w[1] || !s.HasText || s.CallID != "" {
			t.Errorf("span %s: %v has_text %v\n%s\n%s\nwant\n%s\n%s", id, err, s.HasText, req, res, w[0], w[1])
		}
	}

	s5 := spans["00f067aa0ba90204"]
	req, res, err := readCapture(t, srv, s5.ID)
	var out struct {
		StatusMessage string               `json:"status_message"`
		Exceptions    []core.SpanException `json:"exceptions"`
	}
	if err != nil || !s5.HasText || string(req) != `{"gen_ai.tool.call.arguments":{"order_id":"1234"}}` || json.Unmarshal(res, &out) != nil ||
		out.StatusMessage != "refund not allowed" || len(out.Exceptions) != 1 ||
		out.Exceptions[0] != (core.SpanException{Type: "PermissionDenied", Message: "refund not allowed for order 1234",
			Time: time.Unix(0, 1767225601390000000).UTC()}) {
		t.Errorf("S5: %v has_text %v\n%s\n%s", err, s5.HasText, req, res)
	}

	// S6, a gateway span with no text, keeps none.
	if s6 := spans["00f067aa0ba90205"]; s6.HasText {
		t.Errorf("S6 has text")
	} else if _, _, err := readCapture(t, srv, s6.ID); !errors.Is(err, core.ErrNotFound) {
		t.Errorf("S6's capture: %v, want none", err)
	}

	// S2's text is task 10's capture of its row, under the row's id.
	s2, rows := spans["00f067aa0ba90201"], otelRows(t, srv)
	if len(rows) != 1 || s2.CallID != rows[0].ID || s2.ID != rows[0].ID || !s2.HasText {
		t.Fatalf("S2: %+v, rows %+v", s2, rows)
	}
	req, _, err = readCapture(t, srv, s2.CallID)
	r, _ := decodeCapture(t, req, nil)
	if err != nil || len(r.Messages) != 1 || r.Messages[0].Content[0].Text != "Where is order 1234?" {
		t.Errorf("S2's capture: %v %s", err, req)
	}
}

// Acceptance step 5, text (security rule): the root, the tool and the retrieval span of a sensitive operation keep
// no capture and no media, each counted span_text_dropped_sensitive; "secret 7731", which every text of the file
// holds, is in no capture of the project.
func TestSensitiveTextDropped(t *testing.T) {
	srv := slice(t)
	srv.MustCLI(t, "op", "add", "support.secret", "--group", "support", "--model", "small-1", "--sensitive")
	refresh(t, srv)
	in, clk := textIngester(srv)
	if out := ingest(in, srv, traceFile(t, "agent-secret.json"), true); out.Status != http.StatusOK || out.RejectedSpans != 0 {
		t.Fatalf("post: %+v", out)
	}
	srv.Settle(t)
	if got := spanCounts(t, srv, clk.Now())[core.OutcomeSpanTextDroppedSensitive]; got != 3 {
		t.Errorf("span_text_dropped_sensitive %d, want 3", got)
	}
	spans := storedSpans(t, srv, secretTrace)
	for _, id := range []string{"a1b2c3d4e5f60001", "a1b2c3d4e5f60002", "a1b2c3d4e5f60003"} {
		s := spans[id]
		if !s.Sensitive || s.HasText {
			t.Errorf("span %s: %+v", id, s)
		}
		if _, _, err := readCapture(t, srv, s.ID); !errors.Is(err, core.ErrNotFound) {
			t.Errorf("span %s: capture %v, want none", id, err)
		}
	}
	if rows := mediaRows(t, srv, srv.Project, ""); len(rows) != 0 {
		t.Errorf("%d trace_media rows, want none", len(rows))
	}
	pgRows, err := srv.Store.Pool().Query(context.Background(), `SELECT call_id::text FROM captures WHERE project = $1`, srv.Project)
	if err != nil {
		t.Fatal(err)
	}
	var ids []string
	for pgRows.Next() {
		var id string
		if err := pgRows.Scan(&id); err != nil {
			t.Fatal(err)
		}
		ids = append(ids, id)
	}
	pgRows.Close()
	// The whole text, not its digits: a capture can hold ids and times, and one of them can hold 7731.
	for _, id := range ids {
		req, res, err := readCapture(t, srv, id)
		if err != nil || bytes.Contains(req, []byte("secret 7731")) || bytes.Contains(res, []byte("secret 7731")) {
			t.Errorf("capture %s: %v\n%s\n%s", id, err, req, res)
		}
	}
}

// With capture off in the project's defaults, spans keep no text and no media, and nothing counts as sensitive.
func TestCaptureOffKeepsNoText(t *testing.T) {
	srv := gatewaySlice(t)
	patchSettings(t, srv, `{"defaults":{"capture":false}}`)
	in, clk := textIngester(srv)
	body, _, _ := mediaFixture(t)
	for _, b := range [][]byte{agentRun(t), body} {
		if out := ingest(in, srv, b, true); out.Status != http.StatusOK || out.RejectedSpans != 0 {
			t.Fatalf("post: %+v", out)
		}
	}
	srv.Settle(t)
	spans := storedSpans(t, srv, agentTrace)
	for _, id := range []string{"b7ad6b7169203331", "00f067aa0ba90202"} {
		if s := spans[id]; s.HasText {
			t.Errorf("span %s has text", id)
		} else if _, _, err := readCapture(t, srv, s.ID); !errors.Is(err, core.ErrNotFound) {
			t.Errorf("span %s: capture %v, want none", id, err)
		}
	}
	if m1 := storedSpans(t, srv, mediaTrace)["5d00000000000001"]; m1.HasText || m1.SpanID == "" {
		t.Errorf("M1: %+v", m1)
	}
	if rows := mediaRows(t, srv, srv.Project, ""); len(rows) != 0 {
		t.Errorf("%d trace_media rows, want none", len(rows))
	}
	if got := spanCounts(t, srv, clk.Now())[core.OutcomeSpanTextDroppedSensitive]; got != 0 {
		t.Errorf("span_text_dropped_sensitive %d, want 0", got)
	}
}

// Acceptance step 20, data URIs: media.json's image becomes one sealed trace_media item, named by a token in the
// span's capture; the same image again, or in another trace, is the same item; another project keeps its own.
func TestDataURIBecomesMedia(t *testing.T) {
	// Without the trace retention job: the ingester's clock dates the items' expiry in January 2026, and the job's
	// first round, on the real clock, deletes them when it runs after the ingest.
	srv := servertest.Start(t, func(p *api.Parts) {
		p.BootstrapToken = "tok"
		p.Jobs = slices.DeleteFunc(p.Jobs, func(j api.Job) bool { return j.Name == "observability.traces_retention" })
	})
	in, clk := textIngester(srv)
	body, png, sum := mediaFixture(t)
	if out := ingest(in, srv, body, true); out.Status != http.StatusOK || out.RejectedSpans != 0 {
		t.Fatalf("post: %+v", out)
	}
	srv.Settle(t)
	m1 := storedSpans(t, srv, mediaTrace)["5d00000000000001"]
	req, res, err := readCapture(t, srv, m1.ID)
	if err != nil || !m1.HasText || res != nil && len(res) != 0 {
		t.Fatalf("M1: %v has_text %v\n%s\n%s", err, m1.HasText, req, res)
	}
	rows := mediaRows(t, srv, srv.Project, mediaTrace)
	if len(rows) != 1 {
		t.Fatalf("%d trace_media rows, want 1", len(rows))
	}
	m := rows[0]
	if want := `{"bobr.input":{"image":"` + traces.MediaToken("image/png", m.id) + `"}}`; string(req) != want || bytes.Contains(req, []byte("base64,")) {
		t.Fatalf("M1's capture %s, want %s", req, want)
	}
	if m.contentType != "image/png" || m.sha256 != sum || m.source != core.MediaSourceDataURI ||
		!m.expiresAt.Equal(clk.Now().AddDate(0, 0, 30)) {
		t.Fatalf("row %+v", m)
	}
	if got, err := srv.Parts.TraceMedia.Open(m.data, traces.MediaAAD(srv.Project, sum)); err != nil || !bytes.Equal(got, png) {
		t.Fatalf("the sealed bytes open to %d bytes, %v", len(got), err)
	}
	if _, err := srv.Parts.TraceMedia.Open(m.data, traces.MediaAAD("other", sum)); err == nil {
		t.Fatal("the sealed bytes open under another project")
	}

	// The same post again, and the same image in another trace: one item.
	const second = "8d1e2f3041526374a5b6c7d8e9fa0b1d"
	for _, b := range [][]byte{body, bytes.ReplaceAll(body, []byte(mediaTrace), []byte(second))} {
		if out := ingest(in, srv, b, true); out.Status != http.StatusOK {
			t.Fatalf("post: %+v", out)
		}
	}
	srv.Settle(t)
	if rows := mediaRows(t, srv, srv.Project, ""); len(rows) != 1 || rows[0].id != m.id {
		t.Fatalf("after the second posts: %d rows", len(rows))
	}
	req2, _, err := readCapture(t, srv, storedSpans(t, srv, second)["5d00000000000001"].ID)
	if ids := traces.MediaIDs(string(req2)); err != nil || len(ids) != 1 || ids[0] != m.id {
		t.Fatalf("the second trace's capture: %v %s", err, req2)
	}

	// Another project keeps its own copy.
	resp, out := srv.Do(t, "POST", "/admin/v1/projects", `{"name":"other"}`, "Authorization", "Bearer tok")
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("project other: %d %s", resp.StatusCode, out)
	}
	if err := srv.Parts.Registry.Refresh(context.Background(), "other"); err != nil {
		t.Fatal(err)
	}
	if o := in.Ingest(context.Background(), core.IngestInput{Project: "other", Caller: "app-1", JSON: true, Body: body}); o.Status != http.StatusOK {
		t.Fatalf("post to other: %+v", o)
	}
	other := mediaRows(t, srv, "other", mediaTrace)
	if len(other) != 1 || other[0].id == m.id || other[0].sha256 != sum {
		t.Fatalf("other's rows: %+v", other)
	}
	if got, err := srv.Parts.TraceMedia.Open(other[0].data, traces.MediaAAD("other", sum)); err != nil || !bytes.Equal(got, png) {
		t.Fatalf("other's sealed bytes: %v", err)
	}
}
