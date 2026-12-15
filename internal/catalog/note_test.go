// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package catalog

import (
	"strings"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
)

// TestWriteNote: a write sends --note as X-Bobr-Reason, else --reason (its older name), and no header with
// neither: the change then has no note.
func TestWriteNote(t *testing.T) {
	c, _, ok := Find([]string{"op", "set"})
	if !ok {
		t.Fatal("op set not found")
	}
	for _, tc := range []struct {
		name string
		v    Values
		want string // "" means no header
	}{
		{"none", Values{"name": "support.reply", "model": "small-1"}, ""},
		{"blank", Values{"name": "support.reply", "model": "small-1", "note": "  "}, ""},
		{"note", Values{"name": "support.reply", "model": "small-1", "note": " swap "}, "swap"},
		{"older name", Values{"name": "support.reply", "model": "small-1", "reason": "old flag"}, "old flag"},
		{"note wins", Values{"name": "support.reply", "model": "small-1", "note": "n", "reason": "r"}, "n"},
	} {
		req, err := c.Prepare(tc.v)
		if err != nil {
			t.Fatalf("%s: %v", tc.name, err)
		}
		got, has := req.Header[core.HeaderReason]
		if tc.want == "" && has {
			t.Fatalf("%s: sent %q, want no header", tc.name, got)
		}
		if tc.want != "" && got != tc.want {
			t.Fatalf("%s: sent %q, want %q", tc.name, got, tc.want)
		}
	}
}

// TestNoWriteNeedsANote: no Write command requires a note, and each takes --note and --reason.
func TestNoWriteNeedsANote(t *testing.T) {
	for _, c := range All() {
		if !c.Write {
			continue
		}
		seen := map[string]bool{}
		for _, a := range c.AllArgs() {
			if a.Name == "note" || a.Name == "reason" {
				seen[a.Name] = true
				if a.Required {
					t.Errorf("%s: --%s is required", c.Usage(), a.Name)
				}
			}
		}
		if !seen["note"] || !seen["reason"] {
			t.Errorf("%s: takes %v, want both --note and --reason", c.Usage(), seen)
		}
	}
}

// TestAuditListNote: audit list prints a NOTE column, "-" for a change with no note, and a revert's note
// followed by the change it reverts.
func TestAuditListNote(t *testing.T) {
	body := `{"changes":[
		{"id":4,"kind":"operation","name":"support.reply","version":4,"reason":"","actor":"admin","revert_of":2,"created_at":"2026-01-02T03:04:05Z"},
		{"id":3,"kind":"operation","name":"support.reply","version":3,"reason":"undo","actor":"admin","revert_of":1,"created_at":"2026-01-02T03:04:05Z"},
		{"id":2,"kind":"operation","name":"support.reply","version":2,"reason":"","actor":"admin","created_at":"2026-01-02T03:04:05Z"},
		{"id":1,"kind":"operation","name":"support.reply","version":1,"reason":"swap","actor":"admin","created_at":"2026-01-02T03:04:05Z"}
	],"next_cursor":""}`
	var b strings.Builder
	if err := printChanges(&b, []byte(body)); err != nil {
		t.Fatal(err)
	}
	want := "" +
		"ID  WHEN                  KIND       NAME           VERSION  ACTOR  NOTE\n" +
		"4   2026-01-02T03:04:05Z  operation  support.reply  4        admin  (revert of 2)\n" +
		"3   2026-01-02T03:04:05Z  operation  support.reply  3        admin  undo (revert of 1)\n" +
		"2   2026-01-02T03:04:05Z  operation  support.reply  2        admin  -\n" +
		"1   2026-01-02T03:04:05Z  operation  support.reply  1        admin  swap\n"
	if b.String() != want {
		t.Fatalf("audit list:\n%s\nwant:\n%s", b.String(), want)
	}
}
