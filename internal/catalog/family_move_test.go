// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package catalog

import "testing"

// TestFamilyRevertCommand checks the request family revert makes: no body, or the move the caller means to revert.
func TestFamilyRevertCommand(t *testing.T) {
	for _, c := range []struct {
		v    Values
		body string
	}{
		{Values{"name": "swift", "reason": "r"}, ""},
		{Values{"name": "swift", "expected-move": 4, "reason": "r"}, `{"expected_move":4}`},
	} {
		req, err := mustFind(t, "family", "revert").Prepare(c.v)
		if err != nil {
			t.Fatalf("%v: %v", c.v, err)
		}
		if req.Method != "POST" || req.Path != "/admin/v1/families/swift/revert" || bodyOf(t, req) != c.body {
			t.Errorf("%v: %s %s %s, want POST /admin/v1/families/swift/revert %s", c.v, req.Method, req.Path, bodyOf(t, req), c.body)
		}
	}
}
