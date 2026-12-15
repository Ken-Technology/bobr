// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package server_test

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/api"
	"github.com/Ken-Technology/bobr/internal/catalog"
	"github.com/Ken-Technology/bobr/internal/config"
	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/fakevendor"
	"github.com/Ken-Technology/bobr/internal/modelcat"
	"github.com/Ken-Technology/bobr/internal/outbound"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
)

// manualClock is the catalog's clock in these tests: it moves only when manualSync moves it.
type manualClock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *manualClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

// manualServer is the server of these tests, its catalog's clock and folder, and fake vendor fake-a.
type manualServer struct {
	*servertest.Server
	clock *manualClock
	dir   string
	a     *fakevendor.Vendor
}

// catalog writes a demo catalog file as the file source's and runs that source.
func (m *manualServer) catalog(t *testing.T, file string) {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("..", "..", "testdata", "catalog", file))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(m.dir, "demo.yaml"), data, 0o644); err != nil {
		t.Fatal(err)
	}
	if rr, err := m.Parts.Catalog.Run(context.Background(), "demo", "", modelcat.RunOptions{}); err != nil || rr.Run.Status != "ok" {
		t.Fatalf("%s run: %+v %v", file, rr.Run, err)
	}
}

// sync runs bobr catalog sync --source vendors a minute after the last run, so the once-a-minute limit lets it.
func (m *manualServer) sync(t *testing.T) {
	t.Helper()
	m.clock.mu.Lock()
	m.clock.t = m.clock.t.Add(time.Minute)
	m.clock.mu.Unlock()
	m.MustCLI(t, "catalog", "sync", "--source", "vendors")
}

// manualSwift2 is model swift-2: acme/swift-2 on fake-a, then fake-b.
const manualSwift2 = `{"catalog": "acme/swift-2", "types": ["chat"], "capabilities": {"thinking_levels": ["low", "medium", "high"]},
	"price": {"input": 2, "output": 8},
	"route": [{"vendors": [{"vendor": "fake-a", "vendor_model": "swift-2"}]}, {"vendors": [{"vendor": "fake-b", "vendor_model": "swift-2"}]}]}`

// manualStart is the workstream's acceptance setup up to the planner's move: demo-v2 synced from a file source,
// the slice on two fake vendors bound to demo-a (listing swift-1 to swift-3) and demo-b (not listed), model swift-2,
// family swift following latest and family locked-swift (follow off, locked), both on swift-2; then a vendors
// sync, which moves swift to swift-3.
func manualStart(t *testing.T) *manualServer {
	t.Helper()
	m := &manualServer{clock: &manualClock{t: time.Now().UTC()}, dir: t.TempDir()}
	srv := servertest.Start(t, func(p *api.Parts) {
		p.Catalog = modelcat.New(modelcat.Options{Store: p.Store, Registry: p.Registry, Box: p.Box, Client: outbound.NewClient(false),
			Clock: m.clock, Log: p.Log, Config: config.Config{CatalogDir: m.dir}})
	})
	m.Server = srv
	srv.MustCLI(t, "set", "catalog_source", "demo", "--spec", `{"kind": "file", "location": "demo.yaml"}`, "--reason", "r")
	m.catalog(t, "demo-v2.yaml")
	a, b := fakevendor.Start(t), fakevendor.Start(t)
	m.a = a
	srv.RegisterSlice(t, a, b)
	a.SetModels(fakevendor.Model{ID: "swift-1"}, fakevendor.Model{ID: "swift-2"}, fakevendor.Model{ID: "swift-3"})
	srv.MustCLI(t, "set", "vendor", "fake-a", "--patch", `{"catalog": {"provider": "demo-a"}}`, "--reason", "r")
	srv.MustCLI(t, "set", "vendor", "fake-b", "--patch", `{"catalog": {"provider": "demo-b", "list": "off"}}`, "--reason", "r")
	srv.MustCLI(t, "set", "model", "swift-2", "--spec", manualSwift2, "--reason", "r")
	srv.MustCLI(t, "set", "family", "swift", "--spec", `{"catalog_family": "acme/swift", "current": "swift-2", "follow": "latest"}`,
		"--reason", "r")
	srv.MustCLI(t, "set", "family", "locked-swift", "--spec", `{"catalog_family": "acme/swift", "current": "swift-2", "locked": true}`,
		"--reason", "r")
	m.sync(t)
	if got := manualCurrent(t, m, "swift"); got != "swift-3" {
		t.Fatalf("after the vendors sync family swift is on %s, want swift-3", got)
	}
	return m
}

