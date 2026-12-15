// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package core

import "time"

// BreakerRules are the circuit breaker's thresholds: when bobr stops sending a model's calls to a vendor, and for how long.
type BreakerRules struct {
	Failures       int           // straight counted failures that open a route entry's circuit
	CoolDown       time.Duration // how long an open circuit refuses before one trial call
	VendorCoolDown time.Duration // how long a billing or key failure skips every model of the vendor
	MaxOpen        time.Duration // the longest any circuit stays open, whatever a Retry-After says
	SlowTimeout    time.Duration // how long a try must run before its timeout counts, unless the entry's own timeout is shorter
}
