// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package modelcat

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/registry"
)

// manualStore is catStore with GetObject: each family of its snapshot at its version, each model at version 1.
type manualStore struct{ *catStore }

func (f manualStore) GetObject(_ context.Context, project string, kind core.Kind, name string) (*core.Object, error) {
	var spec any
	version, ok := int64(1), false
	switch kind {
	case core.KindFamily:
		spec, ok = f.snap.Families[name]
		version = f.snap.FamilyVersion[name]
	case core.KindModel:
		spec, ok = f.snap.Models[name]
	}
	if !ok || project != "demo" {
		return nil, core.Errorf(core.ErrNotFound, "%s %s does not exist", kind, name)
	}
	raw, err := json.Marshal(spec)
	if err != nil {
		return nil, err
	}
	return &core.Object{Project: project, Kind: kind, Name: name, Version: version, Spec: raw}, nil
}

// skipAndBuild is gates 10 to 40 and gate 60: the gates on main when this was written, without 50 and 70.
func skipAndBuild(order int) bool { return order <= 40 || order == gateFrom }

// manualSetup is family swift on swift-2, following follow, with members acme/swift-1 to acme/swift-3 and fake-a
// listing the ids given, on a service whose store answers GetObject. Only gates 10 to 40 and 60 run, and no pass
// or after-move hook.
func manualSetup(t *testing.T, follow string, listed ...string) (*Service, *catStore) {
	t.Helper()
	onlyGates(t, skipAndBuild)
	onlySteps(t)
	st := newCatStore()
	fam := st.snap.Families["swift"]
	fam.Follow = follow
	st.snap.Families["swift"] = fam
	st.models = []core.CatalogModel{
		{ID: "acme/swift-1", Lab: "acme", Name: "swift-1", Family: "acme/swift", ReleaseDate: "2026-01-15", Status: "ga"},
		{ID: "acme/swift-2", Lab: "acme", Name: "swift-2", Family: "acme/swift", ReleaseDate: "2026-06-01", Status: "ga"},
		swift3(),
	}
	for _, id := range listed {
		st.listings = append(st.listings, listing("fake-a", id, "acme/"+id))
	}
	log := slog.New(slog.DiscardHandler)
	ms := manualStore{st}
	s := New(Options{Store: ms, Registry: registry.New(ms, time.Minute, log), Client: &http.Client{}, Clock: fakeClock{now}, Log: log})
	s.Estimator = unknownEstimator{}
	return s, st
}

// manualPlanMove runs the planner once and fails unless it moved swift to swift-3.
func manualPlanMove(t *testing.T, s *Service, st *catStore) {
	t.Helper()
	rr := &RunResult{}
	if err := s.plan(context.Background(), "demo", rr, RunOptions{}); err != nil {
		t.Fatal(err)
	}
	if len(rr.Moves) != 1 || st.snap.Families["swift"].Current != "swift-3" {
		t.Fatalf("planner moves %+v, family %+v; want one move to swift-3", rr.Moves, st.snap.Families["swift"])
	}
}

// revertReq is the revert the tests ask for, as the admin key.
func revertReq(version int64) RevertRequest {
	return RevertRequest{Project: "demo", Family: "swift", Version: version, Reason: "test revert", Actor: "admin", ActorKind: "key",
		OnBehalfOf: "ticket-7"}
}

// manualReq is a manual move to to, as the admin key.
func manualReq(to string) MoveRequest {
	return MoveRequest{Project: "demo", Family: "swift", To: to, Reason: "back", Actor: "admin", ActorKind: "key"}
}

func manualNotices(st *catStore, typ string) []core.Notice {
	var out []core.Notice
	for _, n := range st.notices {
		if n.Type == typ {
			out = append(out, n)
		}
	}
	return out
}

