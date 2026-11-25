// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store_test

import (
	"context"
	"reflect"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/store"
	"github.com/Ken-Technology/bobr/internal/testdb"
)

// prefixT0 is whole microseconds, as Postgres keeps them.
var prefixT0 = time.Date(2026, 11, 20, 10, 0, 0, 123456000, time.UTC)

// fingerprintOf is a full fingerprint of support.reply in the ledger project, with hashes above 2^63.
func fingerprintOf(callID string, at time.Time) core.Fingerprint {
	return core.Fingerprint{CallID: callID, Project: ledgerProject, Operation: "support.reply", Variant: "default", StartedAt: at,
		PromptBytes: 4000, Signature: 0xfedcba9876543210, Affinity: 1<<63 + 5,
		Breakpoints: []core.Breakpoint{{Mark: 0, TTL: core.CacheTTLShort}, {Mark: 2, TTL: core.CacheTTLLong}},
		Parts:       core.ComponentHashes{System: 1, Messages: 1<<64 - 1, Parameters: 3, Extra: 4, Model: 5},
		Marks: []core.Mark{{Offset: 60, Hash: 11, PartEnd: true}, {Offset: 256, Hash: 1<<63 + 1},
			{Offset: 3100, Hash: 13, PartEnd: true}, {Offset: 4000, Hash: 14, PartEnd: true}}}
}

// wantFingerprint compares a fingerprint read back with the one stored: StartedAt as an instant, the rest exactly.
func wantFingerprint(t *testing.T, got, want core.Fingerprint) {
	t.Helper()
	if !got.StartedAt.Equal(want.StartedAt) {
		t.Errorf("call %s: started_at %v, want %v", want.CallID, got.StartedAt, want.StartedAt)
	}
	got.StartedAt = want.StartedAt
	if !reflect.DeepEqual(got, want) {
		t.Errorf("call %s: read back\n%+v\nwant\n%+v", want.CallID, got, want)
	}
}

func insertCalls(t *testing.T, st interface {
	InsertCalls(context.Context, []core.CallRow) (int64, error)
}, rows ...core.CallRow) {
	t.Helper()
	if _, err := st.InsertCalls(context.Background(), rows); err != nil {
		t.Fatal(err)
	}
}

func callIDs(pcs []core.PrefixCall) []string {
	out := []string{}
	for _, pc := range pcs {
		out = append(out, pc.CallID)
	}
	return out
}

func TestPutAndReadPrefixes(t *testing.T) {
	ctx := context.Background()
	st := testdb.Store(t)
	callA, callB, callC, callD := core.NewID(), core.NewID(), core.NewID(), core.NewID()

	a1 := callRow(callA, 1, "support.reply", prefixT0)
	a1.Vendor, a1.Status, a1.ErrorKind, a1.HTTPStatus = "fake-b", "error", core.ErrServer, 500
	a2 := callRow(callA, 2, "support.reply", prefixT0.Add(time.Second))
	a2.LatencyMS, a2.TTFTMS, a2.CachePlanID, a2.SessionID = 250, 40, 7, "s-1"
	a2.Usage = core.Usage{InputTokens: 100, CacheReadTokens: 900, CacheWriteTokens: 20, CacheWriteLongTokens: 30, ReasoningTokens: 6, OutputTokens: 50}
	b1 := callRow(callB, 1, "support.reply", prefixT0.Add(time.Minute))
	insertCalls(t, st, a1, a2, b1)

	fpA, fpB, fpC := fingerprintOf(callA, prefixT0), fingerprintOf(callB, prefixT0.Add(time.Minute)), fingerprintOf(callC, prefixT0.Add(2*time.Minute))
	fpB.Breakpoints, fpB.Affinity, fpB.Signature = nil, 0, 1
	fpD := fingerprintOf(callD, prefixT0)
	fpD.Marks = []core.Mark{{Offset: 1 << 33, PartEnd: true}} // does not encode: left out
	bad := fingerprintOf("not-a-uuid", prefixT0)              // left out
	if err := st.PutFingerprints(ctx, []core.Fingerprint{fpA, fpB, fpC, fpD, bad}); err != nil {
		t.Fatal(err)
	}
	if err := st.PutFingerprints(ctx, nil); err != nil {
		t.Fatalf("an empty batch: %v", err)
	}

	got, err := st.PrefixCalls(ctx, core.PrefixQuery{Project: ledgerProject, Operation: "support.reply"})
	if err != nil {
		t.Fatal(err)
	}
	if ids := callIDs(got); !reflect.DeepEqual(ids, []string{callA, callB}) {
		t.Fatalf("calls %v, want A then B (C has no ledger row)", ids)
	}
	wantFingerprint(t, got[0].Fingerprint, fpA)
	wantFingerprint(t, got[1].Fingerprint, fpB)
	a := got[0]
	if a.Vendor != "fake-a" || a.VendorModel != "small-1-2026" || a.Status != "ok" || a.Lane != core.LaneSync ||
		a.LatencyMS != 250 || a.TTFTMS != 40 || a.CachePlanID != 7 || a.Tenant != "t1" || a.Entity != "e1" || a.SessionID != "s-1" ||
		!a.AttemptAt.Equal(a2.StartedAt) {
		t.Errorf("call A's last attempt: %+v", a)
	}
	if !reflect.DeepEqual(a.Usage, a2.Usage) {
		t.Errorf("call A's usage %+v, want %+v", a.Usage, a2.Usage)
	}

	// A call id already stored is skipped, with no error.
	again := fpA
	again.Signature = 99
	if err := st.PutFingerprints(ctx, []core.Fingerprint{again}); err != nil {
		t.Fatalf("a second put: %v", err)
	}
	var n int
	if err := st.Pool().QueryRow(ctx, `SELECT count(*) FROM call_prefixes WHERE call_id = $1`, callA).Scan(&n); err != nil || n != 1 {
		t.Errorf("call A: %d rows, %v; want 1", n, err)
	}
	if err := st.Pool().QueryRow(ctx, `SELECT count(*) FROM call_prefixes`).Scan(&n); err != nil || n != 3 {
		t.Errorf("%d rows, %v; want 3: the fingerprints that do not encode are left out", n, err)
	}

	// A row whose marks do not decode is skipped.
	if _, err := st.Pool().Exec(ctx, `UPDATE call_prefixes SET marks = '\x0102'::bytea WHERE call_id = $1`, callB); err != nil {
		t.Fatal(err)
	}
	got, err = st.PrefixCalls(ctx, core.PrefixQuery{Project: ledgerProject, Operation: "support.reply"})
	if err != nil {
		t.Fatal(err)
	}
	if ids := callIDs(got); !reflect.DeepEqual(ids, []string{callA}) {
		t.Errorf("calls %v, want A alone", ids)
	}
	wantFingerprint(t, got[0].Fingerprint, fpA)
}

