// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import "time"

// Writes dated in the past, for history moved from another tool: a dataset add's ?at and a comment's at.

// datedFloor is the earliest time a dated write may carry: a time must be after it.
var datedFloor = time.Date(2000, 1, 1, 0, 0, 0, 0, time.UTC)

// pastTime reports whether t may date a write: after 2000-01-01T00:00:00Z and not after now.
func pastTime(t, now time.Time) bool { return t.After(datedFloor) && !t.After(now) }
