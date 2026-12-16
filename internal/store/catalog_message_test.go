// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store_test

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/store"
	"github.com/Ken-Technology/bobr/internal/testdb"
)

// usageRow is a production row of project demo on model swift-2 and family swift: the rows UsageSums counts.
func usageRow(op, vendor string, at time.Time, in, out int64) core.CallRow {
	id := core.NewID()
	return core.CallRow{
		ID: id, CallID: id, Attempt: 1, Project: "demo", StartedAt: at, Operation: op, Group: "support",
		Variant: "default", Type: core.TypeChat, Model: "swift-2", ModelVersion: 3, Vendor: vendor,
		VendorModel: "swift-2-v", Status: "ok", Usage: core.Usage{InputTokens: in, OutputTokens: out},
		CostSource: core.CostPriceTable, Trusted: true, Source: core.SourceGateway, Family: "swift",
		Payer: core.PayerOperator,
	}
}

func TestUsageSumsFilters(t *testing.T) {
	ctx := context.Background()
	st := testdb.Store(t)
	since := time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)
	until := since.Add(30 * 24 * time.Hour)
	t1, t2, t3 := since.Add(time.Hour), since.Add(2*time.Hour), since.Add(3*time.Hour)

	cost := func(r core.CallRow, usd float64) core.CallRow { r.Usage.VendorCostUSD = &usd; return r }
	counted := []core.CallRow{
		cost(usageRow("a", "fake-a", t2, 10, 4), 0.25),
		usageRow("a", "fake-a", t1, 20, 6),
		cost(usageRow("a", "fake-b", t3, 7, 3), 0.5),
	}
	tenant := usageRow("a", "fake-a", t3, 100, 50)
	tenant.Payer, tenant.TenantKeyID = core.PayerTenant, "tk-1"
	counted = append(counted, tenant)
	counted[0].Usage.CacheReadTokens, counted[0].Usage.CacheWriteTokens = 2, 3
	counted[0].Usage.CacheWriteLongTokens, counted[0].Usage.ReasoningTokens, counted[0].Usage.Units = 4, 5, 1.5

	var skipped []core.CallRow
	for _, change := range []func(r *core.CallRow){
		func(r *core.CallRow) { r.Status = "error" },
		func(r *core.CallRow) { r.Trusted = false },
		func(r *core.CallRow) { r.Source = "ingest" },
		func(r *core.CallRow) { r.Run = "tag-1" },
		func(r *core.CallRow) { r.Family = "other" },
		func(r *core.CallRow) { r.Model = "swift-3" },
		func(r *core.CallRow) { r.StartedAt = since.Add(-time.Minute) },
		func(r *core.CallRow) { r.StartedAt = until },
		func(r *core.CallRow) { r.Project = "other" },
	} {
		for _, vendor := range []string{"fake-a", "fake-b"} {
			r := usageRow("a", vendor, t2, 1000, 1000)
			change(&r)
			skipped = append(skipped, r)
		}
	}
	if _, err := st.InsertCalls(ctx, append(counted, skipped...)); err != nil {
		t.Fatal(err)
	}

	got, err := st.UsageSums(ctx, core.UsageQuery{Project: "demo", Model: "swift-2", Family: "swift", Since: since, Until: until})
	if err != nil {
		t.Fatal(err)
	}
	want := []core.UsageSum{
		{Operation: "a", Vendor: "fake-a", Model: "swift-2", Payer: core.PayerOperator, Calls: 2, InputTokens: 30,
			CacheReadTokens: 2, CacheWriteTokens: 3, CacheWriteLongTokens: 4, ReasoningTokens: 5, OutputTokens: 10,
			Units: 1.5, VendorCostUSD: 0.25, First: t1},
		{Operation: "a", Vendor: "fake-a", Model: "swift-2", Payer: core.PayerTenant, Calls: 1, InputTokens: 100,
			OutputTokens: 50, First: t3},
		{Operation: "a", Vendor: "fake-b", Model: "swift-2", Payer: core.PayerOperator, Calls: 1, InputTokens: 7,
			OutputTokens: 3, VendorCostUSD: 0.5, First: t3},
	}
	for i := range got {
		got[i].First = got[i].First.UTC()
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("UsageSums:\n got %+v\nwant %+v", got, want)
	}

	// No family: the row of family other counts too. No end: the row at until counts too.
	got, err = st.UsageSums(ctx, core.UsageQuery{Project: "demo", Model: "swift-2", Since: since})
	if err != nil {
		t.Fatal(err)
	}
	var calls int64
	for _, s := range got {
		calls += s.Calls
	}
	if calls != 4+2+2 {
		t.Errorf("without family and end: %d calls, want 8", calls)
	}

	// ByLane splits the sums by the call's lane; without it every lane is one sum, and Lane is "".
	batch := usageRow("b", "fake-a", t1, 40, 10)
	batch.Lane = core.LaneBatch
	if _, err := st.InsertCalls(ctx, []core.CallRow{usageRow("b", "fake-a", t1, 20, 5), batch}); err != nil {
		t.Fatal(err)
	}
	got, err = st.UsageSums(ctx, core.UsageQuery{Project: "demo", Model: "swift-2", Since: since, ByLane: true})
	if err != nil {
		t.Fatal(err)
	}
	lanes := map[string]int64{}
	for _, s := range got {
		if s.Operation == "b" {
			lanes[s.Lane] += s.InputTokens
		}
	}
	if !reflect.DeepEqual(lanes, map[string]int64{core.LaneSync: 20, core.LaneBatch: 40}) {
		t.Errorf("by lane: %v", lanes)
	}
	got, _ = st.UsageSums(ctx, core.UsageQuery{Project: "demo", Model: "swift-2", Since: since})
	for _, s := range got {
		if s.Operation == "b" && (s.Lane != "" || s.InputTokens != 60) {
			t.Errorf("not by lane: %+v", s)
		}
	}

	for _, q := range []core.UsageQuery{{Project: "demo", Since: since}, {Project: "demo", Model: "swift-2"}} {
		if _, err := st.UsageSums(ctx, q); !errors.Is(err, core.ErrInvalid) {
			t.Errorf("UsageSums(%+v) = %v, want invalid", q, err)
		}
	}
}

