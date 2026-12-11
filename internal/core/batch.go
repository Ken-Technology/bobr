// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package core

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
)

// This file is the batch workstream's shared contract: the registry blocks it adds, its header names and
// limits, and the job, row, chunk, event and view types every batch task builds on.

// HeaderLane is X-Bobr-Lane: on POST /v1/calls it forces the lane (flex or sync), and the answer names
// the lane that served.
const HeaderLane = "X-Bobr-Lane"

// HeaderIdempotencyKey makes a repeated job create by the same creator return the first job.
const HeaderIdempotencyKey = "Idempotency-Key"

// VendorBatch is a vendor's batch API (VendorSpec.Batch). A zero number means the default named.
type VendorBatch struct {
	API             string `json:"api,omitempty"`              // "openai" | "anthropic"; "" means the vendor's adapter
	MaxRows         int    `json:"max_rows,omitempty"`         // rows per vendor batch; 0 means the API's own limit
	MaxBytes        int64  `json:"max_bytes,omitempty"`        // bytes per vendor batch; 0 means the API's own limit
	MaxActive       int    `json:"max_active,omitempty"`       // vendor batches in flight per project; 0 means 20
	QueuedTokens    int64  `json:"queued_tokens,omitempty"`    // enqueued input tokens per vendor model; 0 means no cap
	WindowHours     int    `json:"window_hours,omitempty"`     // the completion window; 0 means 24, at most 168
	ExpectedMinutes int    `json:"expected_minutes,omitempty"` // prior turnaround until 10 batches are measured; 0 means the window
	CancelMinutes   int    `json:"cancel_minutes,omitempty"`   // prior time a cancel takes to finish; 0 means 10
	// openai: how the batch file is uploaded, for a vendor whose upload differs from OpenAI's.
	UploadPath    string `json:"upload_path,omitempty"`     // the upload's path under the base URL; "" means /files
	FilePurpose   string `json:"file_purpose,omitempty"`    // the upload's purpose field; "" means batch
	FileNameField string `json:"file_name_field,omitempty"` // a form field that repeats the file's name; "" sends none
}

// The defaults of a vendor's batch block.
const (
	defaultBatchMaxActive     = 20
	defaultBatchWindowHours   = 24
	defaultBatchCancelMinutes = 10
	maxBatchWindowHours       = 168
)

// Effective is vb with every zero filled: API from adapter, MaxRows and MaxBytes from api (the batch
// adapter's Defaults()), MaxActive 20, WindowHours 24, ExpectedMinutes WindowHours*60, CancelMinutes 10.
// QueuedTokens stays 0 (no cap).
func (vb VendorBatch) Effective(adapter string, api VendorBatch) VendorBatch {
	if vb.API == "" {
		vb.API = adapter
	}
	if vb.MaxRows == 0 {
		vb.MaxRows = api.MaxRows
	}
	if vb.MaxBytes == 0 {
		vb.MaxBytes = api.MaxBytes
	}
	if vb.MaxActive == 0 {
		vb.MaxActive = defaultBatchMaxActive
	}
	if vb.WindowHours == 0 {
		vb.WindowHours = defaultBatchWindowHours
	}
	if vb.ExpectedMinutes == 0 {
		vb.ExpectedMinutes = vb.WindowHours * 60
	}
	if vb.CancelMinutes == 0 {
		vb.CancelMinutes = defaultBatchCancelMinutes
	}
	return vb
}

