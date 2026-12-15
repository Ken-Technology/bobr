// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store_test

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/testdb"
)

const ledgerProject = "ledger-test"

// callRow is a full gateway row; every field is set so a round trip checks every column.
func callRow(callID string, attempt int, op string, at time.Time) core.CallRow {
	id := callID
	if attempt > 1 {
		id = core.NewID()
	}
	return core.CallRow{
		ID: id, CallID: callID, Attempt: attempt, Project: ledgerProject, StartedAt: at, Operation: op,
		Group: "support", Variant: "default", Type: core.TypeChat, Model: "small-1", ModelVersion: 2,
		Vendor: "fake-a", VendorModel: "small-1-2026", Status: "ok", HTTPStatus: 200, FellBack: attempt > 1,
		FinishReason: "stop", Tier: attempt - 1,
		// Raw is written the way Postgres prints jsonb, so the round trip compares equal.
		Usage: core.Usage{InputTokens: 12, CacheReadTokens: 3, CacheWriteTokens: 4, CacheWriteLongTokens: 7, ReasoningTokens: 6,
			OutputTokens: 5, Units: 1.5, Raw: json.RawMessage(`{"prompt_tokens": 25, "completion_tokens": 11}`)},
		CostUSD: 0.000022, CostSource: core.CostPriceTable, LatencyMS: 120, TTFTMS: 30, CacheStatus: "off",
		ThinkingAsked: core.ThinkingLow, ThinkingSent: core.ThinkingLow, PromptName: "reply", PromptVersion: 4,
		Tenant: "t1", Entity: "e1", UnitKey: "u1", ConfigHash: "h1", Trusted: true, Source: "gateway",
		Lane: core.LaneSync, Payer: core.PayerOperator, // what the store reads back for ""
	}
}

