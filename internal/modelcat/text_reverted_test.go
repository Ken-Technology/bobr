// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package modelcat

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
)

func TestRevertedText(t *testing.T) {
	notice := func(reason string) core.Notice {
		data, err := json.Marshal(revertMessage{MoveID: 9, Family: "swift", FromModel: "swift-3", ToModel: "swift-2", Identity: "acme/swift-3",
			Actor: "admin", Reason: reason})
		if err != nil {
			t.Fatal(err)
		}
		return core.Notice{Type: "family.reverted", Subject: "family:swift", Data: data}
	}
	want := "swift moved back from swift-3 to swift-2.\n" +
		"Reverted by admin: test revert\n" +
		`The catalog will not move swift to acme/swift-3 again by itself. To move it there: bobr family move swift --to swift-3 --reason "<why>"`
	if got := texts["family.reverted"](notice("test revert")); got != want {
		t.Errorf("text:\n%s\nwant:\n%s", got, want)
	}

	long := strings.Repeat("a", 300)
	lines := strings.Split(revertText(notice(long)), "\n")
	if len(lines) != 3 || lines[1] != "Reverted by admin: "+long[:200]+"..." {
		t.Errorf("a 300-character reason gives %q", lines)
	}

	if lines := strings.Split(revertText(notice("")), "\n"); len(lines) != 3 || lines[1] != "Reverted by admin." {
		t.Errorf("a revert without a note gives %q", lines)
	}

	if got := revertText(core.Notice{Type: "family.reverted", Subject: "family:swift", Data: json.RawMessage(`[]`)}); got != "family.reverted: family:swift" {
		t.Errorf("data that does not decode: %q", got)
	}
}
