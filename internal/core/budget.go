// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package core

import (
	"bytes"
	"context"
	"encoding/json"
	"slices"
	"sync"
	"time"
	_ "time/tzdata" // the zone database in the binary, so a budget's timezone loads the same on every host
	"unicode"
	"unicode/utf8"
)

// budgets: the budget kind, its spec, and the shapes the budget routes and the budget store share.

const (
	KindBudget   Kind = "budget"
	KindCapacity Kind = "capacity" // change log only: a learned limit reset
	KindHold     Kind = "hold"     // change log only: a billing hold released
	KindBills    Kind = "bills"    // change log only: vendor bills imported
)

const (
	MaxBudgetsPerProject = 1000
	MaxBudgetBuckets     = 100000 // buckets per budget per window
	MaxBucketValue       = 128    // characters in one bucket value or bucket_limits key
)

// BudgetDim is a dimension a budget splits its count by: vendor, model, group, operation, tenant.
type BudgetDim string

const (
	BudgetDimGroup     BudgetDim = "group"
	BudgetDimModel     BudgetDim = "model"
	BudgetDimOperation BudgetDim = "operation"
	BudgetDimTenant    BudgetDim = "tenant"
	BudgetDimVendor    BudgetDim = "vendor"
)

// BudgetDims is the fixed order of dimensions in a bucket name: "tenant=a,vendor=b".
var BudgetDims = []BudgetDim{BudgetDimGroup, BudgetDimModel, BudgetDimOperation, BudgetDimTenant, BudgetDimVendor}

// BudgetMetric is what a budget counts.
type BudgetMetric string

const (
	BudgetUSD    BudgetMetric = "usd"
	BudgetTokens BudgetMetric = "tokens"
	BudgetCalls  BudgetMetric = "calls"
)

// BudgetWindow is how long a budget's count runs before it starts again.
type BudgetWindow string

const (
	BudgetDay   BudgetWindow = "day"
	BudgetWeek  BudgetWindow = "week"
	BudgetMonth BudgetWindow = "month"
	BudgetTotal BudgetWindow = "total"
)

// BudgetMode says whether a budget acts on calls or only counts them.
type BudgetMode string

const (
	BudgetEnforce BudgetMode = "enforce"
	BudgetObserve BudgetMode = "observe"
)

// BudgetFail is what a budget does when its state cannot be read.
type BudgetFail string

const (
	BudgetFailDefault BudgetFail = ""
	BudgetFailOpen    BudgetFail = "open"
	BudgetFailClosed  BudgetFail = "closed"
)

// BudgetLevel is the state of a bucket, or of a budget (its worst bucket, or counting).
type BudgetLevel string

const (
	BudgetLevelOK        BudgetLevel = "ok"        // below the first alert_at
	BudgetLevelAlert     BudgetLevel = "alert"     // at or above an alert_at, below the limit
	BudgetLevelExhausted BudgetLevel = "exhausted" // spent equals the limit, or above it for a hard budget
	BudgetLevelOver      BudgetLevel = "over"      // a soft budget spent past its limit
	BudgetLevelCounting  BudgetLevel = "counting"  // the budget's recount has not finished
)

// BudgetAlertKind is why an alert fired.
type BudgetAlertKind string

const (
	BudgetAlertThreshold     BudgetAlertKind = "threshold"
	BudgetAlertExhausted     BudgetAlertKind = "exhausted"
	BudgetAlertOver          BudgetAlertKind = "over"
	BudgetAlertBlocked       BudgetAlertKind = "blocked"
	BudgetAlertSwitched      BudgetAlertKind = "switched" // a spent bucket's first call ran on the cheaper model
	BudgetAlertForecast      BudgetAlertKind = "forecast"
	BudgetAlertVendorBilling BudgetAlertKind = "vendor_billing"
	BudgetAlertUnbucketed    BudgetAlertKind = "unbucketed" // a value fell in no bucket: too long, odd, or past MaxBudgetBuckets
)

