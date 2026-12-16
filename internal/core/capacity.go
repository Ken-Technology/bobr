// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package core

import (
	"context"
	"sync"
	"time"
)

// budgets: pools, learned vendor capacity, billing holds and vendor bills.

// PoolSpec makes a tier a pool: its entries share the load by learned limits.
type PoolSpec struct {
	Initial int `json:"initial,omitempty"` // a new member's limit before anything is learned
	Min     int `json:"min,omitempty"`
	QueueMS int `json:"queue_ms,omitempty"` // how long a call may wait for a free member, 0 to MaxQueueMS
}

// MaxQueueMS is the longest queue_ms a pool takes: the longest deadline a call takes, so a pool can wait out a
// vendor's Retry-After of minutes, as long as the call's own deadline lets it.
const MaxQueueMS = 600000

// validate: Initial and Min at least 0; QueueMS 0 to MaxQueueMS; Min not above Initial when both are above 0.
func (s *PoolSpec) validate(p *problems, field string) {
	if s.Initial < 0 {
		p.add(field+".initial", "must be at least 0")
	}
	if s.Min < 0 {
		p.add(field+".min", "must be at least 0")
	}
	if s.QueueMS < 0 || s.QueueMS > MaxQueueMS {
		p.add(field+".queue_ms", "must be 0 to %d, got %d", MaxQueueMS, s.QueueMS)
	}
	if s.Initial > 0 && s.Min > 0 && s.Min > s.Initial {
		p.add(field+".min", "must not be above initial (%d), got %d", s.Initial, s.Min)
	}
}

// VendorCapacity is what one process learned about one vendor credential and vendor model.
type VendorCapacity struct {
	Credential      string     `json:"credential"` // first 16 hex of SHA-256(base URL + "\n" + key)
	VendorModel     string     `json:"vendor_model"`
	Node            string     `json:"node"`
	Project         string     `json:"project"` // the project that saved it last
	Vendor          string     `json:"vendor"`  // its vendor name in that project
	Concurrency     float64    `json:"concurrency"`
	RPM             int        `json:"rpm"`
	TPM             int64      `json:"tpm"`
	InFlight        int        `json:"in_flight"`
	LimitsSource    string     `json:"limits_source"` // vendor_header, learned or config
	LastRateLimitAt *time.Time `json:"last_rate_limit_at,omitempty"`
	UpdatedAt       time.Time  `json:"updated_at"`
}

// CapacityMember is one row of listCapacity: a pool member and what bobr knows of its limits.
type CapacityMember struct {
	Model              string     `json:"model"`
	Vendor             string     `json:"vendor"`
	VendorModel        string     `json:"vendor_model"`
	Concurrency        float64    `json:"concurrency"`
	Ceiling            float64    `json:"ceiling"`
	InFlight           int        `json:"in_flight"`
	RPM                int        `json:"rpm"`
	TPM                int64      `json:"tpm"`
	LimitsSource       string     `json:"limits_source"`
	LastRateLimitAt    *time.Time `json:"last_rate_limit_at,omitempty"`
	ShareLastHour      float64    `json:"share_last_hour"`
	RateLimitsLastHour int        `json:"rate_limits_last_hour"`
	SavedAt            *time.Time `json:"saved_at,omitempty"`
}

// CapacityUsage is what the ledger says about one model, vendor and vendor model of a project since a
// time: the tries sent there, and how many failed with error kind rate_limit. listCapacity reads it for
// a member's share_last_hour and rate_limits_last_hour. A try counts when its row is trusted and was sent
// to the vendor: not an imported or otel row, and not one of bobr's own refusals (error kinds limited,
// circuit_open, budget and privacy). rate_limit is the vendor's answer only: bobr's own limits use limited.
type CapacityUsage struct {
	Model, Vendor, VendorModel string
	Tries, RateLimits          int
}

// CapacityList is the answer of listCapacity.
type CapacityList struct {
	Members  []CapacityMember `json:"members"`
	Holds    []VendorHold     `json:"holds"`
	Circuits []OpenCircuit    `json:"circuits"` // the answering process's, never nil in an answer
}

