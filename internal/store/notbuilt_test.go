// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store_test

import (
	"errors"
	"fmt"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/store"
)

// ErrNotBuilt is a not-found error a reader can still tell apart from a real miss.
func TestErrNotBuilt(t *testing.T) {
	if !errors.Is(store.ErrNotBuilt, core.ErrNotFound) {
		t.Fatal("ErrNotBuilt does not wrap core.ErrNotFound")
	}
	if got := store.ErrNotBuilt.Error(); got != "not built yet" {
		t.Fatalf("ErrNotBuilt says %q, want %q", got, "not built yet")
	}
	wrapped := fmt.Errorf("budget spend: %w", store.ErrNotBuilt)
	if !errors.Is(wrapped, store.ErrNotBuilt) || !errors.Is(wrapped, core.ErrNotFound) {
		t.Fatal("a wrapped ErrNotBuilt is no longer ErrNotBuilt and not found")
	}
	if errors.Is(core.Errorf(core.ErrNotFound, "no such key"), store.ErrNotBuilt) {
		t.Fatal("a real miss counts as ErrNotBuilt")
	}
}
