// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package server

import (
	"context"
	"log/slog"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/config"
	"github.com/Ken-Technology/bobr/internal/testdb"
)

// TestStoreWrappersSitInsideChangehook: Background finds the change webhook delivery (Run) on
// Parts.Store, and a store wrapper embeds core.Store, which has no Run. So the store wrapper slots sit
// above the changehook.Wrap line, and the store Wire hands out still has Run.
func TestStoreWrappersSitInsideChangehook(t *testing.T) {
	src, err := os.ReadFile("wire.go")
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(string(src), "\n")
	at := func(prefix string) int {
		i := slices.IndexFunc(lines, func(l string) bool { return strings.HasPrefix(strings.TrimSpace(l), prefix) })
		if i < 0 {
			t.Fatalf("wire.go has no line %q", prefix)
		}
		return i
	}
	wrap := at("st = changehook.Wrap(")
	section, prompts, ab := at("// Store wrappers"), at("// prompts: the prompt guard."), at("// ab: the experiment state guard.")
	if !(section < prompts && prompts < ab && ab < wrap) {
		t.Fatalf("wire.go lines: store wrappers %d, prompts %d, ab %d, changehook.Wrap %d: "+
			"want the section and its slots, in that order, above changehook.Wrap", section+1, prompts+1, ab+1, wrap+1)
	}

	p, err := Wire(config.Config{MasterKey: make([]byte, 32)}, testdb.Store(t), slog.New(slog.DiscardHandler), "test")
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := p.Store.(interface{ Run(context.Context) }); !ok {
		t.Fatalf("Parts.Store is %T, with no change webhook delivery (Run)", p.Store)
	}
}

// TestClocks: the gate's clock keeps the monotonic reading (Go prints it as "m=..."), and the clock that
// stamps rows is in UTC.
func TestClocks(t *testing.T) {
	if s := (monoClock{}).Now().String(); !strings.Contains(s, "m=") {
		t.Fatalf("monoClock reads %s, with no monotonic reading", s)
	}
	if loc := (systemClock{}).Now().Location(); loc != time.UTC {
		t.Fatalf("systemClock is in %v, want UTC", loc)
	}
}