// validate checks a vendor's batch block; adapter is the vendor's adapter, which names the batch API when
// API is empty.
func (vb *VendorBatch) validate(p *problems, adapter string) {
	switch vb.API {
	case "", "openai", "anthropic":
	default:
		p.add("batch.api", "must be openai or anthropic, got %q", vb.API)
	}
	for _, n := range []struct {
		field string
		value int64
	}{
		{"max_rows", int64(vb.MaxRows)}, {"max_bytes", vb.MaxBytes}, {"max_active", int64(vb.MaxActive)},
		{"queued_tokens", vb.QueuedTokens}, {"window_hours", int64(vb.WindowHours)},
		{"expected_minutes", int64(vb.ExpectedMinutes)}, {"cancel_minutes", int64(vb.CancelMinutes)},
	} {
		if n.value < 0 {
			p.add("batch."+n.field, "must be >= 0")
		}
	}
	api := vb.API
	if api == "" {
		api = adapter
	}
	switch {
	case vb.WindowHours > maxBatchWindowHours:
		p.add("batch.window_hours", "must be at most 168")
	case api == "anthropic" && vb.WindowHours > 0 && vb.WindowHours != defaultBatchWindowHours:
		p.add("batch.window_hours", "the anthropic batch API has a fixed 24 hour window")
	}
	for _, f := range []struct{ field, value string }{
		{"upload_path", vb.UploadPath}, {"file_purpose", vb.FilePurpose}, {"file_name_field", vb.FileNameField},
	} {
		if f.value != "" && api != "openai" {
			p.add("batch."+f.field, "only the openai batch API takes it")
		}
	}
	if vb.UploadPath != "" && !uploadPathOK(vb.UploadPath) {
		p.add("batch.upload_path", `must be a path such as /files/upload: a leading /, then letters, digits, '/', '-', '_' and '.', no "..", at most 128 characters`)
	}
	if vb.FilePurpose != "" && !formNameOK(vb.FilePurpose) {
		p.add("batch.file_purpose", "must be 1 to 64 characters of a-z, 0-9, '-' and '_'")
	}
	switch {
	case vb.FileNameField == "":
	case !formNameOK(vb.FileNameField):
		p.add("batch.file_name_field", "must be 1 to 64 characters of a-z, 0-9, '-' and '_'")
	case vb.FileNameField == "file" || vb.FileNameField == "purpose":
		p.add("batch.file_name_field", "must not be file or purpose, which the upload already sends")
	}
}

// uploadPathOK reports whether s is a path under a vendor's base URL: a leading /, then letters, digits, '/', '-',
// '_' and '.', no "..", 2 to 128 bytes.
func uploadPathOK(s string) bool {
	if len(s) < 2 || len(s) > 128 || s[0] != '/' || strings.Contains(s, "..") {
		return false
	}
	for _, c := range s {
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || strings.ContainsRune("/-_.", c)) {
			return false
		}
	}
	return true
}

// formNameOK reports whether s is 1 to 64 characters of a-z, 0-9, '-' and '_'.
func formNameOK(s string) bool {
	if len(s) < 1 || len(s) > 64 {
		return false
	}
	for _, c := range s {
		if !(c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '-' || c == '_') {
			return false
		}
	}
	return true
}

// FlexPolicy is when a native call runs on the flex lane first (Settings.Flex).
type FlexPolicy struct {
	MinDeadlineMS int `json:"min_deadline_ms"` // a call whose deadline_ms is at least this runs on flex first; 0 to 600000
}

// maxFlexDeadlineMS is the largest FlexPolicy.MinDeadlineMS: ten minutes.
const maxFlexDeadlineMS = 600_000

// validate checks the flex setting of the settings under field.
func (f *FlexPolicy) validate(p *problems, field string) {
	if f.MinDeadlineMS < 0 || f.MinDeadlineMS > maxFlexDeadlineMS {
		p.add(field+".flex.min_deadline_ms", "must be from 0 to 600000")
	}
}

// BatchSettings are the project's batch settings (SettingsSpec.Batch). A zero number means the default named.
type BatchSettings struct {
	Notify         []string `json:"notify,omitempty"`           // channel names a job's end is sent to; at most 5
	ResultsDays    int      `json:"results_days,omitempty"`     // 1 to 30; 0 means 7
	MaxStoredBytes int64    `json:"max_stored_bytes,omitempty"` // request text stored across the project's jobs; 0 means 20 GiB
	MaxRunningJobs int      `json:"max_running_jobs,omitempty"` // jobs in draft or running; 0 means 100
}

// The defaults and limits of the project's batch settings.
const (
	defaultBatchResultsDays    = 7
	maxBatchResultsDays        = 30
	defaultBatchMaxStoredBytes = 20 << 30
	defaultBatchMaxRunningJobs = 100
	maxBatchNotify             = 5
)

