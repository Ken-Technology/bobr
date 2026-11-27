// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/api"
	"github.com/Ken-Technology/bobr/internal/cli"
	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/fakevendor"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
)

// ingestUSD writes an amount of nano-dollars as Postgres prints a numeric(18,9).
func ingestUSD(nanos int64) string {
	return fmt.Sprintf("%d.%09d", nanos/1_000_000_000, nanos%1_000_000_000)
}

type ingestResult struct {
	Inserted int64 `json:"inserted"`
	Skipped  int64 `json:"skipped"`
	Lines    int64 `json:"lines"`
}

// TestIngestImportTwice is acceptance step 18 on invented rows: the count matches, the cost per month
// matches the file to nine decimals, and a second run stores nothing.
func TestIngestImportTwice(t *testing.T) {
	srv := servertest.Start(t)
	months := []string{"2026-08", "2026-09", "2026-10"}
	wantNanos := map[string]int64{}
	var file strings.Builder
	for i := 0; i < 1200; i++ {
		month := months[i%3]
		nanos := int64(1_000 + i*7_919) // from 0.000001 USD up, nine decimals
		wantNanos[month] += nanos
		fmt.Fprintf(&file, `{"external_id":"ingest-ext-%d","started_at":"%s-%02dT10:00:00Z","operation":"support.reply",`+
			`"model":"small-1","vendor":"fake-a","status":"ok","usage":{"input_tokens":%d,"output_tokens":5},`+
			`"cost_usd":%s,"cost_source":"price_table"}`+"\n", i, month, 1+i%28, 100+i, ingestUSD(nanos))
	}
	path := filepath.Join(t.TempDir(), "calls.ndjson")
	if err := os.WriteFile(path, []byte(file.String()), 0o600); err != nil {
		t.Fatal(err)
	}

	var first ingestResult
	if err := json.Unmarshal([]byte(srv.MustCLI(t, "ledger", "import", path, "--batch", "500", "--json")), &first); err != nil ||
		first != (ingestResult{Inserted: 1200, Skipped: 0, Lines: 1200}) {
		t.Fatalf("first import: %+v, %v", first, err)
	}

	rows, err := srv.Store.Pool().Query(context.Background(), `
		SELECT to_char(started_at AT TIME ZONE 'UTC', 'YYYY-MM'), count(*), sum(cost_usd)::text,
		       bool_and(trusted), bool_and(source = 'import')
		FROM calls WHERE project = $1 GROUP BY 1 ORDER BY 1`, srv.Project)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	seen := 0
	for rows.Next() {
		var month, sum string
		var count int64
		var trusted, imported bool
		if err := rows.Scan(&month, &count, &sum, &trusted, &imported); err != nil {
			t.Fatal(err)
		}
		if count != 400 || sum != ingestUSD(wantNanos[month]) || !trusted || !imported {
			t.Errorf("%s: %d rows, %s USD, trusted %v, source import %v; want 400 rows, %s USD",
				month, count, sum, trusted, imported, ingestUSD(wantNanos[month]))
		}
		seen++
	}
	if rows.Err() != nil || seen != 3 {
		t.Fatalf("%d months, %v", seen, rows.Err())
	}

	// Run it twice: every row is skipped by its external_id.
	var second ingestResult
	if err := json.Unmarshal([]byte(srv.MustCLI(t, "ledger", "import", path, "--json")), &second); err != nil ||
		second != (ingestResult{Inserted: 0, Skipped: 1200, Lines: 1200}) {
		t.Fatalf("second import: %+v, %v", second, err)
	}
}

// ingestError is the error answer of a route, or of bobr ledger import --json with its counts.
type ingestError struct {
	Error struct {
		Code    string `json:"code"`
		Message string `json:"message"`
	} `json:"error"`
	Inserted int64 `json:"inserted"`
	Skipped  int64 `json:"skipped"`
	Lines    int64 `json:"lines"`
}

func ingestReadError(t *testing.T, body []byte) ingestError {
	t.Helper()
	var e ingestError
	if err := json.Unmarshal(body, &e); err != nil {
		t.Fatalf("not an error answer: %v: %s", err, body)
	}
	return e
}

