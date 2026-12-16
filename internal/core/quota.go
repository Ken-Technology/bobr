// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package core

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"math"
	"slices"
	"strings"
)

// A quota is a budget limited to one caller (the key or person that made a call) or one tenant. Each caller or
// tenant gets its own budget, named for it, so each has its own bar and its own limit. A tenant is only a name
// callers send, so a quota is all it gets.

// QuotaAction is what a quota does at its limit.
type QuotaAction string

const (
	QuotaBlock  QuotaAction = "block"  // a hard budget: the call is refused
	QuotaSwitch QuotaAction = "switch" // the call runs on the cheaper model switch_to
	QuotaAlert  QuotaAction = "alert"  // observe: the call goes ahead, and the quota alerts
)

// MaxQuotaNames is the most callers and tenants one quota write names.
const MaxQuotaNames = 1000

// maxQuotaSlug is the most characters of a name kept in its quota's budget name.
const maxQuotaSlug = 48

// QuotaPrefix starts the name of every quota's budget (QuotaBudgetName). A budget so named always has a quota's
// shape (QuotaOf): the store refuses any other.
const QuotaPrefix = "quota."

// Quota is one quota as the quota routes show it. SpentUSD is what its caller or tenant has spent in the quota's
// current window, and Share is that over the limit.
type Quota struct {
	Budget   string       `json:"budget"`
	Caller   string       `json:"caller,omitempty"`
	Tenant   string       `json:"tenant,omitempty"`
	LimitUSD float64      `json:"limit_usd"`
	Window   BudgetWindow `json:"window"`
	AlertAt  float64      `json:"alert_at"`
	AtLimit  QuotaAction  `json:"at_limit"`
	SwitchTo string       `json:"switch_to,omitempty"`
	SpentUSD float64      `json:"spent_usd"`
	Share    float64      `json:"share"`
}

// QuotaRequest sets one quota on each caller and tenant it names.
type QuotaRequest struct {
	Callers  []string     `json:"callers,omitempty"`
	Tenants  []string     `json:"tenants,omitempty"`
	LimitUSD float64      `json:"limit_usd"`
	Window   BudgetWindow `json:"window"`
	AlertAt  *float64     `json:"alert_at,omitempty"`
	AtLimit  QuotaAction  `json:"at_limit"`
	SwitchTo string       `json:"switch_to,omitempty"`
}

// Check refuses a request the quota routes cannot write, with ErrInvalid.
func (r QuotaRequest) Check() error {
	n := len(r.Callers) + len(r.Tenants)
	switch {
	case n == 0:
		return Errorf(ErrInvalid, "name at least one caller or tenant")
	case n > MaxQuotaNames:
		return Errorf(ErrInvalid, "at most %d callers and tenants in one write, not %d", MaxQuotaNames, n)
	}
	for _, list := range []struct {
		field  string
		values []string
	}{{"caller", r.Callers}, {"tenant", r.Tenants}} {
		seen := make(map[string]bool, len(list.values))
		for _, v := range list.values {
			switch {
			case v == "":
				return Errorf(ErrInvalid, "a %s name must not be empty", list.field)
			case !ValidBucketValue(v):
				return Errorf(ErrInvalid, "%s %q must be at most %d printable characters with no comma", list.field, v, MaxBucketValue)
			case seen[v]:
				return Errorf(ErrInvalid, "%s %q is named twice", list.field, v)
			}
			seen[v] = true
		}
	}
	switch {
	case math.IsNaN(r.LimitUSD) || math.IsInf(r.LimitUSD, 0) || r.LimitUSD <= 0:
		return Errorf(ErrInvalid, "limit_usd must be a number above 0")
	case r.Window != BudgetDay && r.Window != BudgetMonth:
		return Errorf(ErrInvalid, "window must be day or month, not %q", r.Window)
	case r.AlertAt != nil && (!(*r.AlertAt > 0) || *r.AlertAt >= 1):
		return Errorf(ErrInvalid, "alert_at must be above 0 and below 1")
	case r.AtLimit != QuotaBlock && r.AtLimit != QuotaSwitch && r.AtLimit != QuotaAlert:
		return Errorf(ErrInvalid, "at_limit must be block, switch or alert, not %q", r.AtLimit)
	case r.AtLimit == QuotaSwitch && r.SwitchTo == "":
		return Errorf(ErrInvalid, "switch_to is required when at_limit is switch")
	case r.AtLimit != QuotaSwitch && r.SwitchTo != "":
		return Errorf(ErrInvalid, "switch_to goes only with at_limit switch")
	}
	return nil
}

// QuotaBudgetName is the name of the budget that holds the quota of one caller or tenant (field "caller" or
// "tenant"): quota.<field>.<slug>, the slug being the name lowercased with each run of other characters than a-z
// and 0-9 one dash, at most 48 characters. When the slug is not the name itself, the first 8 hex characters of
// the name's SHA-256 follow after a dot, so two names never share a budget.
func QuotaBudgetName(field, value string) string {
	var b strings.Builder
	dash := false
	for _, r := range strings.ToLower(value) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			if dash && b.Len() > 0 {
				b.WriteByte('-')
			}
			b.WriteRune(r)
			dash = false
			continue
		}
		dash = true
	}
	slug := b.String()
	if len(slug) > maxQuotaSlug {
		slug = strings.TrimRight(slug[:maxQuotaSlug], "-")
	}
	prefix := QuotaPrefix + field + "."
	if slug == value {
		return prefix + slug
	}
	sum := sha256.Sum256([]byte(value))
	tag := hex.EncodeToString(sum[:])[:8]
	if slug == "" {
		return prefix + tag
	}
	return prefix + slug + "." + tag
}

