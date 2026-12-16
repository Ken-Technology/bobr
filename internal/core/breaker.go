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

// OpenCircuit is one circuit the gate holds open: bobr sends no call of Model (of any model of the vendor when Model
// is "") to Vendor until Until. Trial says that wait is over: the next call, or the one in flight, tries the vendor
// again, and a success closes the circuit. Only the operator's key's circuits are listed.
type OpenCircuit struct {
	Model  string    `json:"model,omitempty"`
	Vendor string    `json:"vendor"`
	Until  time.Time `json:"until"`
	Trial  bool      `json:"trial"`
}