// ingestCount is the number of ledger rows of the project.
func ingestCount(t *testing.T, srv *servertest.Server) int64 {
	t.Helper()
	var n int64
	if err := srv.Store.Pool().QueryRow(context.Background(), `SELECT count(*) FROM calls WHERE project = $1`, srv.Project).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// ingestRow is a valid posted row, with fields replaced or added by set; a nil value drops the field.
func ingestRow(set map[string]any) map[string]any {
	row := map[string]any{
		"external_id": "ingest-bad", "operation": "support.reply", "status": "ok",
		"started_at": time.Now().Add(-time.Hour).UTC().Format(time.RFC3339Nano),
	}
	for k, v := range set {
		if v == nil {
			delete(row, k)
		} else {
			row[k] = v
		}
	}
	return row
}

func ingestBody(t *testing.T, rows ...map[string]any) string {
	t.Helper()
	b, err := json.Marshal(map[string]any{"calls": rows})
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// TestIngestCalls: posted rows are stored untrusted in the key's project, empty fields are filled, bobr
// prices each row (these name no model, so they cost 0) while the vendor's cost stays in usage, a vendor's
// finish reason is mapped, a row posted twice is skipped, and one bad row refuses the whole request.
func TestIngestCalls(t *testing.T) {
	srv := servertest.Start(t)
	srv.RegisterSlice(t, fakevendor.Start(t), nil)
	hourAgo := time.Now().Add(-time.Hour).UTC().Format(time.RFC3339Nano)
	body := ingestBody(t,
		map[string]any{"external_id": "ingest-a", "operation": "support.reply", "started_at": hourAgo, "status": "ok",
			"cost_usd": 0.0012345678, "cost_source": "price_table",
			"trusted": true, "source": "gateway", "project": "someone-else", "has_capture": true},
		map[string]any{"external_id": "ingest-b", "operation": "support.other", "started_at": hourAgo, "status": "error",
			"error_kind": "server_error", "sensitive": true, "error_message": "the vendor saw ingest-secret-text"},
		map[string]any{"external_id": "ingest-c", "operation": "support.reply", "started_at": hourAgo, "status": "ok",
			"finish_reason": "eos", "tier": 1, // a vendor's own word for stop, as an SDK's direct call posts it
			"usage":    map[string]any{"input_tokens": 60, "cache_read_tokens": 40, "output_tokens": 5, "vendor_cost_usd": 0.002},
			"cost_usd": 0.5, "cost_source": "price_table"},
	)
	resp, got := srv.Do(t, "POST", "/v1/ledger/calls", body)
	if resp.StatusCode != http.StatusOK || strings.TrimSpace(string(got)) != `{"inserted":3,"skipped":0}` {
		t.Fatalf("ingest: %d %s", resp.StatusCode, got)
	}

	rows, _, err := srv.Store.ListCalls(context.Background(), srv.Project, core.CallFilter{})
	if err != nil || len(rows) != 3 {
		t.Fatalf("ListCalls: %d rows, %v", len(rows), err)
	}
	byExt := map[string]core.CallRow{}
	for _, r := range rows {
		byExt[r.ExternalID] = r
		if r.Project != "demo" || r.Trusted || r.Source != "ingest" || r.HasCapture {
			t.Errorf("%s: project %q, trusted %v, source %q, has_capture %v; want demo, false, ingest, false",
				r.ExternalID, r.Project, r.Trusted, r.Source, r.HasCapture)
		}
		if len(r.CallID) != 36 || r.ID != r.CallID || r.Attempt != 1 || r.Variant != "default" || r.CacheStatus != "off" {
			t.Errorf("%s: call_id %q, id %q, attempt %d, variant %q, cache_status %q", r.ExternalID, r.CallID, r.ID, r.Attempt, r.Variant, r.CacheStatus)
		}
	}
	if a := byExt["ingest-a"]; a.Group != "support" || a.Type != "chat" || a.CostUSD != 0 || a.CostSource != core.CostNone {
		t.Errorf("row A: group %q, type %q, cost %v %q; want support, chat, 0 none", a.Group, a.Type, a.CostUSD, a.CostSource)
	}
	if b := byExt["ingest-b"]; b.Group != "unsorted" || b.Type != "external" || b.CostSource != core.CostNone || b.CostUSD != 0 ||
		b.ErrorMessage != "" || !b.Sensitive || b.ErrorKind != core.ErrServer {
		t.Errorf("row B: group %q, type %q, cost %v %q, error_message %q, sensitive %v, error_kind %q",
			b.Group, b.Type, b.CostUSD, b.CostSource, b.ErrorMessage, b.Sensitive, b.ErrorKind)
	}
	c := byExt["ingest-c"]
	if c.CostUSD != 0 || c.CostSource != core.CostNone || c.Usage.VendorCostUSD == nil || *c.Usage.VendorCostUSD != 0.002 {
		t.Errorf("row C: cost %v %q, vendor cost %v; want 0 none, and 0.002 kept in usage", c.CostUSD, c.CostSource, c.Usage.VendorCostUSD)
	}
	if c.Usage.InputTokens != 60 || c.Usage.CacheReadTokens != 40 || c.Usage.OutputTokens != 5 || c.FinishReason != "stop" || c.Tier != 1 {
		t.Errorf("row C: usage %+v, finish_reason %q, tier %d", c.Usage, c.FinishReason, c.Tier)
	}

	// The same rows again: each is skipped by its external_id.
	resp, got = srv.Do(t, "POST", "/v1/ledger/calls", body)
	if resp.StatusCode != http.StatusOK || strings.TrimSpace(string(got)) != `{"inserted":0,"skipped":3}` {
		t.Fatalf("ingest again: %d %s", resp.StatusCode, got)
	}

	// One bad row refuses the whole request, and nothing is stored.
	var many []map[string]any
	for i := 0; i < 1001; i++ {
		many = append(many, ingestRow(map[string]any{"external_id": fmt.Sprintf("ingest-many-%d", i)}))
	}
	future := time.Now().Add(48 * time.Hour).UTC().Format(time.RFC3339)
	bigRaw := map[string]any{"vendor": strings.Repeat("x", 5000)}
	for _, tc := range []struct {
		name, body, want string // want: the message starts with it, or holds it when it starts with "~"
	}{
		{"bad operation in the second row", ingestBody(t, ingestRow(map[string]any{"external_id": "ingest-ok"}),
			ingestRow(map[string]any{"operation": "Support Reply"})), "calls[1]: operation"},
		{"unknown field", ingestBody(t, ingestRow(map[string]any{"costs": 1})), `~"costs"`},
		{"OpenAI usage", ingestBody(t, ingestRow(map[string]any{"usage": json.RawMessage(`{"prompt_tokens": 100, "cached_tokens": 40}`)})), "~prompt_tokens"},
		{"started_at ahead", ingestBody(t, ingestRow(map[string]any{"started_at": future})), "calls[0]: started_at"},
		{"no started_at", ingestBody(t, ingestRow(map[string]any{"started_at": nil})), "calls[0]: started_at is required"},
		{"no operation", ingestBody(t, ingestRow(map[string]any{"operation": nil})), "calls[0]: operation is required"},
		{"cost without source", ingestBody(t, ingestRow(map[string]any{"cost_usd": 0.5})), "calls[0]: cost_source"},
		{"unknown cost source", ingestBody(t, ingestRow(map[string]any{"cost_usd": 0.5, "cost_source": "guess"})), "calls[0]: cost_source"},
		{"negative cost", ingestBody(t, ingestRow(map[string]any{"cost_usd": -0.5, "cost_source": "estimate"})), "calls[0]: cost_usd"},
		{"cost too large", ingestBody(t, ingestRow(map[string]any{"cost_usd": 1e9, "cost_source": "estimate"})), "calls[0]: cost_usd"},
		{"negative vendor cost", ingestBody(t, ingestRow(map[string]any{"usage": map[string]any{"vendor_cost_usd": -1}})), "calls[0]: usage.vendor_cost_usd"},
		{"bad status", ingestBody(t, ingestRow(map[string]any{"status": "maybe"})), "calls[0]: status"},
		{"control character", ingestBody(t, ingestRow(map[string]any{"tenant": "acme\nfake"})), "calls[0]: tenant"},
		{"raw over 4 KiB", ingestBody(t, ingestRow(map[string]any{"usage": map[string]any{"raw": bigRaw}})), "calls[0]: usage.raw"},
		{"raw not an object", ingestBody(t, ingestRow(map[string]any{"usage": map[string]any{"raw": []int{1}}})), "calls[0]: usage.raw"},
		{"raw with NUL", ingestBody(t, ingestRow(map[string]any{"usage": map[string]any{"raw": map[string]any{"a": "x\x00"}}})), "calls[0]: usage.raw"},
		{"NUL in error_message", ingestBody(t, ingestRow(map[string]any{"error_message": "x\x00y"})), "calls[0]: error_message"},
		{"bad call_id", ingestBody(t, ingestRow(map[string]any{"call_id": "call-1"})), "calls[0]: call_id"},
		{"bad id", ingestBody(t, ingestRow(map[string]any{"id": "0190a5c4-8e2b-7c3d-9f00-12345678zzzz"})), "calls[0]: id"},
		{"attempt too high", ingestBody(t, ingestRow(map[string]any{"attempt": 101})), "calls[0]: attempt"},
		{"unknown error_kind", ingestBody(t, ingestRow(map[string]any{"error_kind": "oops"})), "calls[0]: error_kind"},
		{"unknown type", ingestBody(t, ingestRow(map[string]any{"type": "poem"})), "calls[0]: type"},
		{"bad http_status", ingestBody(t, ingestRow(map[string]any{"http_status": 600})), "calls[0]: http_status"},
		{"bad tier", ingestBody(t, ingestRow(map[string]any{"tier": 101})), "calls[0]: tier"},
		{"negative tokens", ingestBody(t, ingestRow(map[string]any{"usage": map[string]any{"cache_write_long_tokens": -1}})), "calls[0]: usage.cache_write_long_tokens"},
		{"negative latency", ingestBody(t, ingestRow(map[string]any{"latency_ms": -1})), "calls[0]: latency_ms"},
		{"bad cache_status", ingestBody(t, ingestRow(map[string]any{"cache_status": "warm"})), "calls[0]: cache_status"},
		{"bad thinking", ingestBody(t, ingestRow(map[string]any{"thinking_sent": "huge"})), "calls[0]: thinking_sent"},
		{"bad thinking_caller", ingestBody(t, ingestRow(map[string]any{"thinking_caller": "huge"})), "calls[0]: thinking_caller"},
		{"long external_id", ingestBody(t, ingestRow(map[string]any{"external_id": strings.Repeat("e", 257)})), "calls[0]: external_id"},
		{"long config_hash", ingestBody(t, ingestRow(map[string]any{"config_hash": strings.Repeat("c", 129)})), "calls[0]: config_hash"},
		{"bad lane", ingestBody(t, ingestRow(map[string]any{"lane": "warp"})), "calls[0]: lane"},
		{"bad budget_action", ingestBody(t, ingestRow(map[string]any{"budget_action": "whatever"})), "calls[0]: budget_action"},
		{"bad payer", ingestBody(t, ingestRow(map[string]any{"payer": "nobody"})), "calls[0]: payer"},
		{"bad schema_mode", ingestBody(t, ingestRow(map[string]any{"schema_mode": "x"})), "calls[0]: schema_mode"},
		{"bad unit_kind", ingestBody(t, ingestRow(map[string]any{"usage": map[string]any{"unit_kind": "furlong"}})), "calls[0]: usage.unit_kind"},
		{"negative saved_usd", ingestBody(t, ingestRow(map[string]any{"saved_usd": -0.5})), "calls[0]: saved_usd"},
		{"saved_usd too large", ingestBody(t, ingestRow(map[string]any{"saved_usd": 5e9})), "calls[0]: saved_usd"},
		{"negative cache_plan_id", ingestBody(t, ingestRow(map[string]any{"cache_plan_id": -1})), "calls[0]: cache_plan_id"},
		{"negative dimensions", ingestBody(t, ingestRow(map[string]any{"dimensions": -1})), "calls[0]: dimensions"},
		{"dimensions too large", ingestBody(t, ingestRow(map[string]any{"dimensions": 3000000000})), "calls[0]: dimensions"},
		{"long trace_id", ingestBody(t, ingestRow(map[string]any{"trace_id": strings.Repeat("t", 3000)})), "calls[0]: trace_id"},
		{"control character in run", ingestBody(t, ingestRow(map[string]any{"run": "eval\a1"})), "calls[0]: run"},
		{"empty", `{"calls": []}`, "calls is empty"},
		{"1,001 rows", ingestBody(t, many...), "calls has 1001 rows"},
	} {
		resp, got := srv.Do(t, "POST", "/v1/ledger/calls", tc.body)
		e := ingestReadError(t, got)
		ok := strings.HasPrefix(e.Error.Message, tc.want)
		if want, contains := strings.CutPrefix(tc.want, "~"); contains {
			ok = strings.Contains(e.Error.Message, want)
		}
		if resp.StatusCode != http.StatusBadRequest || e.Error.Code != "invalid" || !ok {
			t.Errorf("%s: %d %s; want 400 invalid %q", tc.name, resp.StatusCode, got, tc.want)
		}
	}
	if n := ingestCount(t, srv); n != 3 {
		t.Fatalf("%d rows after the refused requests; want 3", n)
	}

	// A long error message is cut to 500 characters, and a later attempt gets an id of its own.
	callID := core.NewID()
	resp, got = srv.Do(t, "POST", "/v1/ledger/calls", ingestBody(t, ingestRow(map[string]any{
		"external_id": "ingest-d", "call_id": callID, "attempt": 2, "status": "error", "error_message": strings.Repeat("é", 600),
	})))
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("ingest d: %d %s", resp.StatusCode, got)
	}
	d, _, err := srv.Store.ListCalls(context.Background(), srv.Project, core.CallFilter{CallID: callID})
	if err != nil || len(d) != 1 || d[0].ID == callID || d[0].Attempt != 2 || d[0].ErrorMessage != strings.Repeat("é", 500) {
		t.Fatalf("row D: %+v, %v", d, err)
	}
}

// TestIngestNewFields: the fields later workstreams fill are stored as posted when valid, an empty
// cache status reads off, and caller is the posting key's name whatever the row says. The cost source
// is bobr's: the row names no model, so none.
func TestIngestNewFields(t *testing.T) {
	srv := servertest.Start(t)
	var created struct {
		Key string `json:"key"`
	}
	if err := json.Unmarshal([]byte(srv.MustCLI(t, "key", "create", "app-1", "--role", "call", "--json")), &created); err != nil {
		t.Fatal(err)
	}
	trace := "0af7651916cd43dd8448eb211c80319c"
	body := ingestBody(t, ingestRow(map[string]any{
		"external_id": "ingest-new", "cache_status": "partial", "cost_source": "subscription",
		"cache_reason": "too_large", "cache_hit_of": "c-1", "saved_usd": 0.25, "cache_plan_id": 7,
		"budget_action": "over", "budget_name": "monthly", "lane": "flex", "job_id": "job-1", "run": "eval-1",
		"variant_forced": true, "experiment": "exp-1", "family": "swift", "catalog_model": "acme/swift-3",
		"trace_id": trace, "parent_span_id": "b7ad6b7169203331", "session_id": "s-1", "caller": "admin",
		"payer": "tenant", "tenant_key_id": "tk-1", "privacy": "zdr", "privacy_met": true, "picked": "small-1",
		"dimensions": 256, "schema_mode": "json_schema", "usage": map[string]any{"units": 3, "unit_kind": "vendor_unit"},
		"thinking_asked": "low", "thinking_caller": "none",
	}))
	resp, got := srv.Do(t, "POST", "/v1/ledger/calls", body, "Authorization", "Bearer "+created.Key)
	if resp.StatusCode != http.StatusOK || strings.TrimSpace(string(got)) != `{"inserted":1,"skipped":0}` {
		t.Fatalf("ingest: %d %s", resp.StatusCode, got)
	}
	rows, _, err := srv.Store.ListCalls(context.Background(), srv.Project, core.CallFilter{})
	if err != nil || len(rows) != 1 {
		t.Fatalf("ListCalls: %d rows, %v", len(rows), err)
	}
	r := rows[0]
	if r.Caller != "app-1" {
		t.Errorf("caller %q; want app-1, the posting key, not the row's admin", r.Caller)
	}
	if r.CacheStatus != core.CachePartial || r.CostSource != core.CostNone || r.SavedUSD != 0.25 || r.CachePlanID != 7 ||
		r.BudgetAction != core.BudgetOver || r.Lane != core.LaneFlex || r.Payer != core.PayerTenant || r.Run != "eval-1" ||
		r.TraceID != trace || r.Dimensions != 256 || r.SchemaMode != "json_schema" || r.Usage.UnitKind != "vendor_unit" ||
		!r.VariantForced || !r.PrivacyMet || r.CatalogModel != "acme/swift-3" ||
		r.ThinkingAsked != core.ThinkingLow || r.ThinkingCaller != core.ThinkingNone {
		t.Errorf("stored row: %+v", r)
	}
}

// TestIngestBudgetSwitched: a row with budget_action switched, which the budgets' call path writes, is
// accepted and stored, so an exported ledger imports again.
func TestIngestBudgetSwitched(t *testing.T) {
	srv := servertest.Start(t)
	body := ingestBody(t, ingestRow(map[string]any{
		"external_id": "ingest-switched", "budget_action": "switched", "budget_name": "monthly",
	}))
	resp, got := srv.Do(t, "POST", "/v1/ledger/calls", body)
	if resp.StatusCode != http.StatusOK || strings.TrimSpace(string(got)) != `{"inserted":1,"skipped":0}` {
		t.Fatalf("ingest: %d %s", resp.StatusCode, got)
	}
	rows, _, err := srv.Store.ListCalls(context.Background(), srv.Project, core.CallFilter{})
	if err != nil || len(rows) != 1 || rows[0].BudgetAction != core.BudgetSwitched || rows[0].BudgetName != "monthly" {
		t.Fatalf("stored rows: %+v, %v", rows, err)
	}
}

// TestIngestImportRefusesBadLine: a bad line stores nothing, and the error names the line in the file.
func TestIngestImportRefusesBadLine(t *testing.T) {
	srv := servertest.Start(t)
	good := `{"external_id":"ingest-good","started_at":"2026-09-01T10:00:00Z","operation":"support.reply","status":"ok"}`
	noID := `{"started_at":"2026-09-01T10:00:00Z","operation":"support.reply","status":"ok"}`
	file := good + "\n\n" + noID + "\n"
	dir := t.TempDir()
	path := filepath.Join(dir, "bad.ndjson")
	if err := os.WriteFile(path, []byte(file), 0o600); err != nil {
		t.Fatal(err)
	}

	_, stderr, code := srv.CLI(t, "ledger", "import", path)
	if code == 0 || code == cli.ExitUsage || !strings.Contains(stderr, "line 3: external_id is required") ||
		!strings.Contains(stderr, "running the import again is safe") {
		t.Fatalf("import: exit %d, stderr %q", code, stderr)
	}
	stdout, _, code := srv.CLI(t, "ledger", "import", path, "--json")
	if e := ingestReadError(t, []byte(stdout)); code == 0 || !strings.HasPrefix(e.Error.Message, "line 3:") || e.Inserted != 0 {
		t.Fatalf("import --json: exit %d, %s", code, stdout)
	}
	if n := ingestCount(t, srv); n != 0 {
		t.Fatalf("%d rows stored; want 0", n)
	}

	post := func(body string) (*http.Response, ingestError, []byte) {
		resp, got := srv.Do(t, "POST", "/admin/v1/ledger/import", body, "Content-Type", "application/x-ndjson")
		var e ingestError
		_ = json.Unmarshal(got, &e)
		return resp, e, got
	}
	for _, tc := range []struct{ name, body, want string }{
		{"the body counts the blank line", file, "line 3: external_id is required"},
		{"trailing data", good + " " + good + "\n", "line 1: more than one JSON value"},
		{"unknown field", strings.Replace(good, `"status"`, `"costs":1,"status"`, 1) + "\n", `line 1: json: unknown field "costs"`},
		{"not JSON", "\r\n" + good + "\r\n{oops\r\n", "line 3: "},
		{"bad row", strings.Replace(good, `"ok"`, `"maybe"`, 1), "line 1: status"},
		{"no rows", "\n \r\n\n", "the body has no rows"},
		{"a line over 1 MiB", good + "\n" + `{"external_id":"` + strings.Repeat("x", 1<<20) + `"}` + "\n", "line 2: longer than 1 MiB"},
		// Blank lines, one byte over: the server reads all of it, so the client sees the answer and no reset.
		{"a body over 64 MiB", strings.Repeat(strings.Repeat(" ", 1<<20-1)+"\n", 64) + "\n", "the body is over 64 MiB; bobr ledger import sends a file in batches"},
	} {
		resp, e, got := post(tc.body)
		if resp.StatusCode != http.StatusBadRequest || e.Error.Code != "invalid" || !strings.HasPrefix(e.Error.Message, tc.want) {
			t.Errorf("%s: %d %.300s; want 400 invalid %q", tc.name, resp.StatusCode, got, tc.want)
		}
	}
	if n := ingestCount(t, srv); n != 0 {
		t.Fatalf("%d rows stored; want 0", n)
	}

	// CRLF line ends and blank lines are fine; rows are stored trusted, with source import.
	resp, e, got := post("\r\n" + good + "\r\n\r\n" + strings.Replace(good, "ingest-good", "ingest-good-2", 1) + "\r\n")
	if resp.StatusCode != http.StatusOK || e.Error.Code != "" || strings.TrimSpace(string(got)) != `{"inserted":2,"skipped":0}` {
		t.Fatalf("CRLF import: %d %s", resp.StatusCode, got)
	}
	var trusted, imported bool
	if err := srv.Store.Pool().QueryRow(context.Background(),
		`SELECT bool_and(trusted), bool_and(source = 'import') FROM calls WHERE project = $1`, srv.Project).Scan(&trusted, &imported); err != nil ||
		!trusted || !imported {
		t.Fatalf("trusted %v, source import %v, %v", trusted, imported, err)
	}

	// A line over 1 MiB is refused on this side, before its batch is sent: the good line before it is not stored.
	long := filepath.Join(dir, "long.ndjson")
	longLine := `{"external_id":"` + strings.Repeat("x", 1<<20) + `"}`
	if err := os.WriteFile(long, []byte(strings.Replace(good, "ingest-good", "ingest-before-long", 1)+"\n"+longLine+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	stdout, _, code = srv.CLI(t, "ledger", "import", long, "--json")
	if e := ingestReadError(t, []byte(stdout)); code != cli.ExitError || e.Error.Code != "local" || e.Error.Message != "line 2: longer than 1 MiB" {
		t.Fatalf("long line: exit %d, %s", code, stdout)
	}
	if n := ingestCount(t, srv); n != 2 {
		t.Fatalf("%d rows stored; want the 2 of the CRLF import", n)
	}

	stdout, _, code = srv.CLI(t, "ledger", "import", filepath.Join(dir, "missing.ndjson"), "--json")
	if e := ingestReadError(t, []byte(stdout)); code == 0 || e.Error.Code != "local" {
		t.Fatalf("missing file: exit %d, %s", code, stdout)
	}

	// Standard input (empty in tests) imports nothing; a bad --batch is a usage error.
	var empty ingestResult
	if err := json.Unmarshal([]byte(srv.MustCLI(t, "ledger", "import", "-", "--json")), &empty); err != nil || empty != (ingestResult{}) {
		t.Fatalf("empty standard input: %+v, %v", empty, err)
	}
	if _, _, code := srv.CLI(t, "ledger", "import", path, "--batch", "0"); code != cli.ExitUsage {
		t.Fatalf("--batch 0: exit %d; want %d", code, cli.ExitUsage)
	}
}

// TestImportKeepsCaller: an import keeps each row's caller, or sets the importing key's name when
// the row has none; POST /v1/ledger/calls always sets the posting key's name.
func TestImportKeepsCaller(t *testing.T) {
	srv := servertest.Start(t)
	line := func(ext, caller string) string {
		row := map[string]any{"external_id": ext, "started_at": "2026-09-01T10:00:00Z", "operation": "support.reply", "status": "ok"}
		if caller != "" {
			row["caller"] = caller
		}
		b, err := json.Marshal(row)
		if err != nil {
			t.Fatal(err)
		}
		return string(b) + "\n"
	}
	importBody := func(body string) (*http.Response, []byte) {
		return srv.Do(t, "POST", "/admin/v1/ledger/import", body, "Content-Type", "application/x-ndjson")
	}
	resp, got := importBody(line("caller-kept", "batch-runner") + line("caller-none", ""))
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("import: %d %s", resp.StatusCode, got)
	}
	resp, got = srv.Do(t, "POST", "/v1/ledger/calls", ingestBody(t, ingestRow(map[string]any{"external_id": "caller-ingest", "caller": "someone"})))
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("ingest: %d %s", resp.StatusCode, got)
	}
	rows, _, err := srv.Store.ListCalls(context.Background(), srv.Project, core.CallFilter{})
	if err != nil || len(rows) != 3 {
		t.Fatalf("ListCalls: %d rows, %v", len(rows), err)
	}
	want := map[string]string{"caller-kept": "batch-runner", "caller-none": "admin", "caller-ingest": "admin"}
	for _, r := range rows {
		if r.Caller != want[r.ExternalID] {
			t.Errorf("%s: caller %q, want %q", r.ExternalID, r.Caller, want[r.ExternalID])
		}
	}

	resp, got = importBody(line("caller-long", strings.Repeat("c", 257)))
	if e := ingestReadError(t, got); resp.StatusCode != http.StatusBadRequest || e.Error.Code != "invalid" ||
		!strings.HasPrefix(e.Error.Message, "line 1: caller") {
		t.Fatalf("a 257-byte caller: %d %s; want 400 invalid naming caller", resp.StatusCode, got)
	}
}

// TestIngestSensitiveOperation: a row for an operation the registry marks sensitive is stored as
// sensitive, with no error message, whatever the row says.
func TestIngestSensitiveOperation(t *testing.T) {
	srv := servertest.Start(t)
	srv.RegisterSlice(t, fakevendor.Start(t), nil)
	resp, got := srv.Do(t, "PATCH", "/admin/v1/objects/operation/support.reply", `{"patch":{"sensitive":true}}`, core.HeaderReason, "test")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("mark sensitive: %d %s", resp.StatusCode, got)
	}
	resp, got = srv.Do(t, "POST", "/v1/ledger/calls", ingestBody(t, ingestRow(map[string]any{
		"external_id": "ingest-sensitive", "status": "error", "sensitive": false, "error_message": "echoed request text",
	})))
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("ingest: %d %s", resp.StatusCode, got)
	}
	rows, _, err := srv.Store.ListCalls(context.Background(), srv.Project, core.CallFilter{})
	if err != nil || len(rows) != 1 {
		t.Fatalf("ListCalls: %d rows, %v", len(rows), err)
	}
	if !rows[0].Sensitive || rows[0].ErrorMessage != "" {
		t.Fatalf("stored row: sensitive %v, error_message %q; want true and empty", rows[0].Sensitive, rows[0].ErrorMessage)
	}
}

