// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package core

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// This file holds the A/B workstream's shared names: the experiment kind and its spec, the project's A/B
// settings, the API types of reports, outcomes and plans, the sums the report computes from, and the store
// interface. Each later A/B task fills its own files and builds on these.

// KindExperiment is an A/B test on one operation.
const KindExperiment Kind = "experiment"

// ExperimentState is where an experiment is in its life. Only the A/B routes and auto-stop change it.
type ExperimentState string

const (
	ExperimentDraft     ExperimentState = "draft"
	ExperimentRunning   ExperimentState = "running"
	ExperimentStopped   ExperimentState = "stopped"
	ExperimentConcluded ExperimentState = "concluded"
)

// UnitKind says which call field an experiment randomizes on.
type UnitKind string

const (
	UnitUnit   UnitKind = "unit"   // X-Bobr-Unit (ResolveInput.UnitKey)
	UnitTenant UnitKind = "tenant" // X-Bobr-Tenant
	UnitEntity UnitKind = "entity" // X-Bobr-Entity
	UnitCall   UnitKind = "call"   // each call on its own
)

// The interval modes.
const (
	ExperimentModeSequential = "sequential" // valid at every look
	ExperimentModeFixed      = "fixed"      // valid once, at the planned size
)

// The directions a metric can be better in.
const (
	BetterLower  = "lower"
	BetterHigher = "higher"
	BetterNone   = "none" // descriptive: never decides
)

// MetricRef names a metric. Better "" means the metric's own direction.
type MetricRef struct {
	Metric string `json:"metric"`
	Better string `json:"better,omitempty"`
}

// Guardrail is a limit on how much worse a treatment arm may be on one metric. MaxWorse is
// absolute, or a share of the control's value when Relative is set (0.25 is 25% worse).
type Guardrail struct {
	Metric   string  `json:"metric"`
	MaxWorse float64 `json:"max_worse"`
	Relative bool    `json:"relative,omitempty"`
}

// ExperimentSpec is the spec of an experiment object. A field left out (a number left at 0)
// takes its default when read through the methods below; the store keeps the spec as written.
type ExperimentSpec struct {
	Operation            string          `json:"operation"`
	Control              string          `json:"control,omitempty"` // "" means "default"
	Unit                 UnitKind        `json:"unit,omitempty"`    // "" means unit
	Primary              MetricRef       `json:"primary"`
	Guardrails           []Guardrail     `json:"guardrails,omitempty"`
	Metrics              []string        `json:"metrics,omitempty"`                // watched; every call metric is always shown
	OutcomeWindowSeconds int             `json:"outcome_window_seconds,omitempty"` // 0 means 604800; else from 60 to 31536000
	MDE                  float64         `json:"mde,omitempty"`                    // 0 means not set
	PlannedUnits         int             `json:"planned_units,omitempty"`          // per arm; 0 means not set
	Alpha                float64         `json:"alpha,omitempty"`                  // 0 means 0.05
	Mode                 string          `json:"mode,omitempty"`                   // "" means sequential
	AutoStop             *bool           `json:"auto_stop,omitempty"`              // nil means true
	State                ExperimentState `json:"state,omitempty"`                  // "" means draft
	StartedAt            *time.Time      `json:"started_at,omitempty"`
	EndedAt              *time.Time      `json:"ended_at,omitempty"`
	EndReason            string          `json:"end_reason,omitempty"` // "stopped by <who>", "guardrail <metric>" or "concluded"
	Shipped              string          `json:"shipped,omitempty"`    // the variant a conclude shipped
}

// The defaults of an experiment spec.
const (
	defaultOutcomeWindowSeconds = 604800 // seven days
	defaultExperimentAlpha      = 0.05
)

// WithDefaults returns s with every default filled: control "default", unit "unit", alpha 0.05,
// mode "sequential", auto_stop true, outcome_window_seconds 604800, state "draft". MDE and
// PlannedUnits have no default. Readers call it; the store never stores its result.
func (s ExperimentSpec) WithDefaults() ExperimentSpec {
	if s.Control == "" {
		s.Control = DefaultVariant
	}
	if s.Unit == "" {
		s.Unit = UnitUnit
	}
	if s.Alpha == 0 {
		s.Alpha = defaultExperimentAlpha
	}
	if s.Mode == "" {
		s.Mode = ExperimentModeSequential
	}
	if s.AutoStop == nil {
		on := true
		s.AutoStop = &on
	}
	if s.OutcomeWindowSeconds == 0 {
		s.OutcomeWindowSeconds = defaultOutcomeWindowSeconds
	}
	if s.State == "" {
		s.State = ExperimentDraft
	}
	return s
}