// insertNotice writes a notice row as it is, for reading back.
func insertNotice(t *testing.T, st *store.PG, n core.Notice) int64 {
	t.Helper()
	deliveries, err := json.Marshal(n.Deliveries)
	if err != nil {
		t.Fatal(err)
	}
	if n.Deliveries == nil {
		deliveries = []byte(`{}`)
	}
	data := []byte(n.Data)
	if len(data) == 0 {
		data = []byte(`{}`)
	}
	var next *time.Time
	if !n.NextAttemptAt.IsZero() {
		next = &n.NextAttemptAt
	}
	var id int64
	err = st.Pool().QueryRow(context.Background(), `INSERT INTO notices
		(project, type, subject, text, data, created_at, delivery, deliveries, next_attempt_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9) RETURNING id`,
		n.Project, n.Type, n.Subject, n.Text, data, n.CreatedAt, n.Delivery, deliveries, next).Scan(&id)
	if err != nil {
		t.Fatal(err)
	}
	return id
}

func TestListNotices(t *testing.T) {
	ctx := context.Background()
	st := testdb.Store(t)
	t0 := time.Date(2026, 11, 20, 9, 0, 0, 0, time.UTC)
	sent := t0.Add(time.Minute)
	moved := core.Notice{Project: "demo", Type: "family.moved", Subject: "family:swift", Text: "swift moved",
		Data: json.RawMessage(`{"family": "swift"}`), CreatedAt: t0, Delivery: "failed",
		Deliveries: map[string]core.NoticeDelivery{
			"ops":    {State: "sent", Attempts: 1, SentAt: sent},
			"alerts": {State: "failed", Attempts: 3, LastError: "answered 500"},
		}}
	moved.ID = insertNotice(t, st, moved)
	price := core.Notice{Project: "demo", Type: "price.changed", Subject: "model:swift-2", Text: "price changed",
		Data: json.RawMessage(`{}`), CreatedAt: t0.Add(time.Hour), Delivery: "pending",
		Deliveries: map[string]core.NoticeDelivery{"ops": {State: "pending"}}, NextAttemptAt: t0.Add(time.Hour)}
	price.ID = insertNotice(t, st, price)
	moved2 := core.Notice{Project: "demo", Type: "family.moved", Subject: "family:quill", Text: "quill moved",
		Data: json.RawMessage(`{}`), CreatedAt: t0.Add(2 * time.Hour), Delivery: "off"}
	moved2.ID = insertNotice(t, st, moved2)
	other := core.Notice{Project: "other", Type: "family.moved", Subject: "family:swift", Text: "theirs",
		CreatedAt: t0.Add(3 * time.Hour), Delivery: "off"}
	other.ID = insertNotice(t, st, other)

	list := func(q core.NoticeQuery) []int64 {
		t.Helper()
		ns, err := st.ListNotices(ctx, q)
		if err != nil {
			t.Fatal(err)
		}
		ids := []int64{}
		for _, n := range ns {
			if n.Project != q.Project {
				t.Errorf("ListNotices(%+v) gave a notice of project %s", q, n.Project)
			}
			ids = append(ids, n.ID)
		}
		return ids
	}
	for _, c := range []struct {
		name string
		q    core.NoticeQuery
		want []int64
	}{
		{"all", core.NoticeQuery{Project: "demo"}, []int64{moved2.ID, price.ID, moved.ID}},
		{"type", core.NoticeQuery{Project: "demo", Type: "family.moved"}, []int64{moved2.ID, moved.ID}},
		{"first page", core.NoticeQuery{Project: "demo", Limit: 2}, []int64{moved2.ID, price.ID}},
		{"next page", core.NoticeQuery{Project: "demo", Limit: 2, BeforeID: price.ID}, []int64{moved.ID}},
		{"since", core.NoticeQuery{Project: "demo", Since: t0.Add(time.Hour)}, []int64{moved2.ID, price.ID}},
		{"other project", core.NoticeQuery{Project: "other"}, []int64{other.ID}},
		{"no project", core.NoticeQuery{Project: "none"}, []int64{}},
	} {
		if got := list(c.q); !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s: ids %v, want %v", c.name, got, c.want)
		}
	}

	got, err := st.GetNotice(ctx, "demo", moved.ID)
	if err != nil {
		t.Fatal(err)
	}
	got.CreatedAt = got.CreatedAt.UTC()
	for ch, d := range got.Deliveries {
		d.SentAt = d.SentAt.UTC()
		got.Deliveries[ch] = d
	}
	if !reflect.DeepEqual(got, moved) {
		t.Errorf("GetNotice:\n got %+v\nwant %+v", got, moved)
	}
	pending, err := st.GetNotice(ctx, "demo", price.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !pending.NextAttemptAt.Equal(price.NextAttemptAt) || pending.Delivery != "pending" {
		t.Errorf("GetNotice: next attempt %v, delivery %q; want %v, pending", pending.NextAttemptAt, pending.Delivery, price.NextAttemptAt)
	}
	if _, err := st.GetNotice(ctx, "demo", other.ID); !errors.Is(err, core.ErrNotFound) || errors.Is(err, store.ErrNotBuilt) {
		t.Errorf("another project's notice: %v, want not found", err)
	}
	if _, err := st.GetNotice(ctx, "demo", 9999); !errors.Is(err, core.ErrNotFound) || errors.Is(err, store.ErrNotBuilt) {
		t.Errorf("a missing notice: %v, want not found", err)
	}
}

