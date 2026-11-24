// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Package assign draws a running experiment's arm for each call. It reads the in-memory snapshot only: it never
// touches the database and never fails a call.
package assign

import "github.com/Ken-Technology/bobr/internal/core"

// Wrap returns a resolver that draws a running experiment's arm before calling next (spec section 4).
// Task 02 replaces the body; keep the exported signature.
func Wrap(next core.Resolver) core.Resolver { return next }
