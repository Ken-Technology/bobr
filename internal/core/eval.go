// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package core

import (
	"context"
	"crypto/hkdf"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"hash"
	"log/slog"
	"strconv"
	"time"
)

// The evals kinds. Rubric, judge and suite are registry objects; dataset and judge_status
// appear only in the change log.
const (
	KindRubric      Kind = "rubric"
	KindJudge       Kind = "judge"
	KindSuite       Kind = "suite"
	KindDataset     Kind = "dataset"
	KindJudgeStatus Kind = "judge_status"
)

// TestSettings is SettingsSpec.Tests: the test spend caps and how long eval outputs are kept.
// Every cap is the project's own setting; the defaults are the values a new project starts with.
type TestSettings struct {
	RunCapUSD             float64 `json:"run_cap_usd,omitempty"`              // 0 means 5
	DailyCapUSD           float64 `json:"daily_cap_usd,omitempty"`            // 0 means 50, per UTC day
	PlaygroundDailyCapUSD float64 `json:"playground_daily_cap_usd,omitempty"` // 0 means 5, per UTC day, run tags starting "playground-"
	OutputDays            int     `json:"output_days,omitempty"`              // outputs bobr generates; 0 means 90
	ImportedOutputDays    *int    `json:"imported_output_days,omitempty"`     // outputs an import stores, from the import; 0 means forever, absent follows output_days
}

// RunCapOrDefault, DailyCapOrDefault, PlaygroundDailyCapOrDefault and OutputDaysOrDefault answer
// the setting, or its default when t is nil or the value is 0 or below.
func (t *TestSettings) RunCapOrDefault() float64 {
	if t == nil || t.RunCapUSD <= 0 {
		return 5
	}
	return t.RunCapUSD
}

// DailyCapOrDefault answers DailyCapUSD, or 50.
func (t *TestSettings) DailyCapOrDefault() float64 {
	if t == nil || t.DailyCapUSD <= 0 {
		return 50
	}
	return t.DailyCapUSD
}

// PlaygroundDailyCapOrDefault answers PlaygroundDailyCapUSD, or 5.
func (t *TestSettings) PlaygroundDailyCapOrDefault() float64 {
	if t == nil || t.PlaygroundDailyCapUSD <= 0 {
		return 5
	}
	return t.PlaygroundDailyCapUSD
}

// OutputDaysOrDefault answers OutputDays, or 90.
func (t *TestSettings) OutputDaysOrDefault() int {
	if t == nil || t.OutputDays <= 0 {
		return 90
	}
	return t.OutputDays
}

// ImportedOutputExpiry answers when an output imported at now expires, or nil when it never does:
//   - ImportedOutputDays set: that many days after now, and never when it is 0.
//   - ImportedOutputDays absent: OutputDays after now when the project set OutputDays, so an admin's retention binds
//     imports too, and never when it did not: an import is the only copy of that history.
func (t *TestSettings) ImportedOutputExpiry(now time.Time) *time.Time {
	if t == nil {
		return nil
	}
	days := t.OutputDays
	if t.ImportedOutputDays != nil {
		days = *t.ImportedOutputDays
	}
	if days <= 0 {
		return nil
	}
	expires := now.AddDate(0, 0, days)
	return &expires
}

// The budget names of the test spend admitter's marks: the daily cap, the playground's daily cap,
// and "run:" + the run tag. PlaygroundRunPrefix starts every playground run tag.
const (
	TestDailyBudget      = "tests:daily"
	TestPlaygroundBudget = "tests:playground-daily"
	TestRunBudgetPrefix  = "run:"
	PlaygroundRunPrefix  = "playground-"
)

// Subjects: what one eval item is.
const (
	SubjectCall    = "call" // one call or case; "" means call
	SubjectTrace   = "trace"
	SubjectSession = "session"
)

// EvalSubjects lists the subjects.
var EvalSubjects = []string{SubjectCall, SubjectTrace, SubjectSession}

// RubricSpec is the spec of a rubric.
type RubricSpec struct {
	Instructions string         `json:"instructions,omitempty"`
	Criteria     []Criterion    `json:"criteria"`
	Codes        []Code         `json:"codes,omitempty"`
	Calibration  CalibrationBar `json:"calibration,omitzero"`
	Subject      string         `json:"subject,omitempty"` // what the rubric's item is: call (""), trace or session
}

// Criterion is one question of a rubric, answered with one of its choices.
type Criterion struct {
	Name     string   `json:"name"`
	Question string   `json:"question"`
	Choices  []Choice `json:"choices"`
	Ordinal  bool     `json:"ordinal"`
	Weight   float64  `json:"weight,omitempty"` // 0 means 1
}

// Choice is one answer to a criterion and its score in [0, 1].
type Choice struct {
	Key   string  `json:"key"`
	Score float64 `json:"score"`
}

// Code is one multi-select tag a labeller may add, such as invented_fact.
type Code struct {
	Key         string `json:"key"`
	Description string `json:"description,omitempty"`
}

// CalibrationBar is what a judge of the rubric must reach to decide a gate.
type CalibrationBar struct {
	MinLabels        int      `json:"min_labels,omitempty"`         // held-out labels per criterion; 0 means 30
	MinKappa         *float64 `json:"min_kappa,omitempty"`          // the kappa lower bound; nil means 0.6
	DoubleLabelShare float64  `json:"double_label_share,omitempty"` // the share of items a second person labels
}

// MinLabelsOrDefault and MinKappaOrDefault answer the bar with its defaults filled.
func (b CalibrationBar) MinLabelsOrDefault() int {
	if b.MinLabels <= 0 {
		return 30
	}
	return b.MinLabels
}

// MinKappaOrDefault answers MinKappa, or 0.6.
func (b CalibrationBar) MinKappaOrDefault() float64 {
	if b.MinKappa == nil {
		return 0.6
	}
	return *b.MinKappa
}

// LabelsToGo answers how many more held-out labels a judge version needs before its scores can count: minLabels
// minus the held-out labels of the criterion with the fewest in c, its newest calibration (0 when c has no
// criteria), at least 0. With c nil it counts heldNow, the held-out labels people gave so far, as a calibration
// would count them. The judge overview's to_go, the label queues' judges and the inbox's judge_labels items all
// count with it.
func LabelsToGo(minLabels int, c *Calibration, heldNow int) int {
	held := heldNow
	if c != nil {
		held = 0
		for i, m := range c.Metrics.Criteria {
			if i == 0 || m.HeldOut < held {
				held = m.HeldOut
			}
		}
	}
	return max(minLabels-held, 0)
}

// Judge kinds.
const (
	JudgeClassify = "classify"
	JudgePairwise = "pairwise"
)

