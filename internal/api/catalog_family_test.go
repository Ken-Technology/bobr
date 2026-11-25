// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api_test

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/api"
	"github.com/Ken-Technology/bobr/internal/config"
	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/fakevendor"
	"github.com/Ken-Technology/bobr/internal/modelcat"
	"github.com/Ken-Technology/bobr/internal/outbound"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
)

// halfEstimator answers every move as +$0.50 a month.
type halfEstimator struct{}

func (halfEstimator) Estimate(_ context.Context, q core.EstimateQuery) (core.Estimate, error) {
	delta := 0.5
	return core.Estimate{From: q.From, To: q.To, DeltaMonthlyUSD: &delta, Basis: "test"}, nil
}

// putFails is the catalog service's store in a test: its Put of a family the planner writes answers err when
// fail says so. The server's own writes do not go through it.
type putFails struct {
	core.Store
	fail func(in core.PutObject) error
}

func (p *putFails) Put(ctx context.Context, in core.PutObject) (*core.Object, *core.Change, error) {
	if in.Kind == core.KindFamily && p.fail != nil {
		if err := p.fail(in); err != nil {
			return nil, nil, err
		}
	}
	return p.Store.Put(ctx, in)
}

// mvServer is the acceptance setup of the move: demo-v2 synced from a file source, the slice on two fake vendors
// bound to demo-a (listed) and demo-b (not listed), model swift-2 on fake-a then fake-b, operation support.pinned
// naming swift-2, and the families given, each on swift-2.
type mvServer struct {
	*catalogServer
	a *fakevendor.Vendor
}

const swift2Spec = `{"catalog": "acme/swift-2", "types": ["chat"], "capabilities": {"thinking_levels": ["low", "medium", "high"]},
	"price": {"input": 2, "output": 8},
	"route": [{"vendors": [{"vendor": "fake-a", "vendor_model": "swift-2"}]}, {"vendors": [{"vendor": "fake-b", "vendor_model": "swift-2"}]}]}`

