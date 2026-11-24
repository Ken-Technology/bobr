// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/api"
	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/fakevendor"
	"github.com/Ken-Technology/bobr/internal/modelcat"
	"github.com/Ken-Technology/bobr/internal/outbound"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
	"github.com/Ken-Technology/bobr/internal/store"
)

// noticeFallback is the server's store for the catalog service. While the store's AddNotice is not built yet, it
// writes the notice row itself, so Notify stores what the notice routes read.
type noticeFallback struct {
	core.Store
	pg func() *store.PG
}

func (s noticeFallback) AddNotice(ctx context.Context, n core.Notice) (core.Notice, error) {
	got, err := s.Store.AddNotice(ctx, n)
	if !errors.Is(err, store.ErrNotBuilt) {
		return got, err
	}
	return insertNoticeRow(ctx, s.pg(), n)
}

// insertNoticeRow writes n as it is and returns it with its id.
func insertNoticeRow(ctx context.Context, pg *store.PG, n core.Notice) (core.Notice, error) {
	data, deliveries := []byte(n.Data), []byte(`{}`)
	if len(data) == 0 {
		data = []byte(`{}`)
	}
	if len(n.Deliveries) > 0 {
		var err error
		if deliveries, err = json.Marshal(n.Deliveries); err != nil {
			return core.Notice{}, err
		}
	}
	var next *time.Time
	if !n.NextAttemptAt.IsZero() {
		next = &n.NextAttemptAt
	}
	err := pg.Pool().QueryRow(ctx, `INSERT INTO notices
		(project, type, subject, text, data, created_at, delivery, deliveries, next_attempt_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9) RETURNING id`,
		n.Project, n.Type, n.Subject, n.Text, data, n.CreatedAt, n.Delivery, deliveries, next).Scan(&n.ID)
	return n, err
}

// messageServer starts bobr with the catalog service wired, as the server will once wire.go builds it.
func messageServer(t *testing.T) *servertest.Server {
	t.Helper()
	var srv *servertest.Server
	srv = servertest.Start(t, func(p *api.Parts) {
		st := noticeFallback{Store: p.Store, pg: func() *store.PG { return srv.Store }}
		p.Catalog = modelcat.New(modelcat.Options{Store: st, Registry: p.Registry, Box: p.Box,
			Client: outbound.NewClient(false), Clock: p.Clock, Log: p.Log})
	})
	return srv
}

// swiftModel is a model on fake-a at the given price per million input and output tokens.
func swiftModel(input, output float64) string {
	return fmt.Sprintf(`{"types":["chat"],"capabilities":{"thinking_levels":["low","medium","high"]},`+
		`"price":{"input":%g,"output":%g},"route":[{"vendors":[{"vendor":"fake-a","vendor_model":"swift"}]}]}`, input, output)
}

func TestCatalogEstimateRoute(t *testing.T) {
	srv := messageServer(t)
	srv.RegisterSlice(t, fakevendor.Start(t), nil)
	srv.MustCLI(t, "set", "model", "swift-2", "--spec", swiftModel(2, 8), "--reason", "r")
	srv.MustCLI(t, "set", "model", "swift-3", "--spec", swiftModel(3, 12), "--reason", "r")
	srv.MustCLI(t, "op", "set", "support.reply", "--model", "swift-2", "--reason", "r")
	for i := range 20 {
		resp, body := srv.Do(t, "POST", "/v1/chat/completions", `{"messages":[{"role":"user","content":"hi"}]}`,
			core.HeaderOperation, "support.reply")
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("call %d: %d %s", i, resp.StatusCode, body)
		}
	}
	srv.Settle(t)

	var e core.Estimate
	out := srv.MustCLI(t, "catalog", "estimate", "--from", "swift-2", "--to", "swift-3", "--json")
	if err := json.Unmarshal([]byte(out), &e); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	if e.DeltaMonthlyUSD == nil || math.Abs(*e.DeltaMonthlyUSD-0.0192) > 1e-9 || e.DeltaPercent == nil || math.Abs(*e.DeltaPercent-50) > 1e-9 ||
		e.Calls != 20 || e.Days != 1 || e.Operations != 1 || e.TenantCalls != 0 || e.Basis != "20 calls over 1 day on 1 operation" ||
		e.From != "swift-2" || e.To != "swift-3" || e.Unknown != "" {
		t.Fatalf("estimate %s", out)
	}
	if strings.Contains(out, `"notes"`) {
		t.Errorf("an estimate with no notes holds notes: %s", out)
	}

	out = srv.MustCLI(t, "catalog", "estimate", "--from", "swift-2", "--to", "swift-3")
	want := "swift-2 -> swift-3: +$0.0192 a month (+50%)\nold $0.0384 a month, new $0.0576 a month\nbasis: 20 calls over 1 day on 1 operation\n"
	if out != want {
		t.Errorf("catalog estimate printed:\n%s\nwant:\n%s", out, want)
	}
	// The other way, and for a family no call ran on.
	if out := srv.MustCLI(t, "catalog", "estimate", "--from", "swift-3", "--to", "swift-2", "--family", "swift"); out != "swift-3 -> swift-2: monthly change unknown: no calls in 30 days\n" {
		t.Errorf("no calls printed %q", out)
	}

	resp, body := srv.Do(t, "GET", "/admin/v1/catalog/estimate?from=swift-2", "")
	wantError(t, resp, body, http.StatusBadRequest, "invalid", "from and to are required")
	resp, body = srv.Do(t, "GET", "/admin/v1/catalog/estimate?from=swift-2&to=swift-9", "")
	wantError(t, resp, body, http.StatusNotFound, "not_found", "model swift-9 does not exist")
}

