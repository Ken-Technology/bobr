// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api_test

import (
	"fmt"
	"net/http"
	"strings"
	"sync"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
)

// moveRoles is a startMove wrap that records the role of each family write and lets it through.
type moveRoles struct {
	mu    sync.Mutex
	roles []core.Role4Key
}

func (m *moveRoles) record(in core.PutObject) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.roles = append(m.roles, in.ActorRole)
	return nil
}

func (m *moveRoles) last() core.Role4Key {
	m.mu.Lock()
	defer m.mu.Unlock()
	if len(m.roles) == 0 {
		return "none"
	}
	return m.roles[len(m.roles)-1]
}

// A person's move and revert write the family with the caller's role, so the store's role checks see who asked.
// A to that holds a NUL byte, and a revert body that is not empty, {} or {"expected_move": <move id>}, are refused
// with 400. A revert whose expected_move is not the family's last move answers 409 and changes nothing.
func TestFamilyMoveAndRevertInput(t *testing.T) {
	rec := &moveRoles{}
	m := startMove(t, "off", rec.record)
	setList(m.a, "swift-2", "swift-3")
	m.vendorsRun(t)
	change, _ := rolesNewKey(t, m.Server, "mover", core.RoleChange)
	post := func(path, body string) (*http.Response, []byte) {
		t.Helper()
		return m.Do(t, "POST", path, body, "Authorization", "Bearer "+change, core.HeaderReason, "test", core.HeaderOnBehalf, "OPS-1")
	}

	resp, body := post("/admin/v1/families/swift/move", `{"to": "swi\u0000ft"}`)
	wantError(t, resp, body, http.StatusBadRequest, "invalid", "model swi\x00ft does not exist")
	resp, body = post("/admin/v1/families/swift/move", `{"to": "acme/s\u0000w"}`)
	wantError(t, resp, body, http.StatusBadRequest, "invalid", "acme/s\x00w is not in the catalog")

	resp, body = post("/admin/v1/families/swift/move", `{"to": "acme/swift-3"}`)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("move: %d %s", resp.StatusCode, body)
	}
	moveID, _ := at(decode(t, body), "move", "id").(float64)
	if moveID < 1 {
		t.Fatalf("move: no move id in %s", body)
	}
	if got := rec.last(); got != core.RoleChange {
		t.Errorf("the move wrote the family with role %q, want change", got)
	}

	for _, bad := range []string{"not json", `{"to": "swift-2"}`, `{} {}`, `{"expected_move": 0}`, `{"expected_move": "1"}`} {
		resp, body = post("/admin/v1/families/swift/revert", bad)
		wantError(t, resp, body, http.StatusBadRequest, "invalid", "")
		if msg, _ := at(decode(t, body), "error", "message").(string); !strings.HasPrefix(msg, `revert takes no body, {} or {"expected_move": <move id>}: `) {
			t.Errorf("revert with body %q: message %q", bad, msg)
		}
	}
	stale := int64(moveID) + 1 // the caller saw another move as the last one
	resp, body = post("/admin/v1/families/swift/revert", fmt.Sprintf(`{"expected_move": %d}`, stale))
	wantError(t, resp, body, http.StatusConflict, "conflict",
		fmt.Sprintf("family swift's last move to revert is move %d, not move %d; read its moves again", int64(moveID), stale))
	if got := m.snapshot(t).Families["swift"].Current; got != "swift-3" {
		t.Fatalf("after refused reverts family swift is on %s, want swift-3", got)
	}
	resp, body = post("/admin/v1/families/swift/revert", " {} ")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("revert with {}: %d %s", resp.StatusCode, body)
	}
	if got := rec.last(); got != core.RoleChange {
		t.Errorf("the revert wrote the family with role %q, want change", got)
	}
	if got := m.snapshot(t).Families["swift"].Current; got != "swift-2" {
		t.Errorf("after the revert family swift is on %s, want swift-2", got)
	}
}