// Effective is b with every zero filled (a nil b gives every default): ResultsDays 7, MaxStoredBytes
// 20 GiB (20 << 30), MaxRunningJobs 100. Notify is copied as it is.
func (b *BatchSettings) Effective() BatchSettings {
	var out BatchSettings
	if b != nil {
		out = *b
		out.Notify = slices.Clone(b.Notify)
	}
	if out.ResultsDays == 0 {
		out.ResultsDays = defaultBatchResultsDays
	}
	if out.MaxStoredBytes == 0 {
		out.MaxStoredBytes = defaultBatchMaxStoredBytes
	}
	if out.MaxRunningJobs == 0 {
		out.MaxRunningJobs = defaultBatchMaxRunningJobs
	}
	return out
}

// validate checks the project's batch settings.
func (b *BatchSettings) validate(p *problems) {
	if len(b.Notify) > maxBatchNotify {
		p.add("batch.notify", "at most 5 channels")
	}
	for i, name := range b.Notify {
		field := fmt.Sprintf("batch.notify[%d]", i)
		if !ValidName(name) {
			p.add(field, "must be a channel name, got %q", name)
		} else if slices.Contains(b.Notify[:i], name) {
			p.add(field, "channel %s is listed twice", name)
		}
	}
	if b.ResultsDays != 0 && (b.ResultsDays < 1 || b.ResultsDays > maxBatchResultsDays) {
		p.add("batch.results_days", "must be from 1 to 30")
	}
	if b.MaxStoredBytes < 0 {
		p.add("batch.max_stored_bytes", "must be >= 0")
	}
	if b.MaxRunningJobs < 0 {
		p.add("batch.max_running_jobs", "must be >= 0")
	}
}

// The states of a job.
type BatchJobState string

const (
	JobDraft     BatchJobState = "draft"     // created; rows are being added; nothing runs
	JobRunning   BatchJobState = "running"   // started; an open job still takes rows
	JobCanceling BatchJobState = "canceling" // cancel asked; vendor batches are being cancelled
	JobCompleted BatchJobState = "completed" // every row is terminal
	JobCanceled  BatchJobState = "canceled"  // cancelled; rows that had not finished are canceled
)

// The states of a row. Succeeded, failed and canceled are terminal; a succeeded row's answer never changes.
type RowState string

const (
	RowQueued    RowState = "queued"
	RowRunning   RowState = "running"
	RowSucceeded RowState = "succeeded"
	RowFailed    RowState = "failed"
	RowCanceled  RowState = "canceled"
)

// The states of a chunk.
type ChunkState string

const (
	ChunkPlanned    ChunkState = "planned"
	ChunkSubmitting ChunkState = "submitting"
	ChunkRunning    ChunkState = "running"
	ChunkCanceling  ChunkState = "canceling"
	ChunkEnded      ChunkState = "ended"
	ChunkFailed     ChunkState = "failed"
	ChunkAbandoned  ChunkState = "abandoned"
)

// Escalate says whether a late vendor batch is cancelled and its rows moved to a faster lane.
type Escalate string

const (
	EscalateNever Escalate = "never" // the default: a late batch keeps its rows and finishes late and cheap
	EscalateAuto  Escalate = "auto"  // opt-in: needs the job's MaxCostUSD above 0
)

// The sources of a job.
const (
	JobSourceNative = "native" // POST /v1/batch/jobs
	JobSourceOpenAI = "openai" // POST /v1/files and /v1/batches
)

// The batch limits.
const (
	BatchMaxJobRows     = 1_000_000 // rows per job
	BatchMaxJobBytes    = 2 << 30   // request text per job
	BatchMaxCreateRows  = 1_000     // inline rows on create
	BatchMaxAddRows     = 10_000    // rows per add
	BatchMaxAddBytes    = 32 << 20  // body bytes per add
	BatchMaxResultsPage = 1_000     // results per page
	BatchMaxPlanRows    = 10_000    // rows per plan request
	BatchMaxAttempts    = 4         // placements per row
)

// ErrBatchRefused is what a job, a file or a plan naming an operation that says no_batch answers:
// 400 batch_refused. Wrap it with Errorf(ErrBatchRefused, ...) to give the message.
var ErrBatchRefused = errors.New("batch refused")

// ErrTooLarge is a body over its size limit: 413 invalid.
var ErrTooLarge = errors.New("too large")

// ErrNotCreator is an act on a job or file the principal can see but did not create, and whose act
// needs the creator (or, for a cancel, role change): 403 forbidden.
var ErrNotCreator = errors.New("not the creator")