func TestRevertMovesBack(t *testing.T) {
	s, st := manualSetup(t, "latest", "swift-3")
	manualPlanMove(t, s, st)
	moveID := st.moves[0].ID

	// A measure stored between the revert's first read of the move and its update is kept.
	measured := json.RawMessage(`{"calls":20}`)
	st.afterPut = func(in core.PutObject) {
		if in.Kind == core.KindFamily && in.Actor == "admin" {
			st.moves[0].Measured = measured
			st.moves[0].Evals = []core.CompareResult{{ID: "cmp-1", Operation: "support.reply", Done: true}}
		}
	}
	req := revertReq(st.snap.FamilyVersion["swift"])
	req.ExpectedMove = moveID // the move the caller saw is the last one
	res, err := s.Revert(context.Background(), req)
	if err != nil {
		t.Fatal(err)
	}
	if got := st.snap.Families["swift"].Current; got != "swift-2" {
		t.Fatalf("family swift is on %s, want swift-2", got)
	}
	if _, ok := st.snap.Models["swift-3"]; !ok {
		t.Error("the revert deleted model swift-3")
	}
	put := st.puts[len(st.puts)-1]
	if put.Kind != core.KindFamily || put.Actor != "admin" || put.ActorKind != "key" || put.Reason != "test revert" ||
		put.OnBehalfOf != "ticket-7" || put.DryRun || put.ExpectedVersion == nil || *put.ExpectedVersion != 4 {
		t.Errorf("family write %+v", put)
	}
	stored := st.moves[0]
	if stored.ID != moveID || stored.Status != "reverted" || string(stored.Measured) != string(measured) || len(stored.Evals) != 1 {
		t.Errorf("stored move %+v, want reverted with its measure and eval kept", stored)
	}
	if res.Move.ID != moveID || res.Move.Status != "reverted" || res.Change == nil || res.Change.Kind != core.KindFamily ||
		res.WouldHold == nil || len(res.WouldHold) != 0 {
		t.Errorf("answer %+v", res)
	}

	reverted := manualNotices(st, "family.reverted")
	if len(reverted) != 1 || res.Notice == nil || res.Notice.ID != reverted[0].ID || reverted[0].Subject != "family:swift" {
		t.Fatalf("family.reverted notices %+v, answer's %+v; want one", reverted, res.Notice)
	}
	var data map[string]any
	if err := json.Unmarshal(reverted[0].Data, &data); err != nil {
		t.Fatal(err)
	}
	want := map[string]any{"move_id": float64(moveID), "family": "swift", "from_model": "swift-3", "to_model": "swift-2",
		"identity": "acme/swift-3", "actor": "admin", "reason": "test revert"}
	if len(data) != len(want) {
		t.Errorf("notice data %v, want %v", data, want)
	}
	for k, v := range want {
		if data[k] != v {
			t.Errorf("notice data %s = %v, want %v", k, data[k], v)
		}
	}
	if !strings.HasPrefix(reverted[0].Text, "swift moved back from swift-3 to swift-2.\n") {
		t.Errorf("notice text %q", reverted[0].Text)
	}
}

// The family write of a revert has landed: a move row that can no longer be marked is only logged. The snapshot
// is refreshed, the notice sent and the answer has no error. The write carries the caller's role.
func TestRevertFinishesWhenTheMoveRowFails(t *testing.T) {
	s, st := manualSetup(t, "latest", "swift-3")
	manualPlanMove(t, s, st)
	st.afterPut = func(in core.PutObject) {
		if in.Kind == core.KindFamily && in.Actor == "admin" {
			st.moves = nil // the row is gone: UpdateMove answers not found
		}
	}
	req := revertReq(st.snap.FamilyVersion["swift"])
	req.ActorRole = core.RoleChange
	res, err := s.Revert(context.Background(), req)
	if err != nil {
		t.Fatalf("revert: %v, want no error once the family is written", err)
	}
	if got := st.snap.Families["swift"].Current; got != "swift-2" {
		t.Fatalf("family swift is on %s, want swift-2", got)
	}
	if put := st.puts[len(st.puts)-1]; put.Kind != core.KindFamily || put.ActorRole != core.RoleChange {
		t.Errorf("family write %+v, want role change", put)
	}
	if snap, err := s.registry.Snapshot("demo"); err != nil || snap.Families["swift"].Current != "swift-2" {
		t.Errorf("the registry's snapshot has swift on %s (%v), want swift-2: not refreshed", snap.Families["swift"].Current, err)
	}
	if res.Move.Status != "moved" {
		t.Errorf("answered move %+v, want the row as read: it was not marked", res.Move)
	}
	if reverted := manualNotices(st, "family.reverted"); len(reverted) != 1 || res.Notice == nil || res.Notice.ID != reverted[0].ID {
		t.Errorf("family.reverted notices %+v, answer's %+v; want one", reverted, res.Notice)
	}
}