func TestCallsLedger(t *testing.T) {
	ctx := context.Background()
	st := testdb.Store(t)
	t0 := time.Date(2026, 11, 20, 10, 0, 0, 123456000, time.UTC)
	callA, callB := core.NewID(), core.NewID()
	a1 := callRow(callA, 1, "support.reply", t0)
	a1.Status, a1.ErrorKind, a1.ErrorMessage, a1.HTTPStatus = "error", core.ErrServer, "fake vendor error 500", 500
	a1.CostUSD, a1.CostSource, a1.FinishReason, a1.Usage.Raw = 0, core.CostNone, "", nil // no usage object kept: NULL, read back as nil
	a2 := callRow(callA, 2, "support.reply", t0.Add(time.Second))
	cost := 0.0001234
	a2.Usage.VendorCostUSD = &cost
	b1 := callRow(callB, 1, "support.other", t0.Add(2*time.Second))
	b1.Sensitive, b1.HasCapture = true, true

	n, err := st.InsertCalls(ctx, []core.CallRow{a1, a2, b1})
	if err != nil || n != 3 {
		t.Fatalf("insert: %d %v", n, err)
	}
	if n, err := st.InsertCalls(ctx, nil); err != nil || n != 0 {
		t.Fatalf("insert nothing: %d %v", n, err)
	}

	rows, next, err := st.ListCalls(ctx, ledgerProject, core.CallFilter{Operation: "support.reply"})
	if err != nil || next != "" || len(rows) != 2 || rows[0].ID != a2.ID || rows[1].ID != a1.ID {
		t.Fatalf("by operation: %+v %q %v", rows, next, err)
	}
	// Every field round-trips.
	for _, want := range []core.CallRow{a1, a2} {
		got := rows[0]
		if want.ID == a1.ID {
			got = rows[1]
		}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("round trip:\ngot  %+v\nwant %+v", got, want)
		}
	}

	// Pages.
	page, next, err := st.ListCalls(ctx, ledgerProject, core.CallFilter{Limit: 1})
	if err != nil || len(page) != 1 || page[0].ID != b1.ID || next == "" {
		t.Fatalf("page 1: %+v %q %v", page, next, err)
	}
	page, next, err = st.ListCalls(ctx, ledgerProject, core.CallFilter{Limit: 1, Cursor: next})
	if err != nil || len(page) != 1 || page[0].ID != a2.ID || next == "" {
		t.Fatalf("page 2: %+v %q %v", page, next, err)
	}
	page, next, err = st.ListCalls(ctx, ledgerProject, core.CallFilter{Limit: 2, Cursor: next})
	if err != nil || len(page) != 1 || page[0].ID != a1.ID || next != "" {
		t.Fatalf("page 3: %+v %q %v", page, next, err)
	}

	// Filters.
	tier0, tier1 := 0, 1
	for name, c := range map[string]struct {
		f    core.CallFilter
		want []string
	}{
		"call id":     {core.CallFilter{CallID: callA}, []string{a2.ID, a1.ID}},
		"status":      {core.CallFilter{Status: "error"}, []string{a1.ID}},
		"tier 0":      {core.CallFilter{Tier: &tier0}, []string{b1.ID, a1.ID}},
		"tier 1":      {core.CallFilter{Tier: &tier1}, []string{a2.ID}},
		"since":       {core.CallFilter{Since: t0.Add(time.Second)}, []string{b1.ID, a2.ID}},
		"until":       {core.CallFilter{Until: t0.Add(time.Second)}, []string{a1.ID}},
		"group":       {core.CallFilter{Group: "support", Model: "small-1", Vendor: "fake-a", Tenant: "t1"}, []string{b1.ID, a2.ID, a1.ID}},
		"no match":    {core.CallFilter{Tenant: "t2"}, []string{}},
		"two filters": {core.CallFilter{CallID: callB, Operation: "support.reply"}, []string{}},
	} {
		rows, _, err := st.ListCalls(ctx, ledgerProject, c.f)
		ids := []string{}
		for _, r := range rows {
			ids = append(ids, r.ID)
		}
		if err != nil || rows == nil || !reflect.DeepEqual(ids, c.want) {
			t.Errorf("%s: %v %v, want %v", name, ids, err, c.want)
		}
	}
	if rows, next, err := st.ListCalls(ctx, ledgerProject, core.CallFilter{CallID: "not-a-uuid"}); err != nil || rows == nil || len(rows) != 0 || next != "" {
		t.Fatalf("non-UUID call id: %v %q %v", rows, next, err)
	}
	if rows, _, err := st.ListCalls(ctx, "someone-else", core.CallFilter{}); err != nil || len(rows) != 0 {
		t.Fatalf("another project sees %d rows, %v", len(rows), err)
	}
	if _, _, err := st.ListCalls(ctx, ledgerProject, core.CallFilter{Cursor: "%%%"}); !errors.Is(err, core.ErrInvalid) {
		t.Fatalf("bad cursor: %v", err)
	}

	// GetCall: a call id finds attempt 1; a row id finds its own row.
	got, err := st.GetCall(ctx, ledgerProject, callA)
	if err != nil || got.Attempt != 1 || got.ID != callA {
		t.Fatalf("get by call id: %+v %v", got, err)
	}
	if got, err = st.GetCall(ctx, ledgerProject, a2.ID); err != nil || got.Attempt != 2 || got.Usage.VendorCostUSD == nil || *got.Usage.VendorCostUSD != cost {
		t.Fatalf("get attempt 2: %+v %v", got, err)
	}
	for _, id := range []string{"not-a-uuid", core.NewID()} {
		if _, err := st.GetCall(ctx, ledgerProject, id); !errors.Is(err, core.ErrNotFound) {
			t.Fatalf("get %s: %v", id, err)
		}
	}
	if _, err := st.GetCall(ctx, "someone-else", callA); !errors.Is(err, core.ErrNotFound) {
		t.Fatalf("get from another project: %v", err)
	}

	// external_id: unique per project when set, NULL (and read back as "") when empty. A trusted row with it takes
	// an untrusted row's place (TestTrustedRowReplacesUntrustedTwin); another untrusted row is skipped.
	e1 := callRow(core.NewID(), 1, "support.ingest", t0)
	e1.ExternalID, e1.Source, e1.Trusted = "ext-1", "ingest", false
	if n, err := st.InsertCalls(ctx, []core.CallRow{e1}); err != nil || n != 1 {
		t.Fatalf("insert ext-1: %d %v", n, err)
	}
	e2 := callRow(core.NewID(), 1, "support.ingest", t0)
	e2.ExternalID, e2.Source, e2.Trusted = "ext-1", "ingest", false
	if n, err := st.InsertCalls(ctx, []core.CallRow{e2}); err != nil || n != 0 {
		t.Fatalf("insert ext-1 again: %d %v", n, err)
	}
	if got, err := st.GetCall(ctx, ledgerProject, e1.CallID); err != nil || got.ExternalID != "ext-1" || got.Trusted {
		t.Fatalf("get ext-1: %+v %v", got, err)
	}
}