// A call served through a bridge bills its chat tokens; its units (OCR pages) are only the record, so UsageSums
// counts its tokens and never its units.
func TestUsageSumsLeaveOutBridgedUnits(t *testing.T) {
	ctx := context.Background()
	st := testdb.Store(t)
	since := time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)
	plain := usageRow("a", "fake-a", since.Add(time.Hour), 10, 4)
	plain.Usage.Units = 2
	bridged := usageRow("a", "fake-a", since.Add(2*time.Hour), 30, 6)
	bridged.Usage.Units, bridged.Usage.Facts = 5, map[string]string{core.FactBridge: "ocr/v1"}
	onlyBridged := usageRow("b", "fake-a", since.Add(time.Hour), 7, 3)
	onlyBridged.Usage.Units, onlyBridged.Usage.Facts = 3, map[string]string{core.FactBridge: "ocr/v1"}
	if _, err := st.InsertCalls(ctx, []core.CallRow{plain, bridged, onlyBridged}); err != nil {
		t.Fatal(err)
	}
	got, err := st.UsageSums(ctx, core.UsageQuery{Project: "demo", Model: "swift-2", Since: since})
	if err != nil {
		t.Fatal(err)
	}
	want := []core.UsageSum{
		{Operation: "a", Vendor: "fake-a", Model: "swift-2", Payer: core.PayerOperator, Calls: 2, InputTokens: 40,
			OutputTokens: 10, Units: 2, First: since.Add(time.Hour)},
		{Operation: "b", Vendor: "fake-a", Model: "swift-2", Payer: core.PayerOperator, Calls: 1, InputTokens: 7,
			OutputTokens: 3, First: since.Add(time.Hour)},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("UsageSums:\n got %+v\nwant %+v", got, want)
	}
}