// A person's move writes the family with the caller's role.
func TestMoveToCarriesTheRole(t *testing.T) {
	s, st := manualSetup(t, "off", "swift-3")
	req := manualReq("acme/swift-3")
	req.ActorRole = core.RoleChange
	if _, err := s.MoveTo(context.Background(), req); err != nil {
		t.Fatal(err)
	}
	if put := st.puts[len(st.puts)-1]; put.Kind != core.KindFamily || put.ActorRole != core.RoleChange {
		t.Errorf("family write %+v, want role change", put)
	}
}

func TestRevertRefuses(t *testing.T) {
	ctx := context.Background()

	s, st := manualSetup(t, "latest", "swift-3")
	_, err := s.Revert(ctx, revertReq(0))
	if !errors.Is(err, core.ErrConflict) || err.Error() != "family swift has no move to revert" {
		t.Errorf("no move: %v", err)
	}
	if len(st.puts) != 0 || len(st.notices) != 0 {
		t.Errorf("no move: wrote %+v, sent %+v", st.puts, st.notices)
	}

	refused := func(name string, s *Service, st *catStore, req RevertRequest, check func(error) bool, want string) {
		t.Helper()
		puts, notices := len(st.puts), len(st.notices)
		before := st.snap.Families["swift"]
		_, err := s.Revert(ctx, req)
		if !check(err) || (want != "" && err.Error() != want) {
			t.Errorf("%s: %v, want %q", name, err, want)
		}
		if len(st.puts) != puts || len(st.notices) != notices || st.snap.Families["swift"] != before || st.moves[0].Status != "moved" {
			t.Errorf("%s: wrote %+v, sent %+v, family %+v, move %+v", name, st.puts[puts:], st.notices[notices:],
				st.snap.Families["swift"], st.moves[0])
		}
	}
	isConflict := func(err error) bool { return errors.Is(err, core.ErrConflict) }

	// A version older than the stored one.
	s, st = manualSetup(t, "latest", "swift-3")
	manualPlanMove(t, s, st)
	refused("old version", s, st, revertReq(st.snap.FamilyVersion["swift"]-1),
		func(err error) bool { return errors.Is(err, core.ErrVersionConflict) }, "")

	// The caller saw another last move: a newer one landed since, or the one it saw is reverted already.
	stale := revertReq(0)
	stale.ExpectedMove = st.moves[0].ID + 1
	refused("stale expected move", s, st, stale, isConflict,
		fmt.Sprintf("family swift's last move to revert is move %d, not move %d; read its moves again", st.moves[0].ID, stale.ExpectedMove))

	// The model the move came from is gone.
	snap := *st.snap
	snap.Models = map[string]core.ModelSpec{"swift-3": st.snap.Models["swift-3"]}
	st.snap = &snap
	refused("from model gone", s, st, revertReq(0), isConflict, "model swift-2 no longer exists; write the family to change it")

	// A direct write of the family to another model since the move.
	s, st = manualSetup(t, "latest", "swift-3")
	manualPlanMove(t, s, st)
	direct, _ := json.Marshal(core.FamilySpec{CatalogFamily: "acme/swift", Current: "swift-2", Follow: "latest"})
	if _, _, err := st.Put(ctx, core.PutObject{Project: "demo", Kind: core.KindFamily, Name: "swift", Spec: direct, Reason: "r",
		Actor: "admin", ActorKind: "key"}); err != nil {
		t.Fatal(err)
	}
	refused("direct write", s, st, revertReq(0), isConflict,
		"family swift is on swift-2, not on swift-3 that move 1 set; write the family to change it")

	_, err = s.Revert(ctx, RevertRequest{Project: "demo", Family: "nope", Reason: "r", Actor: "admin", ActorKind: "key"})
	if !errors.Is(err, core.ErrNotFound) || err.Error() != "family nope does not exist" {
		t.Errorf("unknown family: %v", err)
	}
}