// BudgetScope selects ledger rows. Values in a field are OR, fields are AND. An empty field selects all.
type BudgetScope struct {
	Vendor    []string `json:"vendor,omitempty"`
	Model     []string `json:"model,omitempty"`
	Group     []string `json:"group,omitempty"`
	Operation []string `json:"operation,omitempty"`
	Tenant    []string `json:"tenant,omitempty"`
	Payer     []string `json:"payer,omitempty"`  // "operator" or "tenant", the values of CallRow.Payer
	Caller    []string `json:"caller,omitempty"` // the key or person that made the call, the values of CallRow.Caller
}

// BudgetSpec is the spec of a budget object: a cap on what one slice of traffic spends.
type BudgetSpec struct {
	Match        BudgetScope        `json:"match,omitzero"`
	Exclude      BudgetScope        `json:"exclude,omitzero"`
	SplitBy      []BudgetDim        `json:"split_by,omitempty"`
	Metric       BudgetMetric       `json:"metric,omitempty"`        // default usd
	Limit        float64            `json:"limit"`                   // per bucket, in the metric's unit
	BucketLimits map[string]float64 `json:"bucket_limits,omitempty"` // key: the bare value of the one split_by dimension, such as t-big, not tenant=t-big
	Window       BudgetWindow       `json:"window,omitempty"`        // default month
	Timezone     string             `json:"timezone,omitempty"`      // IANA name, default UTC
	StartsAt     *time.Time         `json:"starts_at,omitempty"`     // window total only, and required there
	AlertAt      []float64          `json:"alert_at,omitempty"`      // empty means [0.8]
	Notify       []string           `json:"notify,omitempty"`        // channel names
	Hard         bool               `json:"hard,omitempty"`
	Mode         BudgetMode         `json:"mode,omitempty"`         // default enforce
	Fail         BudgetFail         `json:"fail,omitempty"`         // "" means open for soft, closed for hard
	SwitchTo     string             `json:"switch_to,omitempty"`    // a model: spent with no vendor left, calls run on it
	Exempt       []BudgetExemption  `json:"exempt,omitempty"`       // models that do not count until a date
	FormerNames  BudgetFormerNames  `json:"former_names,omitempty"` // renames: rows under a former name count as the current one
	Note         string             `json:"note,omitempty"`
}

// BudgetExemption: calls on these models do not count toward the budget while they start before Until.
type BudgetExemption struct {
	Models []string  `json:"models"`
	Until  time.Time `json:"until"` // RFC 3339
}

// Defaults returns a copy with every default filled: metric usd, window month, timezone UTC,
// mode enforce, alert_at [0.8], and fail open for a soft budget or closed for a hard one.
func (s BudgetSpec) Defaults() BudgetSpec {
	if s.Metric == "" {
		s.Metric = BudgetUSD
	}
	if s.Window == "" {
		s.Window = BudgetMonth
	}
	if s.Timezone == "" {
		s.Timezone = "UTC"
	}
	if s.Mode == "" {
		s.Mode = BudgetEnforce
	}
	if len(s.AlertAt) == 0 {
		s.AlertAt = []float64{0.8}
	} else {
		s.AlertAt = slices.Clone(s.AlertAt)
	}
	if s.Fail == BudgetFailDefault {
		s.Fail = BudgetFailOpen
		if s.Hard {
			s.Fail = BudgetFailClosed
		}
	}
	return s
}

// CallScope is what the call path knows about a call when it asks which budgets apply.
type CallScope struct{ Project, Group, Operation, Variant, Model, Tenant, Caller string }

// BudgetSwitch says the resolver moved a call to a cheaper model: the budgets named were spent
// and no vendor was left. Those budgets count the call and never act on it.
type BudgetSwitch struct {
	From    string   `json:"from"`    // the model the call left
	To      string   `json:"to"`      // the model it runs on
	Budgets []string `json:"budgets"` // sorted
}

// QualityFloor says whether a model may serve an operation's calls after a budget switch. The
// evals workstream implements it; nil means no operation has a floor.
type QualityFloor interface {
	// Clears is true when the operation has no quality floor, or when model clears it.
	Clears(ctx context.Context, project, operation, model string) (bool, error)
}

// BudgetModelOf reads an operation spec's budget_model with an anonymous decode, as captureView
// reads the capture settings; ok is false when the spec does not decode. Empty or null reads "".
func BudgetModelOf(spec json.RawMessage) (model string, ok bool) {
	// Anonymous on purpose, as in captureView: only the one field is read.
	var v struct {
		BudgetModel string `json:"budget_model"`
	}
	if t := bytes.TrimSpace(spec); len(t) > 0 && json.Unmarshal(t, &v) != nil {
		return "", false
	}
	return v.BudgetModel, true
}