// startMove starts the setup. wrap, when set, gives the catalog service's store a Put that fails.
func startMove(t *testing.T, follow string, wrap func(in core.PutObject) error, families ...string) *mvServer {
	t.Helper()
	dir := t.TempDir()
	data, err := os.ReadFile(filepath.Join("..", "..", "testdata", "catalog", "demo-v2.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "demo.yaml"), data, 0o644); err != nil {
		t.Fatal(err)
	}
	clock := &catalogClock{t: time.Now().UTC()}
	tweak := func(p *api.Parts) {
		var st core.Store = p.Store
		if wrap != nil {
			st = &putFails{Store: p.Store, fail: wrap}
		}
		p.Catalog = modelcat.New(modelcat.Options{Store: st, Registry: p.Registry, Box: p.Box, Client: outbound.NewClient(false),
			Clock: clock, Log: p.Log, Config: config.Config{CatalogDir: dir}})
		p.Catalog.Estimator = halfEstimator{}
	}
	srv := &catalogServer{Server: servertest.Start(t, tweak), dir: dir, clock: clock}
	ctx := context.Background()
	srv.MustCLI(t, "set", "catalog_source", "demo", "--spec", `{"kind": "file", "location": "demo.yaml"}`, "--reason", "r")
	if rr, err := srv.Parts.Catalog.Run(ctx, "demo", "", modelcat.RunOptions{}); err != nil || rr.Run.Status != "ok" {
		t.Fatalf("demo run: %+v %v", rr.Run, err)
	}
	a, b := fakevendor.Start(t), fakevendor.Start(t)
	srv.RegisterSlice(t, a, b)
	srv.MustCLI(t, "set", "vendor", "fake-a", "--patch", `{"catalog": {"provider": "demo-a"}}`, "--reason", "r")
	srv.MustCLI(t, "set", "vendor", "fake-b", "--patch", `{"catalog": {"provider": "demo-b", "list": "off"}}`, "--reason", "r")
	srv.MustCLI(t, "set", "model", "swift-2", "--spec", swift2Spec, "--reason", "r")
	srv.MustCLI(t, "set", "operation", "support.pinned", "--spec", `{"group": "support", "type": "chat", "settings": {"model": "swift-2"}}`,
		"--reason", "r")
	if len(families) == 0 {
		families = []string{"swift"}
	}
	for _, f := range families {
		srv.MustCLI(t, "set", "family", f, "--spec", `{"catalog_family": "acme/swift", "current": "swift-2", "follow": "`+follow+`"}`,
			"--reason", "r")
	}
	return &mvServer{catalogServer: srv, a: a}
}

// vendorsRun runs the vendors source of project demo.
func (m *mvServer) vendorsRun(t *testing.T) modelcat.RunResult {
	t.Helper()
	rr, err := m.Parts.Catalog.Run(context.Background(), "vendors", "demo", modelcat.RunOptions{})
	if err != nil || rr.Run.Status != "ok" {
		t.Fatalf("vendors run: %+v %v", rr.Run, err)
	}
	return rr
}

func (m *mvServer) snapshot(t *testing.T) *core.Snapshot {
	t.Helper()
	snap, err := m.Store.LoadSnapshot(context.Background(), "demo")
	if err != nil {
		t.Fatal(err)
	}
	return snap
}

func (m *mvServer) notices(t *testing.T, typ string) []core.Notice {
	t.Helper()
	ns, err := m.Store.ListNotices(context.Background(), core.NoticeQuery{Project: "demo", Type: typ})
	if err != nil {
		t.Fatal(err)
	}
	return ns
}

func (m *mvServer) familyNotices(t *testing.T) []core.Notice {
	t.Helper()
	var out []core.Notice
	for _, n := range m.notices(t, "") {
		if strings.HasPrefix(n.Type, "family.") {
			out = append(out, n)
		}
	}
	return out
}

func (m *mvServer) changes(t *testing.T, kind core.Kind, name string) []core.Change {
	t.Helper()
	cs, err := m.Store.ListChanges(context.Background(), "demo", kind, name, 0, 50)
	if err != nil {
		t.Fatal(err)
	}
	return cs
}

func (m *mvServer) moves(t *testing.T, family string) []core.Move {
	t.Helper()
	resp, body := m.Do(t, "GET", "/admin/v1/families/"+family+"/moves", "")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("moves: %d %s", resp.StatusCode, body)
	}
	var out struct {
		Moves []core.Move `json:"moves"`
	}
	if err := json.Unmarshal(body, &out); err != nil || out.Moves == nil {
		t.Fatalf("moves %s: %v", body, err)
	}
	return out.Moves
}

func (m *mvServer) status(t *testing.T, family string) core.FamilyStatus {
	t.Helper()
	resp, body := m.Do(t, "GET", "/admin/v1/families/"+family+"/status", "")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status: %d %s", resp.StatusCode, body)
	}
	var st core.FamilyStatus
	if err := json.Unmarshal(body, &st); err != nil {
		t.Fatal(err)
	}
	return st
}

// openReview is the project's open review items of a kind, subject to reason.
func (m *mvServer) openReview(t *testing.T, kind string) map[string]string {
	t.Helper()
	rows, err := m.Store.Pool().Query(context.Background(), `SELECT subject, details->>'reason' FROM review_items
		WHERE project = 'demo' AND kind = $1 AND status = 'open'`, kind)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	out := map[string]string{}
	for rows.Next() {
		var subject, reason string
		if err := rows.Scan(&subject, &reason); err != nil {
			t.Fatal(err)
		}
		out[subject] = reason
	}
	return out
}