// TestIngestImportLaterBatch: a bad row in a later batch is named by its line in the file, blank
// lines counted, after the batches before it were stored.
func TestIngestImportLaterBatch(t *testing.T) {
	srv := servertest.Start(t)
	var file strings.Builder
	for i := 1; i <= 6; i++ {
		if i == 3 {
			file.WriteString("\n") // line 3 is blank
		}
		status := "ok"
		if i == 5 {
			status = "maybe" // the fifth row, on line 6
		}
		fmt.Fprintf(&file, `{"external_id":"later-%d","started_at":"2026-09-01T10:00:00Z","operation":"support.reply","status":%q}`+"\n", i, status)
	}
	path := filepath.Join(t.TempDir(), "later.ndjson")
	if err := os.WriteFile(path, []byte(file.String()), 0o600); err != nil {
		t.Fatal(err)
	}
	_, stderr, code := srv.CLI(t, "ledger", "import", path, "--batch", "2")
	if code == 0 || !strings.Contains(stderr, "lines 1-2: 2 inserted, 0 skipped") || !strings.Contains(stderr, "lines 4-5: 2 inserted, 0 skipped") ||
		!strings.Contains(stderr, "line 6: status") || !strings.Contains(stderr, "4 rows were inserted before the error") {
		t.Fatalf("import: exit %d, stderr %q", code, stderr)
	}
	if n := ingestCount(t, srv); n != 4 {
		t.Fatalf("%d rows stored; want the 4 of the first two batches", n)
	}
}