// The columns later workstreams fill round-trip, and a row that sets none of them reads back with the
// column defaults: lane sync, payer operator, cache status off, the rest zero.
func TestCallsNewColumnsRoundTrip(t *testing.T) {
	ctx := context.Background()
	st := testdb.Store(t)
	t0 := time.Date(2026, 11, 21, 10, 0, 0, 0, time.UTC)

	full := callRow(core.NewID(), 1, "support.reply", t0)
	full.CacheStatus, full.CacheReason, full.CacheHitOf, full.SavedUSD, full.CachePlanID = core.CacheBypass, "no-store", core.NewID(), 0.000123456, 9
	full.BudgetAction, full.BudgetName = core.BudgetRerouted, "monthly"
	full.Lane, full.JobID, full.Run, full.VariantForced, full.Experiment = core.LaneFlex, "job-1", "run-1", true, "exp-1"
	full.Family, full.CatalogModel = "small", "acme/small-1"
	full.TraceID, full.ParentSpanID, full.SessionID, full.Caller = "0af7651916cd43dd8448eb211c80319c", "b7ad6b7169203331", "sess-1", "ci"
	full.Payer, full.TenantKeyID, full.Privacy, full.PrivacyMet, full.Picked = core.PayerTenant, "tk-1", "zdr", true, "small-2"
	full.Usage.UnitKind, full.Dimensions, full.SchemaMode = "page", 256, "json_schema"
	full.ThinkingCaller = core.ThinkingNone
	full.LeftOut = "left out for an input of about 3000 tokens: fake-a small-1 (max_input_tokens 2400)"

	zero := callRow(core.NewID(), 1, "support.reply", t0)
	zero.CacheStatus, zero.Lane, zero.Payer = "", "", ""

	if n, err := st.InsertCalls(ctx, []core.CallRow{full, zero}); err != nil || n != 2 {
		t.Fatalf("insert: %d %v", n, err)
	}
	want := zero
	want.CacheStatus, want.Lane, want.Payer = core.CacheOff, core.LaneSync, core.PayerOperator
	for _, w := range []core.CallRow{full, want} {
		got, err := st.GetCall(ctx, ledgerProject, w.ID)
		if err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(*got, w) {
			t.Errorf("round trip:\ngot  %+v\nwant %+v", *got, w)
		}
	}
}

// TestCallsHasCaptureReadsStoredCapture: has_capture reads true only while the call's capture is stored and
// has not expired, whatever the row was inserted with.
func TestCallsHasCaptureReadsStoredCapture(t *testing.T) {
	ctx := context.Background()
	st := testdb.Store(t)
	now := time.Now().UTC().Truncate(time.Microsecond)
	hasCapture := func(name string, r core.CallRow, want bool) {
		t.Helper()
		got, err := st.GetCall(ctx, r.Project, r.ID)
		if err != nil || got.HasCapture != want {
			t.Fatalf("%s: get has_capture %v (%v), want %v", name, got != nil && got.HasCapture, err, want)
		}
		rows, _, err := st.ListCalls(ctx, r.Project, core.CallFilter{CallID: r.CallID})
		for _, row := range rows {
			if row.ID == r.ID && row.HasCapture == want {
				return
			}
		}
		t.Fatalf("%s: list %+v (%v), want has_capture %v", name, rows, err, want)
	}
	put := func(callID, project string, expires time.Time) {
		t.Helper()
		c := core.Capture{CallID: callID, Project: project, CreatedAt: now, ExpiresAt: expires}
		if err := st.PutCapture(ctx, c, []byte("sealed request"), []byte("sealed response")); err != nil {
			t.Fatal(err)
		}
	}

	// The pipeline queued a capture and set the flag; the capture is not stored (yet, or ever).
	queued := callRow(core.NewID(), 1, "support.reply", now)
	queued.HasCapture = true
	// An earlier attempt of the same call, which answered nothing, never has the capture.
	failed := callRow(queued.CallID, 2, "support.reply", now)
	failed.Status, failed.HasCapture = "error", false
	expired := callRow(core.NewID(), 1, "support.reply", now)
	expired.HasCapture = true
	// A row of another project naming a call id whose capture belongs to this one.
	other := callRow(queued.CallID, 1, "support.reply", now)
	other.ID, other.Project, other.HasCapture = core.NewID(), "someone-else", true
	if n, err := st.InsertCalls(ctx, []core.CallRow{queued, failed, expired, other}); err != nil || n != 4 {
		t.Fatalf("insert: %d %v", n, err)
	}
	hasCapture("not stored", queued, false)

	put(queued.CallID, ledgerProject, now.Add(24*time.Hour))
	hasCapture("stored", queued, true)
	hasCapture("attempt without capture", failed, false)
	hasCapture("another project", other, false)

	put(expired.CallID, ledgerProject, now.Add(-time.Minute))
	hasCapture("expired", expired, false)
}

