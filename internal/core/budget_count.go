// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package core

import (
	"cmp"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"
)

// budgets: how a budget counts. The store's counter, the call path and every later budget task read
// these, so a row and a call land in the same bucket of the same window everywhere. Each gives the
// same answer whether or not the spec has its defaults filled.

// countDef is what CountHash hashes: the fields that decide which rows count and where. It has no
// JSON tags on purpose: it is never sent anywhere, and json.Marshal writes a struct's fields in their
// fixed order under their Go names.
type countDef struct {
	Match    BudgetScope
	Exclude  BudgetScope
	SplitBy  []BudgetDim
	Metric   BudgetMetric
	Window   BudgetWindow
	Timezone string
	StartsAt *time.Time
}

// callsRule is the version of the calls metric's counting rule, which CountHash adds to a calls budget's
// definition so a new version recounts each calls budget once. 1: an attempt counts only when it names a
// vendor, so a response-cache hit, which reaches none, adds 0. The other metrics' rules never changed, and
// their hashes hold no version.
const callsRule = 1

// countDefExempt is countDef with the spec's exempt entries, which marshal after its fields. A spec with
// no entry hashes countDef alone, the bytes it hashed before exempt, so its hash and every budget_defs
// row stay valid.
type countDefExempt struct {
	countDef
	Exempt []countExemption
}

// countDefFormer is the definition (countDef or countDefExempt) with the spec's former names, each entry as
// "field NUL former NUL current", sorted. A spec with none hashes the definition alone.
type countDefFormer struct {
	Def         any
	FormerNames []string
}

// countExemption is one exempt entry as CountHash hashes it: its models sorted, its until in UTC.
type countExemption struct {
	Models []string
	Until  time.Time
}