// BatchJobSpec is what a caller asks of a job.
type BatchJobSpec struct {
	Operation      string     `json:"operation"`
	Within         string     `json:"within,omitempty"`          // a Go duration from 5m to 168h, counted from the start; not with Deadline; neither set means 24h
	Deadline       *time.Time `json:"deadline,omitempty"`        // RFC 3339, 5 minutes to 168 hours ahead; not with Within
	Lanes          []string   `json:"lanes,omitempty"`           // the lanes rows may run on: sync, flex, batch; empty means all three
	Escalate       Escalate   `json:"escalate,omitempty"`        // "" means never; auto needs MaxCostUSD above 0
	MaxCostUSD     float64    `json:"max_cost_usd,omitempty"`    // 0 means no cap
	Confidence     float64    `json:"confidence,omitempty"`      // the quantile turnaround is read at; 0 means 0.95, else 0.5 to 0.999
	Open           bool       `json:"open,omitempty"`            // keeps taking rows after the start, until close
	MinChunkRows   int        `json:"min_chunk_rows,omitempty"`  // open jobs: rows a chunk waits for; 0 means 1000
	MaxWaitS       int        `json:"max_wait_s,omitempty"`      // open jobs: the longest the oldest queued row waits; 0 means 300
	MaxConcurrency int        `json:"max_concurrency,omitempty"` // sync and flex rows at once; 0 means 8
}

// RowCounts are a job's (or a chunk's) rows by state.
type RowCounts struct {
	Total     int64 `json:"total"`
	Queued    int64 `json:"queued"`
	Running   int64 `json:"running"`
	Succeeded int64 `json:"succeeded"`
	Failed    int64 `json:"failed"`
	Canceled  int64 `json:"canceled"`
}

// LaneTotals are a job's numbers on one lane.
type LaneTotals struct {
	Rows              int64   `json:"rows"`     // rows whose answer came from this lane
	Attempts          int64   `json:"attempts"` // ledger rows recorded on this lane
	CostUSD           float64 `json:"cost_usd"`
	SyncEquivalentUSD float64 `json:"sync_equivalent_usd"`
	SavingsUSD        float64 `json:"savings_usd"` // SyncEquivalentUSD - CostUSD, on read; never stored
	SupersededUSD     float64 `json:"superseded_usd"`
	UnpricedLane      bool    `json:"unpriced_lane,omitempty"` // an attempt ran on an entry with no price: billed at the model's, it saved nothing
}

// BatchTotals is what batch_jobs.totals holds.
type BatchTotals struct {
	CostUSD           float64               `json:"cost_usd"`
	SyncEquivalentUSD float64               `json:"sync_equivalent_usd"` // the same usage at the sync price; superseded attempts add none
	SupersededUSD     float64               `json:"superseded_usd"`      // billed answers that came after the row was answered: the hedge tax
	ByLane            map[string]LaneTotals `json:"by_lane"`
}

// BatchJob is a job as stored and answered. It never holds row text.
type BatchJob struct {
	ID                string                `json:"id"` // UUIDv7
	Project           string                `json:"project"`
	Operation         string                `json:"operation"`
	State             BatchJobState         `json:"state"`
	Source            string                `json:"source"` // JobSourceNative | JobSourceOpenAI
	Spec              BatchJobSpec          `json:"spec"`
	Open              bool                  `json:"open"`            // takes rows now: a draft, or a running open job not closed
	Sensitive         bool                  `json:"sensitive"`       // its operation was sensitive at create: each row's text is served once
	CreatedBy         string                `json:"created_by"`      // key name or user email
	CreatedByKind     string                `json:"created_by_kind"` // "key" | "user"
	DeadlineAt        *time.Time            `json:"deadline_at,omitempty"`
	Counts            RowCounts             `json:"counts"`
	Bytes             int64                 `json:"bytes"`   // request text stored for its rows
	ByLane            map[string]LaneTotals `json:"by_lane"` // never null: {} before any row ran
	CostUSD           float64               `json:"cost_usd"`
	SyncEquivalentUSD float64               `json:"sync_equivalent_usd"`
	SavingsUSD        float64               `json:"savings_usd"` // SyncEquivalentUSD - CostUSD; negative when the job cost more than sync
	SupersededUSD     float64               `json:"superseded_usd"`
	CancelReason      string                `json:"cancel_reason,omitempty"`
	CreatedAt         time.Time             `json:"created_at"`
	StartedAt         *time.Time            `json:"started_at,omitempty"`
	EndedAt           *time.Time            `json:"ended_at,omitempty"`
	ResultsExpireAt   *time.Time            `json:"results_expire_at,omitempty"`
}