func TestRevertDryRun(t *testing.T) {
	s, st := manualSetup(t, "latest", "swift-3")
	manualPlanMove(t, s, st)
	notices := len(st.notices)
	req := revertReq(0)
	req.DryRun = true
	res, err := s.Revert(context.Background(), req)
	if err != nil {
		t.Fatal(err)
	}
	if st.snap.Families["swift"].Current != "swift-3" || st.moves[0].Status != "moved" || len(st.updates) != 0 || len(st.notices) != notices {
		t.Errorf("a dry run wrote: family %+v, move %+v, notices %+v", st.snap.Families["swift"], st.moves[0], st.notices[notices:])
	}
	if res.Notice != nil || res.Change == nil || !st.puts[len(st.puts)-1].DryRun || res.Move.Status != "moved" ||
		res.WouldHold == nil || len(res.WouldHold) != 0 {
		t.Errorf("dry run answer %+v", res)
	}
	raw, err := json.Marshal(res)
	if err != nil || !strings.Contains(string(raw), `"notice":null`) || !strings.Contains(string(raw), `"would_hold":[]`) {
		t.Errorf("dry run answer as JSON: %s %v", raw, err)
	}
}

func TestMoveToBuildsAndMoves(t *testing.T) {
	s, st := manualSetup(t, "off", "swift-3")
	res, err := s.MoveTo(context.Background(), manualReq("acme/swift-3"))
	if err != nil {
		t.Fatal(err)
	}
	spec, ok := st.snap.Models["swift-3"]
	if !ok || spec.Catalog != "acme/swift-3" || spec.Family != "swift" {
		t.Fatalf("model swift-3 %+v (built %v)", spec, ok)
	}
	if got := st.snap.Families["swift"].Current; got != "swift-3" {
		t.Fatalf("family swift is on %s, want swift-3", got)
	}
	put := st.puts[len(st.puts)-1]
	if put.Kind != core.KindFamily || put.Actor != "admin" || put.ActorKind != "key" || put.Reason != "back" ||
		put.ExpectedVersion == nil || *put.ExpectedVersion != 3 {
		t.Errorf("family write %+v", put)
	}
	if len(st.moves) != 1 || st.moves[0].Trigger != "person" || st.moves[0].ToModel != "swift-3" || st.moves[0].ToCatalog != "acme/swift-3" {
		t.Fatalf("moves %+v, want one with trigger person", st.moves)
	}
	moved := manualNotices(st, "family.moved")
	if len(moved) != 1 || moved[0].Subject != "family:swift" || res.Notice == nil || res.Notice.ID != moved[0].ID {
		t.Fatalf("family.moved notices %+v, answer's %+v; want one", moved, res.Notice)
	}
	var msg core.MoveMessage
	if err := json.Unmarshal(moved[0].Data, &msg); err != nil || msg.Trigger != "person" || msg.MoveID != st.moves[0].ID {
		t.Errorf("message %+v: %v", msg, err)
	}
	if res.Move.ID != st.moves[0].ID || res.Change == nil || res.WouldHold == nil || len(res.WouldHold) != 0 {
		t.Errorf("answer %+v", res)
	}
}