// movedExample is the family.moved message of the example, and its text.
var movedExample = core.MoveMessage{
	MoveID: 1, Family: "swift", From: "swift-2", To: "swift-3", Identity: "acme/swift-3", Released: "2026-11-20", Trigger: "catalog",
	ServedBy: []core.VendorSince{{Vendor: "fake-a", Since: time.Date(2026, 11, 23, 14, 5, 0, 0, time.UTC)}},
	NotYet:   []string{"fake-b"},
	Prices:   []core.PriceLine{{Vendor: "fake-a", Old: core.Price{Input: 2, Output: 8}, New: core.Price{Input: 3, Output: 12}}},
	Predicted: core.Estimate{From: "swift-2", To: "swift-3", DeltaMonthlyUSD: new(0.0192), DeltaPercent: new(50.0),
		OldMonthlyUSD: 0.0384, NewMonthlyUSD: 0.0576, Calls: 20, Days: 1, Operations: 1, Basis: "20 calls over 1 day on 1 operation"},
	Moved:  []string{"support.reply"},
	Pinned: map[string]string{"support.pinned": "swift-2"},
}

const movedExampleText = `swift moved from swift-2 to swift-3 (acme/swift-3, released 2026-11-20).
Served by fake-a since 2026-11-23 14:05 UTC. fake-b does not serve it yet; it joins the route when it does.
Price per million tokens on fake-a: input $2 -> $3, output $8 -> $12.
Expected monthly change: +$0.0192 (+50%), from 20 calls over 1 day on 1 operation, assuming the same tokens per call.
Moved: support.reply. Pinned, not moved: support.pinned (swift-2).
Eval: support.reply has no test set.
Undo: bobr family revert swift --reason "<why>"`

type noticePage struct {
	Notices    []core.Notice `json:"notices"`
	NextCursor *string       `json:"next_cursor"`
}