// CountHash is the hex SHA-256 of the count definition: match, exclude, split_by, metric,
// window, timezone, starts_at, exempt and former_names of s.Defaults(), as JSON with every list sorted
// (the exempt entries by until, then by their sorted models; the former names as sorted entries), and for
// calls the version of its counting rule after the JSON. Two specs that count the same rows the same way
// have the same hash; limit, alert_at, notify, hard, mode, fail and note do not change it.
func (s BudgetSpec) CountHash() string {
	d := countDef{
		Match:    s.Match.sorted(),
		Exclude:  s.Exclude.sorted(),
		SplitBy:  slices.Sorted(slices.Values(s.SplitBy)),
		Metric:   s.metric(),
		Window:   s.window(),
		Timezone: s.timezone(),
	}
	if s.StartsAt != nil {
		at := s.StartsAt.UTC().Truncate(time.Microsecond) // as Postgres keeps it
		d.StartsAt = &at
	}
	var v any = d
	if len(s.Exempt) > 0 {
		ex := countDefExempt{countDef: d}
		for _, e := range s.Exempt {
			ex.Exempt = append(ex.Exempt, countExemption{Models: slices.Sorted(slices.Values(e.Models)), Until: e.until()})
		}
		slices.SortFunc(ex.Exempt, func(a, b countExemption) int {
			return cmp.Or(a.Until.Compare(b.Until), slices.Compare(a.Models, b.Models))
		})
		v = ex
	}
	// former_names: a spec with no entry hashes what it hashed before the field, so its budget_defs rows stay
	// valid; one with entries hashes them too, so a rename that adds one recounts the window from the ledger.
	if pairs := s.FormerNames.hashPairs(); len(pairs) > 0 {
		v = countDefFormer{Def: v, FormerNames: pairs}
	}
	b, _ := json.Marshal(v) // plain strings and times: never fails
	if d.Metric == BudgetCalls {
		b = fmt.Appendf(b, " rule %d", callsRule)
	}
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

// sorted returns a copy of the scope with every field sorted.
func (s BudgetScope) sorted() BudgetScope {
	sort := func(v []string) []string { return slices.Sorted(slices.Values(v)) }
	return BudgetScope{Vendor: sort(s.Vendor), Model: sort(s.Model), Group: sort(s.Group),
		Operation: sort(s.Operation), Tenant: sort(s.Tenant), Payer: sort(s.Payer), Caller: sort(s.Caller)}
}

// WindowAt returns the window holding t: 00:00 of t's day, of the Monday of t's week or of the 1st
// of t's month, in the spec's time zone, and the next such start as end. For total, start is
// StartsAt and end is zero. Both are returned in UTC. (The task named it Window; the spec's Window
// field holds that name.)
func (s BudgetSpec) WindowAt(t time.Time) (start, end time.Time) {
	w := s.window()
	if w == BudgetTotal {
		if s.StartsAt == nil {
			return time.Time{}, time.Time{}
		}
		return s.StartsAt.UTC().Truncate(time.Microsecond), time.Time{}
	}
	loc := budgetLocation(s.timezone())
	lt := t.In(loc)
	y, m, d := lt.Date()
	switch w {
	case BudgetDay:
		start, end = time.Date(y, m, d, 0, 0, 0, 0, loc), time.Date(y, m, d+1, 0, 0, 0, 0, loc)
	case BudgetWeek:
		back := (int(lt.Weekday()) + 6) % 7 // days since Monday
		start, end = time.Date(y, m, d-back, 0, 0, 0, 0, loc), time.Date(y, m, d-back+7, 0, 0, 0, 0, loc)
	default: // month
		start, end = time.Date(y, m, 1, 0, 0, 0, 0, loc), time.Date(y, m+1, 1, 0, 0, 0, 0, loc)
	}
	return start.UTC(), end.UTC()
}

// InWindow reports whether t is at or after start (and, for windows with an end, before end).
func (s BudgetSpec) InWindow(t time.Time) bool {
	start, end := s.WindowAt(t)
	return !t.Before(start) && (end.IsZero() || t.Before(end))
}

// MatchesRow reports whether a ledger row counts toward the budget, ignoring the window: it is
// trusted, it matches match and not exclude, it passes the payer rule, and its model is not exempt
// at its start. Payer rule: a row with Payer "tenant" counts only when match.payer names tenant; a
// budget with no payer in match counts only operator rows ("" counts as operator).
func (s BudgetSpec) MatchesRow(r CallRow) bool {
	v := s.FormerNames.apply(budgetValues{r.Vendor, r.Model, r.Group, r.Operation, r.Tenant, r.Caller})
	return r.Trusted && s.matches(v, r.Payer) && !s.ExemptAt(r.Model, r.StartedAt) // ExemptAt maps the model itself
}

// MatchesCall reports whether an attempt of a call with scope c on route entry vendor, paid by
// payer, would add to the budget. The same rules as MatchesRow, with the call's fields.
func (s BudgetSpec) MatchesCall(c CallScope, vendor, payer string) bool {
	return s.matches(s.FormerNames.apply(budgetValues{vendor, c.Model, c.Group, c.Operation, c.Tenant, c.Caller}), payer)
}

// budgetValues is what a row or a call holds for each scope field but the payer.
type budgetValues struct{ vendor, model, group, operation, tenant, caller string }

// matches is MatchesRow and MatchesCall: the scope rules and the payer rule. An exclude with no field
// set excludes nothing; one with fields set excludes what it selects, by the same rules as match.
func (s BudgetSpec) matches(v budgetValues, payer string) bool {
	if payer == "" {
		payer = PayerOperator
	}
	payers := s.Match.Payer
	if len(payers) == 0 {
		payers = []string{PayerOperator}
	}
	if !slices.Contains(payers, payer) || !s.Match.selects(v, payer) {
		return false
	}
	return s.Exclude.empty() || !s.Exclude.selects(v, payer)
}

// selects reports whether the scope selects the values: each field empty or naming its value.
func (s BudgetScope) selects(v budgetValues, payer string) bool {
	in := func(vals []string, x string) bool { return len(vals) == 0 || slices.Contains(vals, x) }
	return in(s.Vendor, v.vendor) && in(s.Model, v.model) && in(s.Group, v.group) &&
		in(s.Operation, v.operation) && in(s.Tenant, v.tenant) && in(s.Payer, payer) && in(s.Caller, v.caller)
}

// empty reports whether no field of the scope is set.
func (s BudgetScope) empty() bool {
	return len(s.Vendor)+len(s.Model)+len(s.Group)+len(s.Operation)+len(s.Tenant)+len(s.Payer)+len(s.Caller) == 0
}

// BucketOf names the bucket the attempt adds to: "" with no split_by, else "dim=value" for each
// split_by dimension in BudgetDims order, joined by ",". ok is false when a value fails
// ValidBucketValue: the attempt then adds to no bucket of this budget.
func (s BudgetSpec) BucketOf(c CallScope, vendor string) (bucket string, ok bool) {
	return s.bucket(s.FormerNames.apply(budgetValues{vendor, c.Model, c.Group, c.Operation, c.Tenant, c.Caller}))
}

// BucketOfRow is BucketOf for a ledger row.
func (s BudgetSpec) BucketOfRow(r CallRow) (bucket string, ok bool) {
	return s.bucket(s.FormerNames.apply(budgetValues{r.Vendor, r.Model, r.Group, r.Operation, r.Tenant, r.Caller}))
}

func (s BudgetSpec) bucket(v budgetValues) (string, bool) {
	if len(s.SplitBy) == 0 {
		return "", true
	}
	parts := make([]string, 0, len(s.SplitBy))
	for _, d := range BudgetDims {
		if !slices.Contains(s.SplitBy, d) {
			continue
		}
		var x string
		switch d {
		case BudgetDimGroup:
			x = v.group
		case BudgetDimModel:
			x = v.model
		case BudgetDimOperation:
			x = v.operation
		case BudgetDimTenant:
			x = v.tenant
		case BudgetDimVendor:
			x = v.vendor
		}
		if !ValidBucketValue(x) {
			return "", false
		}
		parts = append(parts, string(d)+"="+x)
	}
	return strings.Join(parts, ","), true
}

// LimitFor is the bucket's limit: with exactly one split_by, bucket_limits[the bucket's value]
// when set, else Limit.
func (s BudgetSpec) LimitFor(bucket string) float64 {
	if len(s.SplitBy) == 1 && len(s.BucketLimits) > 0 {
		if l, ok := s.BucketLimits[strings.TrimPrefix(bucket, string(s.SplitBy[0])+"=")]; ok {
			return l
		}
	}
	return s.Limit
}

// RowAmount is what the row adds in the budget's metric: usd adds CostUSD; tokens adds input,
// cache read, cache write, long cache write, reasoning and output tokens; calls adds 1 for an attempt
// sent to a vendor (one that names its vendor, with status ok, or error whose error kind is not budget,
// limited, circuit_open or privacy), and 0 otherwise. A response-cache hit names no vendor: it adds 0.
func (s BudgetSpec) RowAmount(r CallRow) float64 {
	switch s.metric() {
	case BudgetTokens:
		u := r.Usage
		return float64(u.InputTokens + u.CacheReadTokens + u.CacheWriteTokens + u.CacheWriteLongTokens + u.ReasoningTokens + u.OutputTokens)
	case BudgetCalls:
		switch {
		case r.Vendor == "":
			return 0
		case r.Status == "ok":
			return 1
		case r.Status == "error" && !slices.Contains([]ErrorKind{ErrBudget, ErrLimited, ErrCircuitOpen, ErrPrivacy}, r.ErrorKind):
			return 1
		}
		return 0
	default:
		return r.CostUSD
	}
}

// metric, window and timezone read a field with its default, as Defaults fills it.
func (s BudgetSpec) metric() BudgetMetric {
	if s.Metric == "" {
		return BudgetUSD
	}
	return s.Metric
}

func (s BudgetSpec) window() BudgetWindow {
	if s.Window == "" {
		return BudgetMonth
	}
	return s.Window
}

func (s BudgetSpec) timezone() string {
	if s.Timezone == "" {
		return "UTC"
	}
	return s.Timezone
}

// locations holds the *time.Location of each budget time zone loaded, so a window costs no zone parse.
var locations sync.Map

// budgetLocation loads the named zone once. A name that does not load (validate refuses one) is UTC.
func budgetLocation(name string) *time.Location {
	if l, ok := locations.Load(name); ok {
		return l.(*time.Location)
	}
	loc, err := time.LoadLocation(name)
	if err != nil || name == "Local" {
		return time.UTC
	}
	locations.Store(name, loc)
	return loc
}