// ValidBucketValue reports whether v may name a bucket: at most MaxBucketValue characters,
// each printable (unicode.IsPrint) and none a comma.
func ValidBucketValue(v string) bool {
	if !utf8.ValidString(v) || utf8.RuneCountInString(v) > MaxBucketValue {
		return false
	}
	for _, r := range v {
		if r == ',' || !unicode.IsPrint(r) {
			return false
		}
	}
	return true
}

func (s *BudgetSpec) validate(p *problems) {
	if !(s.Limit > 0) {
		p.add("limit", "must be above 0")
	}
	if len(s.SplitBy) > 2 {
		p.add("split_by", "may name at most 2 dimensions, got %d", len(s.SplitBy))
	}
	for i, d := range s.SplitBy {
		switch {
		case !slices.Contains(BudgetDims, d):
			p.add("split_by", "unknown dimension %q; use group, model, operation, tenant or vendor", d)
		case slices.Contains(s.SplitBy[:i], d):
			p.add("split_by", "names %s twice", d)
		}
	}
	switch s.Metric {
	case "", BudgetUSD, BudgetTokens, BudgetCalls:
	default:
		p.add("metric", "must be usd, tokens or calls, got %q", s.Metric)
	}
	switch s.Window {
	case "", BudgetDay, BudgetWeek, BudgetMonth, BudgetTotal:
	default:
		p.add("window", "must be day, week, month or total, got %q", s.Window)
	}
	switch s.Mode {
	case "", BudgetEnforce, BudgetObserve:
	default:
		p.add("mode", "must be enforce or observe, got %q", s.Mode)
	}
	switch s.Fail {
	case BudgetFailDefault, BudgetFailOpen, BudgetFailClosed:
	default:
		p.add("fail", "must be open or closed, got %q", s.Fail)
	}
	if s.Timezone != "" && !validZone(s.Timezone) {
		p.add("timezone", "must be an IANA time zone name, got %q", s.Timezone)
	}
	switch {
	case s.Window == BudgetTotal && s.StartsAt == nil:
		p.add("starts_at", "is required with window total")
	case s.Window != BudgetTotal && s.StartsAt != nil:
		p.add("starts_at", "is allowed only with window total")
	}
	if len(s.AlertAt) > 5 {
		p.add("alert_at", "may list at most 5 values, got %d", len(s.AlertAt))
	}
	for i, a := range s.AlertAt {
		if !(a > 0 && a <= 1) {
			p.add("alert_at", "each value must be above 0 and at most 1, got %g", a)
		}
		if i > 0 && !(a > s.AlertAt[i-1]) {
			p.add("alert_at", "must be sorted from low to high with no value twice, got %g after %g", a, s.AlertAt[i-1])
		}
	}
	if len(s.Notify) > 5 {
		p.add("notify", "may name at most 5 channels, got %d", len(s.Notify))
	}
	for i, ch := range s.Notify {
		switch {
		case !ValidName(ch):
			p.add("notify", "%q is not a channel name", ch)
		case slices.Contains(s.Notify[:i], ch):
			p.add("notify", "names %s twice", ch)
		}
	}
	s.Match.validate(p, "match")
	s.Exclude.validate(p, "exclude")
	for _, f := range s.Match.fields() {
		other := s.Exclude.field(f.name)
		for _, v := range f.values {
			if slices.Contains(other, v) {
				p.add("match."+f.name, "match.%s and exclude.%s both name %s", f.name, f.name, v)
			}
		}
	}
	if len(s.BucketLimits) > 0 {
		if len(s.SplitBy) != 1 {
			p.add("bucket_limits", "needs exactly one split_by dimension, got %d", len(s.SplitBy))
		}
		if len(s.BucketLimits) > 1000 {
			p.add("bucket_limits", "may hold at most 1000 keys, got %d", len(s.BucketLimits))
		}
		for _, k := range sortedKeys(s.BucketLimits) {
			if k == "" || !ValidBucketValue(k) {
				p.add("bucket_limits", "key %q must be 1 to %d printable characters with no comma", k, MaxBucketValue)
			}
			if !(s.BucketLimits[k] > 0) {
				p.add("bucket_limits", "the limit of %q must be above 0", k)
			}
		}
	}
	if s.Hard && s.Mode == BudgetObserve {
		p.add("hard", "a hard budget in observe mode can never block")
	}
	if s.SwitchTo != "" {
		if !ValidName(s.SwitchTo) {
			p.add("switch_to", "must be a model name, got %q", s.SwitchTo)
		}
		if s.Mode == BudgetObserve {
			p.add("switch_to", "a budget in observe mode never switches")
		}
		if len(s.Match.Vendor) > 0 || len(s.Match.Payer) > 0 || len(s.Exclude.Vendor) > 0 || len(s.Exclude.Payer) > 0 ||
			slices.Contains(s.SplitBy, BudgetDimVendor) {
			p.add("switch_to", "switch_to needs a budget on what the call is, not on a vendor or payer")
		}
	}
	s.validateExempt(p)
	s.FormerNames.validate(p)
}