func manualCurrent(t *testing.T, srv *manualServer, family string) string {
	t.Helper()
	snap, err := srv.Store.LoadSnapshot(context.Background(), "demo")
	if err != nil {
		t.Fatal(err)
	}
	return snap.Families[family].Current
}

func manualNoticeCount(t *testing.T, srv *manualServer, typ string) int {
	t.Helper()
	ns, err := srv.Store.ListNotices(context.Background(), core.NoticeQuery{Project: "demo", Type: typ})
	if err != nil {
		t.Fatal(err)
	}
	return len(ns)
}

func manualChanges(t *testing.T, srv *manualServer, family string) []core.Change {
	t.Helper()
	cs, err := srv.Store.ListChanges(context.Background(), "demo", core.KindFamily, family, 0, 50)
	if err != nil {
		t.Fatal(err)
	}
	return cs
}

func manualMoves(t *testing.T, srv *manualServer, family string) []core.Move {
	t.Helper()
	moves, err := srv.Store.ListMoves(context.Background(), "demo", family)
	if err != nil {
		t.Fatal(err)
	}
	return moves
}

// manualKey creates a key of the role and returns it.
func manualKey(t *testing.T, srv *manualServer, name string, role core.Role4Key) string {
	t.Helper()
	var created struct {
		Key string `json:"key"`
	}
	if err := json.Unmarshal([]byte(srv.MustCLI(t, "key", "create", name, "--role", string(role), "--json")), &created); err != nil ||
		created.Key == "" {
		t.Fatalf("key create %s: %v", name, err)
	}
	return created.Key
}