// knownState reports whether st is one of the four experiment states.
func knownState(st ExperimentState) bool {
	switch st {
	case ExperimentDraft, ExperimentRunning, ExperimentStopped, ExperimentConcluded:
		return true
	}
	return false
}

func (s *ExperimentSpec) validate(p *problems) {
	switch {
	case s.Operation == "":
		p.add("operation", "is required")
	case !ValidName(s.Operation):
		p.add("operation", "must be an operation name, got %q", s.Operation)
	}
	if s.Control != "" && !ValidName(s.Control) {
		p.add("control", "must be a variant name, got %q", s.Control)
	}
	switch s.Unit {
	case "", UnitUnit, UnitTenant, UnitEntity, UnitCall:
	default:
		p.add("unit", "must be unit, tenant, entity or call, got %q", s.Unit)
	}
	if s.State != "" && !knownState(s.State) {
		p.add("state", "must be draft, running, stopped or concluded, got %q", s.State)
	}
	switch s.Mode {
	case "", ExperimentModeSequential, ExperimentModeFixed:
	default:
		p.add("mode", "must be sequential or fixed, got %q", s.Mode)
	}

	deciding := func(field, name string) {
		switch {
		case name == "":
			p.add(field, "is required")
		case !ValidMetricName(name):
			p.add(field, "unknown metric %q", name)
		case slices.Contains(DescriptiveMetricNames, name):
			p.add(field, "%s is descriptive and never decides", name)
		}
	}
	deciding("primary.metric", s.Primary.Metric)
	switch s.Primary.Better {
	case "", BetterLower, BetterHigher:
	default:
		p.add("primary.better", "must be lower or higher, got %q", s.Primary.Better)
	}
	for i, g := range s.Guardrails {
		field := fmt.Sprintf("guardrails[%d]", i)
		deciding(field+".metric", g.Metric)
		if !(g.MaxWorse > 0) {
			p.add(field+".max_worse", "must be above 0")
		}
	}
	for i, m := range s.Metrics {
		if !ValidMetricName(m) {
			p.add(fmt.Sprintf("metrics[%d]", i), "unknown metric %q", m)
		}
	}

	if s.Alpha != 0 && !(s.Alpha > 0 && s.Alpha <= 0.2) {
		p.add("alpha", "must be above 0 and at most 0.2")
	}
	if s.MDE != 0 && !(s.MDE > 0 && s.MDE < 1) {
		p.add("mde", "must be above 0 and below 1")
	}
	if s.PlannedUnits < 0 {
		p.add("planned_units", "must be >= 0")
	}
	if s.OutcomeWindowSeconds != 0 && (s.OutcomeWindowSeconds < 60 || s.OutcomeWindowSeconds > maxOutcomeWindowSeconds) {
		p.add("outcome_window_seconds", "must be 0, or from 60 to %d", maxOutcomeWindowSeconds)
	}

	// The lifecycle fields follow the state, defaults applied. An unknown state is refused above.
	if st := s.WithDefaults().State; knownState(st) {
		started := st != ExperimentDraft
		ended := st == ExperimentStopped || st == ExperimentConcluded
		switch {
		case started && s.StartedAt == nil:
			p.add("started_at", "is required when the state is %s", st)
		case !started && s.StartedAt != nil:
			p.add("started_at", "must not be set when the state is %s", st)
		}
		switch {
		case ended && s.EndedAt == nil:
			p.add("ended_at", "is required when the state is %s", st)
		case !ended && s.EndedAt != nil:
			p.add("ended_at", "must not be set when the state is %s", st)
		}
		switch {
		case s.Shipped == "":
		case st != ExperimentConcluded:
			p.add("shipped", "may be set only when the state is concluded")
		case !ValidName(s.Shipped):
			p.add("shipped", "must be a variant name, got %q", s.Shipped)
		}
	}
	if len(s.EndReason) > 256 || !utf8.ValidString(s.EndReason) || strings.ContainsFunc(s.EndReason, unicode.IsControl) {
		p.add("end_reason", "must be at most 256 bytes of valid UTF-8, with no control characters")
	}
}

