// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package sessionpin_test

import (
	"testing"

	"github.com/Ken-Technology/bobr/internal/adapter/base"
	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/sessionpin"
)

// speaker is an optional interface an adapter may have beyond core.Adapter.
type speaker interface{ Speak() string }

type speakingAdapter struct{ base.Base }

func (speakingAdapter) Name() string  { return "speaking" }
func (speakingAdapter) Speak() string { return "hello" }

func TestAdaptersCacheKeysUnwrap(t *testing.T) {
	wrapped := sessionpin.CacheKeys(speakingAdapter{})
	if _, ok := wrapped.(speaker); ok {
		t.Fatal("the wrapper itself has Speak; the test checks nothing")
	}
	s, ok := core.AdapterAs[speaker](wrapped)
	if !ok || s.Speak() != "hello" {
		t.Fatalf("AdapterAs through CacheKeys: %v %v", s, ok)
	}
}
