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

// TenantDeleteSQL holds the tenant delete's own statements, for the scale test's plans: the plan's reads, and the
// statements of its batches that select rows by more than an id.
var TenantDeleteSQL = map[string]string{
	"candidate sessions": candidateSessionsSQL,
	"candidate traces":   candidateTracesSQL,
	"call results":       callResultsSQL,
	"label items":        labelItemsSQL,
	"owned sessions":     ownedSessionsSQL,
	"split traces":       splitTracesSQL,
	"late spans":         lateSpansSQL,
	"run results batch":  `DELETE FROM eval_results WHERE project = $1 AND ` + runResultsBatchSQL + ` RETURNING id::text`,
	"calls batch":        callsBatchSQL,
	"session score ids":  sessionScoreIDs,
	"usage batch":        usageBatchSQL,
	"usage clear":        usageClearSQL,
	"usage content left": usageContentLeftSQL,
}

// TenantDeleteRuns is the run tree of the eval runs that name the tenant ($2), as evalRuns reads it.
var TenantDeleteRuns = runTree(`tenant = $2`)

// TenantRemainingSQL is the count of what of the tenant is left that a tenant delete's last transaction runs.
var TenantRemainingSQL = remainingSQL

// TenantClearedColumns answers the ledger columns a keep usage delete clears.
func TenantClearedColumns() []string {
	cols := make([]string, len(usageCleared))
	for i, c := range usageCleared {
		cols[i] = c.col
	}
	return cols
}