// Success criterion 1: no vendor of swift-2's route lists swift-3, so family swift waits, and says so once.
func TestFamilyWaits(t *testing.T) {
	m := startMove(t, "latest", nil)
	setList(m.a, "swift-1", "swift-2")
	m.vendorsRun(t)

	if got := m.snapshot(t).Families["swift"].Current; got != "swift-2" {
		t.Fatalf("family swift is on %s, want swift-2", got)
	}
	resp, body := m.Do(t, "GET", "/admin/v1/families/swift/status", "")
	if resp.StatusCode != http.StatusOK || !strings.Contains(string(body), `"skipped":[]`) {
		t.Fatalf("status: %d %s", resp.StatusCode, body)
	}
	st := m.status(t, "swift")
	want := core.FamilyWait{Model: "acme/swift-3", Reason: "no vendor in swift-2's route serves it"}
	if st.Waiting == nil || *st.Waiting != want || st.NewestServed != "acme/swift-2" || st.Current != "swift-2" || st.Follow != "latest" ||
		st.CatalogFamily != "acme/swift" || st.Name != "swift" {
		t.Fatalf("status %+v (waiting %+v)", st, st.Waiting)
	}
	waiting := m.notices(t, "family.waiting")
	if len(waiting) != 1 || waiting[0].Subject != "family:swift:acme/swift-3" {
		t.Fatalf("family.waiting notices %+v, want one", waiting)
	}
	var data map[string]string
	if err := json.Unmarshal(waiting[0].Data, &data); err != nil || data["family"] != "swift" || data["current"] != "swift-2" ||
		data["model"] != "acme/swift-3" || data["reason"] != want.Reason {
		t.Errorf("notice data %s", waiting[0].Data)
	}

	m.vendorsRun(t)
	if got := len(m.notices(t, "family.waiting")); got != 1 {
		t.Errorf("after a second run: %d family.waiting notices, want 1", got)
	}
	if moves := m.moves(t, "swift"); len(moves) != 0 {
		t.Errorf("moves %+v, want none", moves)
	}
}