// BatchRowIn is one row a caller adds: exactly one of Request (chat) and Embed (embedding), as the
// job's operation type says. CustomID, Tenant, Entity, Unit and Privacy stay in bobr; no vendor sees them.
type BatchRowIn struct {
	CustomID string `json:"custom_id"` // unique in the job; 1 to 256 bytes of text
	Tenant   string `json:"tenant,omitempty"`
	Entity   string `json:"entity,omitempty"`
	Unit     string `json:"unit,omitempty"`
	// Privacy is the row's own requirement, the object a native call's privacy is; it narrows the resolved one,
	// and a row that carries one runs on sync only.
	Privacy *PrivacyNeed  `json:"privacy,omitempty"`
	Request *Request      `json:"request,omitempty"`
	Embed   *EmbedRequest `json:"embed,omitempty"`
}

// UnmarshalJSON reads a row with no unknown field, as every route and file that takes rows reads one, and its
// privacy with DecodePrivacyObject: null, a field set to null and anything that is not such an object are refused,
// so a row that fills privacy from a template and leaves it unset never loses the requirement quietly. A native
// call's own privacy is not read here and keeps its rules.
func (r *BatchRowIn) UnmarshalJSON(b []byte) error {
	type row BatchRowIn // no methods: decoding it does not come back here
	var in struct {
		row
		Privacy json.RawMessage `json:"privacy"` // hides row's; a RawMessage keeps a null
	}
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&in); err != nil {
		return err
	}
	*r = BatchRowIn(in.row)
	if in.Privacy != nil {
		need, ok := DecodePrivacyObject(in.Privacy)
		if !ok {
			return errors.New(MsgPrivacyObject)
		}
		r.Privacy = need
	}
	return nil
}

// BatchRow is one row as stored. It is never JSON: Request and Result are sealed bytes.
type BatchRow struct {
	JobID          string
	Seq            int64  // from 0, in the order rows were added
	ID             string // UUIDv7: the call id of every attempt of the row
	CustomID       string
	State          RowState
	Lane           string         // the lane of its current or last chunk; "" before the first
	Attempts       int            // placements so far (ledger rows recorded for it)
	AttemptLog     []BatchAttempt // every attempt, in order
	ChunkID        string         // its current or last chunk; "" before the first
	Excluded       []string       // TargetKey.String() of each target that failed it
	Tenant         string
	Entity         string
	Unit           string
	Privacy        string // the row's requirement in X-Bobr-Privacy's header form ((*PrivacyNeed).String()); "" for none
	EstInputTokens int
	Bytes          int64
	Request        []byte // sealed; nil once deleted
	Result         []byte // sealed; nil until it succeeded
	ErrorKind      ErrorKind
	ErrorMessage   string
	CostUSD        float64 // the sum of its attempts' cost
	Sensitive      bool    // its text is deleted by the first read of its result
	UpdatedAt      time.Time
}

// BatchRowError is why a row failed.
type BatchRowError struct {
	Kind    ErrorKind `json:"kind"`
	Message string    `json:"message"`
}

// BatchRowResult is one row as GET /v1/batch/jobs/{id}/results answers it.
type BatchRowResult struct {
	CustomID    string         `json:"custom_id"`
	State       RowState       `json:"state"`
	Lane        string         `json:"lane,omitempty"`      // the lane that answered, or that last tried
	Response    *Response      `json:"response,omitempty"`  // a chat row that succeeded
	Embedding   *EmbedResponse `json:"embedding,omitempty"` // an embedding row that succeeded
	Error       *BatchRowError `json:"error,omitempty"`     // a failed or canceled row
	CostUSD     float64        `json:"cost_usd"`
	TextDeleted bool           `json:"text_deleted,omitempty"` // a sensitive row whose text an earlier read deleted: no response or embedding
	Attempts    []BatchAttempt `json:"attempts"`               // every attempt of the row, in order, across lanes and vendors; never null
}