// zones holds the time zone names time.LoadLocation has loaded, so decoding a project's budgets does not read
// the zone files again on every write and snapshot. Only names that load are kept, so it stays small.
var zones sync.Map

// validZone reports whether time.LoadLocation loads name. Local is refused: it is the zone of the host a
// process runs on, so two processes in different zones would start a window at different times.
func validZone(name string) bool {
	if name == "Local" {
		return false
	}
	if _, ok := zones.Load(name); ok {
		return true
	}
	if _, err := time.LoadLocation(name); err != nil {
		return false
	}
	zones.Store(name, true)
	return true
}

// scopeField is one field of a BudgetScope, by its JSON name.
type scopeField struct {
	name   string
	values []string
}

// fields lists the scope's fields in JSON order.
func (s *BudgetScope) fields() []scopeField {
	return []scopeField{
		{"vendor", s.Vendor}, {"model", s.Model}, {"group", s.Group},
		{"operation", s.Operation}, {"tenant", s.Tenant}, {"payer", s.Payer}, {"caller", s.Caller},
	}
}

// field returns the values of the field with this JSON name.
func (s *BudgetScope) field(name string) []string {
	for _, f := range s.fields() {
		if f.name == name {
			return f.values
		}
	}
	return nil
}

func (s *BudgetScope) validate(p *problems, field string) {
	for _, f := range s.fields() {
		name := field + "." + f.name
		for _, v := range f.values {
			switch f.name {
			case "tenant", "caller":
				if !ValidBucketValue(v) {
					p.add(name, "%q must be at most %d printable characters with no comma", v, MaxBucketValue)
				}
			case "payer":
				if v != PayerOperator && v != PayerTenant {
					p.add(name, "must be operator or tenant, got %q", v)
				}
			default:
				if !ValidName(v) {
					p.add(name, "%q is not a %s name", v, f.name)
				}
			}
		}
	}
}

// BudgetKey names one budget's count in one window.
type BudgetKey struct {
	Budget      string    `json:"budget"`
	DefHash     string    `json:"def_hash"`
	WindowStart time.Time `json:"window_start"`
}

// BudgetCount is what BudgetState reads for one BudgetKey.
type BudgetCount struct {
	Key      BudgetKey
	Counting bool               // a budget_defs row exists for (budget, def_hash) with counted_at null
	Buckets  map[string]float64 // spent per bucket, from budget_spend
}

// BudgetDef is one definition of a budget the counter has seen: a budget gets a new one each time
// what it counts changes.
type BudgetDef struct {
	Budget    string     `json:"budget"`
	DefHash   string     `json:"def_hash"`
	CreatedAt time.Time  `json:"created_at"`
	CountedAt *time.Time `json:"counted_at,omitempty"`
}

// BudgetBucket is one bucket of a budget in its current window.
type BudgetBucket struct {
	Bucket    string          `json:"bucket"`
	Spent     float64         `json:"spent"`
	Limit     float64         `json:"limit"`
	Used      float64         `json:"used"`      // spent / limit
	Remaining float64         `json:"remaining"` // limit - spent, at least 0
	State     BudgetLevel     `json:"state"`
	Forecast  *BudgetForecast `json:"forecast,omitempty"`
}