// Success criterion 2: fake-a lists swift-3, so bobr builds model swift-3 and moves family swift to it.
func TestFamilyMoves(t *testing.T) {
	m := startMove(t, "latest", nil)
	setList(m.a, "swift-1", "swift-2")
	m.vendorsRun(t)
	setList(m.a, "swift-1", "swift-2", "swift-3")
	rr := m.vendorsRun(t)

	snap := m.snapshot(t)
	spec, ok := snap.Models["swift-3"]
	if !ok {
		t.Fatalf("no model swift-3; models %v", slices.Sorted(maps.Keys(snap.Models)))
	}
	if spec.Catalog != "acme/swift-3" || spec.Family != "swift" || len(spec.Route) != 1 || len(spec.Route[0].Vendors) != 1 ||
		spec.Route[0].Vendors[0].Vendor != "fake-a" || spec.Route[0].Vendors[0].VendorModel != "swift-3" {
		t.Fatalf("model swift-3 %+v", spec)
	}
	if lv := spec.Capabilities.ThinkingLevels; !slices.Equal(lv, []core.ThinkingLevel{core.ThinkingLow, core.ThinkingMedium, core.ThinkingHigh}) {
		t.Errorf("thinking levels %v", lv)
	}
	if p := spec.Price; p.Input != 3 || p.Output != 12 || p.Source != "catalog" || p.SourceURL != "https://example.com/acme/catalog" {
		t.Errorf("price %+v", p)
	}
	if cs := m.changes(t, core.KindModel, "swift-3"); len(cs) != 1 || cs[0].Actor != "catalog" || cs[0].ActorKind != "system" ||
		cs[0].Reason != "build acme/swift-3 for family swift: served by fake-a" {
		t.Errorf("model swift-3 changes %+v", cs)
	}
	if got := snap.Families["swift"].Current; got != "swift-3" {
		t.Fatalf("family swift is on %s, want swift-3", got)
	}
	fc := m.changes(t, core.KindFamily, "swift")
	if len(fc) != 2 || fc[0].Actor != "catalog" || fc[0].ActorKind != "system" ||
		!strings.HasPrefix(fc[0].Reason, "follow latest: acme/swift-3 served by fake-a since ") {
		t.Fatalf("family swift changes %+v", fc)
	}

	moves := m.moves(t, "swift")
	if len(moves) != 1 {
		t.Fatalf("moves %+v, want one", moves)
	}
	mv := moves[0]
	if mv.FromModel != "swift-2" || mv.ToModel != "swift-3" || mv.ToCatalog != "acme/swift-3" || mv.Trigger != "catalog" ||
		mv.Status != "moved" || mv.ChangeID != fc[0].ID || len(mv.Evals) != 0 {
		t.Errorf("move %+v", mv)
	}
	if !slices.EqualFunc(mv.TemplateRoute, snap.Models["swift-2"].Route, func(a, b core.Tier) bool {
		return len(a.Vendors) == 1 && len(b.Vendors) == 1 && a.Vendors[0].Vendor == b.Vendors[0].Vendor
	}) || len(mv.TemplateRoute) != 2 {
		t.Errorf("template route %+v", mv.TemplateRoute)
	}
	if d := mv.Predicted.DeltaMonthlyUSD; d == nil || *d != 0.5 || mv.Predicted.From != "swift-2" || mv.Predicted.To != "swift-3" {
		t.Errorf("predicted %+v", mv.Predicted)
	}
	if len(rr.Moves) != 1 || rr.Moves[0].ID != mv.ID {
		t.Errorf("run result moves %+v", rr.Moves)
	}

	moved := m.notices(t, "family.moved")
	if len(moved) != 1 || moved[0].Subject != "family:swift" {
		t.Fatalf("family.moved notices %+v, want one", moved)
	}
	if !slices.ContainsFunc(rr.Notices, func(n core.Notice) bool { return n.ID == moved[0].ID }) {
		t.Errorf("the run's notices %+v lack the family.moved one", rr.Notices)
	}
	var msg core.MoveMessage
	if err := json.Unmarshal(moved[0].Data, &msg); err != nil {
		t.Fatal(err)
	}
	if msg.MoveID != mv.ID || msg.Family != "swift" || msg.From != "swift-2" || msg.To != "swift-3" || msg.Identity != "acme/swift-3" ||
		msg.Released != "2026-11-20" || msg.Trigger != "catalog" {
		t.Errorf("message %+v", msg)
	}
	if len(msg.ServedBy) != 1 || msg.ServedBy[0].Vendor != "fake-a" || msg.ServedBy[0].Since.IsZero() || !slices.Equal(msg.NotYet, []string{"fake-b"}) {
		t.Errorf("served by %+v, not yet %v", msg.ServedBy, msg.NotYet)
	}
	if len(msg.Prices) != 1 {
		t.Fatalf("prices %+v, want one line", msg.Prices)
	}
	if pl := msg.Prices[0]; pl.Vendor != "fake-a" || pl.Old.Input != 2 || pl.Old.Output != 8 || pl.New.Input != 3 || pl.New.Output != 12 || pl.Unknown {
		t.Errorf("price line %+v", pl)
	}
	if len(msg.Pinned) != 1 || msg.Pinned["support.pinned"] != "swift-2" || msg.Moved == nil || len(msg.Moved) != 0 {
		t.Errorf("moved %v, pinned %v", msg.Moved, msg.Pinned)
	}
	if d := msg.Predicted.DeltaMonthlyUSD; d == nil || *d != 0.5 {
		t.Errorf("message predicted %+v", msg.Predicted)
	}

	// The family moved to acme/swift-3 before; it is on it now, so status skips nothing and waits on nothing.
	st := m.status(t, "swift")
	if st.Current != "swift-3" || st.Waiting != nil || st.NewestServed != "acme/swift-3" || len(st.Skipped) != 0 {
		t.Errorf("status after the move %+v", st)
	}
	// A second run finds nothing newer.
	m.vendorsRun(t)
	if n := len(m.moves(t, "swift")); n != 1 {
		t.Errorf("after a second run: %d moves, want 1", n)
	}
}