// JudgeSpec is the spec of a judge. Exactly one of Model, Runner and Panel is set.
type JudgeSpec struct {
	Rubric      string        `json:"rubric"`
	Kind        string        `json:"kind"`
	Model       string        `json:"model,omitempty"`
	Runner      string        `json:"runner,omitempty"` // "claude/sonnet": a subscription runner, CLI only
	Panel       []string      `json:"panel,omitempty"`  // 2 to 5 registry models
	Thinking    ThinkingLevel `json:"thinking,omitempty"`
	MaxTokens   int           `json:"max_tokens,omitempty"`
	Temperature *float64      `json:"temperature,omitempty"`
	Reasoning   bool          `json:"reasoning,omitempty"`
	Template    string        `json:"template,omitempty"` // "" uses the built-in template of the kind
}

// Scorer types.
const (
	ScorerRegex      = "regex"
	ScorerExact      = "exact"
	ScorerContains   = "contains"
	ScorerJSONValid  = "json_valid"
	ScorerJSONSchema = "json_schema"
	ScorerJSONFields = "json_fields"
	ScorerNumeric    = "numeric"
	ScorerLength     = "length"
	ScorerJudge      = "judge"
	ScorerPairwise   = "pairwise"

	ScorerTraceTools  = "trace_tools"  // the tools a trace ran, against a list
	ScorerTraceLoops  = "trace_loops"  // no step ran more often than a loop allows
	ScorerTraceLimits = "trace_limits" // the trace stayed within its step, call, error, cost and duration limits
)

// SuiteSpec is the spec of a suite: what good means for one operation.
type SuiteSpec struct {
	Operation string       `json:"operation"`
	Dataset   string       `json:"dataset"`
	Scorers   []ScorerSpec `json:"scorers"`
	ItemPass  float64      `json:"item_pass,omitempty"` // 0 means 0.5
	Repeats   int          `json:"repeats,omitempty"`   // 0 means 1
	CapUSD    float64      `json:"cap_usd,omitempty"`   // 0 means the project's tests.run_cap_usd
	Gate      GateSpec     `json:"gate,omitzero"`
	Online    *OnlineSpec  `json:"online,omitempty"`
	Default   bool         `json:"default,omitempty"`
	Promotes  []string     `json:"promotes,omitempty"`
	Floor     float64      `json:"floor,omitempty"`   // the operation's quality floor in [0, 1]; 0 means none
	Subject   string       `json:"subject,omitempty"` // what one item is: call (""), trace or session
	Where     string       `json:"where,omitempty"`   // a trace or session suite: the trace filter that picks traces for backfill and online
}

// ItemPassOrDefault and RepeatsOrDefault answer the suite's values with their defaults filled.
func (s *SuiteSpec) ItemPassOrDefault() float64 {
	if s.ItemPass == 0 {
		return 0.5
	}
	return s.ItemPass
}

// RepeatsOrDefault answers Repeats, or 1.
func (s *SuiteSpec) RepeatsOrDefault() int {
	if s.Repeats <= 0 {
		return 1
	}
	return s.Repeats
}

// ScorerSpec is one scorer of a suite, run in suite order.
type ScorerSpec struct {
	Name       string          `json:"name"`
	Type       string          `json:"type"`
	Required   bool            `json:"required,omitempty"`
	Sufficient bool            `json:"sufficient,omitempty"`
	Weight     float64         `json:"weight,omitempty"`  // 0 means 1
	Pattern    string          `json:"pattern,omitempty"` // regex
	Value      string          `json:"value,omitempty"`   // exact, contains; "" compares with the case's expected answer
	Schema     json.RawMessage `json:"schema,omitempty"`  // json_schema
	Fields     []string        `json:"fields,omitempty"`  // json_fields; empty means all
	Min        *float64        `json:"min,omitempty"`     // numeric, length; nil means no bound
	Max        *float64        `json:"max,omitempty"`
	Judge      string          `json:"judge,omitempty"`  // judge, pairwise
	Tools      []string        `json:"tools,omitempty"`  // trace_tools
	Match      string          `json:"match,omitempty"`  // trace_tools: one of ToolMatchModes; "" means superset
	Limits     *TraceLimits    `json:"limits,omitempty"` // trace_loops, trace_limits
}

// TraceLimits are the limits of a trace_loops scorer (MaxInParent, MaxInARow) or a trace_limits scorer (the
// rest). nil means not set.
type TraceLimits struct {
	MaxInParent   *int     `json:"max_in_parent,omitempty"`
	MaxInARow     *int     `json:"max_in_a_row,omitempty"`
	MaxSteps      *int     `json:"max_steps,omitempty"`
	MaxCalls      *int     `json:"max_calls,omitempty"`
	MaxErrors     *int     `json:"max_errors,omitempty"`
	MaxCostUSD    *float64 `json:"max_cost_usd,omitempty"`
	MaxDurationMS *int64   `json:"max_duration_ms,omitempty"`
}

// GateSpec is the suite's gate rule.
type GateSpec struct {
	Split           string   `json:"split,omitempty"` // "" means holdout
	MaxDrop         float64  `json:"max_drop,omitempty"`
	Min             *float64 `json:"min,omitempty"`
	MinN            int      `json:"min_n,omitempty"`             // 0 means 20
	MaxGraderErrors *float64 `json:"max_grader_errors,omitempty"` // nil means 0.1
	MaxErrors       *float64 `json:"max_errors,omitempty"`        // nil means 0.1
	MaxCostUSD      float64  `json:"max_cost_usd,omitempty"`      // the candidate's cost per generated item; 0 means no limit
	MaxLatencyMS    int64    `json:"max_latency_ms,omitempty"`    // the candidate's p95 latency; 0 means no limit
	Sample          int      `json:"sample,omitempty"`            // 0 means every case of the split
	Seed            int64    `json:"seed,omitempty"`
}

// OnlineSpec makes the server score a share of the operation's live calls every period.
type OnlineSpec struct {
	Share       float64 `json:"share"`
	Every       string  `json:"every"` // a Go duration such as "1h", at least 1m
	LabelPerDay int     `json:"label_per_day,omitempty"`
	Settle      string  `json:"settle,omitempty"` // a trace or session suite: a Go duration, how long after a trace ends it is scored
}

// Dataset kinds, and the dataset that keeps a rubric's labelled examples.
const (
	DatasetCases  = "cases"
	DatasetLabels = "labels"
)

// LabelsDataset names the dataset of a rubric's labelled examples: "labels." + rubric.
func LabelsDataset(rubric string) string { return "labels." + rubric }

// Dataset is a named set of cases. Cases, Dev and Holdout count its live cases.
type Dataset struct {
	Name        string    `json:"name"`
	Kind        string    `json:"kind"`
	Subject     string    `json:"subject,omitempty"` // call, trace or session; the store answers call for a call dataset
	Operation   string    `json:"operation,omitempty"`
	Rubric      string    `json:"rubric,omitempty"`
	Description string    `json:"description,omitempty"`
	CreatedAt   time.Time `json:"created_at"`
	Cases       int       `json:"cases"`
	Dev         int       `json:"dev"`
	Holdout     int       `json:"holdout"`
}

// Splits. A run's split is dev, holdout or all.
const (
	SplitDev     = "dev"
	SplitHoldout = "holdout"
	SplitAll     = "all"
)