// TestFamilyRevertAndMoveBack is the workstream's acceptance step 9.
func TestFamilyRevertAndMoveBack(t *testing.T) {
	srv := manualStart(t)
	moved := manualMoves(t, srv, "swift")
	if len(moved) != 1 {
		t.Fatalf("moves %+v, want the planner's one", moved)
	}

	out := srv.MustCLI(t, "family", "revert", "swift", "--reason", "test revert")
	if want := "swift moved back from swift-3 to swift-2 (move " + strconv.FormatInt(moved[0].ID, 10) + " reverted).\n"; out != want {
		t.Errorf("revert printed %q, want %q", out, want)
	}
	if got := manualCurrent(t, srv, "swift"); got != "swift-2" {
		t.Fatalf("after the revert family swift is on %s, want swift-2", got)
	}
	if n := manualNoticeCount(t, srv, "family.reverted"); n != 1 {
		t.Errorf("%d family.reverted notices, want 1", n)
	}
	if mv := manualMoves(t, srv, "swift")[0]; mv.Status != "reverted" {
		t.Errorf("move %+v, want reverted", mv)
	}
	revertChange := manualChanges(t, srv, "swift")[0]

	// demo-v3 adds acme/swift-4, which has no tools, and fake-a lists it. swift-2 was added by hand and declares no
	// tools, but the catalog says acme/swift-2 has them on fake-a: the planner holds swift-4 and stays on swift-2.
	srv.catalog(t, "demo-v3.yaml")
	srv.a.SetModels(fakevendor.Model{ID: "swift-1"}, fakevendor.Model{ID: "swift-2"}, fakevendor.Model{ID: "swift-3"},
		fakevendor.Model{ID: "swift-4"})
	srv.sync(t)
	if got := manualCurrent(t, srv, "swift"); got != "swift-2" {
		t.Fatalf("after a second vendors sync family swift is on %s, want swift-2", got)
	}
	var st core.FamilyStatus
	if err := json.Unmarshal([]byte(srv.MustCLI(t, "family", "status", "swift", "--json")), &st); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(st.Skipped, []string{"acme/swift-3"}) {
		t.Errorf("status skipped %q, want [acme/swift-3]", st.Skipped)
	}
	if want := (core.FamilyWait{Model: "acme/swift-4", Reason: "acme/swift-4 lacks tools, which swift-2 has"}); st.Waiting == nil ||
		*st.Waiting != want {
		t.Errorf("status waiting %+v, want %+v", st.Waiting, want)
	}
	if holds := manualHolds(t, srv); len(holds) != 1 || holds[0].Subject != "family:swift:acme/swift-4" || holds[0].Status != "open" {
		t.Errorf("hold items %+v, want one open on acme/swift-4", holds)
	}

	out = srv.MustCLI(t, "family", "move", "swift", "--to", "swift-3", "--reason", "back")
	moves := manualMoves(t, srv, "swift")
	if len(moves) != 2 {
		t.Fatalf("moves %+v, want two", moves)
	}
	want := "swift moved from swift-2 to swift-3 (acme/swift-3), move " + strconv.FormatInt(moves[0].ID, 10) + ".\n" +
		"The catalog would have held it:\n  swift moved to acme/swift-3 before\n"
	if out != want {
		t.Errorf("move printed %q, want %q", out, want)
	}
	if got := manualCurrent(t, srv, "swift"); got != "swift-3" {
		t.Fatalf("after the move family swift is on %s, want swift-3", got)
	}
	if n := manualNoticeCount(t, srv, "family.moved"); n != 2 {
		t.Errorf("%d family.moved notices, want 2: the planner's and the person's", n)
	}
	ch := manualChanges(t, srv, "swift")[0]
	admin := manualChanges(t, srv, "swift")[len(manualChanges(t, srv, "swift"))-1] // the admin key's set family
	if ch.Actor != admin.Actor || ch.ActorKind != "key" || ch.Reason != "back" || moves[0].ChangeID != ch.ID || moves[0].Trigger != "person" {
		t.Errorf("move change %+v, move %+v; want the admin key %s as actor and trigger person", ch, moves[0], admin.Actor)
	}
	if revertChange.Actor != admin.Actor || revertChange.ActorKind != "key" || revertChange.Reason != "test revert" {
		t.Errorf("revert change %+v, want the admin key %s", revertChange, admin.Actor)
	}

	// A move to the identity the planner held ends the hold: its item closes.
	srv.MustCLI(t, "family", "move", "swift", "--to", "acme/swift-4", "--reason", "no tool calls")
	if got := manualCurrent(t, srv, "swift"); got != "swift-4" {
		t.Fatalf("after the move to acme/swift-4 family swift is on %s, want swift-4", got)
	}
	if holds := manualHolds(t, srv); len(holds) != 1 || holds[0].Status != "closed" || holds[0].ResolvedBy != "catalog" ||
		holds[0].Reason != "family swift moved to acme/swift-4" {
		t.Errorf("hold items %+v, want the one on acme/swift-4 closed by catalog", holds)
	}
}

// manualHolds lists project demo's hold items of any status, newest first.
func manualHolds(t *testing.T, srv *manualServer) []core.ReviewItem {
	t.Helper()
	items, err := srv.Store.ListReview(context.Background(), core.ReviewQuery{Project: "demo", Status: "all", Kind: "hold"})
	if err != nil {
		t.Fatal(err)
	}
	return items
}