// A model of the project whose catalog is the candidate is used as it is.
func TestFamilyReusesPersonModel(t *testing.T) {
	m := startMove(t, "latest", nil)
	m.MustCLI(t, "set", "model", "my-swift-3", "--spec", `{"catalog": "acme/swift-3", "types": ["chat"], "price": {"input": 3, "output": 12},
		"route": [{"vendors": [{"vendor": "fake-a", "vendor_model": "swift-3"}]}]}`, "--reason", "r")
	setList(m.a, "swift-2", "swift-3")
	m.vendorsRun(t)

	snap := m.snapshot(t)
	if got := snap.Families["swift"].Current; got != "my-swift-3" {
		t.Fatalf("family swift is on %s, want my-swift-3", got)
	}
	if _, ok := snap.Models["swift-3"]; ok {
		t.Error("model swift-3 was written")
	}
	if cs := m.changes(t, core.KindModel, "my-swift-3"); len(cs) != 1 {
		t.Errorf("model my-swift-3 changed: %+v", cs)
	}
	if moves := m.moves(t, "swift"); len(moves) != 1 || moves[0].ToModel != "my-swift-3" || moves[0].ToCatalog != "acme/swift-3" {
		t.Errorf("moves %+v", moves)
	}
}

// A model named swift-3 with another identity holds the move.
func TestFamilyNameTaken(t *testing.T) {
	m := startMove(t, "latest", nil)
	m.MustCLI(t, "set", "model", "swift-3", "--spec", `{"types": ["chat"], "route": [{"vendors": [{"vendor": "fake-a", "vendor_model": "other"}]}]}`,
		"--reason", "r")
	setList(m.a, "swift-2", "swift-3")
	m.vendorsRun(t)

	if got := m.snapshot(t).Families["swift"].Current; got != "swift-2" {
		t.Fatalf("family swift is on %s, want swift-2", got)
	}
	want := map[string]string{"family:swift:acme/swift-3": "model name swift-3 is taken by a model that is not acme/swift-3"}
	if got := m.openReview(t, "hold"); len(got) != 1 || got["family:swift:acme/swift-3"] != want["family:swift:acme/swift-3"] {
		t.Fatalf("open hold items %v, want %v", got, want)
	}
	if held := m.notices(t, "family.held"); len(held) != 1 || held[0].Subject != "family:swift:acme/swift-3" {
		t.Fatalf("family.held notices %+v, want one", held)
	}
	if moves := m.moves(t, "swift"); len(moves) != 0 {
		t.Errorf("moves %+v", moves)
	}
	st := m.status(t, "swift")
	if st.Waiting != nil {
		t.Errorf("status waits on %+v; a build hold is not a selection gate", st.Waiting)
	}

	m.vendorsRun(t)
	if held := m.notices(t, "family.held"); len(held) != 1 {
		t.Errorf("after a second run: %d family.held notices, want 1", len(held))
	}
}

func TestFamilyFollowOff(t *testing.T) {
	m := startMove(t, "off", nil)
	setList(m.a, "swift-2", "swift-3")
	m.vendorsRun(t)
	snap := m.snapshot(t)
	if got := snap.Families["swift"].Current; got != "swift-2" {
		t.Fatalf("family swift is on %s, want swift-2", got)
	}
	if _, ok := snap.Models["swift-3"]; ok {
		t.Error("model swift-3 was written")
	}
	if ns := m.familyNotices(t); len(ns) != 0 {
		t.Errorf("notices %+v, want none", ns)
	}
	if st := m.status(t, "swift"); st.Follow != "off" {
		t.Errorf("status follow %q, want off", st.Follow)
	}
}