const quotaAlertDefault = 0.8 // the alert of a quota whose budget names none

// QuotaSpec is the budget spec of one quota: base (the stored budget of that name, or a zero spec) with every field
// a quota decides set from r, and notify, note, timezone, fail and exempt kept as a person set them.
func QuotaSpec(base BudgetSpec, field, value string, r QuotaRequest) BudgetSpec {
	s := base
	s.Match, s.Exclude = BudgetScope{}, BudgetScope{}
	if field == "tenant" {
		s.Match.Tenant = []string{value}
	} else {
		s.Match.Caller = []string{value}
	}
	s.SplitBy, s.BucketLimits, s.StartsAt = nil, nil, nil
	s.Metric, s.Limit, s.Window = BudgetUSD, r.LimitUSD, r.Window
	s.AlertAt = nil
	// A budget that names no alert alerts at quotaAlertDefault: asked for that again, it names none still, so a quota
	// set again as it reads is no change.
	if r.AlertAt != nil && (*r.AlertAt != quotaAlertDefault || len(base.AlertAt) > 0) {
		s.AlertAt = []float64{*r.AlertAt}
	}
	s.Hard, s.Mode, s.SwitchTo = false, "", ""
	switch r.AtLimit {
	case QuotaBlock:
		s.Hard = true
	case QuotaSwitch:
		s.SwitchTo = r.SwitchTo
	case QuotaAlert:
		s.Mode = BudgetObserve
	}
	return s
}

// QuotaOf reads a budget as a quota, with SpentUSD and Share zero: true when its name is the quota name of its one
// caller or tenant and its spec has a quota's shape. A budget whose name starts with QuotaPrefix is always in this
// shape, a budget stored before that rule aside; any other budget is not a quota. It reads a spec the same with or
// without its defaults filled.
func QuotaOf(name string, spec BudgetSpec) (Quota, bool) {
	m := spec.Match
	var field, value string
	switch {
	case len(m.Caller) == 1 && len(m.Tenant) == 0:
		field, value = "caller", m.Caller[0]
	case len(m.Tenant) == 1 && len(m.Caller) == 0:
		field, value = "tenant", m.Tenant[0]
	default:
		return Quota{}, false
	}
	w := spec.window()
	if len(m.Vendor)+len(m.Model)+len(m.Group)+len(m.Operation)+len(m.Payer) > 0 || !spec.Exclude.empty() ||
		len(spec.SplitBy) > 0 || len(spec.BucketLimits) > 0 || spec.metric() != BudgetUSD || spec.StartsAt != nil ||
		len(spec.AlertAt) > 1 || (w != BudgetDay && w != BudgetMonth) || name != QuotaBudgetName(field, value) {
		return Quota{}, false
	}
	q := Quota{Budget: name, LimitUSD: spec.Limit, Window: w, AlertAt: quotaAlertDefault, SwitchTo: spec.SwitchTo}
	if field == "caller" {
		q.Caller = value
	} else {
		q.Tenant = value
	}
	if len(spec.AlertAt) == 1 {
		q.AlertAt = spec.AlertAt[0]
	}
	observe := spec.Mode == BudgetObserve
	switch {
	case spec.Hard && !observe && spec.SwitchTo == "":
		q.AtLimit = QuotaBlock
	case !spec.Hard && !observe && spec.SwitchTo != "":
		q.AtLimit = QuotaSwitch
	case !spec.Hard && observe && spec.SwitchTo == "":
		q.AtLimit = QuotaAlert
	default:
		return Quota{}, false
	}
	return q, true
}

// QuotaTitle is the title of the change set a quota write makes: "Set quota for 3 callers", "Set quota for 1
// caller and 2 tenants".
func QuotaTitle(callers, tenants int) string {
	count := func(n int, word string) string {
		if n == 1 {
			return "1 " + word
		}
		return fmt.Sprintf("%d %ss", n, word)
	}
	switch {
	case tenants == 0:
		return "Set quota for " + count(callers, "caller")
	case callers == 0:
		return "Set quota for " + count(tenants, "tenant")
	}
	return "Set quota for " + count(callers, "caller") + " and " + count(tenants, "tenant")
}

// OwnCallers are the callers bobr's own work calls as: evals for online evals, drift checks, calibrations and moves,
// catalog for catalog probes. No key takes one of these names, so bobr's own spend and quotas never mix with a
// key's, and a key is never taken for bobr's own principal.
var OwnCallers = []string{"evals", "catalog"}

// OwnCaller reports whether name is one of OwnCallers.
func OwnCaller(name string) bool { return slices.Contains(OwnCallers, name) }

// OwnCallerError refuses a key name of OwnCallers, with ErrInvalid.
func OwnCallerError(name string) error {
	return Errorf(ErrInvalid, "key name %s is kept for bobr's own calls (evals for its eval runs, catalog for its catalog probes); pick another name", name)
}