// CallMetricNames are the metrics read from the ledger, in the order a report lists them.
var CallMetricNames = []string{"cost_per_call", "cost_per_ok_call", "error_rate", "fallback_rate",
	"latency_ms", "ttft_ms", "input_tokens", "output_tokens", "reasoning_tokens", "cache_read_share",
	"response_cache_hit_rate", "calls_per_unit", "latency_p50", "latency_p95", "ttft_p95"}

// DescriptiveMetricNames never decide a verdict: neither a primary metric nor a guardrail.
var DescriptiveMetricNames = []string{"calls_per_unit", "latency_p50", "latency_p95", "ttft_p95"}

// metricFamilies are the prefixes of the metrics an app or a judge brings, each followed by a name.
var metricFamilies = []string{"outcome:", "outcome_value:", "score:"}

// ValidMetricName reports whether name is a call metric, or "outcome:", "outcome_value:" or
// "score:" followed by a name that passes ValidName.
func ValidMetricName(name string) bool {
	if slices.Contains(CallMetricNames, name) {
		return true
	}
	for _, prefix := range metricFamilies {
		if rest, ok := strings.CutPrefix(name, prefix); ok {
			return ValidName(rest)
		}
	}
	return false
}

// RunningExperiment is the experiment in force on operation op: of the experiments whose state is
// running and whose operation is op, the one with the earliest started_at, ties by name. "" and nil
// when none runs. The second one (bobr's own paths never make two) shows "not in force" on its report.
// It reads the index IndexRunning built, or scans every experiment when there is none.
func (s *Snapshot) RunningExperiment(op string) (string, *ExperimentSpec) {
	if s.running != nil {
		name, ok := s.running[op]
		if !ok {
			return "", nil
		}
		e := s.Experiments[name]
		return name, &e
	}
	var name string
	var found *ExperimentSpec
	for n, e := range s.Experiments {
		if e.State == ExperimentRunning && e.Operation == op && (found == nil || inForceBefore(n, &e, name, found)) {
			name, found = n, &e
		}
	}
	return name, found
}

// IndexRunning records the experiment in force on each operation, so RunningExperiment reads one map
// entry instead of scanning every experiment the project ever wrote. LoadSnapshot calls it once the
// experiments are read; code that changes Experiments after that calls it again.
func (s *Snapshot) IndexRunning() {
	s.running = map[string]string{}
	for n, e := range s.Experiments {
		if e.State != ExperimentRunning {
			continue
		}
		if cur, ok := s.running[e.Operation]; ok {
			if held := s.Experiments[cur]; !inForceBefore(n, &e, cur, &held) {
				continue
			}
		}
		s.running[e.Operation] = n
	}
}

// inForceBefore reports whether experiment a goes before experiment b as the one in force: the earlier
// started_at, ties by name.
func inForceBefore(aName string, a *ExperimentSpec, bName string, b *ExperimentSpec) bool {
	started := func(e *ExperimentSpec) time.Time {
		if e.StartedAt == nil {
			return time.Time{}
		}
		return *e.StartedAt
	}
	return cmp.Or(started(a).Compare(started(b)), strings.Compare(aName, bName)) < 0
}

// ABSettings are a project's A/B settings (settings object, field ab).
type ABSettings struct {
	ReportEverySeconds int      `json:"report_every_seconds,omitempty"` // 0 means 300; else from 10 to 86400
	MaxRunning         int      `json:"max_running,omitempty"`          // 0 means 50
	Notify             []string `json:"notify,omitempty"`               // the channels alerts go to
	ReplayCapUSD       float64  `json:"replay_cap_usd,omitempty"`       // a replay's run cap; 0 means 2
}

// The upper bounds of the two durations, so a duration made from either never overflows.
const (
	maxOutcomeWindowSeconds = 365 * 24 * 3600 // a year
	maxReportEverySeconds   = 24 * 3600       // a day
)

// report_every_seconds 0 or from 10 to a day; max_running >= 0; replay_cap_usd >= 0; each notify entry ValidName.
func (s *ABSettings) validate(p *problems, field string) {
	if s.ReportEverySeconds != 0 && (s.ReportEverySeconds < 10 || s.ReportEverySeconds > maxReportEverySeconds) {
		p.add(field+".report_every_seconds", "must be 0, or from 10 to %d", maxReportEverySeconds)
	}
	if s.MaxRunning < 0 {
		p.add(field+".max_running", "must be >= 0")
	}
	if s.ReplayCapUSD < 0 {
		p.add(field+".replay_cap_usd", "must be >= 0")
	}
	for i, n := range s.Notify {
		if !ValidName(n) {
			p.add(fmt.Sprintf("%s.notify[%d]", field, i), "must be a channel name, got %q", n)
		}
	}
}