// Case is one input with an optional expected answer and recorded output. Split and ValidFrom
// are set by the store on read and ignored on write.
type Case struct {
	ID        string           `json:"id"`
	Split     string           `json:"split,omitempty"`
	Input     Request          `json:"input"`
	Expected  json.RawMessage  `json:"expected,omitempty"` // any JSON: a string, an object, a Response, or []CaseLabel in a labels dataset
	Recorded  *Response        `json:"recorded,omitempty"`
	Meta      CaseMeta         `json:"meta,omitzero"`
	Trace     *TraceTranscript `json:"trace,omitempty"` // a trace or session case: its transcript, sealed as FieldCaseTrace
	ValidFrom time.Time        `json:"valid_from,omitzero"`
}

// CaseMeta is where a case came from. Tenant, Entity and Unit go on its calls.
type CaseMeta struct {
	Tenant     string `json:"tenant,omitempty"`
	Entity     string `json:"entity,omitempty"`
	Unit       string `json:"unit,omitempty"`
	CallID     string `json:"call_id,omitempty"`
	SourceCase string `json:"source_case,omitempty"` // a labelled example: the case id or call id its output answered
	TraceID    string `json:"trace_id,omitempty"`    // a trace case: the trace it came from
	SessionID  string `json:"session_id,omitempty"`  // a session case: the session it came from
}

// CaseLabel is one person's labels of a labelled example. A labels dataset's Expected holds a
// JSON array of them.
type CaseLabel struct {
	Labeler string            `json:"labeler"`
	Choices map[string]string `json:"choices"` // criterion name to choice key
	Codes   []string          `json:"codes,omitempty"`
	At      time.Time         `json:"at"`
}

// CaseCounts is what a case write did. Removed counts the cases a dataset revert closed.
type CaseCounts struct {
	Added     int `json:"added"`
	Changed   int `json:"changed"`
	Unchanged int `json:"unchanged"`
	Removed   int `json:"removed,omitempty"`
}

// CaseFilter picks the cases ListCases answers.
type CaseFilter struct {
	AsOf   time.Time // zero means now
	Split  string    // "", SplitDev or SplitHoldout; "" and SplitAll mean both
	IDs    []string  // only these ids; nil means all
	Cursor string    // answer ids after this one
	Limit  int       // 0 means all
}

// Candidate kinds.
const (
	CandidateVariant     = "variant"
	CandidateStable      = "stable"
	CandidateSettings    = "settings"
	CandidateFile        = "file"
	CandidateRunner      = "runner"
	CandidateRecorded    = "recorded"
	CandidateRecordedRun = "recorded_run"
)

// Candidate is one way to produce an output, parsed from its string by ParseCandidate. Raw is
// the string as written, trimmed; results and summaries name a candidate by Raw.
type Candidate struct {
	Kind              string    `json:"kind"`
	Raw               string    `json:"raw"`
	Variant           string    `json:"variant,omitempty"`
	Override          *Settings `json:"override,omitempty"`
	File              string    `json:"file,omitempty"`
	Operation         string    `json:"operation,omitempty"`
	Runner            string    `json:"runner,omitempty"`
	Model             string    `json:"model,omitempty"`
	RecordedRun       string    `json:"recorded_run,omitempty"`
	RecordedCandidate string    `json:"recorded_candidate,omitempty"`
	// what it ran, resolved when the run started; nil on older runs
	Ran *CandidateRan `json:"ran,omitempty"`
}

// Run kinds, statuses, executors and stop reasons.
const (
	RunKindRun         = "run"
	RunKindCalibration = "calibration"
	RunKindBackfill    = "backfill"
	RunKindOnline      = "online"
	RunKindRescore     = "rescore"
	RunKindImport      = "import"

	RunKindTraceBackfill = "trace_backfill" // a trace or session suite's backfill
	RunKindTraceOnline   = "trace_online"   // a trace or session suite's online scoring

	RunRunning = "running"
	RunPaused  = "paused"
	RunDone    = "done"
	RunStopped = "stopped"
	RunFailed  = "failed"

	ExecutorServer = "server"
	ExecutorClient = "client"

	StopBudget     = "budget"
	StopDailyCap   = "daily_cap"
	StopPrecision  = "precision"
	StopRequested  = "requested"
	StopClientGone = "client_gone"
)

// StartRun is what starting a run asks for. Files holds, by name, the text of each file a
// candidate names (file: and settings:<file>), which the CLI reads and sends.
type StartRun struct {
	Kind       string            `json:"kind,omitempty"` // "" means run
	Suite      string            `json:"suite,omitempty"`
	Dataset    string            `json:"dataset,omitempty"` // a run's dataset, on the suite's operation; "" means the suite's own
	Judge      string            `json:"judge,omitempty"`   // a calibration run's judge
	Candidates []string          `json:"candidates,omitempty"`
	Baseline   string            `json:"baseline,omitempty"`
	Split      string            `json:"split,omitempty"` // "" means the gate's split for a run (all when it has no case), else all
	Repeats    int               `json:"repeats,omitempty"`
	CapUSD     float64           `json:"cap_usd,omitempty"`
	Sample     int               `json:"sample,omitempty"`
	Seed       int64             `json:"seed,omitempty"`
	Precision  float64           `json:"precision,omitempty"`
	Fresh      bool              `json:"fresh,omitempty"`
	Executor   string            `json:"executor,omitempty"` // "" means server
	Files      map[string]string `json:"files,omitempty"`
	Calls      *RunCalls         `json:"calls,omitempty"` // backfill and online
	Parent     string            `json:"parent,omitempty"`
}

// RunCalls picks the calls a backfill or online run scores.
type RunCalls struct {
	Since time.Time `json:"since"`
	Until time.Time `json:"until,omitzero"`
	Share float64   `json:"share,omitempty"` // 0 means 1
}

// EvalRun is one row of eval_runs.
type EvalRun struct {
	ID            string          `json:"id"`
	Project       string          `json:"project"`
	Kind          string          `json:"kind"`
	Suite         string          `json:"suite,omitempty"`
	SuiteVersion  int64           `json:"suite_version,omitempty"`
	Specs         RunSpecs        `json:"specs"`
	Dataset       string          `json:"dataset,omitempty"`
	DatasetAsOf   *time.Time      `json:"dataset_as_of,omitempty"`
	Split         string          `json:"split"`
	SampleN       int             `json:"sample_n,omitempty"`
	SampleSeed    int64           `json:"sample_seed,omitempty"`
	Repeats       int             `json:"repeats"`
	Fresh         bool            `json:"fresh,omitempty"`
	StopPrecision float64         `json:"stop_precision,omitempty"`
	Candidates    []Candidate     `json:"candidates"`
	Baseline      string          `json:"baseline,omitempty"`
	CallFilter    *RunCalls       `json:"call_filter,omitempty"`
	Executor      string          `json:"executor"`
	Status        string          `json:"status"`
	StopReason    string          `json:"stop_reason,omitempty"`
	ResumeAt      *time.Time      `json:"resume_at,omitempty"`
	CapUSD        float64         `json:"cap_usd"`
	SpentUSD      float64         `json:"spent_usd"`
	Owner         string          `json:"-"`
	HeartbeatAt   *time.Time      `json:"-"`
	ParentRun     string          `json:"parent_run,omitempty"`
	Context       json.RawMessage `json:"context,omitempty"` // what a kind keeps of its own, such as the online watermark
	Summary       *RunSummary     `json:"summary,omitempty"`
	CreatedBy     string          `json:"created_by"`
	CreatedByKind string          `json:"created_by_kind"`
	CreatedAt     time.Time       `json:"created_at"`
	FinishedAt    *time.Time      `json:"finished_at,omitempty"`
	ExternalID    string          `json:"external_id,omitempty"` // an imported run's id in the tool it came from; unique in the project
	Tenant        string          `json:"tenant,omitempty"`      // the tenant the run belongs to; "" for none. Set when it is made
}

