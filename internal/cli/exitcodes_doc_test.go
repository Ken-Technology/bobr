// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package cli

import (
	"os"
	"strconv"
	"strings"
	"testing"
)

// Each exit code bobr help describes starts with the meaning docs/cli.md gives it, so the two never drift.
func TestExitCodesMatchTheDoc(t *testing.T) {
	b, err := os.ReadFile("../../docs/cli.md")
	if err != nil {
		t.Fatal(err)
	}
	doc := map[int]string{}
	for line := range strings.Lines(string(b)) {
		cells := strings.Split(strings.TrimSpace(line), "|")
		if len(cells) != 5 {
			continue
		}
		if code, err := strconv.Atoi(strings.TrimSpace(cells[1])); err == nil {
			doc[code] = strings.TrimSpace(cells[2])
		}
	}
	if len(doc) != len(exitCodes) {
		t.Fatalf("docs/cli.md lists %d exit codes, bobr help %d", len(doc), len(exitCodes))
	}
	for _, e := range exitCodes {
		if want, ok := doc[e.Code]; !ok || !strings.HasPrefix(e.Meaning, want) {
			t.Errorf("exit %d: bobr help says %q, docs/cli.md %q", e.Code, e.Meaning, want)
		}
	}
}