// ReportEvery is how often the report job reports a project; nil-safe.
func (s *ABSettings) ReportEvery() time.Duration {
	if s == nil || s.ReportEverySeconds == 0 {
		return 300 * time.Second
	}
	return time.Duration(s.ReportEverySeconds) * time.Second
}

// RunningLimit is how many experiments may run at once in a project; nil-safe.
func (s *ABSettings) RunningLimit() int {
	if s == nil || s.MaxRunning == 0 {
		return 50
	}
	return s.MaxRunning
}

// ReplayCap is the spend cap in USD of one replay's eval run; nil-safe. Each project sets its own;
// 2 is the value a new project starts with. Task 18 passes the smaller of it and the evals
// workstream's tests.run_cap_usd as the run's cap.
func (s *ABSettings) ReplayCap() float64 {
	if s == nil || s.ReplayCapUSD == 0 {
		return 2
	}
	return s.ReplayCapUSD
}

// Outcome is one business result for a unit, reported by an app. It holds no text.
type Outcome struct {
	ID         string    `json:"id"`
	Name       string    `json:"name"`
	Unit       string    `json:"unit,omitempty"`
	Tenant     string    `json:"tenant,omitempty"`
	Entity     string    `json:"entity,omitempty"`
	CallID     string    `json:"call_id,omitempty"`
	Value      float64   `json:"value"`
	At         time.Time `json:"at"` // when it happened (column occurred_at)
	ExternalID string    `json:"external_id,omitempty"`
	ReceivedAt time.Time `json:"received_at"`
}

// OutcomeFilter selects outcomes for ListOutcomes. Zero fields do not filter.
type OutcomeFilter struct {
	Name, Unit, Tenant, Entity string
	Since                      time.Time
	Limit                      int    // 0 means 100; at most 500
	Cursor                     string // from the previous page
}

// Phase is a stretch of an experiment with one set of weights and arm settings.
type Phase struct {
	Number   int            `json:"number"` // from 1
	Start    time.Time      `json:"start"`
	End      *time.Time     `json:"end,omitempty"` // nil while it runs
	ChangeID int64          `json:"change_id"`     // the change row that started it
	Weights  map[string]int `json:"weights"`       // every variant of the operation
	Arms     []string       `json:"arms"`          // variants with weight above 0, by name
	Variants []Variant      `json:"variants"`      // the operation's variants as they were
}

// The PhaseEvent types.
const (
	EventPhase      = "phase"
	EventModel      = "model"
	EventFamily     = "family"
	EventLabel      = "label"
	EventDrain      = "drain"
	EventStop       = "stop"
	EventConclude   = "conclude"
	EventNotInForce = "not_in_force"
)

// PhaseEvent is something that happened during an experiment and did not start a phase, or did.
type PhaseEvent struct {
	At       time.Time `json:"at"`
	Type     string    `json:"type"`
	Phase    int       `json:"phase"`
	ChangeID int64     `json:"change_id,omitempty"`
	Kind     Kind      `json:"kind,omitempty"` // the object that changed
	Name     string    `json:"name,omitempty"`
	Detail   string    `json:"detail,omitempty"` // names and numbers only
}

// The SplitCheck statuses.
const (
	SplitTooFew   = "too_few"
	SplitLeak     = "leak"
	SplitMismatch = "mismatch"
	SplitOK       = "ok"
)

// SplitCheck is the sample ratio check of one phase.
type SplitCheck struct {
	Status      string             `json:"status"`
	Evidence    *float64           `json:"evidence,omitempty"` // the Bayes factor; nil under 100 units
	Units       map[string]int64   `json:"units"`              // by the arm of each unit's first call
	Expected    map[string]float64 `json:"expected"`           // each arm's share of the weights
	Crossovers  int64              `json:"crossovers"`         // units seen in two arms
	LeakUnits   int64              `json:"leak_units"`         // units in an arm of weight 0
	NoUnitCalls int64              `json:"no_unit_calls"`
}