// TestMoveToWithoutNote: a person's move with no note stores none; the follow-latest note is only for a move
// bobr makes by itself.
func TestMoveToWithoutNote(t *testing.T) {
	s, st := manualSetup(t, "off", "swift-3")
	req := manualReq("acme/swift-3")
	req.Reason = ""
	if _, err := s.MoveTo(context.Background(), req); err != nil {
		t.Fatal(err)
	}
	if put := st.puts[len(st.puts)-1]; put.Kind != core.KindFamily || put.Reason != "" {
		t.Errorf("family write %+v, want no note", put)
	}
}

func TestMoveToReportsWouldHold(t *testing.T) {
	ctx := context.Background()
	s, st := manualSetup(t, "latest", "swift-1", "swift-3")
	manualPlanMove(t, s, st)
	if _, err := s.Revert(ctx, revertReq(0)); err != nil {
		t.Fatal(err)
	}
	res, err := s.MoveTo(ctx, manualReq("swift-3"))
	if err != nil {
		t.Fatal(err)
	}
	if st.snap.Families["swift"].Current != "swift-3" || res.Move.ToModel != "swift-3" {
		t.Errorf("family %+v, move %+v; want swift-3", st.snap.Families["swift"], res.Move)
	}
	if want := []string{"swift moved to acme/swift-3 before"}; !slices.Equal(res.WouldHold, want) {
		t.Errorf("would hold %q, want %q", res.WouldHold, want)
	}

	res, err = s.MoveTo(ctx, manualReq("acme/swift-1"))
	if err != nil {
		t.Fatal(err)
	}
	if st.snap.Families["swift"].Current != "swift-1" || res.Move.ToCatalog != "acme/swift-1" || res.Move.Trigger != "person" {
		t.Errorf("family %+v, move %+v; want swift-1", st.snap.Families["swift"], res.Move)
	}
	if want := []string{"acme/swift-1 was released before swift-3 (acme/swift-3)"}; !slices.Equal(res.WouldHold, want) {
		t.Errorf("would hold %q, want %q", res.WouldHold, want)
	}
}

