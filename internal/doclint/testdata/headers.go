// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package core

// A small copy of internal/core/headers.go for the lint's tests.
const (
	HeaderOperation = "X-Bobr-Operation"
	HeaderReason    = "X-Bobr-Reason"       // admin writes: why
	HeaderOnBehalf  = "X-Bobr-On-Behalf-Of" // admin writes: for whom
	HeaderTrace     = "traceparent"
)
