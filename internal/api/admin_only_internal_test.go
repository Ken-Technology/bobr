// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"encoding/json"
	"fmt"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
)

// adminOnlySnap is the snapshot every row of TestAdminOnlyRefusal reads: support.private and group locked are
// listed; support.private and support.mixed are in group support, vault.read in locked, other.op in other.
func adminOnlySnap(list []string) *core.Snapshot {
	return &core.Snapshot{
		Project:  "demo",
		Settings: core.SettingsSpec{AdminOnly: list},
		Operations: map[string]core.OperationSpec{
			"support.private": {Group: "support"},
			"support.mixed":   {Group: "support"},
			"vault.read":      {Group: "locked"},
			"other.op":        {Group: "other"},
		},
	}
}

type adminOnlyRow struct {
	name          string
	kind          core.Kind
	object        string
	before, after string // "" is nil: the object does not exist on that side
	want          string
}

func adminOnlyRows() []adminOnlyRow {
	const set = " (project setting admin_only)"
	return []adminOnlyRow{
		{"listed operation, put", core.KindOperation, "support.private", `{"group":"support"}`, `{"group":"support","settings":{"max_tokens":256}}`,
			"operation support.private is admin-only" + set},
		{"listed operation, delete", core.KindOperation, "support.private", `{"group":"support"}`, "",
			"operation support.private is admin-only" + set},
		{"listed operation, create", core.KindOperation, "support.private", "", `{"group":"support"}`,
			"operation support.private is admin-only" + set},
		{"operation in a listed group", core.KindOperation, "vault.write", "", `{"group":"locked"}`,
			"operation vault.write is in group locked, which is admin-only" + set},
		{"moved out of a listed group", core.KindOperation, "vault.read", `{"group":"locked"}`, `{"group":"other"}`,
			"operation vault.read is in group locked, which is admin-only" + set},
		{"moved into a listed group", core.KindOperation, "other.op", `{"group":"other"}`, `{"group":"locked"}`,
			"operation other.op is in group locked, which is admin-only" + set},
		{"other operation", core.KindOperation, "support.mixed", `{"group":"support"}`, `{"group":"support","settings":{"max_tokens":256}}`, ""},
		{"listed group", core.KindGroup, "locked", `{}`, `{"settings":{"max_tokens":256}}`,
			"group locked is admin-only" + set},
		{"listed group, delete", core.KindGroup, "locked", `{}`, "", "group locked is admin-only" + set},
		{"group holding a listed operation", core.KindGroup, "support", `{}`, `{"settings":{"max_tokens":256}}`, ""},
		{"override on a listed operation", core.KindOverride, "o1", "", `{"tenant":"t9","operation":"support.private"}`,
			"override o1 reaches operation support.private, which is admin-only" + set},
		{"override moved off a listed operation", core.KindOverride, "o1",
			`{"tenant":"t9","operation":"support.private"}`, `{"tenant":"t9","operation":"other.op"}`,
			"override o1 reaches operation support.private, which is admin-only" + set},
		{"override on an operation in a listed group", core.KindOverride, "o2", "", `{"tenant":"t9","operation":"vault.read"}`,
			"override o2 reaches operation vault.read in group locked, which is admin-only" + set},
		{"override on a listed group", core.KindOverride, "o3", "", `{"tenant":"t9","group":"locked"}`,
			"override o3 reaches group locked, which is admin-only" + set},
		{"override on a group holding a listed operation", core.KindOverride, "o4", "", `{"tenant":"t9","group":"support"}`,
			"override o4 reaches group support, which holds admin-only operation support.private" + set},
		{"project-wide override", core.KindOverride, "o5", "", `{"tenant":"t9"}`,
			"override o5 applies to every operation, and the project has admin-only operations" + set},
		{"project-wide override, deleted", core.KindOverride, "o5", `{"tenant":"t9"}`, "",
			"override o5 applies to every operation, and the project has admin-only operations" + set},
		{"override elsewhere", core.KindOverride, "o6", "", `{"tenant":"t9","operation":"other.op"}`, ""},
		{"override on an unknown operation", core.KindOverride, "o7", "", `{"tenant":"t9","operation":"nope"}`, ""},
		{"override on a group with no listed operation", core.KindOverride, "o8", "", `{"tenant":"t9","group":"other"}`, ""},
		{"model", core.KindModel, "support.private", `{"types":["chat"]}`, `{"types":["chat"]}`, ""},
		{"vendor", core.KindVendor, "locked", `{"adapter":"openai"}`, `{"adapter":"openai"}`, ""},
		{"settings", core.KindSettings, "project", `{"admin_only":["support.private"]}`, `{}`, ""},
		{"override created, before null", core.KindOverride, "o6", `null`, `{"tenant":"t9","operation":"other.op"}`, ""},
		{"override deleted, after null", core.KindOverride, "o6", `{"tenant":"t9","operation":"other.op"}`, ` null `, ""},
		{"operation created, before null", core.KindOperation, "other.op", `null`, `{"group":"other"}`, ""},
		{"spec that does not decode", core.KindOperation, "x", "", `not json`, ""},
		{"override that does not decode", core.KindOverride, "o9", "", `not json`, ""},
	}
}

