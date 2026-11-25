// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package core

import "testing"

// TestCallRowSent: the rows that are not sent attempts.
func TestCallRowSent(t *testing.T) {
	for _, c := range []struct {
		row  CallRow
		want bool
	}{
		{CallRow{Status: "ok", HTTPStatus: 200}, true},
		{CallRow{Status: "error", ErrorKind: ErrTimeout}, true},
		{CallRow{Status: "refused", ErrorKind: ErrBadRequest}, false},
		{CallRow{Status: "error", ErrorKind: ErrCircuitOpen}, false},
		{CallRow{Status: "error", ErrorKind: ErrLimited}, false},
		{CallRow{Status: "error", ErrorKind: ErrBudget}, false},
		{CallRow{Status: "error", ErrorKind: ErrPrivacy}, false},
		{CallRow{Status: "error", ErrorKind: ErrLimited, HTTPStatus: 429}, true},
	} {
		if got := c.row.Sent(); got != c.want {
			t.Errorf("Sent(%s %s %d) = %v, want %v", c.row.Status, c.row.ErrorKind, c.row.HTTPStatus, got, c.want)
		}
	}
}