// RunSpecs holds the specs a run copied at its start: edits during the run do not change it.
type RunSpecs struct {
	Suite  *SuiteSpec          `json:"suite,omitempty"`
	Judges map[string]RunJudge `json:"judges,omitempty"` // by judge name
}

// RunJudge is one judge as a run copied it.
type RunJudge struct {
	Version       int64            `json:"version"`
	Spec          JudgeSpec        `json:"spec"`
	Rubric        RubricSpec       `json:"rubric"`
	RubricVersion int64            `json:"rubric_version"`
	ModelVersions map[string]int64 `json:"model_versions,omitempty"` // the judge's model or panel models, by name
}

// Result statuses, score states and score sources.
const (
	ResultOK      = "ok"
	ResultError   = "error"
	ResultReused  = "reused"
	ResultSkipped = "skipped"

	StateScored      = "scored"
	StateUnscored    = "unscored"
	StateGraderError = "grader_error"

	ScoreSourceCode     = "code"
	ScoreSourceJudge    = "judge"
	ScoreSourceHuman    = "human"
	ScoreSourceFeedback = "feedback"
	ScoreSourceImported = "imported"
)

// Codes a judge puts on its score when its panel split or its two orders disagreed. The label
// queue reads them.
const (
	CodePanelSplit   = "panel_split"
	CodePositionFlip = "position_flip"
)

// EvalResult is one (case, candidate, repeat) of a run. State is "" for an error or a skipped item.
// Output is set only by GetResult and FindReusable. Scores are written with the result by PutResults
// and answered by GetResult.
type EvalResult struct {
	ID              string     `json:"id"`
	RunID           string     `json:"run_id"`
	Project         string     `json:"-"`
	CaseID          string     `json:"case_id"`
	CaseValidFrom   *time.Time `json:"case_valid_from,omitempty"`
	CallID          string     `json:"call_id,omitempty"`    // a result over a call: also its CaseID
	TraceID         string     `json:"trace_id,omitempty"`   // a result over a trace
	SessionID       string     `json:"session_id,omitempty"` // a result over a session
	Candidate       string     `json:"candidate"`
	Repeat          int        `json:"repeat"`
	Split           string     `json:"split"`
	ConfigHash      string     `json:"config_hash,omitempty"`
	Status          string     `json:"status"`
	ErrorKind       string     `json:"error_kind,omitempty"`
	GenCallID       string     `json:"gen_call_id,omitempty"`
	Score           *float64   `json:"score"`
	CodeScore       *float64   `json:"code_score"` // the score of the code scorers alone; nil when the suite has none
	State           string     `json:"state"`
	DecidedBy       string     `json:"decided_by,omitempty"`
	CostUSD         float64    `json:"cost_usd"`     // generation plus scorers
	GenCostUSD      float64    `json:"gen_cost_usd"` // generation only
	LatencyMS       int64      `json:"latency_ms"`
	ReusedFrom      string     `json:"reused_from,omitempty"`
	Output          *Response  `json:"output,omitempty"`
	OutputMAC       string     `json:"-"`
	OutputExpiresAt *time.Time `json:"-"`
	Scores          []Score    `json:"scores,omitempty"`
	CreatedAt       time.Time  `json:"created_at"`
}

// ResultID derives a result's id from its run, case, candidate and repeat: the first 16 bytes of
// sha256(run "\x00" case "\x00" candidate "\x00" decimal repeat), with the UUID version nibble set
// to 8 and the variant bits to 10, written like NewID. A retry or a second worker writes the same
// id, so it never pays twice. (Ids and candidate strings are not customer text.)
func ResultID(runID, caseID, candidate string, repeat int) string {
	sum := sha256.Sum256([]byte(runID + "\x00" + caseID + "\x00" + candidate + "\x00" + strconv.Itoa(repeat)))
	b := sum[:16]
	b[6] = 0x80 | b[6]&0x0f // version 8
	b[8] = 0x80 | b[8]&0x3f // variant 10
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
}

// Score is one number or choice on a result, a call, a trace (or one span of it) or a session. Reason
// and Comment are sealed at rest.
type Score struct {
	ID                string    `json:"id"`
	Project           string    `json:"-"`
	ResultID          string    `json:"result_id,omitempty"`
	CallID            string    `json:"call_id,omitempty"`
	TraceID           string    `json:"trace_id,omitempty"`   // a score on a trace: 32 lowercase hex
	SpanID            string    `json:"span_id,omitempty"`    // with TraceID: a score on one span of it, 16 lowercase hex
	SessionID         string    `json:"session_id,omitempty"` // a score on a session
	RunID             string    `json:"run_id,omitempty"`
	Name              string    `json:"name"`
	Criterion         string    `json:"criterion,omitempty"`
	Source            string    `json:"source"`
	Rubric            string    `json:"rubric,omitempty"`
	RubricVersion     int64     `json:"rubric_version,omitempty"`
	Judge             string    `json:"judge,omitempty"`
	JudgeVersion      int64     `json:"judge_version,omitempty"`
	JudgeModelVersion int64     `json:"judge_model_version,omitempty"`
	Labeler           string    `json:"labeler,omitempty"`
	State             string    `json:"state"`
	Choice            string    `json:"choice,omitempty"`
	Codes             []string  `json:"codes,omitempty"`
	Value             *float64  `json:"value,omitempty"`
	Reason            string    `json:"reason,omitempty"`
	Comment           string    `json:"comment,omitempty"`
	OutputMAC         string    `json:"-"`
	ExternalID        string    `json:"external_id,omitempty"`
	CreatedAt         time.Time `json:"created_at"`
}

// RunSummary is what a run reports. Each later part fills its own fields.
type RunSummary struct {
	Candidates []CandidateSummary `json:"candidates"`
	Diffs      []PairedDiff       `json:"diffs,omitempty"`
	CodeDiffs  []PairedDiff       `json:"code_diffs,omitempty"` // the same pairs on the code score
	Pairwise   []PairwiseSummary  `json:"pairwise,omitempty"`
	PanelAlpha map[string]float64 `json:"panel_alpha,omitempty"` // judge name to Krippendorff alpha inside its panel
	Funnel     *Funnel            `json:"funnel,omitempty"`      // backfill and online runs
}

