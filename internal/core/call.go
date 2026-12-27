// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package core

import "time"

// CostSource says where a call row's cost came from.
type CostSource string

const (
	CostVendorReported CostSource = "vendor_reported"
	CostPriceTable     CostSource = "price_table"
	CostEstimate       CostSource = "estimate"
	CostNone           CostSource = "none"
	CostSubscription   CostSource = "subscription" // billed to a flat subscription; recorded at cost 0
)

// CacheStatus is what the response cache did for a call: on every row of the call and in X-Bobr-Cache.
type CacheStatus string

const (
	CacheOff     CacheStatus = "off"     // no response cache, or it is off for this call
	CacheHit     CacheStatus = "hit"     // answered from a stored answer; no vendor was called
	CacheMiss    CacheStatus = "miss"    // looked up and not found; the answer may be stored
	CachePartial CacheStatus = "partial" // some inputs answered from the cache (embeddings)
	CacheBypass  CacheStatus = "bypass"  // the cache will not serve this call; CacheReason says why
	CacheRefresh CacheStatus = "refresh" // the caller sent no-cache; the answer replaces the entry
)

// The sources of a row (CallRow.Source).
const (
	SourceGateway    = "gateway"    // a call through the gateway
	SourceIngest     = "ingest"     // a row an app posted for a call it made itself
	SourceImport     = "import"     // a row from bobr ledger import
	SourcePlayground = "playground" // a person's trial run through the gateway
	SourceEval       = "eval"       // a call bobr's own eval runner made
)

// The payers of an attempt (CallRow.Payer).
const (
	PayerOperator = "operator" // the vendor key the project holds
	PayerTenant   = "tenant"   // a key the call's tenant stored
)

// The budget actions on a row (CallRow.BudgetAction). When several apply, blocked wins over over,
// which wins over switched, which wins over rerouted, which wins over exempt.
const (
	BudgetRerouted = "rerouted" // a spent budget moved the call off a vendor
	BudgetSwitched = "switched" // a spent budget moved the call to a cheaper model
	BudgetOver     = "over"     // every vendor was spent; the call went ahead
	BudgetBlocked  = "blocked"  // a hard budget refused the call
	BudgetExempt   = "exempt"   // a budget let the call through without counting it: its model is exempt until a date
)

