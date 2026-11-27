// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package client

import (
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
)

// TestCacheControl checks the X-Bobr-Cache-Control the client writes, max-age=0 included: it asks for an
// answer younger than 0 seconds, so the cache never serves it.
func TestCacheControl(t *testing.T) {
	for in, want := range map[string]string{
		"":                               "",
		"no-cache, no-store":             "no-cache, no-store",
		"max-age=0":                      "max-age=0",
		"no-store, max-age=60":           "no-store, max-age=60",
		"no-cache, no-store, max-age=10": "no-cache, no-store, max-age=10",
	} {
		if got := cacheControl(core.ParseCacheControl(in)); got != want {
			t.Errorf("%q: %q, want %q", in, got, want)
		}
	}
}