func TestMoveToRefuses(t *testing.T) {
	s, st := manualSetup(t, "latest", "swift-3")
	st.models = append(st.models,
		core.CatalogModel{ID: "acme/swift-4", Lab: "acme", Name: "swift-4", Family: "acme/swift", ReleaseDate: "2026-12-01", Status: "preview"},
		core.CatalogModel{ID: "acme/quill-1", Lab: "acme", Name: "quill-1", Family: "acme/quill", ReleaseDate: "2026-05-01", Status: "ga"})
	plain := swift2()
	plain.Catalog = ""
	st.snap.Models["plain"] = plain
	quill := swift2()
	quill.Catalog = "acme/quill-1"
	st.snap.Models["quill-1"] = quill

	for _, c := range []struct {
		name, to string
		kind     error
		want     string
	}{
		{"no to", "", core.ErrInvalid, "to is required: a model name or a catalog identity"},
		{"unknown model", "nope", core.ErrInvalid, "model nope does not exist"},
		{"model without an identity", "plain", core.ErrInvalid, "model plain has no catalog identity; a family moves only to a member of acme/swift"},
		{"identity not in the catalog", "acme/nope", core.ErrInvalid, "acme/nope is not in the catalog"},
		{"identity outside the family", "acme/quill-1", core.ErrInvalid, "acme/quill-1 is not a member of acme/swift"},
		{"model outside the family", "quill-1", core.ErrInvalid, "acme/quill-1 is not a member of acme/swift"},
		{"current model", "swift-2", core.ErrConflict, "family swift is already on swift-2"},
		{"current identity", "acme/swift-2", core.ErrConflict, "family swift is already on swift-2"},
		{"preview (gate 10)", "acme/swift-4", core.ErrConflict, "acme/swift-4 is preview, not ga"},
	} {
		_, err := s.MoveTo(context.Background(), manualReq(c.to))
		if !errors.Is(err, c.kind) || err.Error() != c.want {
			t.Errorf("%s: %v, want %q", c.name, err, c.want)
		}
	}
	if _, err := s.MoveTo(context.Background(), MoveRequest{Project: "demo", Family: "nope", To: "swift-3", Reason: "r", Actor: "a",
		ActorKind: "key"}); !errors.Is(err, core.ErrNotFound) || err.Error() != "family nope does not exist" {
		t.Errorf("unknown family: %v", err)
	}

	// Gate 60: the name swift-3 is taken by a model with another identity.
	other := swift2()
	other.Catalog = ""
	st.snap.Models["swift-3"] = other
	_, err := s.MoveTo(context.Background(), manualReq("acme/swift-3"))
	if want := "model name swift-3 is taken by a model that is not acme/swift-3; family swift stays on swift-2"; !errors.Is(err, core.ErrConflict) ||
		err.Error() != want {
		t.Errorf("name taken: %v, want %q", err, want)
	}

	// Two models of one identity: the move would go to the first by name, not to the one named.
	mine := swift2()
	mine.Catalog = "acme/swift-3"
	st.snap.Models["a-swift-3"], st.snap.Models["my-swift-3"] = mine, mine
	_, err = s.MoveTo(context.Background(), manualReq("my-swift-3"))
	if want := "models a-swift-3 and my-swift-3 both have catalog identity acme/swift-3, and a move goes to a-swift-3, the first by name; " +
		"write the family to move it to my-swift-3"; !errors.Is(err, core.ErrConflict) || err.Error() != want {
		t.Errorf("two models of one identity: %v, want %q", err, want)
	}

	if len(st.puts) != 0 || len(st.moves) != 0 || len(st.notices) != 0 || len(st.reviews) != 0 || st.snap.Families["swift"].Current != "swift-2" {
		t.Errorf("a refused move wrote %+v, moves %+v, notices %+v, reviews %+v, family %+v", st.puts, st.moves, st.notices, st.reviews,
			st.snap.Families["swift"])
	}
}

func TestMoveToDryRun(t *testing.T) {
	// Model swift-3 is in the project already; no vendor lists it, so gate 30 would have held the move.
	s, st := manualSetup(t, "latest")
	built := swift2()
	built.Catalog = "acme/swift-3"
	st.snap.Models["swift-3"] = built
	req := manualReq("swift-3")
	req.DryRun = true
	res, err := s.MoveTo(context.Background(), req)
	if err != nil {
		t.Fatal(err)
	}
	if st.snap.Families["swift"].Current != "swift-2" || len(st.moves) != 0 || len(st.notices) != 0 || !st.puts[len(st.puts)-1].DryRun {
		t.Errorf("a dry run wrote: family %+v, moves %+v, notices %+v, puts %+v", st.snap.Families["swift"], st.moves, st.notices, st.puts)
	}
	if res.Notice != nil || res.Move.ID != 0 || res.Move.ToModel != "swift-3" || res.Change == nil ||
		!slices.Equal(res.WouldHold, []string{"no vendor in swift-2's route serves it"}) {
		t.Errorf("dry run answer %+v", res)
	}

	// No model for the identity yet: a dry run cannot show the move, and builds nothing.
	s, st = manualSetup(t, "latest", "swift-3")
	req = manualReq("acme/swift-3")
	req.DryRun = true
	_, err = s.MoveTo(context.Background(), req)
	if want := "a dry run cannot show a move to acme/swift-3 before its model is built; run it without --dry-run"; !errors.Is(err, core.ErrConflict) ||
		err.Error() != want {
		t.Errorf("no model yet: %v, want %q", err, want)
	}
	if _, ok := st.snap.Models["swift-3"]; ok || len(st.puts) != 0 {
		t.Errorf("a dry run built %+v", st.puts)
	}
}
