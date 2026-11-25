// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package prompts

import (
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
)

func TestLocked(t *testing.T) {
	for _, name := range []string{"support/tone", "a", ""} {
		if locked(nil, name) || locked(&core.PromptSettings{}, name) {
			t.Errorf("no locks lock %q", name)
		}
	}
	for _, c := range []struct {
		locked []string
		name   string
		want   bool
	}{
		{[]string{"support/tone"}, "support/tone", true},
		{[]string{"support/tone"}, "support/tone2", false},
		{[]string{"support/tone"}, "support/tone/x", false},
		{[]string{"support/tone"}, "support", false},
		{[]string{"support/"}, "support/tone", true},
		{[]string{"support/"}, "support/a/b", true},
		{[]string{"support/"}, "supportx/a", false},
		{[]string{"support/"}, "support", false},
		{[]string{"support/a/"}, "support/a/b", true},
		{[]string{"support/a/"}, "support/b", false},
		{[]string{"billing/x", "support/"}, "billing/x", true},
		{[]string{"billing/x", "support/"}, "billing/y", false},
	} {
		if got := locked(&core.PromptSettings{Locked: c.locked}, c.name); got != c.want {
			t.Errorf("locked(%v, %q) = %v, want %v", c.locked, c.name, got, c.want)
		}
	}
}

// TestProtectedLabels is the rule of protected; TestProtected (admin_test.go) reads it through the store.
func TestProtectedLabels(t *testing.T) {
	for _, s := range []*core.PromptSettings{nil, {}, {ProtectedLabels: []string{}}, {Locked: []string{"a"}}} {
		if !protected(s, "production") || protected(s, "staging") {
			t.Errorf("protected with settings %+v: want production only", s)
		}
	}
	both := &core.PromptSettings{ProtectedLabels: []string{"production", "staging"}}
	if !protected(both, "production") || !protected(both, "staging") || protected(both, "canary") {
		t.Error("protected with production and staging listed")
	}
	staging := &core.PromptSettings{ProtectedLabels: []string{"staging"}}
	if !protected(staging, "staging") || protected(staging, "production") {
		t.Error("protected with staging listed")
	}
}