func TestFamilyVersionConflictSkips(t *testing.T) {
	conflict := func(core.PutObject) error {
		return core.Errorf(core.ErrVersionConflict, "family swift is at version 2; the write expected version 1")
	}
	m := startMove(t, "latest", conflict)
	setList(m.a, "swift-2", "swift-3")
	rr := m.vendorsRun(t)
	if rr.Run.Status != "ok" || len(rr.Moves) != 0 {
		t.Fatalf("run %+v, moves %+v", rr.Run, rr.Moves)
	}
	snap := m.snapshot(t)
	if got := snap.Families["swift"].Current; got != "swift-2" {
		t.Fatalf("family swift is on %s, want swift-2", got)
	}
	if _, ok := snap.Models["swift-3"]; !ok {
		t.Error("model swift-3 was not built: the planner never reached the move")
	}
	if moves := m.moves(t, "swift"); len(moves) != 0 {
		t.Errorf("moves %+v", moves)
	}
	if ns := m.notices(t, "family.moved"); len(ns) != 0 {
		t.Errorf("family.moved notices %+v", ns)
	}
}

func TestFamilyErrorOnOneOthersGoOn(t *testing.T) {
	failA := func(in core.PutObject) error {
		if in.Name == "a" {
			return errors.New("the store is having a bad day")
		}
		return nil
	}
	m := startMove(t, "latest", failA, "a", "b")
	setList(m.a, "swift-2", "swift-3")
	m.vendorsRun(t)
	snap := m.snapshot(t)
	if got := snap.Families["a"].Current; got != "swift-2" {
		t.Errorf("family a is on %s, want swift-2", got)
	}
	if got := snap.Families["b"].Current; got != "swift-3" {
		t.Errorf("family b is on %s, want swift-3", got)
	}
	if moves := m.moves(t, "b"); len(moves) != 1 {
		t.Errorf("family b moves %+v, want one", moves)
	}
}

func TestFamilyStatusRoute(t *testing.T) {
	m := startMove(t, "latest", nil)
	resp, body := m.Do(t, "GET", "/admin/v1/families/quill/status", "")
	wantError(t, resp, body, http.StatusNotFound, "not_found", "family quill does not exist")

	setList(m.a, "swift-2")
	m.vendorsRun(t)
	for _, c := range []struct{ cmd, path string }{
		{"status", "/admin/v1/families/swift/status"},
		{"moves", "/admin/v1/families/swift/moves"},
	} {
		_, routeBody := m.Do(t, "GET", c.path, "")
		var fromRoute, fromCLI any
		if err := json.Unmarshal(routeBody, &fromRoute); err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal([]byte(m.MustCLI(t, "family", c.cmd, "swift", "--json")), &fromCLI); err != nil {
			t.Fatal(err)
		}
		if a, b := mustJSON(t, fromRoute), mustJSON(t, fromCLI); a != b {
			t.Errorf("bobr family %s swift --json = %s, route %s", c.cmd, b, a)
		}
	}
	out := m.MustCLI(t, "family", "status", "swift")
	for _, want := range []string{"family swift: current swift-2, follow latest, catalog family acme/swift", "newest served: acme/swift-2",
		"waiting: acme/swift-3: no vendor in swift-2's route serves it", "skipped: none"} {
		if !strings.Contains(out, want) {
			t.Errorf("bobr family status printed:\n%s\nwant a line %q", out, want)
		}
	}
	if out := m.MustCLI(t, "family", "moves", "swift"); !strings.Contains(out, "ID  WHEN  FROM  TO  TRIGGER  STATUS  MONTHLY CHANGE") {
		t.Errorf("bobr family moves printed:\n%s", out)
	}

	setList(m.a, "swift-2", "swift-3")
	m.vendorsRun(t)
	if out := m.MustCLI(t, "family", "moves", "swift"); !strings.Contains(out, "swift-2  swift-3  catalog  moved   +$0.50") {
		t.Errorf("bobr family moves printed:\n%s", out)
	}
	if out := m.MustCLI(t, "family", "status", "swift"); !strings.Contains(out, "waiting: nothing") {
		t.Errorf("bobr family status printed:\n%s", out)
	}
}

func mustJSON(t *testing.T, v any) string {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}