// CallRow is one ledger row: one vendor attempt, or one refused call with no attempt.
//
// The first attempt's row ID equals its CallID, so the value of X-Bobr-Call-Id
// is always a valid {id} for GET /admin/v1/calls/{id}.
type CallRow struct {
	ID            string        `json:"id"`      // UUIDv7, one per attempt
	CallID        string        `json:"call_id"` // UUIDv7, shared by the attempts of one call
	Attempt       int           `json:"attempt"` // 1-based
	Project       string        `json:"project"`
	StartedAt     time.Time     `json:"started_at"`
	Operation     string        `json:"operation"`
	Group         string        `json:"group"`
	Variant       string        `json:"variant"`
	Type          OperationType `json:"type"`
	Model         string        `json:"model"`         // bobr's model name
	ModelVersion  int64         `json:"model_version"` // version of the model object, which is the price-table version
	Vendor        string        `json:"vendor"`
	VendorModel   string        `json:"vendor_model"`
	Status        string        `json:"status"` // "ok" | "error" | "refused"
	ErrorKind     ErrorKind     `json:"error_kind,omitempty"`
	ErrorMessage  string        `json:"error_message,omitempty"` // the vendor's message, cut to 500 characters (runes); never the request text, and empty when Sensitive but for bobr's fixed text on a reserve_ms skip or cut
	HTTPStatus    int           `json:"http_status,omitempty"`
	FinishReason  string        `json:"finish_reason,omitempty"` // stop, length, tool_calls, content_filter; "" when the attempt failed
	Tier          int           `json:"tier"`                    // 0-based index of the route tier this attempt ran in
	FellBack      bool          `json:"fell_back,omitempty"`     // true on an attempt that was not the first
	Stream        bool          `json:"stream,omitempty"`
	Usage         Usage         `json:"usage"`
	CostUSD       float64       `json:"cost_usd"`
	CostSource    CostSource    `json:"cost_source"`
	LatencyMS     int64         `json:"latency_ms"`
	TTFTMS        int64         `json:"ttft_ms,omitempty"` // time to first chunk, streams only
	CacheStatus   CacheStatus   `json:"cache_status"`
	ThinkingAsked ThinkingLevel `json:"thinking_asked,omitempty"`
	ThinkingSent  ThinkingLevel `json:"thinking_sent,omitempty"`
	PromptName    string        `json:"prompt_name,omitempty"`
	PromptVersion int64         `json:"prompt_version,omitempty"`
	Tenant        string        `json:"tenant,omitempty"`
	Entity        string        `json:"entity,omitempty"`
	UnitKey       string        `json:"unit_key,omitempty"`
	ConfigHash    string        `json:"config_hash,omitempty"`
	Trusted       bool          `json:"trusted"`               // false for rows other apps post
	Source        string        `json:"source"`                // "gateway" | "ingest" | "import" | "playground" | "eval"
	ExternalID    string        `json:"external_id,omitempty"` // unique per project when set
	Sensitive     bool          `json:"sensitive,omitempty"`
	HasCapture    bool          `json:"has_capture,omitempty"`

	// The fields below are filled by the pipeline and the workstreams that hook into it. Each column has a
	// default every older row keeps.
	CacheReason   string  `json:"cache_reason,omitempty"`   // why the response cache bypassed, refreshed or did not store
	CacheHitOf    string  `json:"cache_hit_of,omitempty"`   // on a cache hit: the call_id whose answer was served
	SavedUSD      float64 `json:"saved_usd,omitempty"`      // on a cache hit: what that call cost
	CachePlanID   int64   `json:"cache_plan_id,omitempty"`  // the vendor prompt-cache plan in force; 0 for none
	BudgetAction  string  `json:"budget_action,omitempty"`  // "" | "rerouted" | "switched" | "over" | "blocked" | "exempt"
	BudgetName    string  `json:"budget_name,omitempty"`    // the budget behind BudgetAction
	Lane          string  `json:"lane,omitempty"`           // "sync" | "flex" | "batch"; the store writes "sync" for ""
	JobID         string  `json:"job_id,omitempty"`         // the batch job the row belongs to
	Run           string  `json:"run,omitempty"`            // X-Bobr-Run: the eval run or climb the call belongs to
	VariantForced bool    `json:"variant_forced,omitempty"` // the caller named the variant instead of drawing one
	Experiment    string  `json:"experiment,omitempty"`     // the A/B experiment the variant was drawn for
	Family        string  `json:"family,omitempty"`         // the served model's family (ModelSpec.Family)
	CatalogModel  string  `json:"catalog_model,omitempty"`  // the served model's catalog identity (ModelSpec.Catalog)
	TraceID       string  `json:"trace_id,omitempty"`       // 32 lowercase hex: the caller's W3C trace id, else the call id without dashes
	ParentSpanID  string  `json:"parent_span_id,omitempty"` // 16 lowercase hex: the caller's span id; "" when it sent none
	SessionID     string  `json:"session_id,omitempty"`     // X-Bobr-Session, else the request's session id
	Caller        string  `json:"caller,omitempty"`         // the name of the key or person that made the call
	Payer         string  `json:"payer,omitempty"`          // "operator" | "tenant"; the store writes "operator" for ""
	TenantKeyID   string  `json:"tenant_key_id,omitempty"`  // the tenant key the attempt went out with; "" for the operator's
	Privacy       string  `json:"privacy,omitempty"`        // the call's privacy requirement; "" for none
	PrivacyMet    bool    `json:"privacy_met,omitempty"`    // with Privacy set: the attempt went to an entry that meets it
	Picked        string  `json:"picked,omitempty"`         // the model a tenant or the call picked; "" for none
	Dimensions    int     `json:"dimensions,omitempty"`     // embeddings: the dimensions asked for; 0 for none
	SchemaMode    string  `json:"schema_mode,omitempty"`    // how a JSON output request was sent: "" | "json_schema" | "json_object" | "tool"
	// ThinkingCaller is the level the request asked, after the prompt fill, whether or not the registry
	// replaced it; ThinkingAsked is the level the attempt ran with: its route entry's reasoning when set, else the
	// call's. "" when the request asked none.
	ThinkingCaller ThinkingLevel `json:"thinking_caller,omitempty"`
	// LeftOut names each route entry the call left out before routing because its input estimate was over the
	// entry's max_input_tokens, with the estimate and the limit, which every row of the call's run carries, or because
	// the bucket of the rate limit at entry it names was full for the call, at its start or at the entry's try, with
	// the limit and the bucket, which the rows written from then on carry: bobr's own text, which holds no request
	// text, so a sensitive row keeps it. "" when no entry was left out.
	LeftOut string `json:"left_out,omitempty"`
}

