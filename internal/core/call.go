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
	ErrorMessage  string        `json:"error_message,omitempty"` // the vendor's message, cut to 500 characters (runes); never the request text, and empty when Sensitive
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
	CacheStatus   string        `json:"cache_status"`      // response cache: "off" | "hit" | "miss"
	ThinkingAsked ThinkingLevel `json:"thinking_asked,omitempty"`
	ThinkingSent  ThinkingLevel `json:"thinking_sent,omitempty"`
	PromptName    string        `json:"prompt_name,omitempty"`
	PromptVersion int64         `json:"prompt_version,omitempty"`
	Tenant        string        `json:"tenant,omitempty"`
	Entity        string        `json:"entity,omitempty"`
	UnitKey       string        `json:"unit_key,omitempty"`
	ConfigHash    string        `json:"config_hash,omitempty"`
	Trusted       bool          `json:"trusted"`               // false for rows other apps post
	Source        string        `json:"source"`                // "gateway" | "ingest" | "import"
	ExternalID    string        `json:"external_id,omitempty"` // unique per project when set
	Sensitive     bool          `json:"sensitive,omitempty"`
	HasCapture    bool          `json:"has_capture,omitempty"`
}

// CallFilter selects ledger rows. A zero field does not filter.
type CallFilter struct {
	CallID    string // the attempts of one call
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
}

// SpendFilter selects and groups ledger rows for a spend report. It mirrors
// the query of GET /admin/v1/spend. A zero field does not filter.
type SpendFilter struct {
	By        string // "group" | "operation" | "model" | "vendor" | "tier" | "status" | "day"; "" means "group"
	Interval  string // "" | "day": "day" splits every row by UTC day and sets SpendRow.Day; not allowed with By "day"
	Since     time.Time
	Until     time.Time
	Group     string
	Operation string
	Limit     int // the costliest keys kept, 1 to 1000; 0 means 10; the rest is one Others row per day. Not used with By "day"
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
	UnpricedCalls        int64   `json:"unpriced_calls"`  // distinct calls with a row of cost source "none" that has usage
	InputTokens          int64   `json:"input_tokens"`
	CacheReadTokens      int64   `json:"cache_read_tokens"`
	CacheWriteTokens     int64   `json:"cache_write_tokens"`
	CacheWriteLongTokens int64   `json:"cache_write_long_tokens"`
	ReasoningTokens      int64   `json:"reasoning_tokens"`
	OutputTokens         int64   `json:"output_tokens"`
	Errors               int64   `json:"errors"` // rows whose status is not "ok": failed attempts, not failed calls
}

// Capture is the stored request and response text of one call.
type Capture struct {
	CallID    string    `json:"call_id"`
	Project   string    `json:"project"`
	CreatedAt time.Time `json:"created_at"`
	ExpiresAt time.Time `json:"expires_at"`
	Request   []byte    `json:"request"` // plaintext in memory, encrypted at rest
	Response  []byte    `json:"response"`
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
}

// KeyPrefix starts every key. Key format: "bobr_" + 40 chars of base62. Only its SHA-256 is stored.
const KeyPrefix = "bobr_"