// CandidateSummary is one candidate's numbers. Score is the mean of its case scores, a case's score
// being the mean of its scored repeats, with a 95% interval [Low, High]: Wilson when every case score
// is 0 or 1, else a bootstrap that resamples the cases; Interval names the method ("wilson" or
// "bootstrap"). CodeScore is the same over the items' code scores. Generated counts the items generated in this run (status ok, not
// reused, not recorded); GenCostPerItemUSD and the latencies are over those items.
type CandidateSummary struct {
	Candidate         string   `json:"candidate"`
	N                 int      `json:"n"`
	Scored            int      `json:"scored"`
	Passed            int      `json:"passed"`
	GraderErrors      int      `json:"grader_errors"`
	Unscored          int      `json:"unscored"`
	Errors            int      `json:"errors"`
	Skipped           int      `json:"skipped"`
	Reused            int      `json:"reused"`
	Score             *float64 `json:"score"`
	Low               *float64 `json:"low"`
	High              *float64 `json:"high"`
	Interval          string   `json:"interval,omitempty"`
	Noise             *float64 `json:"noise,omitempty"` // the mean spread across repeats
	CodeScored        int      `json:"code_scored"`
	CodeScore         *float64 `json:"code_score"`
	CodeLow           *float64 `json:"code_low"`
	CodeHigh          *float64 `json:"code_high"`
	CostUSD           float64  `json:"cost_usd"`
	Generated         int      `json:"generated"`
	GenCostPerItemUSD float64  `json:"gen_cost_per_item_usd"`
	LatencyP50MS      int64    `json:"latency_p50_ms"`
	LatencyP95MS      int64    `json:"latency_p95_ms"`
}

// PairedDiff is the candidate minus the baseline over the cases both scored, with a 95% interval.
type PairedDiff struct {
	Candidate    string   `json:"candidate"`
	Baseline     string   `json:"baseline"`
	N            int      `json:"n"`
	Diff         *float64 `json:"diff"`
	Low          *float64 `json:"low"`
	High         *float64 `json:"high"`
	Flips        []Flip   `json:"flips,omitempty"`
	HoldoutFlips int      `json:"holdout_flips,omitempty"`
}

// Flip is a case that passes on one side of a diff and fails on the other.
type Flip struct {
	CaseID string `json:"case_id"`
	Split  string `json:"split"`
	Passes string `json:"passes"` // the candidate string that passes
}

// PairwiseSummary is one pairwise judge's comparison of a candidate with the baseline.
type PairwiseSummary struct {
	Judge        string   `json:"judge"`
	Candidate    string   `json:"candidate"`
	Baseline     string   `json:"baseline"`
	Pairs        int      `json:"pairs"`
	Wins         int      `json:"wins"`
	Losses       int      `json:"losses"`
	Ties         int      `json:"ties"`
	Flips        int      `json:"flips"`
	FlipRate     *float64 `json:"flip_rate"`
	GraderErrors int      `json:"grader_errors"`
}

// Funnel counts what a backfill or online run did with the calls it read.
type Funnel struct {
	Sampled          int `json:"sampled"`
	SkippedSampling  int `json:"skipped_sampling"`
	SkippedNoCapture int `json:"skipped_no_capture"`
}

// Gate answers.
const (
	GatePass       = "pass"
	GateRegression = "regression"
	GateUndecided  = "undecided"
)

// GateDecision is the gate's answer for a candidate against the run's baseline.
type GateDecision struct {
	Answer   string   `json:"answer"`
	Reasons  []string `json:"reasons,omitempty"`
	NeedMore int      `json:"need_more,omitempty"` // about how many more scored cases would settle it
}

// Label item statuses.
const (
	LabelPending = "pending"
	LabelDone    = "done"
	LabelSkipped = "skipped"
	LabelExpired = "expired"
)

// LabelItem is one output waiting for people's labels on one rubric.
type LabelItem struct {
	ID           string     `json:"id"`
	Project      string     `json:"-"`
	Rubric       string     `json:"rubric"`
	SubjectKey   string     `json:"subject_key"`
	ResultID     string     `json:"result_id,omitempty"`
	CallID       string     `json:"call_id,omitempty"`
	TraceID      string     `json:"trace_id,omitempty"`
	SessionID    string     `json:"session_id,omitempty"`
	Priority     int        `json:"priority"`
	Reason       string     `json:"reason"`
	LabelsNeeded int        `json:"labels_needed"`
	LabelsDone   int        `json:"labels_done"`
	Labelers     []string   `json:"labelers,omitempty"`
	LockedBy     string     `json:"locked_by,omitempty"`
	LockedUntil  *time.Time `json:"locked_until,omitempty"`
	Status       string     `json:"status"`
	CreatedAt    time.Time  `json:"created_at"`
}

// LabelQueue counts one rubric's items. Judges is filled by the label queues route, never by the store: the
// classify judges of the rubric, not run by a runner, that still need held-out labels, by name.
type LabelQueue struct {
	Rubric  string            `json:"rubric"`
	Pending int               `json:"pending"`
	Done    int               `json:"done"`
	Skipped int               `json:"skipped"`
	Locked  int               `json:"locked"`
	Judges  []LabelQueueJudge `json:"judges"`
}

// LabelQueueJudge is a judge of a label queue's rubric and the held-out labels it still needs (LabelsToGo, as its
// overview counts them).
type LabelQueueJudge struct {
	Judge string `json:"judge"`
	ToGo  int    `json:"to_go"`
}

// LabelTask is the item nextLabel answers, with its text opened. It never holds the judge's choice.
type LabelTask struct {
	ID          string           `json:"id"`
	Rubric      string           `json:"rubric"`
	Reason      string           `json:"reason"`
	Input       Request          `json:"input"`
	Output      string           `json:"output"`
	Trace       *TraceTranscript `json:"trace,omitempty"` // a trace or session item: its transcript
	CallID      string           `json:"call_id,omitempty"`
	RunID       string           `json:"run_id,omitempty"`
	CaseID      string           `json:"case_id,omitempty"`
	Operation   string           `json:"operation,omitempty"`
	Variant     string           `json:"variant,omitempty"`
	Model       string           `json:"model,omitempty"`
	LockedUntil time.Time        `json:"locked_until"`
}

// Judge statuses.
const (
	JudgeUncalibrated = "uncalibrated"
	JudgeAdvisory     = "advisory"
	JudgeGate         = "gate"
)

// Calibration is one measurement of one judge version against people's labels.
type Calibration struct {
	ID                string             `json:"id"`
	Project           string             `json:"-"`
	Judge             string             `json:"judge"`
	JudgeVersion      int64              `json:"judge_version"`
	RubricVersion     int64              `json:"rubric_version"`
	JudgeModelVersion int64              `json:"judge_model_version"`
	RunID             string             `json:"run_id,omitempty"`
	Metrics           CalibrationMetrics `json:"metrics"`
	Status            string             `json:"status"`
	Reason            string             `json:"reason,omitempty"`
	CreatedAt         time.Time          `json:"created_at"`
}