func adminOnlyRaw(s string) json.RawMessage {
	if s == "" {
		return nil
	}
	return json.RawMessage(s)
}

func TestAdminOnlyRefusal(t *testing.T) {
	snap := adminOnlySnap([]string{"support.private", "locked"})
	for _, c := range adminOnlyRows() {
		t.Run(c.name, func(t *testing.T) {
			if got := adminOnlyRefusal(snap, c.kind, c.object, adminOnlyRaw(c.before), adminOnlyRaw(c.after)); got != c.want {
				t.Fatalf("got %q\nwant %q", got, c.want)
			}
		})
	}
}

// The group of an operation an override names is read from the snapshot, so the message names the same
// operation every time a group holds several listed ones.
func TestAdminOnlyRefusalSortedOperation(t *testing.T) {
	snap := adminOnlySnap([]string{"support.mixed", "support.private"})
	for range 20 {
		got := adminOnlyRefusal(snap, core.KindOverride, "o4", nil, json.RawMessage(`{"tenant":"t9","group":"support"}`))
		if want := "override o4 reaches group support, which holds admin-only operation support.mixed (project setting admin_only)"; got != want {
			t.Fatalf("got %q\nwant %q", got, want)
		}
	}
}

// With no list, or no snapshot, nothing is locked: the project-wide override included.
func TestAdminOnlyRefusalEmptyList(t *testing.T) {
	for _, snap := range []*core.Snapshot{adminOnlySnap(nil), adminOnlySnap([]string{}), nil} {
		for _, c := range adminOnlyRows() {
			if got := adminOnlyRefusal(snap, c.kind, c.object, adminOnlyRaw(c.before), adminOnlyRaw(c.after)); got != "" {
				t.Fatalf("%s (snapshot %v): got %q, want nothing", c.name, snap != nil, got)
			}
		}
	}
}

// While the settings object does not decode, the list cannot be read, so every operation, group and override write
// is refused, a listed list or not; the other kinds are left to their own checks.
func TestAdminOnlyRefusalSettingsSkipped(t *testing.T) {
	const want = "%s %s cannot be checked: the project settings do not decode (project setting admin_only)"
	for _, list := range [][]string{nil, {"support.private"}} {
		snap := adminOnlySnap(list)
		snap.SkippedNames = map[core.Kind][]string{core.KindSettings: {"project"}}
		for _, c := range adminOnlyRows() {
			w := ""
			switch c.kind {
			case core.KindOperation, core.KindGroup, core.KindOverride:
				w = fmt.Sprintf(want, c.kind, c.object)
			}
			if got := adminOnlyRefusal(snap, c.kind, c.object, adminOnlyRaw(c.before), adminOnlyRaw(c.after)); got != w {
				t.Fatalf("%s (list %q): got %q\nwant %q", c.name, list, got, w)
			}
		}
	}
	// Another kind that does not decode leaves the check as it was.
	snap := adminOnlySnap(nil)
	snap.SkippedNames = map[core.Kind][]string{core.KindOperation: {"support.private"}}
	if got := adminOnlyRefusal(snap, core.KindOperation, "other.op", nil, json.RawMessage(`{"group":"other"}`)); got != "" {
		t.Fatalf("a skipped operation, no list: got %q, want nothing", got)
	}
}