// CapacityReset names the learned limits to forget: one vendor's, or one vendor model's of it.
type CapacityReset struct {
	Vendor      string `json:"vendor"`
	VendorModel string `json:"vendor_model,omitempty"`
}

// VendorHold is a billing hold: a vendor key that ran out of money is skipped until HeldUntil.
type VendorHold struct {
	Project   string    `json:"project"`
	Vendor    string    `json:"vendor"`
	KeyID     string    `json:"key_id"`
	Reason    string    `json:"reason"`
	HeldUntil time.Time `json:"held_until"`
	SetAt     time.Time `json:"set_at"`
}

// HoldRelease names the billing holds to release: one vendor's, or one key's of it.
type HoldRelease struct {
	Vendor string `json:"vendor"`
	KeyID  string `json:"key_id,omitempty"`
}

// NodeInfo is one bobr process on the database.
type NodeInfo struct {
	ID        string    `json:"id"`
	StartedAt time.Time `json:"started_at"`
	LastSeen  time.Time `json:"last_seen"`
	Version   string    `json:"version"`
}

// VendorBill is what a vendor billed for one day.
type VendorBill struct {
	Vendor     string    `json:"vendor"`
	Day        string    `json:"day"` // YYYY-MM-DD
	AmountUSD  float64   `json:"amount_usd"`
	Source     string    `json:"source,omitempty"`
	ImportedAt time.Time `json:"imported_at,omitzero"`
}

// BillsImport is the body of putBills.
type BillsImport struct {
	CSV string `json:"csv"` // "vendor,day,amount_usd" then one row per line
}

// BillFilter selects the days ReconcileBills compares.
type BillFilter struct {
	Project, Vendor string
	Since, Until    time.Time
	Tolerance       float64 // 0 means 0.05
}

// BillReconcileRow compares one vendor's bill for one day with the ledger.
type BillReconcileRow struct {
	Vendor           string   `json:"vendor"`
	Day              string   `json:"day"`
	LedgerTrustedUSD float64  `json:"ledger_trusted_usd"`
	LedgerUSD        float64  `json:"ledger_usd"`
	BilledUSD        *float64 `json:"billed_usd,omitempty"`
	Diff             float64  `json:"diff"`     // billed - ledger_usd (all rows)
	DiffPct          float64  `json:"diff_pct"` // diff / max(billed, ledger_usd), 0 when both are 0
	Flag             bool     `json:"flag"`     // |diff_pct| above the tolerance
}

// VendorRateLimit is what a vendor's rate-limit headers said on one answer. 0 means not stated.
type VendorRateLimit struct {
	LimitRequests, RemainingRequests, LimitTokens, RemainingTokens int
	ResetRequests, ResetTokens                                     time.Duration
}

// rateLimitKey is the context key of a rate-limit watch.
type rateLimitKey struct{}

// rateLimitWatch holds the last rate-limit report of the requests sent with its context.
type rateLimitWatch struct {
	mu   sync.Mutex
	last VendorRateLimit
	seen bool
}

// WatchRateLimit returns a context that collects the rate-limit report of a request sent with it,
// and a func that returns the last report and whether there was one.
func WatchRateLimit(ctx context.Context) (context.Context, func() (VendorRateLimit, bool)) {
	w := &rateLimitWatch{}
	return context.WithValue(ctx, rateLimitKey{}, w), func() (VendorRateLimit, bool) {
		w.mu.Lock()
		defer w.mu.Unlock()
		return w.last, w.seen
	}
}

// ReportRateLimit records rl on the watch ctx carries; with no watch it does nothing.
func ReportRateLimit(ctx context.Context, rl VendorRateLimit) {
	w, ok := ctx.Value(rateLimitKey{}).(*rateLimitWatch)
	if !ok {
		return
	}
	w.mu.Lock()
	w.last, w.seen = rl, true
	w.mu.Unlock()
}