// BudgetStatus is one budget as listBudgets (no Buckets) and getBudget answer it.
type BudgetStatus struct {
	Name           string              `json:"name"`
	Spec           BudgetSpec          `json:"spec"` // with defaults
	DefHash        string              `json:"def_hash"`
	State          BudgetLevel         `json:"state"`
	WindowStart    time.Time           `json:"window_start"`
	ResetsAt       *time.Time          `json:"resets_at,omitempty"` // none for total
	Spent          float64             `json:"spent"`               // the sum of the buckets, or the one bucket asked for
	Limit          float64             `json:"limit"`
	Used           float64             `json:"used"`
	BucketCounts   map[BudgetLevel]int `json:"bucket_counts"`
	Buckets        []BudgetBucket      `json:"buckets,omitempty"`
	NextCursor     string              `json:"next_cursor,omitempty"`
	Forecast       *BudgetForecast     `json:"forecast,omitempty"` // the bucket closest to running out
	Bounds         *BudgetBounds       `json:"bounds,omitempty"`   // hard budgets
	UntrustedSpent *float64            `json:"untrusted_spent,omitempty"`
}

// BudgetBucketFilter selects one page of a budget's buckets.
type BudgetBucketFilter struct {
	Project, Budget string
	Bucket          string // one bucket only, when set
	Cursor          string
	Limit           int // 0 means 100, at most 1000
	Now             time.Time
}

// BudgetBounds says how far a hard budget may miss its limit, either way.
type BudgetBounds struct {
	InFlight          int     `json:"in_flight"`          // tries in flight across live leases
	OvershootEstimate float64 `json:"overshoot_estimate"` // in_flight x (p99 - p95) of the last 200 counted tries in scope
	EarlyRefusalMax   float64 `json:"early_refusal_max"`  // the largest sum of unused live leases on one bucket
}

// BudgetForecast says when a bucket runs out at its recent rate.
type BudgetForecast struct {
	Bucket          string     `json:"bucket"`
	Spent           float64    `json:"spent"`
	Remaining       float64    `json:"remaining"`
	RatePerDay      float64    `json:"rate_per_day"`
	Since           time.Time  `json:"since"`                 // start of the period the rate is measured over
	RunsOutAt       *time.Time `json:"runs_out_at,omitempty"` // none when the rate is 0
	RunsOutInWindow bool       `json:"runs_out_in_window"`    // before the window ends; for total, within 7 days
}

// BudgetExplain is how a budget counts, and how its counter compares with the ledger.
type BudgetExplain struct {
	Name        string    `json:"name"`
	Sentence    string    `json:"sentence"`
	SQL         string    `json:"sql"`
	WindowStart time.Time `json:"window_start"`
	Counter     float64   `json:"counter"`
	Ledger      float64   `json:"ledger"`
	Drift       float64   `json:"drift"` // counter - ledger
}

// BudgetPreview is what a budget spec would have done over the ledger's recent windows.
type BudgetPreview struct {
	Windows []BudgetPreviewWindow `json:"windows"` // the current window first, then the previous one
}

// BudgetPreviewWindow is one window of a preview.
type BudgetPreviewWindow struct {
	Start   time.Time             `json:"start"`
	End     *time.Time            `json:"end,omitempty"`
	Buckets []BudgetPreviewBucket `json:"buckets"`
}

// BudgetPreviewBucket is one bucket of a preview window.
type BudgetPreviewBucket struct {
	Bucket          string           `json:"bucket"`
	Spent           float64          `json:"spent"`
	Limit           float64          `json:"limit"`
	Crossed         []BudgetCrossing `json:"crossed"` // each alert_at reached, with when; [] when none, never nil
	Days            []BudgetBurnDay  `json:"days"`    // the burn: cumulative spend at the end of each day that had spend, oldest first; [] when none, never nil
	ExhaustedAt     *time.Time       `json:"exhausted_at,omitempty"`
	CallsAfterLimit int              `json:"calls_after_limit"` // a hard budget blocks them, a soft one reroutes or marks them over, a switch moves them to its model
}