// A move and a revert answer, a dry run too, each setting they leave asking for a thinking level the family's new
// model lacks, as any write's warnings. support.reply asks max of family swift: swift-2 (patched here) has max, the
// swift-3 the catalog builds has low, medium and high.
func TestFamilyMoveWarnsThinkingLevels(t *testing.T) {
	m := startMove(t, "off", nil)
	setList(m.a, "swift-2", "swift-3")
	m.vendorsRun(t)
	m.MustCLI(t, "set", "model", "swift-2", "--patch", `{"capabilities": {"thinking_levels": ["low", "medium", "high", "max"]}}`, "--reason", "r")
	m.MustCLI(t, "set", "operation", "support.reply", "--spec",
		`{"group": "support", "type": "chat", "settings": {"model": "swift", "thinking": "max"}}`, "--reason", "r")
	post := func(path, body string) []any {
		t.Helper()
		resp, out := m.Do(t, "POST", path, body, core.HeaderReason, "test")
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("%s: %d %s", path, resp.StatusCode, out)
		}
		w, ok := at(decode(t, out), "warnings").([]any)
		if !ok {
			t.Fatalf("%s: no warnings list in %s", path, out)
		}
		return w
	}
	const lacks = "operation support.reply asks for thinking max, but family swift (now model swift-3) has only low, medium and high"
	isLevelWarning := func(w []any) bool {
		if len(w) != 1 {
			return false
		}
		name, _ := at(w[0], "name").(string)
		msg, _ := at(w[0], "message").(string)
		return name == "thinking_level" && strings.HasPrefix(msg, lacks)
	}

	if w := post("/admin/v1/families/swift/move", `{"to": "acme/swift-3"}`); !isLevelWarning(w) {
		t.Fatalf("move: warnings %v, want one thinking_level for support.reply", w)
	}
	// Back on swift-2, which has max: nothing lacks its level, and the list is empty, not null.
	if w := post("/admin/v1/families/swift/revert?dry_run=true", `{}`); len(w) != 0 {
		t.Fatalf("revert dry run: warnings %v, want none", w)
	}
	if w := post("/admin/v1/families/swift/revert", `{}`); len(w) != 0 {
		t.Fatalf("revert: warnings %v, want none", w)
	}
	// swift-3 is built now, so a dry run of the move shows the same warning and writes nothing.
	if w := post("/admin/v1/families/swift/move?dry_run=true", `{"to": "swift-3"}`); !isLevelWarning(w) {
		t.Fatalf("move dry run: warnings %v, want one thinking_level for support.reply", w)
	}
	if got := m.snapshot(t).Families["swift"].Current; got != "swift-2" {
		t.Fatalf("after a dry run family swift is on %s, want swift-2", got)
	}
}

// bobr family move prints, after what it printed before, a warn: line for each setting the move leaves asking for
// a thinking level the new model lacks. A revert that leaves none prints its one line, as before, and no warn: line.
func TestFamilyMoveCLIPrintsThinkingWarnings(t *testing.T) {
	m := startMove(t, "off", nil)
	setList(m.a, "swift-2", "swift-3")
	m.vendorsRun(t)
	m.MustCLI(t, "set", "model", "swift-2", "--patch", `{"capabilities": {"thinking_levels": ["low", "medium", "high", "max"]}}`, "--reason", "r")
	m.MustCLI(t, "set", "operation", "support.reply", "--spec",
		`{"group": "support", "type": "chat", "settings": {"model": "swift", "thinking": "max"}}`, "--reason", "r")

	out := m.MustCLI(t, "family", "move", "swift", "--to", "acme/swift-3", "--reason", "r")
	lines := strings.Split(strings.TrimSuffix(out, "\n"), "\n")
	const warn = "warn: thinking_level: operation support.reply asks for thinking max, but family swift (now model swift-3) has only " +
		"low, medium and high"
	if !strings.HasPrefix(lines[0], "swift moved from swift-2 to swift-3 (acme/swift-3), move ") ||
		!strings.HasPrefix(lines[len(lines)-1], warn) || strings.Count(out, "warn:") != 1 {
		t.Fatalf("move printed %q, want the move line first and one warn line last", out)
	}

	out = m.MustCLI(t, "family", "revert", "swift", "--reason", "r")
	if !strings.HasPrefix(out, "swift moved back from swift-3 to swift-2 (move ") || !strings.HasSuffix(out, " reverted).\n") ||
		strings.Count(out, "\n") != 1 {
		t.Fatalf("revert printed %q, want one line and no warn line", out)
	}
}