// BatchAttempt is one ledger row of a batch row: the native call answer's attempt, plus lane and payer.
type BatchAttempt struct {
	Attempt     int        `json:"attempt"`
	Lane        string     `json:"lane"`
	Vendor      string     `json:"vendor"`
	VendorModel string     `json:"vendor_model"`
	Tier        int        `json:"tier"`
	Status      string     `json:"status"`
	ErrorKind   ErrorKind  `json:"error_kind,omitempty"`
	HTTPStatus  int        `json:"http_status,omitempty"`
	LatencyMS   int64      `json:"latency_ms"`
	Usage       Usage      `json:"usage"` // without the vendor's raw object
	CostUSD     float64    `json:"cost_usd"`
	CostSource  CostSource `json:"cost_source"`
	FellBack    bool       `json:"fell_back"`
	SchemaMode  string     `json:"schema_mode,omitempty"`
	Payer       string     `json:"payer,omitempty"`
	TenantKeyID string     `json:"tenant_key_id,omitempty"`
}

// BatchAttemptOf is the attempt of one ledger row: its fields copied, Usage.Raw cleared, and Lane
// LaneSync when the row's lane is "".
func BatchAttemptOf(row CallRow) BatchAttempt {
	u := row.Usage
	u.Raw = nil
	lane := row.Lane
	if lane == "" {
		lane = LaneSync
	}
	return BatchAttempt{Attempt: row.Attempt, Lane: lane, Vendor: row.Vendor, VendorModel: row.VendorModel, Tier: row.Tier,
		Status: row.Status, ErrorKind: row.ErrorKind, HTTPStatus: row.HTTPStatus, LatencyMS: row.LatencyMS, Usage: u,
		CostUSD: row.CostUSD, CostSource: row.CostSource, FellBack: row.FellBack, SchemaMode: row.SchemaMode,
		Payer: row.Payer, TenantKeyID: row.TenantKeyID}
}

// TargetKey names one target: a vendor's entry in one lane of a model's route.
type TargetKey struct {
	Vendor      string `json:"vendor"`
	VendorModel string `json:"vendor_model"`
	Lane        string `json:"lane"`
}

// String is "vendor@lane", the form BatchRow.Excluded and the CLI use.
func (k TargetKey) String() string { return k.Vendor + "@" + k.Lane }

// BatchChunk is the rows sent to one target together.
type BatchChunk struct {
	ID                string     `json:"id"` // UUIDv7; also the vendor batch's bobr_chunk metadata
	JobID             string     `json:"job_id"`
	Project           string     `json:"project"`
	Lane              string     `json:"lane"`
	Model             string     `json:"model"`
	Vendor            string     `json:"vendor"`
	VendorModel       string     `json:"vendor_model"`
	Tier              int        `json:"tier"`
	State             ChunkState `json:"state"`
	VendorBatchID     string     `json:"vendor_batch_id,omitempty"`
	VendorFiles       []string   `json:"vendor_files,omitempty"`
	Rows              int        `json:"rows"`
	Counts            RowCounts  `json:"counts"`
	EstUSD            float64    `json:"est_usd"`
	CreatedAt         time.Time  `json:"created_at"`
	SubmittedAt       *time.Time `json:"submitted_at,omitempty"`
	CancelRequestedAt *time.Time `json:"cancel_requested_at,omitempty"`
	EndedAt           *time.Time `json:"ended_at,omitempty"`
	NextPollAt        *time.Time `json:"next_poll_at,omitempty"`
	PollLeaseUntil    *time.Time `json:"poll_lease_until,omitempty"`
	PollEveryS        int        `json:"poll_every_s"`    // the current poll interval: 30, doubling to 300
	Error             string     `json:"error,omitempty"` // the vendor's message when the chunk failed; never request text
}

