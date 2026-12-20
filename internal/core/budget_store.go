// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package core

import (
	"context"
	"time"
)

// BudgetStore is the budgets workstream's part of Store: counters, leases, alerts, process nodes,
// learned capacity, billing holds and vendor bills. *store.PG implements it in
// internal/store/budget_*.go. A method answers store.ErrNotBuilt until the task its group names
// builds it.
type BudgetStore interface {
	// budgets 02: counting

	// SetCountHook sets the func InsertCalls calls after each commit with the rows it stored.
	// Calls are serialized; the store counts them from 1.
	SetCountHook(hook func(counted []CallRow))
	// BudgetState reads the counted spend of each key. seq is the number of count-hook calls
	// this store had made when it read: the read holds exactly the rows of those calls from this
	// process (plus every other process's committed rows), so the caller drops its own entries
	// up to seq.
	BudgetState(ctx context.Context, project string, keys []BudgetKey) (counts []BudgetCount, seq uint64, err error)
	// BudgetSpend reads the counted spend of each key as BudgetState does, without its lock: it
	// neither waits on ledger batches nor makes them wait. For a reader that keeps no entries of its
	// own, such as the budget check.
	BudgetSpend(ctx context.Context, project string, keys []BudgetKey) ([]BudgetCount, error)

	// budgets 03: leases for hard budgets

	// Lease grows or shrinks this process's lease on one hard bucket, under the bucket's row lock,
	// and answers what it holds and what the others hold.
	Lease(ctx context.Context, req LeaseRequest) (LeaseGrant, error)
	// DropLeases deletes every lease the node holds.
	DropLeases(ctx context.Context, node string) error
	// BudgetBounds says how far a hard budget may miss its limit now, from its live leases and its
	// recent tries.
	BudgetBounds(ctx context.Context, project, name string, spec BudgetSpec, now time.Time) (BudgetBounds, error)

	// budgets 04: hold estimates

	// RecentTryCosts returns the counted tries started since since, at most perKey of each
	// project, operation, model and vendor, oldest first.
	RecentTryCosts(ctx context.Context, since time.Time, perKey int) ([]TryCost, error)

	// budgets 05: alerts

	// ClaimAlert inserts the alert unless one with the same project, budget, def hash, bucket,
	// window start, kind and threshold exists; claimed is false then, and id is the one stored.
	ClaimAlert(ctx context.Context, a BudgetAlert) (id int64, claimed bool, err error)
	// MarkAlertDelivered records how the alert's delivery ended: deliveredAt nil and a non-empty
	// deliveryError when it failed.
	MarkAlertDelivered(ctx context.Context, id int64, deliveredAt *time.Time, deliveryError string) error
	// ListBudgetAlerts returns one page of the project's alerts, newest first.
	ListBudgetAlerts(ctx context.Context, f BudgetAlertFilter) ([]BudgetAlert, error)

	// budgets 06: forecasts

	// BudgetForecast says when each bucket of each budget runs out at its recent rate, by budget name.
	BudgetForecast(ctx context.Context, project string, budgets map[string]BudgetSpec, now time.Time) (map[string][]BudgetForecast, error)

	// budgets 07: recounts, explain and preview

	// BudgetDefs returns every definition of the project's budgets the counter has seen.
	BudgetDefs(ctx context.Context, project string) ([]BudgetDef, error)
	// Recount counts the budget's current window again from the ledger under the spec's def hash,
	// and sets its counted_at. It returns when the recount has committed.
	Recount(ctx context.Context, project, name string, spec BudgetSpec, now time.Time) error
	// LedgerSum sums the trusted ledger rows the spec counts in the window that starts at
	// windowStart, by bucket, and returns the SQL it ran, for explain.
	LedgerSum(ctx context.Context, project string, spec BudgetSpec, windowStart time.Time) (buckets map[string]float64, sql string, err error)
	// QuotaSpend sums cost_usd of the trusted, operator-paid calls started at or after since, by the value of field
	// ("caller" or "tenant"), for the values named: what a quota on each would have counted so far. A value with no
	// call is absent from the map. Another field is ErrInvalid.
	QuotaSpend(ctx context.Context, project, field string, values []string, since time.Time) (map[string]float64, error)
	// PreviewBudget replays the spec over the ledger's current and previous windows. Every slice in
	// the answer is [] when empty, never nil: OpenAPI makes each one a required array.
	PreviewBudget(ctx context.Context, project string, spec BudgetSpec, now time.Time) (BudgetPreview, error)
	// UntrustedSpend sums the rows in the spec's scope and current window that never count:
	// rows apps posted to /v1/ledger/calls.
	UntrustedSpend(ctx context.Context, project string, spec BudgetSpec, now time.Time) (float64, error)

	// budgets 08: reads

	// ListBudgets returns the state of each of the project's budgets in its current window, by name.
	ListBudgets(ctx context.Context, project string, now time.Time) ([]BudgetStatus, error)
	// BudgetBuckets returns one page of a budget's buckets in its current window.
	BudgetBuckets(ctx context.Context, f BudgetBucketFilter) (buckets []BudgetBucket, nextCursor string, err error)

	// budgets 10: process nodes and learned capacity

	// Heartbeat creates or refreshes the node's row, setting last_seen to the database's now().
	Heartbeat(ctx context.Context, n NodeInfo) error
	// LeaveNode deletes only the node's row. The capacity it saved stays.
	LeaveNode(ctx context.Context, node string) error
	// LiveNodes returns the nodes seen lately.
	LiveNodes(ctx context.Context) ([]NodeInfo, error) // last_seen within 30 s of the database's now()
	// SaveCapacity upserts the rows it is given for the node and keeps the node's other rows.
	SaveCapacity(ctx context.Context, node string, rows []VendorCapacity) error
	// LoadCapacity returns every node's saved capacity.
	LoadCapacity(ctx context.Context) ([]VendorCapacity, error)
	// ResetCapacity forgets the learned limits r names in the project, with a change row of kind
	// capacity; dryRun writes nothing and answers the change it would write.
	ResetCapacity(ctx context.Context, project string, r CapacityReset, a Audit, dryRun bool) (*Change, error)
	// ListCapacity returns the project's saved capacity, of one vendor and vendor model when set.
	ListCapacity(ctx context.Context, project, vendor, vendorModel string) ([]VendorCapacity, error)
	// CapacityUsage counts the project's ledger rows started at or after since, per model, vendor and
	// vendor model: every try, and the tries that failed with error kind rate_limit. Only the rows
	// CapacityUsage's doc names count.
	CapacityUsage(ctx context.Context, project string, since time.Time) ([]CapacityUsage, error)

	// budgets 12: billing holds

	// SetHold creates or extends a billing hold.
	SetHold(ctx context.Context, h VendorHold) error
	// Holds returns the billing holds still in force.
	Holds(ctx context.Context) ([]VendorHold, error) // held_until after now(), every project
	// ReleaseHold ends the holds r names in the project, with a change row of kind hold; dryRun
	// writes nothing and answers the change it would write.
	ReleaseHold(ctx context.Context, project string, r HoldRelease, a Audit, dryRun bool) (*Change, error)

	// budgets 13: vendor bills

	// PutBills stores the bills, replacing the ones of the same vendor and day, with a change row
	// of kind bills; dryRun writes nothing and answers the change it would write.
	PutBills(ctx context.Context, project string, bills []VendorBill, a Audit, dryRun bool) (*Change, error)
	// ReconcileBills compares each vendor's bill per day with the ledger.
	ReconcileBills(ctx context.Context, f BillFilter) ([]BillReconcileRow, error)
}