// TestIngestPricedByBobr: a call key cannot set the cost. A posted row is priced from bobr's price
// table whatever cost it claims, a row naming a model bobr does not know costs 0, an admin's import
// keeps its own cost, and spend splits the rows by trusted.
func TestIngestPricedByBobr(t *testing.T) {
	srv := servertest.Start(t)
	srv.RegisterSlice(t, fakevendor.Start(t), nil)
	var created struct {
		Key string `json:"key"`
	}
	if err := json.Unmarshal([]byte(srv.MustCLI(t, "key", "create", "app-1", "--role", "call", "--json")), &created); err != nil {
		t.Fatal(err)
	}
	claim := func(ext, model string) map[string]any {
		return ingestRow(map[string]any{"external_id": ext, "model": model, "vendor": "fake-a",
			"usage":    map[string]any{"input_tokens": 12, "output_tokens": 5, "vendor_cost_usd": 250000},
			"cost_usd": 250000, "cost_source": "vendor_reported"})
	}
	resp, got := srv.Do(t, "POST", "/v1/ledger/calls", ingestBody(t, claim("priced-posted", "small-1"), claim("priced-nope", "nope")),
		"Authorization", "Bearer "+created.Key)
	if resp.StatusCode != http.StatusOK || strings.TrimSpace(string(got)) != `{"inserted":2,"skipped":0}` {
		t.Fatalf("ingest: %d %s", resp.StatusCode, got)
	}
	stored := func() map[string]core.CallRow {
		t.Helper()
		srv.Settle(t)
		rows, _, err := srv.Store.ListCalls(context.Background(), srv.Project, core.CallFilter{})
		if err != nil {
			t.Fatal(err)
		}
		byExt := map[string]core.CallRow{}
		for _, r := range rows {
			byExt[r.ExternalID] = r
		}
		return byExt
	}
	rows := stored()
	if r := rows["priced-posted"]; r.CostUSD != 0.000022 || r.CostSource != core.CostPriceTable ||
		r.Usage.VendorCostUSD == nil || *r.Usage.VendorCostUSD != 250000 {
		t.Errorf("posted row: cost %v %q, vendor cost %v; want 0.000022 price_table, and 250000 kept in usage",
			r.CostUSD, r.CostSource, r.Usage.VendorCostUSD)
	}
	if r := rows["priced-nope"]; r.CostUSD != 0 || r.CostSource != core.CostNone {
		t.Errorf("row of model nope: cost %v %q; want 0 none", r.CostUSD, r.CostSource)
	}
	if _, total := spendAnswer(t, srv, ""); total.Calls != 2 || !spendNear(total.CostUSD, 0.000022) {
		t.Fatalf("spend after the posted rows: %+v; want 2 calls costing 0.000022", total)
	}

	// Two calls through the gateway, trusted: 0.000044.
	for range 2 {
		if code := spendCall(t, srv, "support.reply"); code != http.StatusOK {
			t.Fatalf("call: status %d", code)
		}
	}
	if s, total := spendAnswer(t, srv, "?by=source&trusted=false"); len(s) != 1 || s[0].Key != core.SourceIngest ||
		total.Calls != 2 || !spendNear(total.CostUSD, 0.000022) {
		t.Fatalf("trusted=false: %+v, total %+v; want the 2 posted rows costing 0.000022", s, total)
	}
	if s, total := spendAnswer(t, srv, "?by=source&trusted=true"); len(s) != 1 || s[0].Key != core.SourceGateway ||
		total.Calls != 2 || !spendNear(total.CostUSD, 0.000044) {
		t.Fatalf("trusted=true: %+v, total %+v; want the 2 gateway calls costing 0.000044", s, total)
	}
	var cli struct {
		Total core.SpendRow `json:"total"`
	}
	if out := srv.MustCLI(t, "spend", "--trusted", "false", "--json"); json.Unmarshal([]byte(out), &cli) != nil ||
		cli.Total.Calls != 2 || !spendNear(cli.Total.CostUSD, 0.000022) {
		t.Fatalf("bobr spend --trusted false --json:\n%s", out)
	}
	resp, got = srv.Do(t, "GET", "/admin/v1/spend?trusted=x", "")
	if e := ingestReadError(t, got); resp.StatusCode != http.StatusBadRequest || e.Error.Code != "invalid" ||
		e.Error.Message != "trusted must be true or false" {
		t.Fatalf("trusted=x: %d %s; want 400 invalid", resp.StatusCode, got)
	}

	// An admin's import of the same row keeps its cost.
	line, err := json.Marshal(claim("priced-import", "small-1"))
	if err != nil {
		t.Fatal(err)
	}
	resp, got = srv.Do(t, "POST", "/admin/v1/ledger/import", string(line)+"\n", "Content-Type", "application/x-ndjson")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("import: %d %s", resp.StatusCode, got)
	}
	if r := stored()["priced-import"]; r.CostUSD != 250000 || r.CostSource != core.CostVendorReported || !r.Trusted {
		t.Errorf("imported row: cost %v %q, trusted %v; want 250000 vendor_reported, trusted", r.CostUSD, r.CostSource, r.Trusted)
	}
}