func TestFamilyMoveRoles(t *testing.T) {
	srv := manualStart(t)
	changer := manualKey(t, srv, "mover", core.RoleChange)
	reader := manualKey(t, srv, "reader", core.RoleRead)
	post := func(key, path, body string, header ...string) (*http.Response, []byte) {
		t.Helper()
		return srv.Do(t, "POST", path, body, append([]string{"Authorization", "Bearer " + key, core.HeaderReason, "test", core.HeaderOnBehalf, "OPS-1"}, header...)...)
	}
	const lockedMsg = "this change to family locked-swift needs the admin role"

	resp, body := post(changer, "/admin/v1/families/locked-swift/move", `{"to": "swift-3"}`)
	wantAdminError(t, resp, body, http.StatusForbidden, "forbidden", lockedMsg)
	resp, body = post(changer, "/admin/v1/families/locked-swift/revert", "")
	wantAdminError(t, resp, body, http.StatusForbidden, "forbidden", lockedMsg)
	srv.Env["BOBR_KEY"] = changer
	out, errOut, code := srv.CLI(t, "family", "move", "locked-swift", "--to", "swift-2", "--reason", "test", "--on-behalf-of", "OPS-1")
	srv.Env["BOBR_KEY"] = srv.AdminKey
	if code == 0 || !strings.Contains(errOut, lockedMsg) {
		t.Errorf("change key CLI move of locked-swift: exit %d, stdout %q, stderr %q; want the 403", code, out, errOut)
	}

	resp, body = post(srv.AdminKey, "/admin/v1/families/locked-swift/move", `{"to": "swift-3"}`)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("admin move of locked-swift: %d %s", resp.StatusCode, body)
	}
	var res modelcat.MoveResult
	if err := json.Unmarshal(body, &res); err != nil || res.Move.ToModel != "swift-3" || res.Move.Trigger != "person" || res.Change == nil ||
		res.Notice == nil || res.Notice.Type != "family.moved" || res.WouldHold == nil {
		t.Fatalf("admin move answer %s: %v", body, err)
	}
	resp, body = post(srv.AdminKey, "/admin/v1/families/locked-swift/revert", "")
	if resp.StatusCode != http.StatusOK || !strings.Contains(string(body), `"would_hold":[]`) {
		t.Fatalf("admin revert of locked-swift: %d %s", resp.StatusCode, body)
	}
	if got := manualCurrent(t, srv, "locked-swift"); got != "swift-2" {
		t.Errorf("after the admin revert locked-swift is on %s, want swift-2", got)
	}

	// An unlocked family: a change key moves and reverts it; a read key may not.
	resp, body = post(reader, "/admin/v1/families/swift/revert", "")
	wantAdminError(t, resp, body, http.StatusForbidden, "forbidden", "")
	resp, body = post(changer, "/admin/v1/families/swift/revert", "")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("change key revert of swift: %d %s", resp.StatusCode, body)
	}
	resp, body = post(changer, "/admin/v1/families/swift/move", `{"to": "acme/swift-3"}`)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("change key move of swift: %d %s", resp.StatusCode, body)
	}
	if ch := manualChanges(t, srv, "swift")[0]; ch.Actor != "mover" || ch.ActorKind != "key" || ch.Reason != "test" {
		t.Errorf("change key move's change %+v, want actor mover", ch)
	}

	// A revert with no note is checked like any other: a dry run answers what it would do.
	if resp, body = srv.Do(t, "POST", "/admin/v1/families/swift/revert?dry_run=true", ""); resp.StatusCode != http.StatusOK {
		t.Errorf("a family revert dry run with no note: %d %s, want 200", resp.StatusCode, body)
	}
	resp, body = post(srv.AdminKey, "/admin/v1/families/swift/move", `{}`)
	wantAdminError(t, resp, body, http.StatusBadRequest, "invalid", "to is required: a model name or a catalog identity")
	resp, body = post(srv.AdminKey, "/admin/v1/families/swift/move", `{"to": "swift-2", "when": "now"}`)
	wantAdminError(t, resp, body, http.StatusBadRequest, "invalid", "")
	resp, body = post(srv.AdminKey, "/admin/v1/families/nope/move", `{"to": "swift-2"}`)
	wantAdminError(t, resp, body, http.StatusNotFound, "not_found", "family nope does not exist")
	resp, body = post(srv.AdminKey, "/admin/v1/families/nope/revert", "")
	wantAdminError(t, resp, body, http.StatusNotFound, "not_found", "family nope does not exist")
	resp, body = post(srv.AdminKey, "/admin/v1/families/swift/move", `{"to": "swift-3"}`)
	wantAdminError(t, resp, body, http.StatusConflict, "conflict", "family swift is already on swift-3")
}