// BudgetBurnDay is a preview bucket's spend from the window's start to the end of one day.
type BudgetBurnDay struct {
	Day   string  `json:"day"`   // YYYY-MM-DD in the budget's timezone
	Spent float64 `json:"spent"` // cumulative since the window started
}

// BudgetCrossing is one alert_at a preview bucket reached, and when.
type BudgetCrossing struct {
	Fraction float64   `json:"fraction"`
	At       time.Time `json:"at"`
}

// BudgetCheck says how the budgets would treat one call of an operation now.
type BudgetCheck struct {
	Operation  string           `json:"operation"`
	Tenant     string           `json:"tenant,omitempty"`
	WouldAdmit bool             `json:"would_admit"`         // false when every route entry is covered by a row whose would_admit is false and whose budget did not switch the call
	SwitchTo   string           `json:"switch_to,omitempty"` // the model the call would run on, when a switch applies
	Budgets    []BudgetCheckRow `json:"budgets"`
}

// BudgetCheckRow is one budget a checked call would add to.
type BudgetCheckRow struct {
	Budget     string       `json:"budget"`
	Bucket     string       `json:"bucket"`
	Metric     BudgetMetric `json:"metric"`
	Spent      float64      `json:"spent"`
	Limit      float64      `json:"limit"`
	Remaining  float64      `json:"remaining"`
	Hard       bool         `json:"hard"`
	Mode       BudgetMode   `json:"mode"`
	WouldAdmit bool         `json:"would_admit"`
	ResetsAt   *time.Time   `json:"resets_at,omitempty"`
}

// BudgetAlert is one alert, claimed once in budget_alerts and sent as a notification's Data.
// A vendor_billing alert has Budget and DefHash "", Bucket "vendor=<vendor>,key_id=<key id>"
// and WindowStart the start of its UTC hour.
type BudgetAlert struct {
	ID            int64           `json:"id"`
	Project       string          `json:"project"`
	Budget        string          `json:"budget"`
	DefHash       string          `json:"def_hash"`
	Bucket        string          `json:"bucket"`
	WindowStart   time.Time       `json:"window_start"`
	Kind          BudgetAlertKind `json:"kind"`
	Fraction      float64         `json:"fraction"` // the alert_at value for threshold, else 0; column threshold
	Spent         float64         `json:"spent"`
	Limit         float64         `json:"limit"`
	Metric        BudgetMetric    `json:"metric,omitempty"`
	Mode          BudgetMode      `json:"mode,omitempty"`
	RunsOutAt     *time.Time      `json:"runs_out_at,omitempty"` // forecast
	Vendor        string          `json:"vendor,omitempty"`      // vendor_billing
	KeyID         string          `json:"key_id,omitempty"`      // vendor_billing
	Model         string          `json:"model,omitempty"`       // switched: the model the calls run on
	FiredAt       time.Time       `json:"fired_at"`
	DeliveredAt   *time.Time      `json:"delivered_at,omitempty"`
	DeliveryError string          `json:"delivery_error,omitempty"`
}

// BudgetAlertFilter selects one page of a project's alerts, newest first.
type BudgetAlertFilter struct {
	Project string
	Budget  string          // "" for every budget
	Kind    BudgetAlertKind // "" for every kind
	Before  int64           // only ids below it; 0 starts at the newest
	Limit   int             // 0 means 100, at most 1000
}

// LeaseRequest asks for a share of a hard bucket's money for this process.
type LeaseRequest struct {
	Project, Budget, DefHash, Bucket string
	WindowStart                      time.Time
	Node                             string
	Limit                            float64 // the bucket's limit
	Want                             float64 // the hold plus one slice
	Pending                          float64 // this process's tries not yet counted
	InFlight                         int     // this process's tries in flight on the bucket
}

// LeaseGrant is what a lease request got.
type LeaseGrant struct {
	Amount    float64 // the unused lease this process now holds
	Spent     float64 // budget_spend.spent, read under the row lock
	Others    float64 // the other processes' live leases (unused plus pending)
	ExpiresAt time.Time
}

// TryCost is one counted try, for the hold estimate.
type TryCost struct {
	Project, Operation, Model, Vendor string
	CostUSD                           float64
	Tokens                            int64 // input + cache read + cache write + long cache write + reasoning + output; -1 when not known
	StartedAt                         time.Time
}