// ArmSummary is one arm's counts in a phase.
type ArmSummary struct {
	Variant            string           `json:"variant"`
	Weight             int              `json:"weight"`
	Control            bool             `json:"control,omitempty"`
	Units              int64            `json:"units"`
	Calls              int64            `json:"calls"`
	SpendUSD           float64          `json:"spend_usd"`
	Crossovers         int64            `json:"crossovers"`
	NoUnitCalls        int64            `json:"no_unit_calls"`
	Models             map[string]int64 `json:"models,omitempty"`                 // calls per model
	Sent               []ArmSent        `json:"sent,omitempty"`                   // the calls by what they sent, most first; nil on a report stored before it was recorded
	ExtraCostPerDayUSD *float64         `json:"extra_cost_per_day_usd,omitempty"` // treatments only
}

// The MetricResult roles.
const (
	MetricDecides     = "decides"
	MetricAdvisory    = "advisory"
	MetricDescriptive = "descriptive"
)

// ArmValue is one arm's value of a metric.
type ArmValue struct {
	Variant string   `json:"variant"`
	Value   *float64 `json:"value,omitempty"`
	N       int64    `json:"n"` // units counted
	Low     *float64 `json:"low,omitempty"`
	High    *float64 `json:"high,omitempty"`
}

// The metric verdicts.
const (
	VerdictBetter     = "better"
	VerdictWorse      = "worse"
	VerdictEquivalent = "equivalent"
	VerdictUndecided  = "undecided"
)

// Comparison is one treatment arm against the control on one metric.
type Comparison struct {
	Variant            string   `json:"variant"`
	Change             *float64 `json:"change,omitempty"` // m_t - m_c
	Low                *float64 `json:"low,omitempty"`
	High               *float64 `json:"high,omitempty"`
	Relative           *float64 `json:"relative,omitempty"` // m_t / m_c - 1
	RelativeLow        *float64 `json:"relative_low,omitempty"`
	RelativeHigh       *float64 `json:"relative_high,omitempty"`
	Verdict            string   `json:"verdict"`
	Alpha              float64  `json:"alpha"` // after the Bonferroni split
	UnitsNeeded        *int64   `json:"units_needed,omitempty"`
	UnitsNeededOver10x bool     `json:"units_needed_over_10x,omitempty"`
}

// MetricResult is one metric across the arms of a phase.
type MetricResult struct {
	Metric      string       `json:"metric"`
	Better      string       `json:"better"`
	Role        string       `json:"role"`
	Arms        []ArmValue   `json:"arms"`
	Comparisons []Comparison `json:"comparisons,omitempty"`
	Note        string       `json:"note,omitempty"`
	Scores      *ScoreDetail `json:"scores,omitempty"` // a score metric's: which scores it read
}

// ScoreDetail says which scores a score metric read.
type ScoreDetail struct {
	Sources      []string     `json:"sources"`                 // "human" and "feedback", or "judge"
	Judge        string       `json:"judge,omitempty"`         // set when the value reads judge scores
	JudgeVersion int64        `json:"judge_version,omitempty"` // the judge version the value reads
	Status       string       `json:"status,omitempty"`        // that version's calibration status at report time
	Others       []ScoreGroup `json:"others,omitempty"`        // counted and shown, never in the value
}

// ScoreGroup is one group of scores a score metric did not read into its value.
type ScoreGroup struct {
	Source       string `json:"source"`
	Judge        string `json:"judge,omitempty"`
	JudgeVersion int64  `json:"judge_version,omitempty"`
	Calls        int64  `json:"calls"` // scored calls of the phase in this group
}

// GuardrailResult is one guardrail on one treatment arm.
type GuardrailResult struct {
	Metric   string   `json:"metric"`
	MaxWorse float64  `json:"max_worse"`
	Relative bool     `json:"relative,omitempty"`
	Variant  string   `json:"variant"`
	Change   *float64 `json:"change,omitempty"`
	Low      *float64 `json:"low,omitempty"`
	High     *float64 `json:"high,omitempty"`
	Bound    *float64 `json:"bound,omitempty"` // the one-sided bound in the bad direction
	Broken   bool     `json:"broken"`
}

// The experiment verdict statuses.
const (
	StatusUntrustworthy = "untrustworthy"
	StatusGuardrail     = "guardrail"
	StatusBetter        = "better"
	StatusWorse         = "worse"
	StatusEquivalent    = "equivalent"
	StatusUndecided     = "undecided"
	StatusNoControl     = "no_control"
)