// CalibrationMetrics are a calibration's numbers. ChoiceKeys records each criterion's choice keys
// as calibrated, so a change of them demotes the judge.
type CalibrationMetrics struct {
	Criteria    []CriterionMetrics  `json:"criteria"`
	PeopleAlpha *float64            `json:"people_alpha"`
	PeopleItems int                 `json:"people_items"`
	Bias        CalibrationBias     `json:"bias"`
	Dev         CalibrationDev      `json:"dev"`
	ChoiceKeys  map[string][]string `json:"choice_keys"`
}

// CriterionMetrics are one criterion's numbers on held-out labels. Confusion rows are the
// people's choice and columns the judge's, both in Choices order.
type CriterionMetrics struct {
	Criterion  string              `json:"criterion"`
	HeldOut    int                 `json:"held_out"`
	Weighted   bool                `json:"weighted"`
	Kappa      *float64            `json:"kappa"`
	KappaLower *float64            `json:"kappa_lower"`
	KappaUpper *float64            `json:"kappa_upper"`
	Accuracy   *float64            `json:"accuracy"`
	Choices    []string            `json:"choices"`
	Confusion  [][]int             `json:"confusion"`
	Precision  map[string]*float64 `json:"precision"`
	Recall     map[string]*float64 `json:"recall"`
	Codes      map[string]*float64 `json:"codes,omitempty"`
}

// CalibrationBias holds the bias checks.
type CalibrationBias struct {
	LengthCorrDiff *float64 `json:"length_corr_diff"`
	SameFamily     *bool    `json:"same_family"`
	FlipRate       *float64 `json:"flip_rate"`
}

// CalibrationDev counts the judge against people on dev labels.
type CalibrationDev struct {
	Pairs         int `json:"pairs"`
	Disagreements int `json:"disagreements"`
	GraderErrors  int `json:"grader_errors"`
}

// RunFilter picks runs, newest first.
type RunFilter struct {
	Suite, Kind, Status, Executor string
	Operation                     string   // only the runs whose suite tests this operation
	OperationFormers              []string // the operation's former names: a run whose suite tested it under one matches too
	Tenant                        string   // only the runs of this tenant; "" for every run
	Cursor                        string   // answer runs older than the run with this id
	Limit                         int      // 0 means 50; at most 200
}

// EvalResultFilter picks a run's results, by case id, then candidate, then repeat.
type EvalResultFilter struct {
	RunID, CaseID, Candidate, Split, Status string
	Cursor                                  string // answer results after the result with this id
	Limit                                   int    // 0 means all
}

// ScoreFilter picks scores. At least one of RunID, ResultID, CallID and CallIDs is set.
type ScoreFilter struct {
	RunID, ResultID, CallID, Source string
	CallIDs                         []string // the scores of any of these calls
	Limit                           int      // the oldest Limit scores; 0 means all
}

// ReuseKey finds an earlier output: same case version, candidate config hash and repeat.
type ReuseKey struct {
	CaseID        string
	CaseValidFrom time.Time
	ConfigHash    string
	Repeat        int
}

// VerdictKey finds an earlier judge verdict on the same output.
type VerdictKey struct {
	Judge             string
	JudgeVersion      int64
	JudgeModelVersion int64
	CaseID            string
	OutputMAC         string
	Repeat            int
}

// EvalRunner starts and stops runs. Start checks the caller, the references and the caps, writes
// the run and executes a server run in the background.
type EvalRunner interface {
	Start(ctx context.Context, p Principal, in StartRun) (*EvalRun, error)
	Stop(ctx context.Context, p Principal, project, id string) error
}

// EvalStore is the eval store, embedded in Store. k seals and opens eval text; a method without k
// touches no text.
type EvalStore interface {
	DatasetStore
	RunStore
	TestSpendStore
	LabelStore
	CalibrationStore
	ScoreStore
	EvalCaseCounter
	RunCheckReader
	RunCaseReader
	JudgeVerdictReader
}

// DatasetStore holds datasets and their cases. Every write takes an Audit and dryRun (the change
// is answered with ID 0 and nothing is written) and answers its change row; a write that changes
// nothing answers a nil change.
type DatasetStore interface {
	CreateDataset(ctx context.Context, project string, d Dataset, a Audit, dryRun bool) (*Dataset, *Change, error)
	GetDataset(ctx context.Context, project, name string) (*Dataset, error)
	ListDatasets(ctx context.Context, project string) ([]Dataset, error)
	DeleteDataset(ctx context.Context, project, name string, a Audit, dryRun bool) (*Change, error)
	// RenameDataset renames a dataset with its cases, runs, replays and history, and rewrites every live suite that
	// names it, in one transaction; two or more changes share a change set. A dry run writes nothing and answers ids 0.
	RenameDataset(ctx context.Context, project, from, to string, a Audit, dryRun bool) (*ChangeSet, []Change, error)
	// DeleteDatasets deletes many datasets as DeleteDataset does, in one transaction and in the order of names: all of
	// them or none. Two or more changes share a change set, which cannot be undone (ChangeOnlyKinds). No name, more than
	// MaxChangeSetWrites names or a name given twice is ErrInvalid; a name with no live dataset is ErrNotFound.
	DeleteDatasets(ctx context.Context, project string, names []string, a Audit, dryRun bool) (*ChangeSet, []Change, error)
	// SetDatasetDescriptions gives many datasets one description ("" clears it) in one transaction: all of them or none.
	// A dataset that has it already writes no change and is answered in the third result as "dataset <name>"; two or
	// more changes share a change set. A labels dataset, a description with a control character but newline and tab,
	// or bad names are ErrInvalid; a name with no live dataset is ErrNotFound.
	SetDatasetDescriptions(ctx context.Context, project string, names []string, description string, a Audit, dryRun bool) (*ChangeSet, []Change, []string, error)
	PutCases(ctx context.Context, k EvalKeys, project, dataset string, cases []Case, a Audit, dryRun bool) (CaseCounts, *Change, error)
	// PutCasesAt is PutCases dated at: the cases' valid_from, the valid_to of the rows it closes and its change row
	// are at, and the dataset's created_at becomes at when it holds no case yet or was created after at. A dataset
	// with a row valid from or closed after at is ErrConflict.
	PutCasesAt(ctx context.Context, k EvalKeys, project, dataset string, cases []Case, at time.Time, a Audit, dryRun bool) (CaseCounts, *Change, error)
	ListCases(ctx context.Context, k EvalKeys, project, dataset string, f CaseFilter) (cases []Case, nextCursor string, err error)
	DeleteCase(ctx context.Context, project, dataset, id string, a Audit, dryRun bool) (*Change, error)
	RevertDataset(ctx context.Context, project, dataset string, to time.Time, a Audit, dryRun bool) (CaseCounts, *Change, error)
}