func TestFamilyMoveCommands(t *testing.T) {
	for _, path := range []string{"family move", "family revert"} {
		i := slices.IndexFunc(catalog.All(), func(c catalog.Command) bool { return strings.Join(c.Path, " ") == path })
		if i < 0 {
			t.Fatalf("no command %q", path)
		}
		if c := catalog.All()[i]; !strings.Contains(c.Summary, "Ask a person before") || !c.Write || c.CLIOnly {
			t.Errorf("bobr %s: summary %q, write %v, CLI only %v", path, c.Summary, c.Write, c.CLIOnly)
		}
	}

	srv := manualStart(t)
	srv.MustCLI(t, "family", "revert", "swift", "--reason", "r")
	changes, moves := len(manualChanges(t, srv, "swift")), len(manualMoves(t, srv, "swift"))
	out := srv.MustCLI(t, "family", "move", "swift", "--to", "swift-3", "--reason", "r", "--dry-run")
	if want := "Dry run: swift would move to swift-3.\nThe catalog would have held it:\n  swift moved to acme/swift-3 before\n"; out != want {
		t.Errorf("dry run printed %q, want %q", out, want)
	}
	if manualCurrent(t, srv, "swift") != "swift-2" || len(manualChanges(t, srv, "swift")) != changes || len(manualMoves(t, srv, "swift")) != moves {
		t.Errorf("a dry run changed the family")
	}

	// Over MCP, a move writes the change row the CLI's move writes.
	srv.MustCLI(t, "family", "move", "swift", "--to", "swift-3", "--reason", "back", "--on-behalf-of", "ticket-7")
	viaCLI := manualChanges(t, srv, "swift")[0]
	srv.MustCLI(t, "family", "revert", "swift", "--reason", "r")
	manualMCPTool(t, srv, "family_move", map[string]any{"name": "swift", "to": "swift-3", "reason": "back", "on-behalf-of": "ticket-7"})
	viaMCP := manualChanges(t, srv, "swift")[0]
	if viaMCP.ID == viaCLI.ID || viaMCP.Actor != viaCLI.Actor || viaMCP.ActorKind != viaCLI.ActorKind || viaMCP.Reason != viaCLI.Reason ||
		viaMCP.OnBehalfOf != viaCLI.OnBehalfOf || string(viaMCP.After) != string(viaCLI.After) {
		t.Errorf("the MCP change row differs from the CLI's:\n cli %+v\n mcp %+v", viaCLI, viaMCP)
	}
	if got := manualCurrent(t, srv, "swift"); got != "swift-3" {
		t.Errorf("after the MCP move family swift is on %s, want swift-3", got)
	}
}

// manualMCPTool calls one MCP tool with the admin key and fails the test unless it answers a result that is not an error.
func manualMCPTool(t *testing.T, srv *manualServer, name string, args map[string]any) {
	t.Helper()
	const version = "2026-07-28"
	raw, err := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": 1, "method": "tools/call", "params": map[string]any{
		"name": name, "arguments": args,
		"_meta": map[string]any{"io.modelcontextprotocol/protocolVersion": version, "io.modelcontextprotocol/clientCapabilities": map[string]any{}},
	}})
	if err != nil {
		t.Fatal(err)
	}
	resp, body := srv.Do(t, "POST", "/mcp", string(raw), "Accept", "application/json, text/event-stream", "MCP-Protocol-Version", version,
		"Mcp-Method", "tools/call", "Mcp-Name", name)
	var out struct {
		Result *struct {
			IsError bool `json:"isError"`
		} `json:"result"`
	}
	if resp.StatusCode != http.StatusOK || json.Unmarshal(body, &out) != nil || out.Result == nil || out.Result.IsError {
		t.Fatalf("tools/call %s: %d %s", name, resp.StatusCode, body)
	}
}