// A row whose dimensions overflow the integer column, or whose indexed text is past what a btree
// entry holds, still inserts with its batch: dimensions read 0 and the text is cut to 256 bytes on a
// rune boundary.
func TestCallsIndexedTextAndDimensionsFit(t *testing.T) {
	ctx := context.Background()
	st := testdb.Store(t)
	t0 := time.Date(2026, 11, 22, 10, 0, 0, 0, time.UTC)
	// Random bytes as base64 do not compress, so the index entry stays as long as the text.
	b := make([]byte, 2400)
	if _, err := rand.Read(b); err != nil {
		t.Fatal(err)
	}
	long := base64.StdEncoding.EncodeToString(b) // 3,200 bytes
	accents := "a" + strings.Repeat("é", 2000)   // byte 256 is the middle of an é

	good := callRow(core.NewID(), 1, "support.reply", t0)
	bad := callRow(core.NewID(), 1, "support.reply", t0)
	bad.Dimensions, bad.Run, bad.TraceID, bad.JobID, bad.TenantKeyID, bad.Experiment = 3_000_000_000, long, long, long, long, accents
	neg := callRow(core.NewID(), 1, "support.reply", t0)
	neg.Dimensions = -1
	if n, err := st.InsertCalls(ctx, []core.CallRow{good, bad, neg}); err != nil || n != 3 {
		t.Fatalf("insert: %d %v", n, err)
	}
	got, err := st.GetCall(ctx, ledgerProject, bad.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Dimensions != 0 || got.Run != long[:256] || got.TraceID != long[:256] || got.JobID != long[:256] ||
		got.TenantKeyID != long[:256] || got.Experiment != "a"+strings.Repeat("é", 127) {
		t.Fatalf("dimensions %d, run %d bytes, trace_id %d, job_id %d, tenant_key_id %d, experiment %d (%q)",
			got.Dimensions, len(got.Run), len(got.TraceID), len(got.JobID), len(got.TenantKeyID), len(got.Experiment), got.Experiment[250:])
	}
	if got, err := st.GetCall(ctx, ledgerProject, neg.ID); err != nil || got.Dimensions != 0 {
		t.Fatalf("negative dimensions: %+v, %v", got, err)
	}
}

// What a caller or a vendor sent never fails an insert: invalid UTF-8 and NUL in any text column are
// cleaned, and a usage object Postgres would refuse is left out. A bad row never takes its batch with it.
func TestCallsTextIsCleaned(t *testing.T) {
	ctx := context.Background()
	st := testdb.Store(t)
	t0 := time.Date(2026, 11, 20, 10, 0, 0, 0, time.UTC)
	good := callRow(core.NewID(), 1, "support.reply", t0)
	bad := callRow(core.NewID(), 1, "support.reply\x00", t0)
	bad.Tenant, bad.Entity, bad.UnitKey = "a\xff", "e\x00", "u\xc3"
	bad.FinishReason, bad.ErrorMessage, bad.VendorModel = "stop\x00", "boom \xff\x00", "m\xfe"
	bad.PromptName, bad.ConfigHash, bad.ExternalID, bad.Model = "p\x00", "h\xff", "x\x00", "small-1\xff"
	bad.Usage.Raw = json.RawMessage(`{"prompt_tokens": 25, "note": "a\u0000b"}`)
	if n, err := st.InsertCalls(ctx, []core.CallRow{good, bad}); err != nil || n != 2 {
		t.Fatalf("insert: %d %v", n, err)
	}
	got, err := st.GetCall(ctx, ledgerProject, bad.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Operation != "support.reply" || got.Tenant != "a�" || got.Entity != "e" || got.UnitKey != "u�" ||
		got.FinishReason != "stop" || got.ErrorMessage != "boom �" || got.VendorModel != "m�" || got.PromptName != "p" ||
		got.ConfigHash != "h�" || got.ExternalID != "x" || got.Model != "small-1�" || got.Usage.Raw != nil || got.Usage.InputTokens != 12 {
		t.Fatalf("cleaned row = %+v", got)
	}
	// A usage object with invalid UTF-8 is left out the same way.
	raw := callRow(core.NewID(), 1, "support.reply", t0)
	raw.Usage.Raw = json.RawMessage("{\"note\": \"\xff\"}")
	if n, err := st.InsertCalls(ctx, []core.CallRow{raw}); err != nil || n != 1 {
		t.Fatalf("insert: %d %v", n, err)
	}
}

// The filters on the run, source, experiment, lane, job_id and trace_id columns keep only the rows
// that match, never a row of another project, and a list that sets none of them returns every row.
func TestCallFiltersOnSeamColumns(t *testing.T) {
	ctx := context.Background()
	st := testdb.Store(t)
	t0 := time.Date(2026, 11, 23, 10, 0, 0, 0, time.UTC)
	id1, id2, id3, id4 := core.NewID(), core.NewID(), core.NewID(), core.NewID()
	r1 := callRow(id1, 1, "support.reply", t0)
	r1.Run, r1.Source, r1.Lane, r1.TraceID = "r1", core.SourceEval, core.LaneSync, strings.Repeat("a", 32)
	r2 := callRow(id2, 1, "support.reply", t0.Add(time.Second))
	r2.Run, r2.Source, r2.Experiment, r2.Lane = "r2", core.SourceGateway, "x1", core.LaneSync
	r3 := callRow(id3, 1, "support.reply", t0.Add(2*time.Second))
	r3.Source, r3.Lane, r3.JobID = core.SourceIngest, core.LaneBatch, "j1"
	r4 := callRow(id4, 1, "support.reply", t0.Add(3*time.Second))
	r4.Source, r4.Lane, r4.TraceID = core.SourceGateway, core.LaneFlex, strings.Repeat("b", 32)
	r5 := callRow(core.NewID(), 1, "support.reply", t0)
	r5.Project, r5.Run = "ledger-other", "r1"
	if n, err := st.InsertCalls(ctx, []core.CallRow{r1, r2, r3, r4, r5}); err != nil || n != 5 {
		t.Fatalf("insert: %d %v", n, err)
	}

	yes, no := true, false
	for _, c := range []struct {
		f    core.CallFilter
		want []string // call ids
	}{
		{core.CallFilter{Run: "r1"}, []string{id1}},
		{core.CallFilter{Source: "gateway"}, []string{id2, id4}},
		{core.CallFilter{Experiment: "x1"}, []string{id2}},
		{core.CallFilter{Lane: "batch"}, []string{id3}},
		{core.CallFilter{JobID: "j1"}, []string{id3}},
		{core.CallFilter{TraceID: strings.Repeat("b", 32)}, []string{id4}},
		{core.CallFilter{Tagged: &yes}, []string{id1, id2}},
		{core.CallFilter{Tagged: &no}, []string{id3, id4}},
		{core.CallFilter{Tagged: &no, Lane: "sync"}, nil},
		{core.CallFilter{}, []string{id1, id2, id3, id4}},
	} {
		rows, _, err := st.ListCalls(ctx, ledgerProject, c.f)
		if err != nil {
			t.Fatalf("%+v: %v", c.f, err)
		}
		got := map[string]bool{}
		for _, r := range rows {
			got[r.CallID] = true
		}
		want := map[string]bool{}
		for _, id := range c.want {
			want[id] = true
		}
		if !reflect.DeepEqual(got, want) || len(rows) != len(c.want) {
			t.Errorf("%+v: got %v, want %v", c.f, got, want)
		}
	}
}

func TestListCallsByExternalID(t *testing.T) {
	ctx := context.Background()
	st := testdb.Store(t)
	t0 := time.Date(2026, 11, 23, 10, 0, 0, 0, time.UTC)
	native := callRow(core.NewID(), 1, "support.reply", t0)
	imported := callRow(core.NewID(), 1, "support.reply", t0.Add(time.Second))
	imported.Source, imported.ExternalID = core.SourceImport, "old-1"
	if n, err := st.InsertCalls(ctx, []core.CallRow{native, imported}); err != nil || n != 2 {
		t.Fatalf("insert: %d %v", n, err)
	}
	rows, _, err := st.ListCalls(ctx, ledgerProject, core.CallFilter{ExternalID: "old-1"})
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 1 || rows[0].CallID != imported.CallID || rows[0].ExternalID != "old-1" {
		t.Fatalf("external_id old-1 answered %+v, want the one imported row", rows)
	}
	if rows, _, err = st.ListCalls(ctx, ledgerProject, core.CallFilter{ExternalID: "old-2"}); err != nil || len(rows) != 0 {
		t.Fatalf("external_id old-2 answered %d rows, %v; want none", len(rows), err)
	}
}