// HeldRun is the run that holds an external id: its id and its tenant, "" for none.
type HeldRun struct {
	ID     string
	Tenant string
}

// RunStore holds runs, results and scores, the run leases and the reuse lookups.
type RunStore interface {
	CreateRun(ctx context.Context, r *EvalRun) error
	// ImportedRunIDs answers, of externalIDs, the ones a run of the project holds: external id -> that run.
	ImportedRunIDs(ctx context.Context, project string, externalIDs []string) (map[string]HeldRun, error)
	GetEvalRun(ctx context.Context, project, id string) (*EvalRun, error)
	ListEvalRuns(ctx context.Context, project string, f RunFilter) (runs []EvalRun, nextCursor string, err error)
	// UpdateRun writes r's Status, StopReason, ResumeAt, CapUSD, SpentUSD, Context, Summary,
	// FinishedAt and ExternalID. With ifStatus, it writes only when the stored status is one of them, else it
	// answers an error wrapping ErrConflict.
	UpdateRun(ctx context.Context, r *EvalRun, ifStatus ...string) error
	// PutResults inserts results with their Scores in one transaction; a result whose (run, case,
	// candidate, repeat) exists is skipped with its scores.
	PutResults(ctx context.Context, k EvalKeys, results []EvalResult) (inserted int, err error)
	// CreateImportedRun creates r and inserts its results with their Scores in one transaction, as CreateRun
	// and PutResults do, so all of it is stored or none: a failure or a stop part way leaves no run, and an
	// external id never names a run without its results. An external id another run of the project holds is
	// ErrExists.
	CreateImportedRun(ctx context.Context, k EvalKeys, r *EvalRun, results []EvalResult) (inserted int, err error)
	ListResults(ctx context.Context, project string, f EvalResultFilter) (results []EvalResult, nextCursor string, err error)
	GetResult(ctx context.Context, k EvalKeys, project, id string) (*EvalResult, error)
	PutScores(ctx context.Context, k EvalKeys, scores []Score) error
	ListScores(ctx context.Context, k EvalKeys, project string, f ScoreFilter) ([]Score, error)
	ClaimRun(ctx context.Context, project, id, owner string, staleAfter time.Duration) (claimed bool, err error)
	HeartbeatRun(ctx context.Context, project, id, owner string) (held bool, err error)
	FindReusable(ctx context.Context, k EvalKeys, project string, key ReuseKey) (*EvalResult, error)
	FindVerdict(ctx context.Context, k EvalKeys, project string, key VerdictKey) ([]Score, error)
	ExpireOutputs(ctx context.Context, now time.Time) (deleted int64, err error)
}

// TestSpendStore holds the test spend counters.
type TestSpendStore interface {
	OpenTestRun(ctx context.Context, project, run string, capUSD float64) error
	// Reserve answers "" when admitted, else the budget name that refused. playgroundCapUSD applies
	// only to a run tag that starts with PlaygroundRunPrefix.
	Reserve(ctx context.Context, project, run string, day time.Time, estUSD, runCapUSD, dailyCapUSD, playgroundCapUSD float64) (refusedBy string, err error)
	Settle(ctx context.Context, project, run string, day time.Time, estUSD, costUSD float64) error
	CloseTestRun(ctx context.Context, project, run string) error
	DaySpent(ctx context.Context, project string, day time.Time) (spentUSD, reservedUSD float64, err error)
	ClearStale(ctx context.Context, now time.Time, staleAfter time.Duration) (cleared int64, err error)
}

// LabelStore holds the label queue. NextLabel answers nil and no error when no item is free.
type LabelStore interface {
	EnqueueLabels(ctx context.Context, items []LabelItem) (added int, err error)
	NextLabel(ctx context.Context, project, rubric, person string, lock time.Duration) (*LabelItem, error)
	// SubmitLabel writes the person's scores, counts the label on the item and puts example into
	// labels.<rubric>, its labels merged into the live version's, in one transaction. a.Actor is the person.
	SubmitLabel(ctx context.Context, k EvalKeys, project, itemID string, scores []Score, example *Case, a Audit) (*LabelItem, error)
	SkipLabel(ctx context.Context, project, itemID, person string) error
	LabelQueues(ctx context.Context, project string) ([]LabelQueue, error)

	// GetLabelItem answers one item; an error wrapping ErrNotFound when there is none.
	GetLabelItem(ctx context.Context, project, id string) (*LabelItem, error)
	// ExpireLabel marks a pending item expired and clears its lock: its text is gone.
	ExpireLabel(ctx context.Context, project, id string) error
	// CountOnlineLabels counts the items of rubric created since then whose result belongs to an online run of suite.
	CountOnlineLabels(ctx context.Context, project, rubric, suite string, since time.Time) (int, error)
}

// CalibrationStore holds calibrations. LatestCalibration answers an error wrapping ErrNotFound when
// the judge version has none.
type CalibrationStore interface {
	// PutCalibration writes c, and statusChange (a judge_status change row) in the same
	// transaction when it is not nil. prev is the id of the judge version's latest calibration the
	// caller read ("" for none): when another one is the latest now, nothing is written and the
	// answer wraps ErrConflict, so the caller reads again.
	PutCalibration(ctx context.Context, c Calibration, prev string, statusChange *Change) error
	LatestCalibration(ctx context.Context, project, judge string, version int64) (*Calibration, error)
	// CalibrationFor answers the newest calibration of the judge version taken on rubric version rubricVersion and
	// judge model version modelVersion: what a run that copied exactly that judge ran under. judge is the name the
	// run copied; when it has no such calibration and is a former name of a live judge, that judge's answer. An
	// error wrapping ErrNotFound when there is none.
	CalibrationFor(ctx context.Context, project, judge string, version, rubricVersion, modelVersion int64) (*Calibration, error)
	ListCalibrations(ctx context.Context, project, judge string, limit int) ([]Calibration, error)
}

// ScoreStore holds scores apps post on calls, traces, spans and sessions.
type ScoreStore interface {
	UpsertCallScores(ctx context.Context, k EvalKeys, scores []Score) (upserted int, err error)
	ListCallScores(ctx context.Context, k EvalKeys, project, callID string) ([]Score, error)
	// ListTargetScores answers the scores on a target, oldest first, at most 1,000, opened:
	// a trace's own scores, its spans' and its calls'; with SpanID, the span's and its call's;
	// with SessionID, the session's. None is an empty slice.
	ListTargetScores(ctx context.Context, k EvalKeys, project string, t ScoreTarget) ([]Score, error)
	// ListTargetScorePage answers one page of ListTargetScores: the scores after the cursor after ("" for the
	// first page), oldest first, at most 1,000, and the next page's cursor ("" on the last). A cursor this
	// server did not answer is ErrInvalid.
	ListTargetScorePage(ctx context.Context, k EvalKeys, project string, t ScoreTarget, after string) (scores []Score, next string, err error)
	// DeleteScore deletes an app's own score (source feedback, on no run result) of project, by its id, or by
	// its external id when id is "", and answers what the A/B reports read of it. None in project is
	// ErrNotFound; any other score is ErrConflict and stays.
	DeleteScore(ctx context.Context, project, id, externalID string) (WithdrawnScore, error)
}