func TestPrefixCallsFilters(t *testing.T) {
	ctx := context.Background()
	st := testdb.Store(t)
	var ids []string
	var fps []core.Fingerprint
	var rows []core.CallRow
	for i, c := range []struct{ variant, vendor string }{{"default", "fake-a"}, {"b", "fake-a"}, {"default", "fake-b"}, {"default", "fake-a"}} {
		id, at := core.NewID(), prefixT0.Add(time.Duration(i)*time.Minute)
		ids = append(ids, id)
		r := callRow(id, 1, "support.reply", at)
		r.Variant, r.Vendor = c.variant, c.vendor
		rows = append(rows, r)
		fp := fingerprintOf(id, at)
		fp.Variant = c.variant
		fps = append(fps, fp)
	}
	other := fingerprintOf(core.NewID(), prefixT0) // another operation
	other.Operation = "support.triage"
	rows = append(rows, callRow(other.CallID, 1, "support.triage", prefixT0))
	elsewhere := fingerprintOf(core.NewID(), prefixT0) // another project
	elsewhere.Project = "elsewhere"
	r := callRow(elsewhere.CallID, 1, "support.reply", prefixT0)
	r.Project = "elsewhere"
	rows = append(rows, r)
	insertCalls(t, st, rows...)
	if err := st.PutFingerprints(ctx, append(fps, other, elsewhere)); err != nil {
		t.Fatal(err)
	}

	for _, c := range []struct {
		name string
		q    core.PrefixQuery
		want []string
	}{
		{"all", core.PrefixQuery{}, ids},
		{"variant", core.PrefixQuery{Variant: "b"}, ids[1:2]},
		{"vendor", core.PrefixQuery{Vendor: "fake-b"}, ids[2:3]},
		{"since and until", core.PrefixQuery{Since: prefixT0.Add(time.Minute), Until: prefixT0.Add(3 * time.Minute)}, ids[1:3]},
		{"since", core.PrefixQuery{Since: prefixT0.Add(3 * time.Minute)}, ids[3:]},
		{"limit", core.PrefixQuery{Limit: 2}, ids[2:]},
	} {
		c.q.Project, c.q.Operation = ledgerProject, "support.reply"
		got, err := st.PrefixCalls(ctx, c.q)
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		if g := callIDs(got); !reflect.DeepEqual(g, c.want) {
			t.Errorf("%s: %v, want %v", c.name, g, c.want)
		}
	}
}