// Verdict is the experiment's answer for a phase.
type Verdict struct {
	Status  string            `json:"status"`
	Winner  string            `json:"winner,omitempty"`
	Decided bool              `json:"decided"`
	Arms    map[string]string `json:"arms,omitempty"` // each treatment's primary verdict
}

// The alert types.
const (
	AlertSRM       = "ab.srm"
	AlertDecided   = "ab.decided"
	AlertGuardrail = "ab.guardrail"
)

// AlertDelivery is one channel's delivery of an alert.
type AlertDelivery struct {
	Channel string `json:"channel"`
	Sent    bool   `json:"sent"`
	Error   string `json:"error,omitempty"`
}

// ReportAlert is one alert sent for a phase. Each type is recorded once per phase.
type ReportAlert struct {
	Type     string          `json:"type"`
	At       time.Time       `json:"at"`
	Channels []AlertDelivery `json:"channels"`
}

// ReplaySummary is the newest replay of a phase.
type ReplaySummary struct {
	RunID     string          `json:"run_id"`
	Dataset   string          `json:"dataset"`
	StartedAt time.Time       `json:"started_at"`
	Phase     int             `json:"phase"`
	Summary   json.RawMessage `json:"summary,omitempty"` // the run's paired diff, from the evals workstream
	Gate      json.RawMessage `json:"gate,omitempty"`    // the gate answer, from the evals workstream
	Changed   []string        `json:"changed,omitempty"` // arms whose settings changed since the phase
}

// Report is the computed result of one phase.
type Report struct {
	Project    string            `json:"project"` // the hooks read it: HookEnv carries no project
	Experiment string            `json:"experiment"`
	Operation  string            `json:"operation"`
	Phase      int               `json:"phase"`
	Phases     int               `json:"phases"` // how many phases the experiment has
	Start      time.Time         `json:"start"`
	End        *time.Time        `json:"end,omitempty"`
	ComputedAt time.Time         `json:"computed_at"`
	State      ExperimentState   `json:"state"`
	Control    string            `json:"control"`
	Unit       UnitKind          `json:"unit"`
	Mode       string            `json:"mode"`
	Alpha      float64           `json:"alpha"`
	NoControl  bool              `json:"no_control,omitempty"`
	NotInForce bool              `json:"not_in_force,omitempty"`
	Stale      bool              `json:"stale,omitempty"`
	Hourly     bool              `json:"hourly,omitempty"` // computed once an hour after a timeout
	SplitCheck SplitCheck        `json:"split_check"`
	Arms       []ArmSummary      `json:"arms"`
	Metrics    []MetricResult    `json:"metrics"`
	Guardrails []GuardrailResult `json:"guardrails,omitempty"`
	Verdict    Verdict           `json:"verdict"`
	Result     *ExperimentResult `json:"result,omitempty"` // worked out at each read of the report route; never stored
	Events     []PhaseEvent      `json:"events,omitempty"`
	Replay     *ReplaySummary    `json:"replay,omitempty"`
	Alerts     []ReportAlert     `json:"alerts,omitempty"`
}

// ReportPoint is one hour's stored value of one metric, for the history chart.
type ReportPoint struct {
	Hour        time.Time    `json:"hour"`
	ComputedAt  time.Time    `json:"computed_at"`
	Phase       int          `json:"phase"`
	Metric      string       `json:"metric"`
	Arms        []ArmValue   `json:"arms"`
	Comparisons []Comparison `json:"comparisons,omitempty"`
}

// ExperimentSummary is one row of the experiment list.
type ExperimentSummary struct {
	Name        string         `json:"name"`
	Version     int64          `json:"version"`
	Spec        ExperimentSpec `json:"spec"`
	Phase       *Phase         `json:"phase,omitempty"`        // the current phase; nil for a draft
	ReportPhase int            `json:"report_phase,omitempty"` // the phase of the newest stored report
	ComputedAt  *time.Time     `json:"computed_at,omitempty"`
	Split       string         `json:"split,omitempty"` // the split check's status
	Verdict     *Verdict       `json:"verdict,omitempty"`
	Primary     *MetricResult  `json:"primary,omitempty"`
}