// WithdrawnScore is what DeleteScore answers of the score it deleted, so the stored A/B reports that counted it
// can be computed again: its name, and when it was on a call of an experiment, the experiment and the first
// and last start of the call's rows in it.
type WithdrawnScore struct {
	Name        string
	Experiment  string // "" when the score was on no call of an experiment
	First, Last time.Time
}

// ScoreTarget names the scores to read: a trace (with or without a span) or a session.
type ScoreTarget struct {
	TraceID, SpanID, SessionID string
}

// SeesHoldout reports whether p may see held-out detail: a signed-in person or an admin key.
func SeesHoldout(p Principal) bool { return p.Kind == "user" || p.Role == RoleAdmin }

// EvalField names what a sealed eval text is. A text sealed for one field and project opens
// only for the same field and project.
type EvalField string

// The sealed fields.
const (
	FieldCaseInput    EvalField = "case.input"
	FieldCaseExpected EvalField = "case.expected"
	FieldCaseRecorded EvalField = "case.recorded"
	FieldResultOutput EvalField = "result.output"
	FieldScoreReason  EvalField = "score.reason"
	FieldScoreComment EvalField = "score.comment"
	FieldCaseTrace    EvalField = "case.trace"
)

// EvalKeys seals eval text at rest and fingerprints it. The zero value is not ready: Seal and Open
// answer an error, and MAC panics. It prints as EvalKeys{...}, never its keys.
type EvalKeys struct {
	box SecretBox
	mac func() hash.Hash // HMAC-SHA256 under the fingerprint key; a func, which fmt prints as an address
}

var errEvalKeysNotSet = errors.New("eval keys are not set")

// NewEvalKeys keeps box (the box of purpose "evals") and derives the fingerprint key from the
// master key: hkdf.Key(sha256.New, masterKey, nil, "bobr evals fingerprint v1", 32). A master key
// shorter than 32 bytes leaves the keys not ready.
func NewEvalKeys(box SecretBox, masterKey []byte) EvalKeys {
	if len(masterKey) < 32 {
		return EvalKeys{}
	}
	// hkdf.Key fails only for a length above 255 times the hash size, and 32 is not.
	key, _ := hkdf.Key(sha256.New, masterKey, nil, "bobr evals fingerprint v1", 32)
	return EvalKeys{box: box, mac: func() hash.Hash { return hmac.New(sha256.New, key) }}
}

// Ready reports whether k was made by NewEvalKeys with a box and a long enough master key.
func (k EvalKeys) Ready() bool { return k.box != nil && k.mac != nil }

// String, GoString and LogValue print EvalKeys{...}, so a log line never holds the keys.
func (k EvalKeys) String() string { return "EvalKeys{...}" }

// GoString is String for %#v.
func (k EvalKeys) GoString() string { return k.String() }

// LogValue is String for log/slog.
func (k EvalKeys) LogValue() slog.Value { return slog.StringValue(k.String()) }

// Seal seals plaintext with the additional data "bobr evals v1" 0x00 project 0x00 field.
// A nil plaintext seals to nil.
func (k EvalKeys) Seal(project string, field EvalField, plaintext []byte) ([]byte, error) {
	if !k.Ready() {
		return nil, errEvalKeysNotSet
	}
	if plaintext == nil {
		return nil, nil
	}
	return k.box.Seal(plaintext, evalAAD(project, field))
}

// Open opens what Seal sealed for the same project and field. A nil sealed opens to nil.
func (k EvalKeys) Open(project string, field EvalField, sealed []byte) ([]byte, error) {
	if !k.Ready() {
		return nil, errEvalKeysNotSet
	}
	if sealed == nil {
		return nil, nil
	}
	out, err := k.box.Open(sealed, evalAAD(project, field))
	if err != nil {
		return nil, fmt.Errorf("open %s: %w", field, err)
	}
	return out, nil
}

func evalAAD(project string, field EvalField) []byte {
	return []byte("bobr evals v1\x00" + project + "\x00" + string(field))
}

// MAC is the lowercase hex HMAC-SHA256, under the fingerprint key, of project and parts, each
// written as its 8-byte big-endian length and then its bytes.
func (k EvalKeys) MAC(project string, parts ...[]byte) string {
	if !k.Ready() {
		panic(errEvalKeysNotSet)
	}
	h := k.mac()
	var n [8]byte
	for _, p := range append([][]byte{[]byte(project)}, parts...) {
		binary.BigEndian.PutUint64(n[:], uint64(len(p)))
		h.Write(n[:])
		h.Write(p)
	}
	return hex.EncodeToString(h.Sum(nil))
}

// OutputMAC is the keyed fingerprint of an output: MAC(project, "output", the JSON of
// {"content": out.Content, "tool_calls": out.ToolCalls}) with tool call ids and thinking signatures
// blanked. Two outputs with the same text share it, whatever their call ids and usage. A nil out, or
// one whose JSON fails, answers "", which must never be looked up.
func (k EvalKeys) OutputMAC(project string, out *Response) string {
	if out == nil {
		return ""
	}
	var v struct {
		Content   []ContentPart `json:"content"`
		ToolCalls []ToolCall    `json:"tool_calls"`
	}
	// An empty list is the same text as none. The vendor picks tool call ids and signs thinking
	// anew on every call, so neither is part of the text.
	for _, p := range out.Content {
		p.Signature = ""
		v.Content = append(v.Content, p)
	}
	for _, c := range out.ToolCalls {
		c.ID = ""
		v.ToolCalls = append(v.ToolCalls, c)
	}
	data, err := json.Marshal(v)
	if err != nil {
		// Only an invalid json.RawMessage fails to marshal; such an output has no fingerprint.
		return ""
	}
	return k.MAC(project, []byte("output"), data)
}

// TraceLabelSource picks traces for the label queue (the traces field of enqueueLabels' body).
type TraceLabelSource struct {
	TraceIDs []string  `json:"trace_ids,omitempty"`
	Where    string    `json:"where,omitempty"` // the trace filter's base keys
	Since    time.Time `json:"since,omitzero"`
	Until    time.Time `json:"until,omitzero"`
	N        int       `json:"n,omitempty"`
}

// TraceCaseSource is addCasesFromTraces' body.
type TraceCaseSource struct {
	TraceIDs []string  `json:"trace_ids,omitempty"` // at most FromTracesMaxIDs
	Where    string    `json:"where,omitempty"`     // the trace filter's base keys; needs Since
	Since    time.Time `json:"since,omitzero"`
	Until    time.Time `json:"until,omitzero"`
	Sample   int       `json:"sample,omitempty"`   // cases to take, 1 to FromTracesMaxSample; 0 means FromTracesMaxSample
	Expected string    `json:"expected,omitempty"` // "" or "recorded": copy the output into expected
}