// BatchEvent is one thing that happened to a job. Kinds: created, started, closed, cancel_requested,
// planned, submitted, ingested, vendor_failed, rows_failed_over, cancel_ahead, escalated,
// budget_exceeded, superseded, warmed, taken_over, recovered, resubmitted, rows_requeued, repoll,
// completed, canceled, notified. Detail never holds row text.
type BatchEvent struct {
	ID      int64           `json:"id"`
	JobID   string          `json:"job_id"`
	At      time.Time       `json:"at"`
	Kind    string          `json:"kind"`
	ChunkID string          `json:"chunk_id,omitempty"`
	Rows    int             `json:"rows,omitempty"`
	Detail  json.RawMessage `json:"detail,omitempty"`
	Node    string          `json:"node,omitempty"` // the process that wrote it
}

// BatchExplain is GET /admin/v1/batch/jobs/{id}/explain. It holds no row text.
type BatchExplain struct {
	Job         BatchJob        `json:"job"`
	Chunks      []BatchChunk    `json:"chunks"`
	Events      []BatchEvent    `json:"events"`            // oldest first, at most 5000
	Plans       []BatchEvent    `json:"plans"`             // the planned events of Events: each plan decision as the planner wrote it
	Escalations []BatchEvent    `json:"escalations"`       // the cancel_ahead, escalated and budget_exceeded events of Events
	CallID      string          `json:"call_id,omitempty"` // with custom_id: the row's id, the call id of every attempt
	Row         *BatchRowResult `json:"row,omitempty"`     // with custom_id: that row, its attempts from the ledger
	Calls       []CallRow       `json:"calls,omitempty"`   // with custom_id: that row's ledger rows, by call_id, in attempt order
}

// TargetStats are a target's measured numbers, or its priors until it has 10 samples.
type TargetStats struct {
	Source         string  `json:"source"` // "measured" | "prior"
	Samples        int     `json:"samples"`
	TurnaroundS    float64 `json:"turnaround_s"` // at the confidence asked
	TurnaroundP50S float64 `json:"turnaround_p50_s"`
	TurnaroundP95S float64 `json:"turnaround_p95_s"`
	CancelS        float64 `json:"cancel_s"` // at the confidence asked
	RowFailRate    float64 `json:"row_fail_rate"`
	LatencyP50MS   float64 `json:"latency_p50_ms"` // sync and flex
	LatencyP95MS   float64 `json:"latency_p95_ms"`
	FlexBusyRate   float64 `json:"flex_busy_rate"`
}

// TargetView is one target as GET /admin/v1/batch/targets shows it.
type TargetView struct {
	Target    TargetKey   `json:"target"`
	Model     string      `json:"model"`
	Tier      int         `json:"tier"` // its tier in the model's whole route; a plan numbers tiers within one lane
	Stats     TargetStats `json:"stats"`
	InFlight  int         `json:"in_flight"`  // its vendor batches planned, submitting, running or canceling
	MaxActive int         `json:"max_active"` // the vendor's effective max_active; 0 for sync and flex
}

// JobFilter selects jobs. A zero field does not filter.
type JobFilter struct {
	State         BatchJobState
	Operation     string
	CreatedBy     string // with CreatedByKind: only that creator's jobs (a call key's own)
	CreatedByKind string
	Cursor        string // opaque, from the previous page
	Limit         int    // 0 means 50, max 500
}

// ResultFilter selects a job's results.
type ResultFilter struct {
	State RowState // "" means every terminal state
	After string   // opaque, from the previous page
	Limit int      // 0 means 1000, max 1000
}

// TargetFilter selects targets. A zero field does not filter.
type TargetFilter struct {
	Model  string
	Vendor string
}

// The bodies of the job routes.
type BatchJobCreate struct {
	Spec BatchJobSpec `json:"spec"`
	Rows []BatchRowIn `json:"rows,omitempty"` // at most BatchMaxCreateRows (BatchMaxPlanRows on the plan route)
}

type BatchRowsIn struct {
	Rows []BatchRowIn `json:"rows"`
}

type BatchRowsAdded struct {
	Added   int `json:"added"`
	Skipped int `json:"skipped"` // custom ids already in the job, or repeated in the request
}

type BatchCancel struct {
	Reason string `json:"reason,omitempty"` // at most 256 bytes of text
}

type BatchJobPage struct {
	Jobs       []BatchJob `json:"jobs"` // never null
	NextCursor string     `json:"next_cursor,omitempty"`
}

type BatchResultPage struct {
	Results    []BatchRowResult `json:"results"` // never null
	NextCursor string           `json:"next_cursor,omitempty"`
}