// ExperimentDetail is one experiment with its phases and events.
type ExperimentDetail struct {
	Name    string         `json:"name"`
	Version int64          `json:"version"`
	Spec    ExperimentSpec `json:"spec"`
	Phases  []Phase        `json:"phases"`
	Events  []PhaseEvent   `json:"events"`
}

// PlanCounts are units per arm by interval mode.
type PlanCounts struct {
	Fixed      int64 `json:"fixed"`
	Sequential int64 `json:"sequential"`
}

// Plan is how many units and days a test needs.
type Plan struct {
	Operation    string     `json:"operation"`
	Metric       string     `json:"metric"`
	MDE          float64    `json:"mde"`
	Alpha        float64    `json:"alpha"`
	Power        float64    `json:"power"`
	Share        float64    `json:"share"`
	Since        time.Time  `json:"since"`
	Units        int64      `json:"units"` // the units the baseline read
	Baseline     float64    `json:"baseline"`
	UnitVariance float64    `json:"unit_variance"`
	UnitsPerDay  float64    `json:"units_per_day"`
	UnitsPerArm  PlanCounts `json:"units_per_arm"`
	Days         int64      `json:"days"` // for sequential, the default mode
	DaysFixed    int64      `json:"days_fixed"`
}

// ABPlanInput is what the A/B planner reads. Variant "" means every variant. It is not PlanInput,
// which is the cache planner's input (hooks.go).
type ABPlanInput struct {
	Operation, Variant, Metric string
	Unit                       UnitKind
	MDE, Alpha, Power, Share   float64
	Since                      time.Time
}

// UnitColumn is one column of the per-call aggregate, summed per unit (spec section 6).
type UnitColumn string

const (
	UnitColCalls           UnitColumn = "calls"
	UnitColOKCalls         UnitColumn = "ok_calls"
	UnitColErrorCalls      UnitColumn = "error_calls"
	UnitColFallbackCalls   UnitColumn = "fallback_calls"
	UnitColCost            UnitColumn = "cost"
	UnitColLatencyMS       UnitColumn = "latency_ms"
	UnitColTTFTMS          UnitColumn = "ttft_ms"
	UnitColTTFTCalls       UnitColumn = "ttft_calls" // streamed ok calls
	UnitColInputTokens     UnitColumn = "input_tokens"
	UnitColOutputTokens    UnitColumn = "output_tokens"
	UnitColReasoningTokens UnitColumn = "reasoning_tokens"
	UnitColCacheReadTokens UnitColumn = "cache_read_tokens"
	UnitColPromptTokens    UnitColumn = "prompt_tokens" // input, cache read and both cache write tokens
	UnitColCacheHits       UnitColumn = "cache_hits"
	UnitColOne             UnitColumn = "one" // 1 per unit
)

// MetricPair is one call metric as a numerator and a denominator over the unit columns.
type MetricPair struct {
	Name     string
	Num, Den UnitColumn
}

// SumsQuery is one phase of one experiment, as the store reads it.
type SumsQuery struct {
	Experiment string
	Unit       UnitKind      // the experiment's unit, defaults applied
	Since      time.Time     // the phase's start
	Until      time.Time     // the phase's end, or Now
	Window     time.Duration // the outcome window
	Now        time.Time
	Metrics    []MetricPair
}

// MetricSums are the sufficient statistics of one metric in one arm, over units.
type MetricSums struct {
	N                               int64
	SumX, SumY, SumXX, SumYY, SumXY float64
}

// ArmSums is one arm's sums for one phase. Units count each unit in the arm of its first call in
// the phase; Metrics group by (variant, unit).
type ArmSums struct {
	Variant     string
	Units       int64
	Calls       int64
	SpendUSD    float64
	Crossovers  int64
	NoUnitCalls int64
	Metrics     map[string]MetricSums // by MetricPair.Name
}

// UnitOutcome is one unit's outcome of one name in a phase.
type UnitOutcome struct {
	Unit, Variant string
	Has           bool    // it has the outcome inside its window
	Value         float64 // the sum of values inside the window
	Matured       bool    // its window has passed
}

// UnitScore is one unit's scores of one name, for one judge version and source. A call scored by both a person
// and the app is one call with Source "feedback,human".
type UnitScore struct {
	Unit, Variant, Source, Judge string
	Version                      int64
	Sum                          float64
	Count                        int64
	Newest                       time.Time // the newest created_at of the group's scores for the unit
}

