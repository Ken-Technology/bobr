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

// TestAuditListSetsNote: audit list --sets prints the same NOTE column as audit list: "-" for a change with no
// note, a set's change under the set's line, and a note as given.
func TestAuditListSetsNote(t *testing.T) {
	body := `{"changes":[
		{"id":7,"kind":"operation","name":"support.tag","version":2,"reason":"","actor":"admin","change_set":3,"created_at":"2026-01-02T03:04:05Z"},
		{"id":5,"kind":"group","name":"support","version":1,"reason":"","actor":"admin","created_at":"2026-01-02T03:04:05Z"},
		{"id":4,"kind":"group","name":"billing","version":1,"reason":"split","actor":"admin","created_at":"2026-01-02T03:04:05Z"}
	],"change_sets":[{"id":3,"title":"Move to large-1","size":2}],"next_cursor":""}`
	var b strings.Builder
	if err := printChangesBySet(&b, []byte(body)); err != nil {
		t.Fatal(err)
	}
	want := "" +
		"ID  WHEN                  OBJECT                              VERSION  ACTOR  NOTE\n" +
		"7   2026-01-02T03:04:05Z  set 3: Move to large-1 (2 changes)  -        admin  -\n" +
		"5   2026-01-02T03:04:05Z  group support                       1        admin  -\n" +
		"4   2026-01-02T03:04:05Z  group billing                       1        admin  split\n"
	if b.String() != want {
		t.Fatalf("audit list --sets:\n%s\nwant:\n%s", b.String(), want)
	}
}

// TestNoteOfCommands: the two commands that read the note in Build take it as Prepare does. alert mute stores it
// as the alert's mute_reason and mutes with none; budget recount, not a Write, sends it as X-Bobr-Reason only
// when one is given.
func TestNoteOfCommands(t *testing.T) {
	mute, _, ok := Find([]string{"alert", "mute"})
	recount, _, ok2 := Find([]string{"budget", "recount"})
	if !ok || !ok2 {
		t.Fatal("alert mute or budget recount not found")
	}
	for _, tc := range []struct {
		name string
		v    Values
		want string // "" means no note and no header
	}{
		{"none", Values{}, ""},
		{"blank", Values{"note": "  ", "reason": " "}, ""},
		{"note", Values{"note": " deploy "}, "deploy"},
		{"older name", Values{"reason": "deploy"}, "deploy"},
		{"note wins", Values{"note": "n", "reason": "r"}, "n"},
	} {
		mv := Values{"name": "support-errors", "for": "1h"}
		rv := Values{"name": "b1"}
		for k, x := range tc.v {
			mv[k], rv[k] = x, x
		}
		req, err := mute.Prepare(mv)
		if err != nil {
			t.Fatalf("alert mute, %s: %v", tc.name, err)
		}
		patch, _ := req.Body.(map[string]any)["patch"].(map[string]any)
		if got, has := req.Header[core.HeaderReason]; patch["mute_reason"] != tc.want || patch["muted_until"] == nil ||
			got != tc.want || (tc.want == "" && has) {
			t.Errorf("alert mute, %s: patch %v, header %q (set %v); want mute_reason and header %q", tc.name, patch, got, has, tc.want)
		}
		req, err = recount.Prepare(rv)
		if err != nil {
			t.Fatalf("budget recount, %s: %v", tc.name, err)
		}
		if got, has := req.Header[core.HeaderReason]; got != tc.want || (tc.want == "" && has) {
			t.Errorf("budget recount, %s: header %q (set %v), want %q", tc.name, got, has, tc.want)
		}
	}
}