func TestDeleteFingerprintsBefore(t *testing.T) {
	ctx := context.Background()
	st := testdb.Store(t)
	var fps []core.Fingerprint
	for i := range 3 {
		fps = append(fps, fingerprintOf(core.NewID(), prefixT0.Add(time.Duration(i)*time.Hour)))
	}
	elsewhere := fingerprintOf(core.NewID(), prefixT0)
	elsewhere.Project = "elsewhere"
	if err := st.PutFingerprints(ctx, append(fps, elsewhere)); err != nil {
		t.Fatal(err)
	}
	n, err := st.DeleteFingerprintsBefore(ctx, ledgerProject, prefixT0.Add(time.Hour))
	if err != nil || n != 1 {
		t.Fatalf("deleted %d, %v; want 1 (the boundary row stays)", n, err)
	}
	var left []string
	rows, err := st.Pool().Query(ctx, `SELECT call_id::text FROM call_prefixes ORDER BY started_at, project`)
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			t.Fatal(err)
		}
		left = append(left, id)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	if want := []string{elsewhere.CallID, fps[1].CallID, fps[2].CallID}; !reflect.DeepEqual(left, want) {
		t.Errorf("left %v, want %v", left, want)
	}
}

func TestDeleteFingerprintsBeforeInBatches(t *testing.T) {
	ctx := context.Background()
	st := testdb.Store(t)
	store.SetFingerprintDeleteBatch(t, 2)
	var fps []core.Fingerprint
	for i := range 6 {
		fps = append(fps, fingerprintOf(core.NewID(), prefixT0.Add(time.Duration(i)*time.Minute)))
	}
	if err := st.PutFingerprints(ctx, fps); err != nil {
		t.Fatal(err)
	}
	// Five old rows go in three statements of at most two; the last comes back short and ends the loop.
	n, err := st.DeleteFingerprintsBefore(ctx, ledgerProject, prefixT0.Add(5*time.Minute))
	if err != nil || n != 5 {
		t.Fatalf("deleted %d, %v; want 5", n, err)
	}
	var left int
	if err := st.Pool().QueryRow(ctx, `SELECT count(*) FROM call_prefixes`).Scan(&left); err != nil || left != 1 {
		t.Fatalf("%d rows left, %v; want the newest", left, err)
	}
	// Exactly a batch: the next statement deletes none and ends the loop.
	if err := st.PutFingerprints(ctx, []core.Fingerprint{fingerprintOf(core.NewID(), prefixT0)}); err != nil {
		t.Fatal(err)
	}
	if n, err := st.DeleteFingerprintsBefore(ctx, ledgerProject, prefixT0.Add(time.Hour)); err != nil || n != 2 {
		t.Fatalf("deleted %d, %v; want 2", n, err)
	}
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := st.DeleteFingerprintsBefore(cancelled, ledgerProject, prefixT0.Add(time.Hour)); err == nil {
		t.Error("an ended context gives no error")
	}
}

func TestPromptTokenRatios(t *testing.T) {
	ctx := context.Background()
	st := testdb.Store(t)
	since := prefixT0
	var fps []core.Fingerprint
	var rows []core.CallRow
	add := func(op, vendorModel string, bytes int, at time.Time, rowsOf func(id string) []core.CallRow) {
		id := core.NewID()
		fp := fingerprintOf(id, at)
		fp.Operation, fp.PromptBytes = op, bytes
		fps = append(fps, fp)
		for _, r := range rowsOf(id) {
			r.Operation, r.VendorModel = op, vendorModel
			rows = append(rows, r)
		}
	}
	ok := func(at time.Time) func(string) []core.CallRow { // the four prompt counts sum to 26
		return func(id string) []core.CallRow { return []core.CallRow{callRow(id, 1, "", at)} }
	}
	at := prefixT0.Add(time.Minute)
	add("support.reply", "small-1-2026", 4000, at, ok(at))
	add("support.reply", "small-1-2026", 1000, at, ok(at))
	add("support.reply", "small-1-2026", 9999, at, func(id string) []core.CallRow { // the last attempt failed
		r1, r2 := callRow(id, 1, "", at), callRow(id, 2, "", at.Add(time.Second))
		r2.Status = "error"
		return []core.CallRow{r1, r2}
	})
	add("support.reply", "small-1-2026", 7777, at, func(id string) []core.CallRow { // no prompt tokens reported
		r := callRow(id, 1, "", at)
		r.Usage = core.Usage{OutputTokens: 5}
		return []core.CallRow{r}
	})
	add("support.reply", "small-1-2026", 5555, since.Add(-time.Minute), ok(since.Add(-time.Minute))) // before since
	add("support.reply", "large-1-2026", 2000, at, ok(at))
	add("support.triage", "small-1-2026", 300, at, ok(at))
	insertCalls(t, st, rows...)
	if err := st.PutFingerprints(ctx, fps); err != nil {
		t.Fatal(err)
	}

	got, err := st.PromptTokenRatios(ctx, ledgerProject, since)
	if err != nil {
		t.Fatal(err)
	}
	want := []core.PromptTokenRatio{
		{Operation: "support.reply", Model: "large-1-2026", PromptBytes: 2000, PromptTokens: 26},
		{Operation: "support.reply", Model: "small-1-2026", PromptBytes: 5000, PromptTokens: 52},
		{Operation: "support.triage", Model: "small-1-2026", PromptBytes: 300, PromptTokens: 26},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("ratios %+v, want %+v", got, want)
	}
}
