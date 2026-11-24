// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package anthropic

import (
	"net/http"
	"testing"
	"time"
)

// TestWireRetryAfter: retry-after-ms wins over Retry-After, Retry-After takes seconds or an HTTP date, and
// the wait is never below 0 nor above one hour.
func TestWireRetryAfter(t *testing.T) {
	headers := func(kv ...string) http.Header {
		h := http.Header{}
		for i := 0; i < len(kv); i += 2 {
			h.Set(kv[i], kv[i+1])
		}
		return h
	}
	for _, c := range []struct {
		name     string
		h        http.Header
		min, max time.Duration
	}{
		{"none", headers(), 0, 0},
		{"milliseconds", headers("retry-after-ms", "1500"), 1500 * time.Millisecond, 1500 * time.Millisecond},
		{"milliseconds first", headers("retry-after-ms", "1500", "Retry-After", "30"), 1500 * time.Millisecond, 1500 * time.Millisecond},
		{"seconds", headers("Retry-After", "2"), 2 * time.Second, 2 * time.Second},
		// An HTTP date has whole seconds, so 30 s ahead reads a little under 30 s.
		{"date", headers("Retry-After", time.Now().Add(30*time.Second).UTC().Format(http.TimeFormat)), 28 * time.Second, 30 * time.Second},
		{"date passed", headers("Retry-After", "Mon, 01 Jan 2024 00:00:00 GMT"), 0, 0},
		{"seconds capped", headers("Retry-After", "99999"), time.Hour, time.Hour},
		{"milliseconds capped", headers("retry-after-ms", "1e15"), time.Hour, time.Hour},
		{"negative", headers("Retry-After", "-5"), 0, 0},
		{"not a number", headers("Retry-After", "soon"), 0, 0},
	} {
		if got := wireRetryAfter(c.h); got < c.min || got > c.max {
			t.Errorf("%s: %v, want between %v and %v", c.name, got, c.min, c.max)
		}
	}
}
