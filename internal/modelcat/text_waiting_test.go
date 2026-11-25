// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package modelcat

import (
	"encoding/json"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
)

// waitingNotice is a notice of the type given with the family data a planner sends.
func waitingNotice(t *testing.T, typ, current, model, reason string) core.Notice {
	t.Helper()
	data, err := json.Marshal(map[string]string{"family": "swift", "current": current, "model": model, "reason": reason})
	if err != nil {
		t.Fatal(err)
	}
	return core.Notice{Type: typ, Subject: "family:swift:" + model, Data: data}
}

func TestWaitingText(t *testing.T) {
	n := waitingNotice(t, "family.waiting", "swift-2", "acme/swift-3", "no vendor in swift-2's route serves it")
	want := "swift waits for acme/swift-3: no vendor in swift-2's route serves it."
	if got := texts["family.waiting"](n); got != want {
		t.Errorf("text\n got %q\nwant %q", got, want)
	}
	n = waitingNotice(t, "family.waiting", "swift-2", "acme/swift-3", "no vendor in swift-2's route serves it.")
	if got := texts["family.waiting"](n); got != want {
		t.Errorf("a reason ending in a period\n got %q\nwant %q", got, want)
	}
	n.Data = []byte(`[]`)
	if got := texts["family.waiting"](n); got != "family.waiting: family:swift:acme/swift-3" {
		t.Errorf("data that is not a family's: %q", got)
	}
}

func TestHeldText(t *testing.T) {
	want := "swift stays on swift-3: acme/swift-4 lacks tools, which swift-3 has.\n" +
		"Calls through swift would fail on acme/swift-4, so bobr holds the move. The hold is open in the review queue: bobr catalog review list --kind hold\n" +
		`To move anyway: bobr family move swift --to acme/swift-4 --reason "<why>"`
	for _, reason := range []string{"acme/swift-4 lacks tools, which swift-3 has", "acme/swift-4 lacks tools, which swift-3 has."} {
		n := waitingNotice(t, "family.held", "swift-3", "acme/swift-4", reason)
		if got := texts["family.held"](n); got != want {
			t.Errorf("reason %q\n got %q\nwant %q", reason, got, want)
		}
	}
	n := waitingNotice(t, "family.held", "swift-3", "acme/swift-4", "")
	n.Data = []byte(`{"family": ""}`)
	if got := texts["family.held"](n); got != "family.held: family:swift:acme/swift-4" {
		t.Errorf("data that is not a family's: %q", got)
	}
}