func TestNoticeRoutes(t *testing.T) {
	srv := messageServer(t)
	ctx := context.Background()
	now := time.Now().UTC().Truncate(time.Second)
	price, err := srv.Parts.Catalog.Notify(ctx, core.Notice{Project: "demo", Type: "price.changed", Subject: "model:swift-2",
		Text: "swift-2 input price $2 -> $3", CreatedAt: now.Add(-2 * time.Hour)})
	if err != nil {
		t.Fatal(err)
	}
	data, _ := json.Marshal(movedExample)
	moved, err := srv.Parts.Catalog.Notify(ctx, core.Notice{Project: "demo", Type: "family.moved", Subject: "family:swift",
		Data: data, CreatedAt: now.Add(-time.Hour)})
	if err != nil {
		t.Fatal(err)
	}
	delivered, err := insertNoticeRow(ctx, srv.Store, core.Notice{Project: "demo", Type: "model.retiring", Subject: "model:swift-1",
		Text: "swift-1 retires on 2026-12-31.", CreatedAt: now, Delivery: "failed",
		Deliveries: map[string]core.NoticeDelivery{"ops": {State: "sent", Attempts: 1, SentAt: now}, "alerts": {State: "failed", Attempts: 3, LastError: "answered 500"}}})
	if err != nil {
		t.Fatal(err)
	}
	other, err := insertNoticeRow(ctx, srv.Store, core.Notice{Project: "other", Type: "family.moved", Subject: "family:swift",
		Text: "theirs", CreatedAt: now, Delivery: "off"})
	if err != nil {
		t.Fatal(err)
	}

	list := func(args ...string) noticePage {
		t.Helper()
		out := srv.MustCLI(t, append([]string{"notice", "list", "--json"}, args...)...)
		var p noticePage
		if err := json.Unmarshal([]byte(out), &p); err != nil || p.Notices == nil || p.NextCursor == nil {
			t.Fatalf("notice list %v: %v: %s", args, err, out)
		}
		return p
	}
	ids := func(p noticePage) string {
		var s []string
		for _, n := range p.Notices {
			s = append(s, strconv.FormatInt(n.ID, 10))
		}
		return strings.Join(s, ",") + " next " + *p.NextCursor
	}
	id := func(ns ...core.Notice) string {
		var s []string
		for _, n := range ns {
			s = append(s, strconv.FormatInt(n.ID, 10))
		}
		return strings.Join(s, ",")
	}
	for _, c := range []struct {
		args []string
		want string
	}{
		{nil, id(delivered, moved, price) + " next "},
		{[]string{"--type", "family.moved"}, id(moved) + " next "},
		{[]string{"--since", now.Add(-90 * time.Minute).Format(time.RFC3339)}, id(delivered, moved) + " next "},
		{[]string{"--limit", "2"}, id(delivered, moved) + " next " + id(moved)},
		{[]string{"--limit", "2", "--cursor", id(moved)}, id(price) + " next "},
		{[]string{"--type", "none.such"}, " next "},
	} {
		if got := ids(list(c.args...)); got != c.want {
			t.Errorf("notice list %v: %s, want %s", c.args, got, c.want)
		}
	}
	first := list().Notices[1]
	if first.Text != movedExampleText || first.Delivery != "off" || !first.CreatedAt.Equal(now.Add(-time.Hour)) {
		t.Errorf("listed family.moved notice %+v", first)
	}

	var got core.Notice
	out := srv.MustCLI(t, "notice", "show", id(moved), "--json")
	if err := json.Unmarshal([]byte(out), &got); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	if got.ID != moved.ID || got.Text != movedExampleText || got.Type != "family.moved" || got.Subject != "family:swift" {
		t.Errorf("notice show: %s", out)
	}
	var gotData core.MoveMessage
	if err := json.Unmarshal(got.Data, &gotData); err != nil || gotData.Family != "swift" || gotData.Identity != "acme/swift-3" {
		t.Errorf("notice show data %s: %v", got.Data, err)
	}

	if out := srv.MustCLI(t, "notice", "show", id(moved)); out != movedExampleText+"\n\ndelivery: off\n" {
		t.Errorf("notice show printed:\n%s", out)
	}
	want := "swift-1 retires on 2026-12-31.\n\ndelivery: failed\nalerts: failed, 3 attempts: answered 500\nops: sent, 1 attempt\n"
	if out := srv.MustCLI(t, "notice", "show", id(delivered)); out != want {
		t.Errorf("notice show printed:\n%s\nwant:\n%s", out, want)
	}
	out = srv.MustCLI(t, "notice", "list", "--limit", "1")
	if lines := strings.Split(out, "\n"); len(lines) != 4 || !strings.HasPrefix(lines[0], "ID") || !strings.Contains(lines[1], "model.retiring") ||
		lines[2] != "next: --cursor "+id(delivered) {
		t.Errorf("notice list printed:\n%s", out)
	}

	for _, c := range []struct{ path, msg string }{
		{"/admin/v1/notices?since=yesterday", "since must be an RFC 3339 time, like 2026-01-02T15:04:05Z"},
		{"/admin/v1/notices?limit=0", "limit must be a number from 1 to 500"},
		{"/admin/v1/notices?limit=501", "limit must be a number from 1 to 500"},
		{"/admin/v1/notices?cursor=x", "cursor is not valid"},
		{"/admin/v1/notices/0", "id must be a positive integer"},
		{"/admin/v1/notices/abc", "id must be a positive integer"},
	} {
		resp, body := srv.Do(t, "GET", c.path, "")
		wantError(t, resp, body, http.StatusBadRequest, "invalid", c.msg)
	}
	resp, body := srv.Do(t, "GET", "/admin/v1/notices/"+id(other), "")
	wantError(t, resp, body, http.StatusNotFound, "not_found", fmt.Sprintf("notice %d does not exist", other.ID))
	if _, _, code := srv.CLI(t, "notice", "show", id(other)); code == 0 {
		t.Error("notice show of another project's notice exited 0")
	}
}
