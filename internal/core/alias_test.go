// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package core

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
)

func TestSplitModelRef(t *testing.T) {
	for _, c := range []struct {
		in, name string
		level    ThinkingLevel
	}{{"swift-3", "swift-3", ThinkingUnset}, {"lab/Swift-3@high", "lab/Swift-3", ThinkingHigh}, {"swift-3@none", "swift-3", ThinkingNone},
		{"@high", "@high", ThinkingUnset}} {
		name, level, err := SplitModelRef(c.in)
		if err != nil || name != c.name || level != c.level {
			t.Errorf("SplitModelRef(%q) = %q, %q, %v", c.in, name, level, err)
		}
	}
	_, _, err := SplitModelRef("swift-3@turbo")
	if !errors.Is(err, ErrInvalid) || !strings.Contains(err.Error(),
		`model swift-3: "turbo" after @ is not a thinking level; one of none, minimal, low, medium, high, max`) {
		t.Errorf("a bad level: %v", err)
	}
	for s, want := range map[string]bool{"swift-3": true, "Lab/Swift-3:fast@low": true, "has space": false, "a,b": false, "x@turbo": false, "@high": false, "": false} {
		if got := ValidModelRef(s); got != want {
			t.Errorf("ValidModelRef(%q) = %v, want %v", s, got, want)
		}
	}
}

// A model or family name is itself; an alias, in any case, is its model; a name nothing holds goes on as it is.
func TestCanonicalModel(t *testing.T) {
	snap := &Snapshot{
		Models:   map[string]ModelSpec{"swift-3": {Aliases: []string{"lab/Swift-3", "swift-3-0101"}}, "small-1": {Aliases: []string{"Small-1"}}},
		Families: map[string]FamilySpec{"swift": {}},
	}
	for _, indexed := range []bool{false, true} {
		if indexed {
			snap.IndexModelAliases()
		}
		for _, c := range []struct {
			in, model string
			level     ThinkingLevel
		}{
			{"swift-3", "swift-3", ThinkingUnset}, {"LAB/swift-3", "swift-3", ThinkingUnset},
			{"lab/Swift-3@low", "swift-3", ThinkingLow}, {"SWIFT-3-0101@max", "swift-3", ThinkingMax},
			{"swift", "swift", ThinkingUnset}, {"unknown/x", "unknown/x", ThinkingUnset},
			// A model that lists its own name in another case is found in any case.
			{"SMALL-1@high", "small-1", ThinkingHigh},
		} {
			model, level, err := snap.CanonicalModel(c.in)
			if err != nil || model != c.model || level != c.level {
				t.Errorf("indexed %v: CanonicalModel(%q) = %q, %q, %v; want %q, %q", indexed, c.in, model, level, err, c.model, c.level)
			}
		}
	}
	// A suffix that is not a level is refused on a name something holds: a model, a family or an alias.
	for _, bad := range []string{"lab/Swift-3@turbo", "swift-3@turbo", "swift@turbo", "SMALL-1@20240620"} {
		if _, _, err := snap.CanonicalModel(bad); !errors.Is(err, ErrInvalid) {
			t.Errorf("a bad level on %q: %v", bad, err)
		}
	}
	// On a name nothing holds, such as a dated id, the whole name goes on as it is, '@' and all.
	for _, ref := range []string{"lab-model@20240620", "unknown/x@turbo"} {
		if model, level, err := snap.CanonicalModel(ref); err != nil || model != ref || level != ThinkingUnset {
			t.Errorf("CanonicalModel(%q) = %q, %q, %v; want it unchanged", ref, model, level, err)
		}
	}
}

func TestModelAliasesValidated(t *testing.T) {
	spec := `{"types":["chat"],"route":[{"vendors":[{"vendor":"v1","vendor_model":"m"}]}],"aliases":%s}`
	if _, err := DecodeSpec(KindModel, json.RawMessage(fmt.Sprintf(spec, `["lab/Swift-3:fast","swift-3-0101"]`))); err != nil {
		t.Fatalf("good aliases: %v", err)
	}
	// 248 bytes is the most, so the alias with "@minimal" fits a call's 256-byte model and X-Bobr-Pick.
	if _, err := DecodeSpec(KindModel, json.RawMessage(fmt.Sprintf(spec, `["`+strings.Repeat("a", 248)+`"]`))); err != nil {
		t.Fatalf("a 248-byte alias: %v", err)
	}
	long := `["` + strings.Repeat("a", 249) + `"]`
	if _, err := DecodeSpec(KindModel, json.RawMessage(fmt.Sprintf(spec, long))); err == nil || !strings.Contains(err.Error(), "must be 1 to 248 bytes") {
		t.Errorf("a 249-byte alias: %v", err)
	}
	for _, bad := range []string{`["has space"]`, `["a@high"]`, `["a,b"]`, `[""]`, `["X","x"]`} {
		if _, err := DecodeSpec(KindModel, json.RawMessage(fmt.Sprintf(spec, bad))); err == nil || !strings.Contains(err.Error(), "aliases[") {
			t.Errorf("aliases %s: %v", bad, err)
		}
	}
	aliases := make([]string, MaxModelAliases+1)
	for i := range aliases {
		aliases[i] = fmt.Sprintf("a%d", i)
	}
	many, _ := json.Marshal(aliases)
	if _, err := DecodeSpec(KindModel, json.RawMessage(fmt.Sprintf(spec, many))); err == nil || !strings.Contains(err.Error(), "aliases: at most 64 aliases") {
		t.Errorf("%d aliases: %v", MaxModelAliases+1, err)
	}
}