// Sent reports whether the row made a vendor request: every row except a refused one, and one bobr stopped
// before sending it (circuit_open, limited, budget or privacy) with http_status 0.
func (r CallRow) Sent() bool {
	if r.Status == "refused" {
		return false
	}
	switch r.ErrorKind {
	case ErrCircuitOpen, ErrLimited, ErrBudget, ErrPrivacy:
		return r.HTTPStatus != 0
	}
	return true
}

// CallFilter selects ledger rows. A zero field does not filter.
type CallFilter struct {
	CallID    string   // the attempts of one call
	IDs       []string // only the rows with these ids; a call id is its first attempt's row id
	Operation string
	Group     string
	Model     string
	Vendor    string
	Status    string
	Tenant    string
	Tier      *int // nil does not filter; 0 is the first tier
	Since     time.Time
	Until     time.Time
	Limit     int    // 0 means 50, max 500
	Cursor    string // opaque, from the previous page

	Run        string // only rows of this eval run or climb
	Source     string // only rows of this source, a Source* constant
	Experiment string // only rows drawn for this A/B experiment
	Lane       string // only rows of this lane, a Lane* constant
	JobID      string // only rows of this batch job
	TraceID    string // only rows of this trace
	ExternalID string // only the row with this external_id
	Tagged     *bool  // nil does not filter; true: only rows with a run tag; false: only rows without one

	Payer string // tenancy: only rows of this payer, PayerOperator or PayerTenant

	Where []Filter // the parsed filter grammar, ANDed with the fields above; nil does not filter

	// FormerNames are the project's former names: Operation, Group, Model and Vendor also match the rows
	// written under a former name of theirs. Not JSON: the API fills it from the snapshot.
	FormerNames FormerNames
}

// SpendFilter selects and groups ledger rows for a spend report. It mirrors
// the query of GET /admin/v1/spend. A zero field does not filter.
type SpendFilter struct {
	By        string // "group" | "operation" | "model" | "vendor" | "tier" | "status" | "day" | "run" | "lane" | "experiment" | "source" | "payer" | "tenant" | "variant" | "caller"; "" means "group"
	Interval  string // "" | "day": "day" splits every row by UTC day and sets SpendRow.Day; not allowed with By "day"
	Since     time.Time
	Until     time.Time
	Group     string
	Operation string
	Limit     int // the costliest keys kept, 1 to 1000; 0 means 10; the rest is one Others row per day. Not used with By "day"

	Run     string // only rows of this eval run or climb
	Source  string // only rows of this source
	Tagged  *bool  // as in CallFilter
	Trusted *bool  // nil does not filter; true: only rows bobr wrote or an admin imported; false: only rows an app posted

	// tenancy: only rows of this payer and of this tenant.
	Payer  string
	Tenant string
	Caller string // only rows of this caller: the key or person that made the call

	// FormerNames are former names to count under their current names; the API fills it from the snapshot.
	// By group, operation, model, vendor or caller (a key's former names), a former name's rows are summed into its
	// current name's row, and Group, Operation and Caller also match the rows written under a former name of theirs.
	// Not JSON.
	FormerNames FormerNames
}

