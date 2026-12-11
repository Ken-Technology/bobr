// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"errors"
	"strings"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
)

// The model and the pick become model names; a suffix sets the request's level only when it names none, the
// model's suffix first; the caller's request is never changed.
func TestCanonicalNames(t *testing.T) {
	snap := &core.Snapshot{Models: map[string]core.ModelSpec{
		"swift-3": {Aliases: []string{"lab/Swift-3"}}, "small-1": {Aliases: []string{"lab/small"}}}}
	req := &core.Request{}
	in := CallInput{Model: "LAB/swift-3@high", Pick: "lab/small@low", Request: req}
	if err := canonicalNames(snap, &in); err != nil {
		t.Fatal(err)
	}
	if in.Model != "swift-3" || in.Pick != "small-1" || in.Request.Thinking != core.ThinkingHigh || req.Thinking != core.ThinkingUnset {
		t.Errorf("model %q pick %q thinking %q, caller's %q", in.Model, in.Pick, in.Request.Thinking, req.Thinking)
	}
	in = CallInput{Model: "lab/Swift-3@high", Request: &core.Request{Thinking: core.ThinkingLow}}
	if err := canonicalNames(snap, &in); err != nil || in.Request.Thinking != core.ThinkingLow {
		t.Errorf("the request's own level: %q, %v", in.Request.Thinking, err)
	}
	in = CallInput{Pick: "lab/small@medium", Request: &core.Request{}}
	if err := canonicalNames(snap, &in); err != nil || in.Request.Thinking != core.ThinkingMedium {
		t.Errorf("the pick's suffix: %q, %v", in.Request.Thinking, err)
	}
	in = CallInput{Model: "swift-3@turbo"}
	if err := canonicalNames(snap, &in); !errors.Is(err, core.ErrInvalid) {
		t.Errorf("a bad level: %v", err)
	}
	// A call type with no request, such as one Do makes: the suffix is accepted and changes nothing else.
	in = CallInput{Model: "lab/Swift-3@max"}
	if err := canonicalNames(snap, &in); err != nil || in.Model != "swift-3" || in.Request != nil {
		t.Errorf("no request: model %q request %v, %v", in.Model, in.Request, err)
	}
	// A bad pick suffix still leaves the model rewritten, for the refused row.
	in = CallInput{Model: "lab/Swift-3", Pick: "lab/small@turbo"}
	if err := canonicalNames(snap, &in); !errors.Is(err, core.ErrInvalid) || in.Model != "swift-3" || in.Pick != "lab/small@turbo" {
		t.Errorf("a bad pick level: model %q pick %q, %v", in.Model, in.Pick, err)
	}
}

// The longest alias a model takes, with the longest level suffix, fits a call's model and X-Bobr-Pick.
func TestLongestAliasWithLevelFitsACall(t *testing.T) {
	n := 0
	for n < 1024 && core.ValidAlias(strings.Repeat("a", n+1)) {
		n++
	}
	suffix := ""
	for _, l := range core.ThinkingLadder {
		if len(l) > len(suffix) {
			suffix = string(l)
		}
	}
	ref := strings.Repeat("a", n) + "@" + suffix
	in := CallInput{Model: ref, Pick: ref}
	if err := checkCallInput(&in); err != nil || in.Model != ref || in.Pick != ref {
		t.Fatalf("a %d-byte alias with @%s: %v", n, suffix, err)
	}
}