// flatPricer prices every attempt at 0.25 USD, source estimate, whatever its model, entry and usage.
type flatPricer struct{}

func (flatPricer) Cost(core.ModelSpec, core.RouteVendor, core.Usage) (float64, core.CostSource) {
	return 0.25, core.CostEstimate
}

// TestIngestPricedByTheServersPricer: a posted row is priced by the pricer the server prices its own attempts
// with, not by a pricer of its own.
func TestIngestPricedByTheServersPricer(t *testing.T) {
	srv := servertest.Start(t, func(p *api.Parts) { p.Pricer = flatPricer{} })
	srv.RegisterSlice(t, fakevendor.Start(t), nil)
	row := ingestRow(map[string]any{"external_id": "priced-by-server", "model": "small-1", "vendor": "fake-a",
		"usage": map[string]any{"input_tokens": 12, "output_tokens": 5}})
	if resp, got := srv.Do(t, "POST", "/v1/ledger/calls", ingestBody(t, row)); resp.StatusCode != http.StatusOK {
		t.Fatalf("ingest: %d %s", resp.StatusCode, got)
	}
	rows, _, err := srv.Store.ListCalls(context.Background(), srv.Project, core.CallFilter{ExternalID: "priced-by-server"})
	if err != nil || len(rows) != 1 || rows[0].CostUSD != 0.25 || rows[0].CostSource != core.CostEstimate {
		t.Fatalf("posted row: %+v, %v; want cost 0.25 estimate, from the server's pricer", rows, err)
	}
}
