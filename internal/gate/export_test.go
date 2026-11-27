// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package gate

// Entries is how many route states and vendor circuits g keeps.
func (g *Gate) Entries() (states, vendors int) {
	g.mu.Lock()
	defer g.mu.Unlock()
	return len(g.states), len(g.vendors)
}