// SpendRow is one line of a spend report: the sums of the ledger rows with one
// value of the By dimension, and with Interval "day", on one UTC day.
type SpendRow struct {
	Key                  string  `json:"key"`              // the value of the By dimension; for By "day" the UTC date as YYYY-MM-DD; "" on the Others row
	Day                  string  `json:"day,omitempty"`    // the UTC date as YYYY-MM-DD, set when Interval is "day"
	Others               bool    `json:"others,omitempty"` // the sum of every key past the limit
	Calls                int64   `json:"calls"`            // distinct call ids
	CostUSD              float64 `json:"cost_usd"`
	WastedCostUSD        float64 `json:"wasted_cost_usd"` // the cost of the rows whose status is not "ok": failed attempts, billed or not
	UnpricedCalls        int64   `json:"unpriced_calls"`  // distinct calls with a row of cost source "none" that has usage, or that is "ok" and no cache hit
	InputTokens          int64   `json:"input_tokens"`
	CacheReadTokens      int64   `json:"cache_read_tokens"`
	CacheWriteTokens     int64   `json:"cache_write_tokens"`
	CacheWriteLongTokens int64   `json:"cache_write_long_tokens"`
	ReasoningTokens      int64   `json:"reasoning_tokens"`
	OutputTokens         int64   `json:"output_tokens"`
	Errors               int64   `json:"errors"` // rows whose status is not "ok": failed attempts, not failed calls
	// Total marks the last row Store.Spend returns: the sums over every row the filter keeps, with Calls
	// and UnpricedCalls counting each call once. Its Key, Day and Others are empty.
	Total bool `json:"-"`
}

// Capture is the stored request and response text of one call.
type Capture struct {
	CallID    string    `json:"call_id"`
	Project   string    `json:"project"`
	Operation string    `json:"operation"` // the call's or span's; the write that marks it sensitive deletes the capture by it
	CreatedAt time.Time `json:"created_at"`
	ExpiresAt time.Time `json:"expires_at"`
	Request   []byte    `json:"request"` // plaintext in memory, encrypted at rest
	Response  []byte    `json:"response"`
	TraceID   string    `json:"-"` // the call's or span's, on writes only: the store skips the capture when the trace is capture off
}

// Role4Key is the role of an API key or a signed-in user.
type Role4Key string

const (
	RoleCall   Role4Key = "call"
	RoleRead   Role4Key = "read"
	RoleChange Role4Key = "change"
	RoleAdmin  Role4Key = "admin"
)

// APIKey is an API key as stored and listed. The key itself is shown once, at creation.
type APIKey struct {
	ID        string     `json:"id"`
	Project   string     `json:"project"`
	Name      string     `json:"name"`
	Role      Role4Key   `json:"role"`
	Prefix    string     `json:"prefix"` // first 12 chars, shown in lists
	CreatedAt time.Time  `json:"created_at"`
	RevokedAt *time.Time `json:"revoked_at,omitempty"`
	// LastUsedAt is the last request the key authenticated, to about a minute; nil when never seen. Only ListKeys
	// reads it.
	LastUsedAt *time.Time `json:"last_used_at,omitempty"`
	// Client is the client the key was made for, such as "claude-code" (ValidKeyClient); "" for none. It is set at
	// creation and never changes.
	Client string `json:"client,omitempty"`

	// tenancy: the tenant the key is bound to ("" for none), and its grants, such as "tenant_keys".
	Tenant string   `json:"tenant,omitempty"`
	Grants []string `json:"grants,omitempty"`
}

// KeyNameRule is what a key's name must be (ValidName), on a create and on a rename. A name in the rule is a caller
// value too, and never an email, so a key's calls are never counted as a person's.
const KeyNameRule = "a key name is 1-128 characters of a-z, 0-9, '.', '_' and '-', starting with a letter or digit"

// KeyClientPattern is what a key's client matches: 1 to 64 characters of a-z, 0-9, '.', '_' and '-', starting with
// a letter or digit. api/openapi.yaml holds the same pattern.
const KeyClientPattern = `^[a-z0-9][a-z0-9._-]{0,63}$`

// KeyClientRule is the message refusing a client out of KeyClientPattern.
const KeyClientRule = "a key client is 1-64 characters of a-z, 0-9, '.', '_' and '-', starting with a letter or digit"

// ValidKeyClient reports whether s may be a key's client: "" for none, or a match of KeyClientPattern.
func ValidKeyClient(s string) bool {
	if len(s) > 64 {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c >= 'a' && c <= 'z', c >= '0' && c <= '9':
		case i > 0 && (c == '.' || c == '_' || c == '-'):
		default:
			return false
		}
	}
	return true
}

// FormerKeyNameError refuses name for a key: it is a former name of key current, whose budgets count the calls made
// under it. ErrConflict.
func FormerKeyNameError(name, current string) error {
	return Errorf(ErrConflict, "key %s is a former name of key %s, and its calls count there; pick another name", name, current)
}

// KeyPrefix starts every key. Key format: "bobr_" + 40 chars of base62. Only its SHA-256 is stored.
const KeyPrefix = "bobr_"
