// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store

import "testing"

// SetTenantBatches sets the tenant delete's batch sizes until t ends.
func SetTenantBatches(t *testing.T, rows, traces, sessions int) {
	r, tr, s := tenantRowBatch, tenantTraceBatch, tenantSessionBatch
	tenantRowBatch, tenantTraceBatch, tenantSessionBatch = rows, traces, sessions
	t.Cleanup(func() { tenantRowBatch, tenantTraceBatch, tenantSessionBatch = r, tr, s })
}