// UnitSample is one unit's call latencies, for the bootstrap.
type UnitSample struct {
	Unit              string
	LatencyMS, TTFTMS []float64
}

// ErrReportTimeout is what a sums query answers when it ran past its 60-second statement timeout.
var ErrReportTimeout = errors.New("report query timed out")

// ABStore is what the A/B workstream reads and writes. *store.PG implements it; each method
// answers store.ErrNotBuilt (which wraps ErrNotFound) until the task that builds it merges.
// Every method takes the project and pins it in its query.
type ABStore interface {
	// ArmSums answers the sums of q's metrics per arm for one phase (task 03).
	ArmSums(ctx context.Context, project string, q SumsQuery) ([]ArmSums, error)
	// ArmModels answers calls per model per arm: the sums of ArmSent by model (task 05).
	ArmModels(ctx context.Context, project string, q SumsQuery) (map[string]map[string]int64, error)
	// ArmSent answers per arm its calls grouped by the model, thinking level and prompt version they sent.
	ArmSent(ctx context.Context, project string, q SumsQuery) (map[string][]ArmSent, error)
	// LatencySample answers per-unit latencies per arm, at most maxUnits units per arm (task 05).
	LatencySample(ctx context.Context, project string, q SumsQuery, maxUnits int) (map[string][]UnitSample, error)
	// SaveReport upserts r for its hour (task 06).
	SaveReport(ctx context.Context, project string, r *Report) error
	// LatestReport answers the newest stored report; experiment "" means any, phase 0 any (task 06).
	LatestReport(ctx context.Context, project, experiment string, phase int) (*Report, error)
	// ReportHistory answers one metric's hourly points of a phase, oldest first (task 06).
	ReportHistory(ctx context.Context, project, experiment string, phase int, metric string) ([]ReportPoint, error)
	// InsertOutcomes writes outcomes, skipping repeats of an external id (task 08).
	InsertOutcomes(ctx context.Context, project string, outcomes []Outcome) (inserted, duplicates int64, err error)
	// ListOutcomes answers one page of outcomes and the next cursor (task 08).
	ListOutcomes(ctx context.Context, project string, f OutcomeFilter) ([]Outcome, string, error)
	// OutcomeSums answers each unit of the phase with outcome name (task 09).
	OutcomeSums(ctx context.Context, project string, q SumsQuery, name string) ([]UnitOutcome, error)
	// PlanBaseline answers the baseline sums and the days with data (task 12).
	PlanBaseline(ctx context.Context, project string, in ABPlanInput, m MetricPair) (MetricSums, int, error)
	// ScoreSums answers each unit's scores of name on the phase's calls (task 17).
	ScoreSums(ctx context.Context, project string, q SumsQuery, name string) ([]UnitScore, error)
	// SaveReplay records that run runID replayed a phase (task 18).
	SaveReplay(ctx context.Context, project, experiment string, phase int, runID, dataset string) error
	// LatestReplay answers the newest replay of a phase that started at or after since, the phase's start, so a
	// replay of an earlier experiment of the same name is not one (task 18).
	LatestReplay(ctx context.Context, project, experiment string, phase int, since time.Time) (*ReplaySummary, error)
	// ArchivedExperimentNames answers the names of names that the project's A/B archive holds.
	ArchivedExperimentNames(ctx context.Context, project string, names []string) ([]string, error)
	// ImportABArchive writes an import of the A/B archive, experiments first, 1,000 rows per transaction, as by.
	// With dryRun it writes nothing: every chunk runs in one transaction that rolls back.
	ImportABArchive(ctx context.Context, project, by string, in ABArchiveImport, dryRun bool) (ABArchiveResult, error)
	// CountABArchive answers how many experiments the project's A/B archive holds.
	CountABArchive(ctx context.Context, project string) (int64, error)
	// ListABArchive answers one page of the project's A/B archive, newest origin_at first, then by name. A cursor
	// this did not return is ErrInvalid.
	ListABArchive(ctx context.Context, project string, f ABArchiveFilter) (ABArchivePage, error)
	// GetABArchive answers one archived experiment with its oldest readouts past after (nil for the first), at most
	// maxReadouts holding at most maxPayload bytes of payloads as stored; ErrNotFound when the archive holds no such
	// name.
	GetABArchive(ctx context.Context, project, name string, after *ABArchiveReadoutKey, maxReadouts, maxPayload int) (*ABArchiveDetail, error)
}
