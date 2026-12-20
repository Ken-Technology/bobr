// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Package core holds the types and interfaces every part of bobr shares.
// It has no logic beyond validation helpers.
package core

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/netip"
	"net/url"
	"path"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/Ken-Technology/bobr/internal/outbound"
)

// Kind is the kind of a registry object.
type Kind string

const (
	KindVendor    Kind = "vendor"
	KindModel     Kind = "model"
	KindGroup     Kind = "group"
	KindOperation Kind = "operation"
	KindOverride  Kind = "override"
	KindSettings  Kind = "settings" // one object per project, named "project"

	// Keys and secrets are not registry objects, but their writes are audited
	// with change rows of these kinds. They are in ChangeOnlyKinds, not
	// AllKinds, so export and apply skip them, and DecodeSpec does not know them.
	KindKey    Kind = "key"
	KindSecret Kind = "secret"
	KindCache  Kind = "cache"  // a response cache purge: a change row only, like key and secret
	KindOrigin Kind = "origin" // an origin set on an earlier change: a change row only, named by that change's id

	KindFamily        Kind = "family"         // a catalog family a project follows: operations that name it run its current model
	KindCatalogSource Kind = "catalog_source" // one catalog source's settings; only the catalog admin project's count
)

// AllKinds lists every kind of registry object, one per line, in the order export writes them. A kind goes after the
// kinds its objects name, so apply writes what is named first and prune deletes it last; settings, first, is the one
// exception. Each workstream adds its kinds under its own slot comment.
var AllKinds = []Kind{
	KindSettings,
	KindVendor,
	KindModel,

	// catalog: family
	KindFamily,

	// prompts: prompt, prompt_labels
	KindPrompt,
	KindPromptLabels,

	KindGroup,
	KindOperation,
	KindOverride,

	// ab: experiment
	KindExperiment,

	// evals: rubric, judge, suite
	KindRubric,
	KindJudge,
	KindSuite,

	// budgets: budget
	KindBudget,

	// observability: alert
	KindAlert,

	// rate limits: rate_limit
	KindRateLimit,

	// catalog: catalog_source
	KindCatalogSource,
}

// ChangeOnlyKinds lists the kinds that appear only in the change log, one per line: never exported, applied or
// reverted. Each workstream adds its kinds under its own slot comment.
var ChangeOnlyKinds = []Kind{
	KindKey,
	KindSecret,

	// cache: cache
	KindCache,

	// registry origin: origin
	KindOrigin,

	// budgets: capacity, hold, bills
	KindCapacity,
	KindHold,
	KindBills,

	// evals: dataset, judge_status
	KindDataset,
	KindJudgeStatus,

	// observability: trace_deletion
	KindTraceDeletion,

	// tenancy: pick, tenant_key, tenant_deletion
	KindPick,
	KindTenantKey,
	KindTenantDeletion,
}

// JoinKinds joins the kinds of every list with ", ", in order, for help and error texts.
func JoinKinds(lists ...[]Kind) string {
	var names []string
	for _, kinds := range lists {
		for _, k := range kinds {
			names = append(names, string(k))
		}
	}
	return strings.Join(names, ", ")
}

// AKindChange names a change of kind k with its article, for messages: "a prompt change", "an origin change".
func AKindChange(k Kind) string {
	if k != "" && strings.ContainsRune("aeiou", rune(k[0])) {
		return "an " + string(k) + " change"
	}
	return "a " + string(k) + " change"
}

// Object is one versioned registry object: a kind, a name and a JSON spec.
type Object struct {
	Project   string          `json:"project"`
	Kind      Kind            `json:"kind"`
	Name      string          `json:"name"`
	Version   int64           `json:"version"`
	Spec      json.RawMessage `json:"spec"`
	Deleted   bool            `json:"deleted,omitempty"`
	UpdatedAt time.Time       `json:"updated_at"`
	UpdatedBy string          `json:"updated_by"`
	// FormerNames are the names the object had before a rename, sorted, filled by the admin reads; empty from the store.
	FormerNames []string `json:"former_names,omitempty"`
}

// Change is one audited write to a registry object, an API key or a secret.
// For kinds key and secret, Name is the key's or the secret's name (key names
// are never reused within a project), Before and After hold only
// {"name", "role"} for a key and {"name"} for a secret, never the key or the
// secret value, and Version counts the change rows of that kind and name, this
// one included. The store computes that Version after writing the key or
// secret row, so the row's lock orders two concurrent writes.
type Change struct {
	ID          int64           `json:"id"`
	Project     string          `json:"project"`
	Kind        Kind            `json:"kind"`
	Name        string          `json:"name"`
	Version     int64           `json:"version"`
	Before      json.RawMessage `json:"before,omitempty"` // null on create
	After       json.RawMessage `json:"after,omitempty"`  // null on delete
	Reason      string          `json:"reason"`           // the note given with the change; "" when none
	Actor       string          `json:"actor"`            // key name, user email, "bootstrap", or the part of bobr that wrote it, like "gateway"
	ActorKind   string          `json:"actor_kind"`       // "key" | "user" | "bootstrap" (a project's first admin key) | "system" (a write bobr makes itself)
	OnBehalfOf  string          `json:"on_behalf_of,omitempty"`
	RevertOf    *int64          `json:"revert_of,omitempty"`
	OriginAt    *time.Time      `json:"origin_at,omitempty"`    // when the version was first made, elsewhere; nil when bobr made it
	OriginBy    string          `json:"origin_by,omitempty"`    // who first made it, like "git:alice"
	ChangeSet   *int64          `json:"change_set,omitempty"`   // the change set it belongs to, when one write changed two or more objects
	RenamedFrom string          `json:"renamed_from,omitempty"` // the object's name before this change, when the change renamed it
	CreatedAt   time.Time       `json:"created_at"`
}

// Renames reports whether reverting the change moves its object to another name: RenamedFrom is set and differs from
// Name, the name the object's history is under now. A rename whose object was renamed back since reads its own name
// in RenamedFrom, as the history was relabelled to the name it left; reverting it writes its spec before, as for any
// other change.
func (c Change) Renames() bool { return c.RenamedFrom != "" && c.RenamedFrom != c.Name }

// OperationType is the kind of work an operation does.
type OperationType string

const (
	TypeChat          OperationType = "chat"
	TypeEmbedding     OperationType = "embedding"
	TypeRerank        OperationType = "rerank"
	TypeTranscription OperationType = "transcription"
	TypeSpeech        OperationType = "speech"
	TypeImage         OperationType = "image"
	TypeVideo         OperationType = "video"
	TypeOCR           OperationType = "ocr"
	TypeEvaluation    OperationType = "evaluation"
	TypeExternal      OperationType = "external"
)

// ThinkingLevel is how much a model should reason before it answers.
type ThinkingLevel string

const (
	ThinkingUnset   ThinkingLevel = ""
	ThinkingNone    ThinkingLevel = "none"
	ThinkingMinimal ThinkingLevel = "minimal"
	ThinkingLow     ThinkingLevel = "low"
	ThinkingMedium  ThinkingLevel = "medium"
	ThinkingHigh    ThinkingLevel = "high"
	ThinkingMax     ThinkingLevel = "max"
)

// ThinkingLadder is the levels from lowest to highest.
var ThinkingLadder = []ThinkingLevel{ThinkingNone, ThinkingMinimal, ThinkingLow, ThinkingMedium, ThinkingHigh, ThinkingMax}

// MapThinking is the level to send for the level asked, by the levels caps declare: the rule of the ThinkingMapper
// bobr wires (thinking.Ladder), here so a write can check a route entry's reasoning as a call maps it. A declared
// level is sent as it is. Any other level rounds up to the nearest declared level, or down to the highest one when
// none is above. None is sent only when it was asked and is declared, so rounding never turns thinking off.
// Nothing is sent when nothing was asked, when asked is off the ladder, or when caps declare no level to send.
func MapThinking(caps Capabilities, asked ThinkingLevel) ThinkingLevel {
	want := slices.Index(ThinkingLadder, asked)
	if want < 0 {
		return ThinkingUnset
	}
	up, top := -1, -1 // the ranks of the lowest candidate at or above asked, and of the highest candidate
	for _, l := range caps.ThinkingLevels {
		r := slices.Index(ThinkingLadder, l)
		if r < 0 || (l == ThinkingNone && asked != ThinkingNone) {
			continue
		}
		if r >= want && (up < 0 || r < up) {
			up = r
		}
		top = max(top, r)
	}
	switch {
	case up >= 0:
		return ThinkingLadder[up]
	case top >= 0:
		return ThinkingLadder[top]
	}
	return ThinkingUnset
}

// ThinkingWithin is the level to send in place of level when the call sends maxTokens. A vendor that takes a
// thinking budget refuses one at or above max tokens, so a level whose budget is at or above maxTokens steps down
// to the highest declared level below it whose budget is under maxTokens, else to none when c declares it, else to
// unset, which sends no thinking control. level is kept when maxTokens is 0, when it is none, or when c gives it no
// budget.
func (c Capabilities) ThinkingWithin(level ThinkingLevel, maxTokens int) ThinkingLevel {
	if b, ok := c.ThinkingBudgets[level]; maxTokens <= 0 || level == ThinkingNone || !ok || b < maxTokens {
		return level
	}
	rank, best := slices.Index(ThinkingLadder, level), -1
	for _, l := range c.ThinkingLevels {
		r := slices.Index(ThinkingLadder, l)
		if b, ok := c.ThinkingBudgets[l]; ok && l != ThinkingNone && r < rank && r > best && b < maxTokens {
			best = r
		}
	}
	switch {
	case best >= 0:
		return ThinkingLadder[best]
	case slices.Contains(c.ThinkingLevels, ThinkingNone):
		return ThinkingNone
	}
	return ThinkingUnset
}

// VendorSpec is the spec of a vendor object: where and how to reach a vendor's API.
type VendorSpec struct {
	Adapter   string `json:"adapter"` // a registered adapter (core.KnownAdapter)
	BaseURL   string `json:"base_url"`
	KeyRef    string `json:"key_ref,omitempty"`    // name of the secret that holds the vendor key
	KeyHeader string `json:"key_header,omitempty"` // "" means the adapter's default (AdapterInfo.KeyHeader): "Authorization: Bearer <key>" for openai, "x-api-key: <key>" for anthropic; set sends "<KeyHeader>: <key>"
	// Headers are sent on every request. They are not secret: any read key can
	// read them and export writes them, so a vendor key never goes here. A name
	// that starts with X-Bobr- (any case) is refused: bobr sets those itself.
	Headers        map[string]string `json:"headers,omitempty"`
	MaxTokensField string            `json:"max_tokens_field,omitempty"` // "" means "max_tokens"; the only other value is "max_completion_tokens"
	Batch          *VendorBatch      `json:"batch,omitempty"`            // the vendor's batch API; nil means it has none
	Catalog        *VendorCatalog    `json:"catalog,omitempty"`          // how the catalog knows this vendor; nil: not bound
	// Upstream overrides the project's upstream rules (settings.catalog.upstream) for changes found at this vendor;
	// nil: the project's rules. It is not inside Catalog: a non-nil Catalog means the vendor is bound to the catalog.
	Upstream *UpstreamRules `json:"upstream,omitempty"`

	// adapters: how a request is signed and where it goes, and the mapped adapter's mappings. The auth material
	// is always the secret key_ref names, never a field here.
	Auth     string                    `json:"auth,omitempty"`     // "" or header, aws_sigv4, google_service_account
	Region   string                    `json:"region,omitempty"`   // AWS or Google region
	Service  string                    `json:"service,omitempty"`  // aws_sigv4: "" means bedrock
	Platform string                    `json:"platform,omitempty"` // "", ai_studio or vertex
	Project  string                    `json:"project,omitempty"`  // "" means the service account's project_id
	Query    map[string]string         `json:"query,omitempty"`    // sent on every request
	Dialect  *Dialect                  `json:"dialect,omitempty"`  // how an OpenAI-compatible host differs
	Mapping  map[OperationType]Mapping `json:"mapping,omitempty"`  // the mapped adapter's CEL mappings, one per type
	Samples  []Sample                  `json:"samples,omitempty"`  // recorded vendor answers the mappings are checked on

	// tenancy: what the vendor offers about where data goes, with evidence; nil claims nothing.
	Privacy *VendorPrivacy `json:"privacy,omitempty"`

	// OTelProvider is the gen_ai.provider.name of this vendor's spans; "" means the adapter's name.
	OTelProvider string `json:"otel_provider,omitempty"`
}

// Price is what a model costs.
//
// A cache price of 0 never makes cached tokens free: cache reads and cache
// writes with no price of their own are billed at Input, long cache writes at
// CacheWrite (and so at Input when that is 0 too), and the cost's source is
// then estimate.
type Price struct {
	// USD per million tokens.
	Input          float64 `json:"input,omitempty"`
	CacheRead      float64 `json:"cache_read,omitempty"`       // 0 means bill at Input, source estimate
	CacheWrite     float64 `json:"cache_write,omitempty"`      // short or default lifetime; 0 means bill at Input, source estimate
	CacheWriteLong float64 `json:"cache_write_long,omitempty"` // 0 means bill at CacheWrite, source estimate
	Reasoning      float64 `json:"reasoning,omitempty"`        // 0 means reasoning tokens bill as output
	Output         float64 `json:"output,omitempty"`
	// adapters: USD per million tokens of one modality, parts of the input and output tokens.
	AudioInput  float64 `json:"audio_input,omitempty"` // USD per million audio input tokens; 0 bills them at Input, source estimate
	ImageInput  float64 `json:"image_input,omitempty"`
	AudioOutput float64 `json:"audio_output,omitempty"`
	ImageOutput float64 `json:"image_output,omitempty"`
	// For work not billed by token: USD per unit, and what the unit is.
	PerUnit  float64 `json:"per_unit,omitempty"`
	UnitKind string  `json:"unit_kind,omitempty"` // "second" | "character" | "image" | "page" | "request" | "item" | "vendor_unit"
	// adapters: the unit's label and the prices that depend on the call's facts.
	UnitName  string     `json:"unit_name,omitempty"`  // labels vendor_unit; never priced
	UnitRules []UnitRule `json:"unit_rules,omitempty"` // the first match sets the unit price
	// Where the price came from, for people.
	SourceURL string `json:"source_url,omitempty"` // where the price was read, an http or https URL; for people, bobr never fetches it
	AsOf      string `json:"as_of,omitempty"`      // the day the price was read, YYYY-MM-DD
	Source    string `json:"source,omitempty"`     // who set the price: "" or "manual" (a person), "catalog", "listing", "carried"
	// Included marks calls the operator's plan or allowance pays for: each costs 0, with cost source subscription,
	// unless the vendor reported a cost. It takes no rate and no unit rule; unit_kind and unit_name may label units.
	Included bool `json:"included,omitempty"`
}

// IsZero reports whether p sets nothing: every field is its zero value and UnitRules is empty. ModelSpec.Price
// is omitzero, so JSON calls it: a price that sets nothing is left out. It reads the fields by reflection, so a
// field added to Price later is never missed.
func (p Price) IsZero() bool {
	if len(p.UnitRules) > 0 {
		return false
	}
	p.UnitRules = nil // an empty, non-nil slice sets nothing either
	return reflect.ValueOf(p).IsZero()
}

// Capabilities is what a model can do.
type Capabilities struct {
	ThinkingLevels  []ThinkingLevel `json:"thinking_levels,omitempty"` // levels the model accepts; empty means no thinking control
	Tools           bool            `json:"tools,omitempty"`
	JSONSchema      bool            `json:"json_schema,omitempty"`
	Streaming       bool            `json:"streaming,omitempty"`
	PromptCache     bool            `json:"prompt_cache,omitempty"`
	MaxOutputTokens int             `json:"max_output_tokens,omitempty"`
	ContextWindow   int             `json:"context_window,omitempty"` // input plus output tokens the model takes; 0: unknown
	NoTemperature   bool            `json:"no_temperature,omitempty"` // the model takes no temperature (models.dev temperature false, as most reasoning models)

	// adapters: a Gemini-style token budget per thinking level.
	ThinkingBudgets map[ThinkingLevel]int `json:"thinking_budgets,omitempty"`
}

// ErrorKind is the class of a failed vendor attempt.
type ErrorKind string

const (
	ErrRateLimit   ErrorKind = "rate_limit"
	ErrServer      ErrorKind = "server_error"
	ErrTimeout     ErrorKind = "timeout"
	ErrEmptyOutput ErrorKind = "empty_output"
	ErrBadOutput   ErrorKind = "bad_output"
	ErrBilling     ErrorKind = "billing"
	ErrRefused     ErrorKind = "refused"
	ErrAuth        ErrorKind = "auth"
	ErrBadRequest  ErrorKind = "bad_request"
	ErrCanceled    ErrorKind = "canceled"
	ErrCircuitOpen ErrorKind = "circuit_open"
	ErrLimited     ErrorKind = "limited" // bobr's own concurrency or rate limit

	ErrContextLength ErrorKind = "context_length" // the input is over this model's limit at this vendor
	ErrUnavailable   ErrorKind = "unavailable"    // the vendor does not serve this model here: 404 model not found, deprecated, region blocked

	ErrBudget  ErrorKind = "budget"  // a budget or spend cap refused the attempt before it was sent
	ErrExpired ErrorKind = "expired" // a vendor batch ended without answering the row
	ErrPrivacy ErrorKind = "privacy" // the target does not meet the call's privacy requirement
)

// Action is what the route engine does after a failed attempt.
type Action string

const (
	ActionRetry      Action = "retry"       // same vendor again, honoring Retry-After
	ActionNextVendor Action = "next_vendor" // another vendor in the same tier
	ActionNextTier   Action = "next_tier"
	ActionStop       Action = "stop"
)

// Limits caps the traffic bobr sends to one route vendor. A zero field means no limit.
type Limits struct {
	Concurrency int `json:"concurrency,omitempty"`
	RPM         int `json:"rpm,omitempty"`
	TPM         int `json:"tpm,omitempty"`
}

// The lanes of a route entry. A live call runs on sync entries only.
const (
	LaneSync  = "sync"  // a live call; "" means sync
	LaneFlex  = "flex"  // a live call at the vendor's slower, cheaper tier
	LaneBatch = "batch" // a row of a vendor batch job
)

// SpeedFast is RouteVendor.Speed for the vendor's fast mode: the same model, served faster at a higher rate.
const SpeedFast = "fast"

// SpeedStandard is the fact speed (FactSpeed) on the row of a fast entry's attempt whose answer did not say it ran
// in fast mode: it bills at the model's price (RouteVendor.BilledAs).
const SpeedStandard = "standard"

// DeclinedSpeed is VendorError.Declined on a fast entry's attempt that a vendor answered with a 4xx (DeclineSpeed).
const DeclinedSpeed = "speed"

// MaxTimeoutMS is the most a write may set a route vendor's timeout_ms to: one hour. The store refuses more when a
// model is written. The spec's own validation does not check it, so a model stored with more before the bound
// still loads.
const MaxTimeoutMS = 3_600_000

// MaxRetryMS bounds a call's retries by budget: no retry of a route vendor with retry_ms starts once four minutes
// passed since the call's first try, and such a retry's timeout_ms is cut to end by then, so the retries of a call
// with no deadline (HeaderDeadline) end before the 300-second timeout common to proxies in front of bobr, which would
// answer 504 first. A later tier's first try still runs with its own timeout_ms: only the deadline bounds the whole
// call. It is also the most a write may set a route vendor's retry_ms to. The store refuses more only when the write
// changes an entry's value. The spec's own validation does not check it, so a model stored with more before the bound
// (one hour) still loads, and its budget is held to this one.
const MaxRetryMS = 240_000

// MinRetryLeftMS is the least of a route vendor's retry_ms, in milliseconds, a retry starts with (route.MinRetryLeft),
// so a retry_ms of this or less makes no retry. The store refuses a retry_ms from 1 to this only when the write changes
// an entry's value, so a model stored with one before the bound still loads and takes other writes.
const MinRetryLeftMS = 5_000

// RouteVendor is one vendor in a route tier.
type RouteVendor struct {
	Vendor      string               `json:"vendor"`
	VendorModel string               `json:"vendor_model"`     // the vendor's own id for this model
	Weight      int                  `json:"weight,omitempty"` // 0 means 1
	Limits      Limits               `json:"limits,omitzero"`
	On          map[ErrorKind]Action `json:"on,omitempty"` // overrides DefaultActions
	ServiceTier string               `json:"service_tier,omitempty"`
	Lane        string               `json:"lane,omitempty"`  // "" (sync) | "sync" | "flex" | "batch"; Price is this lane's price
	Price       *Price               `json:"price,omitempty"` // overrides the model's price
	// Speed is the vendor's serving speed a call at this entry asks for: "" for its standard one, or SpeedFast for
	// its fast mode, which bills at a higher rate. Only the route sets it, as only the route sets the service tier.
	// A fast entry carries its own Price, the vendor's fast-mode rate, and is on the sync lane; the store refuses
	// it on a vendor whose adapter cannot send it (AdapterInfo.FastMode). A call there bills that Price only when
	// its answer says it ran fast (BilledAs).
	Speed string `json:"speed,omitempty"`
	// Capabilities replaces the model's Capabilities for this vendor when set.
	// The pipeline maps the thinking level with it, once per target.
	Capabilities *Capabilities `json:"capabilities,omitempty"`
	// NoTemperature says whether a call at this entry sends its temperature: true sends none, false sends it
	// even when the capabilities say no_temperature; nil leaves it to the capabilities (DropsTemperature).
	NoTemperature *bool `json:"no_temperature,omitempty"`
	// MaxTokens bounds the max tokens a call sends at this entry: the call's when lower, else this; a call that
	// sets none sends this. The capabilities' MaxOutputTokens lowers it when set (MaxTokensFor). 0 means no bound,
	// as absent does; a write sets 0 to 1,000,000 (MaxEntryMaxTokens).
	MaxTokens int `json:"max_tokens,omitempty"`
	// Reasoning is the thinking level a call runs with at this entry, in place of the call's own; "" keeps the
	// call's. The entry's capabilities map it as they map the call's.
	Reasoning ThinkingLevel `json:"reasoning,omitempty"`
	// MaxInputTokens is the most input the entry's vendor takes, in the tokens bobr estimates for a call: the text the
	// entry would send, counted by the kind of each character and the word it is in (a quarter token an ASCII letter
	// or space, more for punctuation, digits, capitals inside a word, accented and non-Latin letters and CJK
	// characters), which measured at or above common tokenizers' count on JSON, code and most languages. A live chat
	// or evaluation call whose estimate is over it leaves the entry out of its route before routing, as a resolver
	// leaves out an entry for a static reason: no attempt, no row. An evaluation is estimated by what the entry sends:
	// the chat request through via chat, else the body its adapter builds. Absent (nil) means no limit; a write
	// refuses 0 or less, a model whose types include neither chat nor evaluation, and a lane batch entry, whose vendor
	// batch lines are never checked. The estimate is not the vendor's count, so keep about a quarter of headroom below
	// the vendor's limit, and leave the last tier's entries without one.
	MaxInputTokens *int `json:"max_input_tokens,omitempty"`
	// RateLimit names a rate limit with at: entry (RateLimitSpec.At) that counts each try at this entry: a try takes
	// one request from the bucket the limit puts the call in (RateLimitSpec.Bucket), just before it is sent, and a
	// try that finds that bucket full sends nothing: the call leaves the entry out, as for MaxInputTokens, and the
	// next entry or tier serves it. Every entry that names the limit shares its buckets, and an entry on a tenant's
	// own key (Credential) is never counted. "" means none. A write refuses a name with no such rate limit, a model
	// whose types include neither chat nor evaluation, a lane batch entry, whose vendor batch lines are never
	// counted, and an entry of a pool tier (Tier.Pool), whose queue and slots a full bucket would not see.
	RateLimit string `json:"rate_limit,omitempty"`
	// TimeoutMS bounds one attempt at this vendor; 0 means only the call's
	// deadline. For a stream it runs up to the first chunk. A write sets at
	// most MaxTimeoutMS.
	TimeoutMS int `json:"timeout_ms,omitempty"`
	// FirstTokenMS bounds how long a streamed attempt at this vendor may go before its first output: text, a tool
	// call delta or reasoning, since a vendor that streams its reasoning is working. Nothing has gone to the caller
	// by then, so a breach is a timeout the route's rules handle as any other: the same vendor retries, or the next
	// one runs. The caller's stream still begins at the first text or tool call delta. 0 means no bound of its own.
	// Calls that are not streamed ignore it. A write sets at most MaxTimeoutMS, and below TimeoutMS when that is set.
	FirstTokenMS int `json:"first_token_ms,omitempty"`
	// FirstAnswerMS bounds how long a streamed attempt at this vendor may go before its first text or tool call
	// delta, the point where the caller's stream begins (its commit); reasoning does not end the wait. It is for a
	// caller that shows its user no reasoning: a model that thinks past it is as slow, to that user, as one that
	// sends nothing. Nothing has gone to the caller by then, so a breach is a timeout the route's rules handle as a
	// FirstTokenMS breach: the same vendor retries, or the next one runs. 0 means no bound of its own. Calls that are
	// not streamed ignore it. A write sets at most MaxTimeoutMS, below TimeoutMS when that is set, and above
	// FirstTokenMS when that is set.
	FirstAnswerMS int `json:"first_answer_ms,omitempty"`
	// IdleMS bounds each gap between two chunks of a streamed attempt at this vendor from its first output,
	// reasoning included. A longer gap is a timeout: before the first text or tool call delta nothing has gone to the
	// caller, so the route's rules handle it as they do a breach of TimeoutMS; after it, the stream ends and no other
	// vendor runs. It can only lower the server's idle timeout (BOBR_STREAM_IDLE_TIMEOUT). 0 means only the server's
	// idle timeout. Calls that are not streamed ignore it. A write sets at most MaxTimeoutMS.
	IdleMS int `json:"idle_ms,omitempty"`
	// RetryMS is how long this entry's retries (an On rule that says ActionRetry) may go on in one live call: wall
	// time from the entry's first try, its tries and the waits between them together, and never past MaxRetryMS from
	// the call's first try. Set, the retries have no count limit: the backoff starts at 1 s and doubles up to 30 s, a
	// longer Retry-After wins, no retry starts with less than 5 s of the budget left (route.MinRetryLeft), so the last
	// wait is cut to leave its try those 5 s, and each retry's TimeoutMS is cut to what is left. 0 means two retries,
	// each waiting at most 10 s. A write sets 0 or MinRetryLeftMS+1 to MaxRetryMS, and only on an entry with a retry
	// rule.
	RetryMS int `json:"retry_ms,omitempty"`
	// PromptCacheRules is how this vendor's own prompt cache behaves; nil means DefaultPromptCacheRules
	// of the vendor's adapter. It is apart from Capabilities.PromptCache, which only says whether the
	// model caches at all.
	PromptCacheRules *PromptCacheRules `json:"prompt_cache_rules,omitempty"`

	// adapters: the dialect and the bridge.
	Dialect *Dialect      `json:"dialect,omitempty"` // overrides the vendor's, field by field
	Via     OperationType `json:"via,omitempty"`     // "chat": serve the model's type through a chat model
	// Body holds top-level body fields every request at this entry sends as they are, such as a host's own routing
	// options. The adapter adds them as it adds a privacy claim's fields (Target.ExtraBody): a field bobr writes must
	// hold the same value. A privacy claim the call relies on (Send) merges with them: two objects key by key, and any
	// other value both set must be the same JSON. Either conflict refuses the attempt with kind privacy before
	// anything is sent, so a claim always reaches the vendor (base.MergeBody). The store refuses it on a vendor whose
	// adapter sends no body fields (AdapterInfo.BodyFields), and on a lane batch entry, whose vendor batch lines carry
	// none.
	Body map[string]json.RawMessage `json:"body,omitempty"`

	// tenancy: Privacy is what this entry claims, over its vendor's claims; an input. Credential and Send are
	// output only, set by the tenancy resolver wrapper and never written: the tenant key id the entry runs on
	// ("" for the operator's key), and what a met "request" claim adds to the request.
	Privacy    *VendorPrivacy `json:"privacy,omitempty"`
	Credential string         `json:"credential,omitempty"`
	Send       *SendExtra     `json:"send,omitempty"`
}

// Retries reports whether an On rule of the entry says ActionRetry.
func (rv RouteVendor) Retries() bool {
	for _, a := range rv.On {
		if a == ActionRetry {
			return true
		}
	}
	return false
}

// SentID is the vendor's model id a call at this entry sends: VendorModel, or model, the model's name, when that
// is empty.
func (rv RouteVendor) SentID(model string) string {
	if rv.VendorModel == "" {
		return model
	}
	return rv.VendorModel
}

// LaneOf is the entry's lane: LaneSync when Lane is "".
func (rv RouteVendor) LaneOf() string {
	if rv.Lane == "" {
		return LaneSync
	}
	return rv.Lane
}

// CapabilitiesOf is the capabilities a call at this entry runs by: the entry's own when set, which replace the
// model's whole, else model, the model's.
func (rv RouteVendor) CapabilitiesOf(model Capabilities) Capabilities {
	if rv.Capabilities != nil {
		return *rv.Capabilities
	}
	return model
}

// DropsTemperature reports whether a call at this entry sends no temperature: NoTemperature when set, else the
// entry's Capabilities' when set, else model, the model's capabilities.
func (rv RouteVendor) DropsTemperature(model Capabilities) bool {
	if rv.NoTemperature != nil {
		return *rv.NoTemperature
	}
	if rv.Capabilities != nil {
		return rv.Capabilities.NoTemperature
	}
	return model.NoTemperature
}

// PriceOf is the price a call at this entry bills: the entry's own Price when set, which replaces the model's whole,
// else model, the model's price.
func (rv RouteVendor) PriceOf(model Price) Price {
	if rv.Price != nil {
		return *rv.Price
	}
	return model
}

// BilledAs is the entry an attempt at rv bills as, given the usage its answer reported: rv itself, except a fast
// entry whose answer did not say it ran in fast mode (the fact speed fast). That one bills as a standard entry, at
// the model's price: a host serves a model with no fast tier at its standard speed, and charges that. A cost the
// vendor reports still wins over either price (the Pricer).
func (rv RouteVendor) BilledAs(u Usage) RouteVendor {
	if rv.Speed == "" || u.Facts[FactSpeed] == SpeedFast {
		return rv
	}
	rv.Speed, rv.Price = "", nil
	return rv
}

// DeclineSpeed is e, the error of an attempt at rv, with a vendor's bad_request answer (HTTP 4xx) to a fast entry
// made a decline of its speed: kind unavailable, Declined "speed". A vendor answers an error to fast mode on a
// model that has none, and the route then moves on to its next tier at the standard speed, as it does when a host
// does not take an image field; like any decline, it never counts toward the vendor's circuit or a gone streak.
// Unlike one, it is not the caller's error, so the route engine never answers it as theirs: a failed call answers
// the error of another attempt, the standard tier's own, and a call whose every attempt declined its speed answers
// the last as a vendor failure, server_error. Any other error comes back as it is.
func DeclineSpeed(rv RouteVendor, e *VendorError) *VendorError {
	if rv.Speed == "" || e == nil || e.Kind != ErrBadRequest || e.NotSent || e.HTTPStatus < 400 || e.HTTPStatus > 499 {
		return e
	}
	out := *e
	out.Kind, out.Declined = ErrUnavailable, DeclinedSpeed
	return &out
}

// MaxEntryMaxTokens is the most a route vendor's max_tokens may be. 0 means no bound.
const MaxEntryMaxTokens = 1_000_000

// MaxTokensFor is the max tokens a call that sets n (0 for none) sends at this entry, whose capabilities are caps
// (CapabilitiesOf): n capped at the entry's bound, or the bound when n is 0. The bound is MaxTokens, lowered to
// caps.MaxOutputTokens when both are set, so a bound written for another model (a catalog build or catch-up keeps
// it) never asks the model for more than it writes. An entry with no MaxTokens sends n.
func (rv RouteVendor) MaxTokensFor(caps Capabilities, n int) int {
	bound := rv.MaxTokens
	if bound > 0 && caps.MaxOutputTokens > 0 {
		bound = min(bound, caps.MaxOutputTokens)
	}
	if bound > 0 && (n <= 0 || n > bound) {
		return bound
	}
	return n
}

// OverInput reports whether a call whose input estimate is n is over the entry's MaxInputTokens, so the call leaves
// the entry out of its route. An entry with no MaxInputTokens takes any input.
func (rv RouteVendor) OverInput(n int) bool {
	return rv.MaxInputTokens != nil && n > *rv.MaxInputTokens
}

// ThinkingFor is the thinking level a call that runs with asked runs with at this entry: Reasoning when set.
func (rv RouteVendor) ThinkingFor(asked ThinkingLevel) ThinkingLevel {
	if rv.Reasoning != ThinkingUnset {
		return rv.Reasoning
	}
	return asked
}

// Overridden is the entry as a call with the explicit settings s runs it: an eval candidate's, a playground
// column's or a climb's (ResolveInput.Override; nil for none). A max_tokens or thinking level s sets wins over the
// entry's own for that call, since a person asked for it; the level still steps down when its budget does not fit.
func (rv RouteVendor) Overridden(s *Settings) RouteVendor {
	if s != nil && s.MaxTokens > 0 {
		rv.MaxTokens = 0
	}
	if s != nil && s.Thinking != ThinkingUnset {
		rv.Reasoning = ThinkingUnset
	}
	return rv
}

// Shape sets req's max tokens and thinking level as a call that runs with the level asked sends them at this
// entry, and answers the level it runs with here (ThinkingFor). model is the model's capabilities: m maps the level
// onto the entry's (CapabilitiesOf), and ThinkingWithin steps it down until its thinking budget fits under the
// max tokens. Every path that sends a chat request at an entry shapes it here: live calls and vendor batch lines.
func (rv RouteVendor) Shape(req *Request, asked ThinkingLevel, model Capabilities, m ThinkingMapper) ThinkingLevel {
	caps := rv.CapabilitiesOf(model)
	req.MaxTokens = rv.MaxTokensFor(caps, req.MaxTokens)
	ran := rv.ThinkingFor(asked)
	req.Thinking = caps.ThinkingWithin(m.Map(caps, ran), req.MaxTokens)
	return ran
}

// ReasoningFits reports whether the entry's own reasoning, mapped onto its capabilities (CapabilitiesOf model), has
// a thinking budget under its own max_tokens, as a write requires: a call there would always step it down. True
// when either is unset.
func (rv RouteVendor) ReasoningFits(model Capabilities) bool {
	if rv.MaxTokens <= 0 || rv.Reasoning == ThinkingUnset {
		return true
	}
	caps := rv.CapabilitiesOf(model)
	l := MapThinking(caps, rv.Reasoning)
	return caps.ThinkingWithin(l, rv.MaxTokens) == l
}

// Tier is one step of a route. The route engine tries the next tier when a tier fails.
type Tier struct {
	Vendors []RouteVendor `json:"vendors"`
	Pool    *PoolSpec     `json:"pool,omitempty"` // budgets: the tier is a pool; its entries share the load by learned limits
}

// ModelSpec is the spec of a model object: one model identity across vendors.
type ModelSpec struct {
	Family       string          `json:"family,omitempty"`
	Catalog      string          `json:"catalog,omitempty"` // the catalog identity this model is, such as "acme/swift-3"
	Aliases      []string        `json:"aliases,omitempty"` // other names callers may use for it, matched in any case: at most 64, each 1 to 248 bytes of printable ASCII with no space, @ or comma (ValidAlias), and no other object's name or alias
	Types        []OperationType `json:"types"`
	Capabilities Capabilities    `json:"capabilities,omitzero"`
	Price        Price           `json:"price,omitzero"`
	Route        []Tier          `json:"route"`
	// ReserveMS is the part of a call's deadline, in milliseconds, the route keeps for its last tier: an attempt
	// on an earlier tier ends that long before the deadline, and one that would start later is skipped. 0 keeps
	// none, and so does a call with no deadline; X-Bobr-Reserve-Ms overrides it for one call. 0 to MaxReserveMS,
	// on a route of at least two tiers with sync entries (CanReserve).
	ReserveMS int `json:"reserve_ms,omitempty"`
}

// CachePolicy controls bobr's own response cache.
type CachePolicy struct {
	Response     bool     `json:"response,omitempty"` // bobr's own response cache
	TTLSeconds   int      `json:"ttl_seconds,omitempty"`
	Scope        string   `json:"scope,omitempty"`         // tenant or project (shared by every tenant of the project); "" means tenant
	Sampling     bool     `json:"sampling,omitempty"`      // identical sampled calls may share one answer
	Buckets      int      `json:"buckets,omitempty"`       // 0, or 2 to 20 answers kept per key
	IgnoreFields []string `json:"ignore_fields,omitempty"` // request extra fields left out of the key: at most 32 top-level names
	Plan         string   `json:"plan,omitempty"`          // auto or off: whether bobr applies prompt-cache plans to this operation; "" means auto
	HoldMS       int      `json:"hold_ms,omitempty"`       // warm first: the longest wait, 0 to 60,000
	Predict      *bool    `json:"predict,omitempty"`       // record fingerprints; nil means true, a pointer so false can be written
}

// PromptRef names a stored prompt and, optionally, one of its labels or one version. An empty label with no
// version means production; "latest" means the newest version.
type PromptRef struct {
	Name    string `json:"name"`
	Label   string `json:"label,omitempty"`
	Version int64  `json:"version,omitempty"`
}

// Settings is what every level of the registry can set. A zero field means "not set here".
//
// Levels merge from the widest to the narrowest (project defaults, group,
// operation, variant, overrides), and a field a narrower level sets replaces
// the wider one whole. Vendors follows one more rule: a level that sets a
// different Model and no Vendors drops the list it inherited, because a vendor
// order belongs to the model it was written for.
type Settings struct {
	Model string `json:"model,omitempty"`
	// Vendors is the vendor order for the call: when the resolved settings
	// carry it, the route is these vendors of the model's route, in this
	// order, one per tier (EffectiveRoute). A name the model's route does not
	// have is ErrInvalid: when the object is written, wherever the model it
	// applies to is known then, and when a call resolves.
	Vendors     []string      `json:"vendors,omitempty"`
	Thinking    ThinkingLevel `json:"thinking,omitempty"`
	MaxTokens   int           `json:"max_tokens,omitempty"`
	Temperature *float64      `json:"temperature,omitempty"`
	Prompt      *PromptRef    `json:"prompt,omitempty"`
	Cache       *CachePolicy  `json:"cache,omitempty"`
	Capture     *bool         `json:"capture,omitempty"`
	EvalGate    string        `json:"eval_gate,omitempty"` // evals: how much the gate counts before a production move; never merged
	Flex        *FlexPolicy   `json:"flex,omitempty"`      // when a native call runs on the flex lane first

	// tenancy: what a call requires of its vendor, the models a caller may pick, and whether tenant keys are used.
	Privacy    *PrivacyNeed `json:"privacy,omitempty"`
	Picks      *PickPolicy  `json:"picks,omitempty"`
	TenantKeys TenantKeyUse `json:"tenant_keys,omitempty"`
}

// GroupSpec is the spec of a group object.
type GroupSpec struct {
	Settings Settings `json:"settings,omitzero"`
	Owners   []string `json:"owners,omitempty"`
}

// Variant is one arm of an operation. Weights across variants make an A/B test.
type Variant struct {
	Name     string   `json:"name"`
	Weight   int      `json:"weight"`
	Settings Settings `json:"settings,omitzero"`
}

// OperationSpec is the spec of an operation object: one named kind of AI call an app makes.
type OperationSpec struct {
	Group     string        `json:"group"`
	Type      OperationType `json:"type"`
	Sensitive bool          `json:"sensitive,omitempty"`
	NoBatch   bool          `json:"no_batch,omitempty"` // the operation refuses batch jobs (400 batch_refused); live calls are not touched
	Settings  Settings      `json:"settings,omitzero"`
	Variants  []Variant     `json:"variants,omitempty"` // empty means one variant named "default" at 100

	BudgetModel string `json:"budget_model,omitempty"` // budgets: a model the calls run on when a budget is spent with no vendor left
}

// OverrideSpec is the spec of an override object: settings for one tenant or entity.
type OverrideSpec struct {
	Tenant    string   `json:"tenant,omitempty"`
	Entity    string   `json:"entity,omitempty"`
	Operation string   `json:"operation,omitempty"` // at most one of Operation and Group; neither applies across the project
	Group     string   `json:"group,omitempty"`
	Settings  Settings `json:"settings,omitzero"`
}

// SettingsSpec is the spec of the project's settings object.
type SettingsSpec struct {
	Defaults         Settings `json:"defaults,omitzero"`
	ChangeWebhookURL string   `json:"change_webhook_url,omitempty"`
	// WebhookSecretRef names the secret that signs change webhooks. When it is
	// set, each webhook request carries X-Bobr-Signature: "sha256=" and the hex
	// HMAC-SHA256 of the raw body, keyed with that secret.
	WebhookSecretRef string `json:"webhook_secret_ref,omitempty"`
	CaptureDays      int    `json:"capture_days,omitempty"` // 0 means 30
	// Members gives people who sign in to the web app a role in this project.
	// A key is a lowercase email ("ana@example.com") or "@" and a domain
	// ("@example.com"); an email's own entry wins over its domain's entry. A
	// role is read, change or admin. Someone no entry matches cannot sign in
	// to this project.
	Members map[string]Role4Key `json:"members,omitempty"`
	AB      *ABSettings         `json:"ab,omitempty"`
	// Catalog is the project's catalog settings: the probe before a move, where notices go, the move-eval cap and
	// the upstream rules.
	Catalog CatalogSettings `json:"catalog,omitzero"`
	// Prompts are the prompt rules: the protected labels and the locked prompts. Only admin changes them.
	Prompts *PromptSettings `json:"prompts,omitempty"`
	// Tests is the test spend caps and how long eval outputs are kept.
	Tests *TestSettings `json:"tests,omitempty"`
	// Observability holds the exporters, channels, ingest settings, trace link and health channel.
	Observability *ObservabilitySettings `json:"observability,omitempty"`

	// The cache workstream's project limits; 0 means each one's default (CacheLimits).
	CacheMaxBytes        int64    `json:"cache_max_bytes,omitempty"`        // response cache bytes per project; 0 means 1 GiB
	CacheMaxTTLSeconds   int      `json:"cache_max_ttl_seconds,omitempty"`  // the longest entry lifetime; 0 means 30 days
	CacheHotShare        float64  `json:"cache_hot_share,omitempty"`        // the read share from which an operation is hot; 0 means 0.80
	CacheWarmShare       float64  `json:"cache_warm_share,omitempty"`       // the read share from which an operation is warm; 0 means 0.50
	CacheFingerprintDays int      `json:"cache_fingerprint_days,omitempty"` // how long fingerprints are kept, 0 to 90; 0 means 14
	CacheNotify          []string `json:"cache_notify,omitempty"`           // the channels cache alerts go to, at most 8

	// adapters: how long verdict rows are kept.
	VerdictDays int `json:"verdict_days,omitempty"` // 0 means 30

	// batch: the project's batch settings.
	Batch *BatchSettings `json:"batch,omitempty"` // the project's batch settings

	// tenancy: admin_only.
	// AdminOnly lists operation and group names that only an admin may change. Below admin, a write
	// to a listed operation, to an operation in a listed group, to a listed group, or to an override
	// that reaches one (a project-wide override included) is refused. A name that matches nothing is
	// allowed, so an operation can be locked before it exists.
	AdminOnly []string `json:"admin_only,omitempty"`
}

// MaxAdminOnly is the most names SettingsSpec.AdminOnly holds.
const MaxAdminOnly = 200

// DefaultActions is what the route engine does for a failure kind a RouteVendor does not override.
var DefaultActions = map[ErrorKind]Action{
	ErrRateLimit: ActionNextVendor, ErrServer: ActionNextVendor, ErrTimeout: ActionNextVendor,
	ErrEmptyOutput: ActionNextVendor, ErrBadOutput: ActionNextVendor, ErrBilling: ActionNextVendor,
	ErrAuth: ActionNextVendor, ErrCircuitOpen: ActionNextVendor, ErrLimited: ActionNextVendor,
	ErrContextLength: ActionNextVendor, // another vendor may have a longer window
	ErrUnavailable:   ActionNextVendor,
	ErrBudget:        ActionNextVendor, ErrExpired: ActionNextVendor, ErrPrivacy: ActionNextVendor,
	ErrRefused: ActionStop, ErrBadRequest: ActionStop, ErrCanceled: ActionStop,
}

// UnsortedGroup is the group an operation gets when a call names one the registry has never seen.
const UnsortedGroup = "unsorted"

// DefaultVariant is the variant name of an operation that declares none.
const DefaultVariant = "default"

// MaxWeight is the most weight one variant may have, so the sum of an operation's weights never wraps around.
const MaxWeight = 1_000_000

// ValidName reports whether s is a legal object name: 1-128 chars of [a-z0-9._-], starting with a letter or digit.
func ValidName(s string) bool {
	if len(s) == 0 || len(s) > 128 {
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

// DecodeSpec unmarshals an object's spec into the struct for its kind and validates it.
// It returns one of *VendorSpec, *ModelSpec, *GroupSpec, *OperationSpec, *OverrideSpec, *SettingsSpec, *FamilySpec,
// *CatalogSourceSpec, *AlertSpec, *RateLimitSpec.
// Unknown JSON fields are an error.
func DecodeSpec(kind Kind, spec json.RawMessage) (any, error) {
	var v interface{ validate(*problems) }
	switch kind {
	case KindVendor:
		v = new(VendorSpec)
	case KindModel:
		v = new(ModelSpec)
	case KindGroup:
		v = new(GroupSpec)
	case KindOperation:
		v = new(OperationSpec)
	case KindOverride:
		v = new(OverrideSpec)
	case KindSettings:
		v = new(SettingsSpec)

	// Each workstream that adds a kind adds its case under its own slot.

	// catalog: family, catalog_source
	case KindFamily:
		v = new(FamilySpec)
	case KindCatalogSource:
		v = new(CatalogSourceSpec)

	// prompts: prompt, prompt_labels
	case KindPrompt:
		v = new(PromptSpec)
	case KindPromptLabels:
		v = new(PromptLabelsSpec)

	// ab: experiment
	case KindExperiment:
		v = new(ExperimentSpec)

	// evals: rubric, judge, suite
	case KindRubric:
		v = new(RubricSpec)
	case KindJudge:
		v = new(JudgeSpec)
	case KindSuite:
		v = new(SuiteSpec)

	// budgets: budget
	case KindBudget:
		v = new(BudgetSpec)

	// observability: alert
	case KindAlert:
		v = new(AlertSpec)

	// rate limits: rate_limit
	case KindRateLimit:
		v = new(RateLimitSpec)

	default:
		return nil, fmt.Errorf("unknown kind %q", kind)
	}
	if err := decodeStrict(spec, v); err != nil {
		return nil, fmt.Errorf("invalid %s spec: %w", kind, err)
	}
	var p problems
	v.validate(&p)
	if len(p) > 0 {
		return nil, fmt.Errorf("invalid %s spec: %s", kind, strings.Join(p, "; "))
	}
	return v, nil
}

// decodeStrict decodes one JSON object into v and rejects unknown fields and trailing data.
func decodeStrict(data []byte, v any) error {
	data = bytes.TrimSpace(data)
	if len(data) == 0 || data[0] != '{' {
		return errors.New("spec must be a JSON object")
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		return err
	}
	if _, err := dec.Token(); err != io.EOF {
		return errors.New("spec has data after the JSON object")
	}
	return nil
}

// SkippedPrivacy is the privacy requirement of a group, override or settings object that DecodeSpec refuses,
// read by ReadSkippedPrivacy, so the requirement still applies to the calls the object reaches.
type SkippedPrivacy struct {
	Kind Kind
	Name string
	// Match is an override's tenant, entity, operation and group; its Settings is not used. When the object
	// could not be read at all it is empty, so the override reaches every call.
	Match OverrideSpec
	Need  *PrivacyNeed // nil when the object sets no requirement
	// Unreadable is true when the requirement could not be read: a call the object reaches cannot be checked.
	Unreadable bool
}

// ReadSkippedPrivacy reads only what an object of kind group, override or settings requires of a vendor:
// settings.privacy (defaults.privacy for the settings) and an override's match, with unknown fields allowed
// around them. The requirement itself is decoded strictly and validated: a field this binary does not know there
// may narrow it. Anything that does not read sets Unreadable. ok is false for any other kind.
func ReadSkippedPrivacy(kind Kind, name string, spec json.RawMessage) (sp SkippedPrivacy, ok bool) {
	var err error
	var raw json.RawMessage
	switch kind {
	case KindGroup:
		var group struct {
			Settings struct {
				Privacy json.RawMessage `json:"privacy"`
			} `json:"settings"`
		}
		err = json.Unmarshal(spec, &group)
		raw = group.Settings.Privacy
	case KindOverride:
		var o struct {
			Tenant    string `json:"tenant"`
			Entity    string `json:"entity"`
			Operation string `json:"operation"`
			Group     string `json:"group"`
			Settings  struct {
				Privacy json.RawMessage `json:"privacy"`
			} `json:"settings"`
		}
		err = json.Unmarshal(spec, &o)
		raw = o.Settings.Privacy
		if err == nil {
			sp.Match = OverrideSpec{Tenant: o.Tenant, Entity: o.Entity, Operation: o.Operation, Group: o.Group}
		}
	case KindSettings:
		var settings struct {
			Defaults struct {
				Privacy json.RawMessage `json:"privacy"`
			} `json:"defaults"`
		}
		err = json.Unmarshal(spec, &settings)
		raw = settings.Defaults.Privacy
	default:
		return SkippedPrivacy{}, false
	}
	sp.Kind, sp.Name = kind, name
	if err != nil || !bytes.HasPrefix(bytes.TrimSpace(spec), []byte("{")) { // a JSON null reads as an empty object
		sp.Match, sp.Unreadable = OverrideSpec{}, true
		return sp, true
	}
	if raw = bytes.TrimSpace(raw); len(raw) == 0 || string(raw) == "null" {
		return sp, true
	}
	need := new(PrivacyNeed)
	var p problems
	if err = decodeStrict(raw, need); err == nil {
		validatePrivacyNeed(&p, "privacy", need)
	}
	if err != nil || len(p) > 0 {
		sp.Unreadable = true
		return sp, true
	}
	sp.Need = need
	return sp, true
}

// problems collects validation failures, each as "field: what is wrong".
type problems []string

func (p *problems) add(field, format string, args ...any) {
	*p = append(*p, field+": "+fmt.Sprintf(format, args...))
}

func (s *VendorSpec) validate(p *problems) {
	start := len(*p)
	info, known := LookupAdapter(s.Adapter)
	if !known {
		var names []string
		for _, a := range ListAdapters() {
			names = append(names, a.Name)
		}
		p.add("adapter", "unknown adapter %q; known: %s", s.Adapter, strings.Join(names, ", "))
	}
	if !validOutboundURL(s.BaseURL) || strings.Contains(s.BaseURL, "?") {
		p.add("base_url", "must be an http or https URL with no user info, query or fragment, and not a link-local or metadata address, got %q", s.BaseURL)
	}
	if s.KeyRef != "" && !ValidName(s.KeyRef) {
		p.add("key_ref", "must be a secret name, got %q", s.KeyRef)
	}
	// The header that carries the key: key_header, or the adapter's default.
	keyHeader := info.KeyHeader
	if keyHeader == "" {
		keyHeader = "Authorization"
	}
	if s.KeyHeader != "" {
		keyHeader = s.KeyHeader
		if !validHeaderName(s.KeyHeader) {
			p.add("key_header", "must be an HTTP header name, got %q", s.KeyHeader)
		}
	}
	for _, name := range sortedKeys(s.Headers) {
		if !validHeaderName(name) {
			p.add("headers", "%q is not an HTTP header name", name)
		} else if strings.HasPrefix(strings.ToLower(name), "x-bobr-") {
			p.add("headers", "must not set %s: bobr sets the X-Bobr-* headers itself", name)
		} else if s.Auth != "" && s.Auth != AuthHeader && strings.EqualFold(name, "Authorization") {
			p.add("headers", "must not set %s: auth %s signs the request with it", name, s.Auth)
		} else if strings.EqualFold(name, keyHeader) {
			p.add("headers", "must not set %s, which carries the vendor key; store the key as a secret and name it in key_ref", name)
		}
	}
	switch s.MaxTokensField {
	case "":
	case "max_completion_tokens":
		if s.Adapter == "anthropic" {
			p.add("max_tokens_field", "the anthropic adapter always sends max_tokens")
		}
	default:
		p.add("max_tokens_field", "must be empty or max_completion_tokens, got %q", s.MaxTokensField)
	}
	if s.Catalog != nil {
		s.Catalog.validate(p, "catalog")
	}
	if s.Upstream != nil {
		s.Upstream.validate(p, "upstream")
		if *s.Upstream == (UpstreamRules{}) {
			s.Upstream = nil // no empty block is stored
		}
	}
	if s.Privacy != nil {
		validateVendorPrivacy(p, "privacy", s.Privacy)
	}

	// adapters: auth modes, cloud fields, query, dialect, mapping, and the adapter's own check.
	s.validateAdapterFields(p, info, known)
	if len(*p) == start && known && info.Check != nil {
		if err := info.Check(*s); err != nil {
			*p = append(*p, err.Error())
		}
	}

	// batch: the vendor's batch API.
	if s.Batch != nil {
		s.Batch.validate(p, s.Adapter)
	}

	// observability: the span provider name.
	if s.OTelProvider != "" && !validOTelProvider(s.OTelProvider) {
		p.add("otel_provider", "must be a lowercase name of a-z, 0-9, '.' and '_', like openai or aws.bedrock, got %q", s.OTelProvider)
	}
}

// validateAdapterFields checks the fields the adapters workstream adds to a vendor.
func (s *VendorSpec) validateAdapterFields(p *problems, info AdapterInfo, known bool) {
	header := s.Auth == "" || s.Auth == AuthHeader
	switch {
	case header:
	case !KnownAuth(s.Auth):
		p.add("auth", "unknown auth mode %q", s.Auth)
	case known && !slices.Contains(info.Auth, s.Auth):
		p.add("auth", "adapter %s does not sign with %s", s.Adapter, s.Auth)
	}
	if !header && s.KeyHeader != "" {
		p.add("key_header", "only the header auth mode sends a key header")
	}

	for _, f := range []struct{ name, value string }{{"region", s.Region}, {"service", s.Service}, {"project", s.Project}} {
		if f.value != "" && !validCloudName(f.value) {
			p.add(f.name, "must be 1 to 64 characters of a-z, 0-9, '.', '_' and '-', starting with a letter or digit, got %q", f.value)
		}
	}
	if s.Region == "" && s.Auth == AuthSigV4 {
		p.add("region", "is required with auth aws_sigv4")
	}
	if s.Region == "" && s.Platform == "vertex" {
		p.add("region", "is required with platform vertex")
	}
	if s.Service != "" && s.Auth != AuthSigV4 {
		p.add("service", "is only for auth aws_sigv4")
	}
	if s.Project != "" && s.Platform != "vertex" && s.Auth != AuthGoogleServiceAccount {
		p.add("project", "is only for platform vertex or auth google_service_account")
	}
	switch s.Platform {
	case "", "ai_studio", "vertex":
	default:
		p.add("platform", "must be ai_studio or vertex, got %q", s.Platform)
	}

	if len(s.Query) > 16 {
		p.add("query", "at most 16 parameters")
	}
	for _, name := range sortedKeys(s.Query) {
		if !validQueryName(name) {
			p.add("query", "%q is not a parameter name", name)
		} else if v := s.Query[name]; len(v) > 256 || !plainText(v) {
			p.add("query."+name, "must be at most 256 bytes with no control characters")
		}
	}

	if s.Dialect != nil {
		if known && !info.Dialects {
			p.add("dialect", "adapter %s takes no dialect", s.Adapter)
		} else {
			s.Dialect.validate(p, "dialect")
		}
	}

	if s.Adapter == AdapterMapped {
		validateMapping(s, p)
	} else {
		if len(s.Mapping) > 0 {
			p.add("mapping", "only the mapped adapter takes a mapping")
		}
		if len(s.Samples) > 0 {
			p.add("samples", "only the mapped adapter takes samples")
		}
	}
}

func (s *ModelSpec) validate(p *problems) {
	if len(s.Catalog) > 256 {
		p.add("catalog", "must be at most 256 bytes")
	}
	if len(s.Types) == 0 {
		p.add("types", "needs at least one type")
	}
	for i, t := range s.Types {
		if !KnownType(t) {
			p.add(fmt.Sprintf("types[%d]", i), "unknown type %q", t)
		}
	}
	s.Capabilities.validate(p, "capabilities")
	s.Price.validate(p, "price")
	if len(s.Route) == 0 {
		p.add("route", "needs at least one tier")
	}
	switch {
	case s.ReserveMS < 0 || s.ReserveMS > MaxReserveMS:
		p.add("reserve_ms", "must be from 0 to %d", MaxReserveMS)
	case s.ReserveMS > 0 && !CanReserve(s.Route):
		p.add("reserve_ms", "needs a route of at least two tiers with sync entries: it keeps time for the last tier a live call walks")
	}
	seen := map[[2]string]bool{} // vendor and lane
	// A route entry's request caps shape a chat request only: a realtime session, an embedding or an evaluation
	// through a chat vendor builds its own and never reads them.
	chat := slices.Contains(s.Types, TypeChat)
	// max_input_tokens checks the input of a chat or an evaluation call; no other type reads it.
	sized := chat || slices.Contains(s.Types, TypeEvaluation)
	for i, tier := range s.Route {
		field := fmt.Sprintf("route[%d]", i)
		if len(tier.Vendors) == 0 {
			p.add(field+".vendors", "needs at least one vendor")
		}
		if tier.Pool != nil {
			tier.Pool.validate(p, field+".pool")
		}
		for j := range tier.Vendors {
			rv := &tier.Vendors[j]
			vfield := fmt.Sprintf("%s.vendors[%d]", field, j)
			rv.validate(p, vfield)
			if !chat && rv.MaxTokens != 0 {
				p.add(vfield+".max_tokens", "applies to chat calls only, and the model's types include no chat")
			}
			if !chat && rv.Reasoning != ThinkingUnset {
				p.add(vfield+".reasoning", "applies to chat calls only, and the model's types include no chat")
			}
			if !sized && rv.MaxInputTokens != nil {
				p.add(vfield+".max_input_tokens", "applies to chat and evaluation calls only, and the model's types include neither")
			}
			if !sized && rv.RateLimit != "" {
				p.add(vfield+".rate_limit", "applies to chat and evaluation calls only, and the model's types include neither")
			}
			if tier.Pool != nil && rv.RateLimit != "" {
				p.add(vfield+".rate_limit", "not supported on pool tiers: a pool has its own queue and slot accounting")
			}
			if !chat && rv.Speed != "" {
				p.add(vfield+".speed", "applies to chat calls only, and the model's types include no chat")
			}
			if !rv.ReasoningFits(s.Capabilities) {
				caps := rv.CapabilitiesOf(s.Capabilities)
				l := MapThinking(caps, rv.Reasoning)
				p.add(vfield+".reasoning", "level %s has a thinking budget of %d tokens, at or above the entry's max_tokens %d: "+
					"a call there could never send it", l, caps.ThinkingBudgets[l], rv.MaxTokens)
			}
			key := [2]string{rv.Vendor, rv.LaneOf()}
			if seen[key] {
				p.add(vfield, "vendor %s is in lane %s twice", rv.Vendor, rv.LaneOf())
			}
			seen[key] = true
		}
	}
	if len(s.Aliases) > MaxModelAliases {
		p.add("aliases", "at most %d aliases", MaxModelAliases)
	}
	seenAlias := map[string]bool{}
	for i, a := range s.Aliases {
		field := fmt.Sprintf("aliases[%d]", i)
		switch k := strings.ToLower(a); {
		case !ValidAlias(a):
			p.add(field, "must be 1 to %d bytes of printable ASCII with no space, @ or comma", MaxAliasBytes)
		case seenAlias[k]:
			p.add(field, "%s is listed twice (aliases match in any case)", a)
		default:
			seenAlias[k] = true
		}
	}
}

func (rv *RouteVendor) validate(p *problems, field string) {
	if !ValidName(rv.Vendor) {
		p.add(field+".vendor", "must be a vendor name, got %q", rv.Vendor)
	}
	if rv.VendorModel == "" {
		p.add(field+".vendor_model", "is required")
	} else if !plainText(rv.VendorModel) {
		p.add(field+".vendor_model", "must be valid UTF-8 with no control characters")
	}
	if !plainText(rv.ServiceTier) {
		p.add(field+".service_tier", "must be valid UTF-8 with no control characters")
	}
	if rv.Weight < 0 {
		p.add(field+".weight", "must be >= 0")
	}
	if rv.Limits.Concurrency < 0 || rv.Limits.RPM < 0 || rv.Limits.TPM < 0 {
		p.add(field+".limits", "must be >= 0")
	}
	for _, kind := range sortedKeys(rv.On) {
		if _, ok := DefaultActions[kind]; !ok {
			p.add(field+".on", "unknown error kind %q", kind)
		}
		switch action := rv.On[kind]; action {
		case ActionRetry, ActionNextVendor, ActionNextTier, ActionStop:
		default:
			p.add(field+".on."+string(kind), "unknown action %q", action)
		}
	}
	if rv.Price != nil {
		rv.Price.validate(p, field+".price")
	}
	if rv.Capabilities != nil {
		rv.Capabilities.validate(p, field+".capabilities")
	}
	if rv.TimeoutMS < 0 {
		p.add(field+".timeout_ms", "must be >= 0")
	}
	if rv.FirstTokenMS < 0 {
		p.add(field+".first_token_ms", "must be >= 0")
	}
	if rv.FirstAnswerMS < 0 {
		p.add(field+".first_answer_ms", "must be >= 0")
	}
	if rv.IdleMS < 0 {
		p.add(field+".idle_ms", "must be >= 0")
	}
	switch {
	case rv.RetryMS < 0:
		p.add(field+".retry_ms", "must be >= 0")
	case rv.RetryMS > 0 && !rv.Retries():
		p.add(field+".retry_ms", "needs an on rule that says retry: it bounds those retries")
	}
	if rv.MaxTokens < 0 || rv.MaxTokens > MaxEntryMaxTokens {
		p.add(field+".max_tokens", "must be from 0 (no bound) to %d", MaxEntryMaxTokens)
	}
	if rv.Reasoning != ThinkingUnset && !onLadder(rv.Reasoning) {
		p.add(field+".reasoning", "unknown thinking level %q", rv.Reasoning)
	}
	switch {
	case rv.MaxInputTokens == nil:
	case *rv.MaxInputTokens < 1:
		p.add(field+".max_input_tokens", "must be at least 1; leave it out for no limit")
	case rv.Lane == LaneBatch:
		p.add(field+".max_input_tokens", "applies to live calls only; a lane batch entry's vendor batch lines are never checked against it")
	}
	switch {
	case rv.RateLimit == "":
	case !ValidName(rv.RateLimit):
		p.add(field+".rate_limit", "must be a rate limit name, got %q", rv.RateLimit)
	case rv.Lane == LaneBatch:
		p.add(field+".rate_limit", "applies to live calls only; a lane batch entry's vendor batch lines are never counted")
	}
	if rv.PromptCacheRules != nil {
		rv.PromptCacheRules.validate(p, field+".prompt_cache_rules")
	}
	switch rv.Lane {
	case "", LaneSync, LaneFlex, LaneBatch:
	default:
		p.add(field+".lane", "must be sync, flex or batch, got %q", rv.Lane)
	}
	switch {
	case rv.Speed == "":
	case rv.Speed != SpeedFast:
		p.add(field+".speed", "must be fast, got %q", rv.Speed)
	case rv.LaneOf() != LaneSync:
		p.add(field+".speed", "fast mode serves live calls only, so it takes the sync lane, not %s", rv.Lane)
	case rv.Price == nil:
		// Without its own price the entry would bill at the model's, the vendor's standard rate.
		p.add(field+".speed", "a fast entry needs its own price, the vendor's fast-mode rate")
	}

	// adapters: whether the vendor's adapter takes a dialect, and the via and type rules, need the vendor: the
	// store checks them.
	switch rv.Via {
	case "", TypeChat:
	default:
		p.add(field+".via", "must be chat, got %q", rv.Via)
	}
	if rv.Dialect != nil {
		rv.Dialect.validate(p, field+".dialect")
	}
	for _, key := range sortedKeys(rv.Body) {
		switch {
		case key == "":
			p.add(field+".body", "a field name must not be empty")
		case !json.Valid(rv.Body[key]):
			p.add(field+".body", "the value of %q is not valid JSON", cutBytes(key, 64))
		}
	}
	if len(rv.Body) > 0 && rv.Lane == LaneBatch {
		p.add(field+".body", "applies to live calls only; a lane batch entry's vendor batch lines carry no body fields")
	}
	if rv.Credential != "" {
		p.add(field+".credential", "is set by bobr and cannot be written")
	}
	if rv.Send != nil {
		p.add(field+".send", "is set by bobr and cannot be written")
	}
	if rv.Privacy != nil {
		validateVendorPrivacy(p, field+".privacy", rv.Privacy)
	}
}

func (c *Capabilities) validate(p *problems, field string) {
	for i, l := range c.ThinkingLevels {
		if !onLadder(l) {
			p.add(fmt.Sprintf("%s.thinking_levels[%d]", field, i), "unknown thinking level %q", l)
		}
	}
	if c.MaxOutputTokens < 0 {
		p.add(field+".max_output_tokens", "must be >= 0")
	}
	if c.ContextWindow < 0 {
		p.add(field+".context_window", "must be >= 0")
	}

	// adapters: thinking budgets.
	if len(c.ThinkingBudgets) > 0 && len(c.ThinkingLevels) == 0 {
		p.add(field+".thinking_budgets", "needs thinking_levels")
	}
	for _, l := range sortedKeys(c.ThinkingBudgets) {
		bfield := field + ".thinking_budgets." + string(l)
		if len(c.ThinkingLevels) > 0 && !slices.Contains(c.ThinkingLevels, l) {
			p.add(bfield, "level %s is not in thinking_levels", l)
		}
		if b := c.ThinkingBudgets[l]; b < 0 || b > 1000000 {
			p.add(bfield, "must be from 0 to 1000000")
		}
	}
}

func (pr *Price) validate(p *problems, field string) {
	if pr.Input < 0 || pr.CacheRead < 0 || pr.CacheWrite < 0 || pr.CacheWriteLong < 0 || pr.Reasoning < 0 || pr.Output < 0 || pr.PerUnit < 0 ||
		pr.AudioInput < 0 || pr.ImageInput < 0 || pr.AudioOutput < 0 || pr.ImageOutput < 0 {
		p.add(field, "prices must be >= 0")
	}
	if pr.Included {
		rates := *pr // what is left once the fields an included price may hold are cleared
		rates.Included, rates.UnitKind, rates.UnitName, rates.SourceURL, rates.AsOf, rates.Source = false, "", "", "", "", ""
		if !rates.IsZero() {
			p.add(field+".included", "an included price has no rates or unit rules")
		}
	}
	switch pr.UnitKind {
	case "", UnitSecond, UnitCharacter, UnitImage, UnitPage, UnitRequest, UnitItem, UnitVendorUnit:
	default:
		p.add(field+".unit_kind", "must be second, character, image, page, request, item or vendor_unit, got %q", pr.UnitKind)
	}
	if pr.AsOf != "" {
		if _, err := time.Parse(time.DateOnly, pr.AsOf); err != nil {
			p.add(field+".as_of", "must be a date as YYYY-MM-DD, got %q", pr.AsOf)
		}
	}
	if pr.SourceURL != "" {
		u, err := url.Parse(pr.SourceURL)
		if len(pr.SourceURL) > 2048 || err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
			p.add(field+".source_url", "must be an http or https URL of at most 2048 bytes")
		} else if u.User != nil {
			// A pasted URL with a login would be stored, audited, shown and exported.
			p.add(field+".source_url", "must not hold a user name or password")
		}
	}
	switch pr.Source {
	case "", "manual", "catalog", "listing", "carried":
	default:
		p.add(field+".source", "must be manual, catalog, listing or carried, got %q", pr.Source)
	}

	// adapters: the unit's label and the unit rules.
	if pr.UnitName != "" {
		if pr.UnitKind != UnitVendorUnit {
			p.add(field+".unit_name", "needs unit_kind vendor_unit")
		}
		if !validUnitName(pr.UnitName) {
			p.add(field+".unit_name", "must be 1 to 64 characters of a-z, 0-9 and '_', got %q", pr.UnitName)
		}
	}
	if len(pr.UnitRules) > 32 {
		p.add(field+".unit_rules", "at most 32 rules")
	}
	for i, r := range pr.UnitRules {
		rfield := fmt.Sprintf("%s.unit_rules[%d]", field, i)
		if len(r.When) == 0 || len(r.When) > MaxFacts {
			p.add(rfield+".when", "needs 1 to 8 facts")
		}
		for _, k := range sortedKeys(r.When) {
			switch {
			case !slices.Contains(FactKeys, k):
				p.add(rfield+".when", "%q is not a fact; facts are %s and %s", k,
					strings.Join(FactKeys[:len(FactKeys)-1], ", "), FactKeys[len(FactKeys)-1])
			case !factText(r.When[k], 1):
				p.add(rfield+".when."+k, "must be 1 to 64 characters with no control characters")
			case slices.Contains(ListFacts, k) && strings.Contains(r.When[k], ","):
				p.add(rfield+".when."+k, "names one value, with no ','") // a list fact's values are split at ','
			}
		}
		if r.PerUnit < 0 {
			p.add(rfield+".per_unit", "must be >= 0")
		}
	}
}

func (s *GroupSpec) validate(p *problems) {
	s.Settings.validate(p, "settings")
}

func (s *OperationSpec) validate(p *problems) {
	if !ValidName(s.Group) {
		p.add("group", "must be a group name, got %q", s.Group)
	}
	if !KnownType(s.Type) {
		p.add("type", "unknown type %q", s.Type)
	}
	s.Settings.validate(p, "settings")
	seen := map[string]bool{}
	sum := 0
	for i := range s.Variants {
		v := &s.Variants[i]
		field := fmt.Sprintf("variants[%d]", i)
		if v.Name == "" {
			p.add(field+".name", "is required")
		} else if seen[v.Name] {
			p.add(field+".name", "duplicate variant %q", v.Name)
		}
		seen[v.Name] = true
		if v.Weight < 0 {
			p.add(field+".weight", "must be >= 0")
		} else if v.Weight > MaxWeight {
			p.add(field+".weight", "must be at most %d", MaxWeight)
		}
		sum += min(v.Weight, MaxWeight)
		v.Settings.validate(p, field+".settings")
		noEvalGate(p, field+".settings", v.Settings)
	}
	if len(s.Variants) > 0 && sum <= 0 {
		p.add("variants", "weights must add up to more than 0")
	}
	if s.BudgetModel != "" && !ValidName(s.BudgetModel) {
		p.add("budget_model", "must be a model name, got %q", s.BudgetModel)
	}
}

func (s *OverrideSpec) validate(p *problems) {
	if s.Operation != "" && s.Group != "" {
		p.add("operation", "set at most one of operation and group")
	}
	if s.Operation != "" && !ValidName(s.Operation) {
		p.add("operation", "must be an operation name, got %q", s.Operation)
	}
	if s.Group != "" && !ValidName(s.Group) {
		p.add("group", "must be a group name, got %q", s.Group)
	}
	if s.Tenant == "" && s.Entity == "" {
		p.add("tenant", "set at least one of tenant and entity")
	}
	for _, f := range [][2]string{{"tenant", s.Tenant}, {"entity", s.Entity}} {
		if !ValidTenant(f[1]) {
			p.add(f[0], "must be at most 256 bytes of plain text, with no space at either end")
		}
	}
	s.Settings.validate(p, "settings")
	noEvalGate(p, "settings", s.Settings)
}

func (s *SettingsSpec) validate(p *problems) {
	s.Defaults.validate(p, "defaults")
	if s.ChangeWebhookURL != "" && !validOutboundURL(s.ChangeWebhookURL) {
		p.add("change_webhook_url", "must be an http or https URL with no user info or fragment, and not a link-local or metadata address, got %q", s.ChangeWebhookURL)
	}
	if s.WebhookSecretRef != "" && !ValidName(s.WebhookSecretRef) {
		p.add("webhook_secret_ref", "must be a secret name, got %q", s.WebhookSecretRef)
	}
	if s.CaptureDays < 0 {
		p.add("capture_days", "must be >= 0")
	}
	for _, m := range sortedKeys(s.Members) {
		if !validMember(m) {
			p.add("members", "%q must be a lowercase email, or @ and a domain", m)
		}
		switch role := s.Members[m]; role {
		case RoleRead, RoleChange, RoleAdmin:
		default:
			p.add("members."+m, "role must be read, change or admin, got %q", role)
		}
	}
	if s.AB != nil {
		s.AB.validate(p, "ab")
	}
	s.Catalog.validate(p, "catalog")
	s.validateCache(p)
	if s.Prompts != nil {
		s.Prompts.validate(p)
		if len(s.Prompts.ProtectedLabels) == 0 && len(s.Prompts.Locked) == 0 {
			s.Prompts = nil // no empty block is stored
		}
	}
	if s.Observability != nil {
		s.Observability.validate(p)
	}
	// evals: the test spend caps and how long eval outputs are kept.
	if t := s.Tests; t != nil {
		for _, f := range []struct {
			name string
			v    float64
		}{{"run_cap_usd", t.RunCapUSD}, {"daily_cap_usd", t.DailyCapUSD}, {"playground_daily_cap_usd", t.PlaygroundDailyCapUSD}} {
			if f.v < 0 || f.v > MaxCapUSD {
				p.add("tests."+f.name, "must be between 0 and %d, got %g", MaxCapUSD, f.v)
			}
		}
		if t.OutputDays < 0 || t.OutputDays > MaxOutputDays {
			p.add("tests.output_days", "must be from 0 to %d, got %d", MaxOutputDays, t.OutputDays)
		}
		if d := t.ImportedOutputDays; d != nil && (*d < 0 || *d > MaxOutputDays) {
			p.add("tests.imported_output_days", "must be from 0 to %d, got %d", MaxOutputDays, *d)
		}
	}

	// adapters: verdict retention.
	if s.VerdictDays < 0 || s.VerdictDays > 3650 {
		p.add("verdict_days", "must be from 0 to 3650")
	}

	// batch: the project's batch settings.
	if s.Batch != nil {
		s.Batch.validate(p)
	}

	// tenancy: admin_only.
	// Names are checked one by one only within the cap, so a long list of bad names gives one problem, not one each.
	if len(s.AdminOnly) > MaxAdminOnly {
		p.add("admin_only", "lists at most %d names, got %d", MaxAdminOnly, len(s.AdminOnly))
	} else {
		for i, n := range s.AdminOnly {
			if !ValidName(n) {
				p.add(fmt.Sprintf("admin_only[%d]", i), "must be an operation or group name, got %q", n)
			}
		}
	}
}

// ValidateSettings checks s the way an operation's settings are checked, each field under
// "settings". The error wraps ErrInvalid.
func ValidateSettings(s Settings) error {
	var p problems
	s.validate(&p, "settings")
	noEvalGate(&p, "settings", s)
	if len(p) > 0 {
		return Errorf(ErrInvalid, "%s", strings.Join(p, "; "))
	}
	return nil
}

func (s *Settings) validate(p *problems, field string) {
	if s.Model != "" && !ValidName(s.Model) {
		p.add(field+".model", "must be a model name, got %q", s.Model)
	}
	seen := make(map[string]bool, len(s.Vendors))
	for i, v := range s.Vendors {
		if !ValidName(v) {
			p.add(fmt.Sprintf("%s.vendors[%d]", field, i), "must be a vendor name, got %q", v)
		} else if seen[v] {
			p.add(fmt.Sprintf("%s.vendors[%d]", field, i), "vendor %s is listed twice", v)
		}
		seen[v] = true
	}
	if s.Thinking != ThinkingUnset && !onLadder(s.Thinking) {
		p.add(field+".thinking", "unknown thinking level %q", s.Thinking)
	}
	if s.MaxTokens < 0 {
		p.add(field+".max_tokens", "must be >= 0")
	}
	if s.Temperature != nil && *s.Temperature < 0 {
		p.add(field+".temperature", "must be >= 0")
	}
	if s.Prompt != nil && s.Prompt.Name == "" {
		p.add(field+".prompt.name", "is required")
	}
	if s.Prompt != nil {
		validatePromptRef(p, field, s.Prompt)
	}
	if s.Cache != nil && s.Cache.TTLSeconds < 0 {
		p.add(field+".cache.ttl_seconds", "must be >= 0")
	}
	if s.Cache != nil {
		s.Cache.validate(p, field+".cache")
	}
	if s.Privacy != nil {
		validatePrivacyNeed(p, field+".privacy", s.Privacy)
	}
	switch s.TenantKeys {
	case "", TenantKeysUse, TenantKeysRequired, TenantKeysOff:
	default:
		p.add(field+".tenant_keys", "must be use, required or off")
	}

	// batch: the flex lane.
	if s.Flex != nil {
		s.Flex.validate(p, field)
	}

	// evals: eval_gate.
	switch s.EvalGate {
	case "", EvalGateRequired, EvalGateAdvisory, EvalGateOff:
	default:
		p.add(field+".eval_gate", "must be required, advisory or off")
	}
}

// KnownType reports whether t is one of the operation types.
func KnownType(t OperationType) bool {
	switch t {
	case TypeChat, TypeEmbedding, TypeRerank, TypeTranscription, TypeSpeech,
		TypeImage, TypeVideo, TypeOCR, TypeEvaluation, TypeExternal, TypeRealtime:
		return true
	}
	return false
}

func onLadder(l ThinkingLevel) bool {
	return slices.Contains(ThinkingLadder, l)
}

func sortedKeys[K ~string, V any](m map[K]V) []K {
	keys := make([]K, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	return keys
}

// validOutboundURL reports whether s is an http or https URL bobr may send
// requests to: no user info, no fragment, and a host that is not a literal
// address outbound.Allowed always refuses (link-local, unspecified, cloud
// metadata), so that mistake shows when the URL is saved. The check when the
// connection is made stays the real guard: a name can resolve to anything.
// "#" is looked for in the raw string, because url.Parse drops an empty
// fragment, and a trailing "#" would cancel the path an adapter appends. A
// vendor's base_url also refuses a query; a change webhook URL may carry one.
func validOutboundURL(s string) bool {
	u, err := url.Parse(s)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.User != nil || strings.Contains(s, "#") {
		return false
	}
	ip, err := netip.ParseAddr(u.Hostname())
	return err != nil || outbound.Allowed(ip, false)
}

// Errorf returns an error whose text is the formatted message and which
// errors.Is finds as kind: Errorf(ErrInvalid, "model %s has no route", name).
// The text is safe to show a caller, so it must never hold a key or request text.
func Errorf(kind error, format string, args ...any) error {
	return &kindError{kind: kind, msg: fmt.Sprintf(format, args...)}
}

type kindError struct {
	kind error
	msg  string
}

func (e *kindError) Error() string { return e.msg }
func (e *kindError) Unwrap() error { return e.kind }

// EffectiveRoute returns the route a live call runs on: the model's sync entries
// (LaneOf() == LaneSync), with tiers left empty dropped. Flex and batch entries
// serve only their lane's work. With vendors (Settings.Vendors) it is those
// vendors in that order, one per tier, each the model's own sync RouteVendor for
// that name (the first in route order), so its vendor model, limits, price, on
// rules and capabilities carry over. A route with no sync entry, and a name the
// sync route does not have, are errors wrapping ErrInvalid. The result shares
// nothing a caller may write to with route.
func EffectiveRoute(model string, route []Tier, vendors []string) ([]Tier, error) {
	live := syncRoute(route)
	if len(live) == 0 {
		return nil, Errorf(ErrInvalid, "model %s has no sync route entry", model)
	}
	if len(vendors) == 0 {
		return live, nil
	}
	out := make([]Tier, 0, len(vendors))
next:
	for _, name := range vendors {
		for _, tier := range live {
			for _, rv := range tier.Vendors {
				if rv.Vendor == name {
					out = append(out, Tier{Vendors: []RouteVendor{rv}})
					continue next
				}
			}
		}
		for _, tier := range route {
			for _, rv := range tier.Vendors {
				if rv.Vendor == name {
					return nil, Errorf(ErrInvalid, "vendors names %s, which is not in the sync route of model %s", name, model)
				}
			}
		}
		return nil, Errorf(ErrInvalid, "vendors names %s, which is not in the route of model %s", name, model)
	}
	return out, nil
}

// syncRoute is route without its flex and batch entries. It returns route itself when it has none.
func syncRoute(route []Tier) []Tier {
	other := false
	for _, tier := range route {
		for _, rv := range tier.Vendors {
			other = other || rv.LaneOf() != LaneSync
		}
	}
	if !other {
		return route
	}
	out := make([]Tier, 0, len(route))
	for _, tier := range route {
		var vs []RouteVendor
		for _, rv := range tier.Vendors {
			if rv.LaneOf() == LaneSync {
				vs = append(vs, rv)
			}
		}
		if len(vs) > 0 {
			out = append(out, Tier{Vendors: vs, Pool: tier.Pool})
		}
	}
	return out
}

// changeRoleKinds holds the kinds a change key may write, one per line; every other kind needs admin. Each
// workstream adds its kinds under its own slot comment.
var changeRoleKinds = map[Kind]bool{
	KindModel:     true,
	KindGroup:     true,
	KindOperation: true,
	KindOverride:  true,

	// catalog: family
	KindFamily: true,

	// prompts: prompt, prompt_labels
	KindPrompt:       true,
	KindPromptLabels: true,

	// ab: experiment
	KindExperiment: true,

	// evals: rubric, judge, suite
	KindRubric: true,
	KindJudge:  true,
	KindSuite:  true,

	// observability: alert
	KindAlert: true,
}

// NeedsAdmin reports whether a registry write needs the admin role, whatever
// the route's own role: every write of a kind not in changeRoleKinds, each
// write a workstream's rule below asks admin for, and any write that changes
// an operation's sensitive flag or a capture setting at any level (a group's,
// an operation's, a variant's, an override's). before and
// after are the object's spec before and after the write; null or empty means
// the object does not exist on that side. A spec that does not decode needs admin.
func NeedsAdmin(kind Kind, before, after json.RawMessage) bool {
	if !changeRoleKinds[kind] {
		return true
	}

	// Rules that ask for admin on a kind a change key may otherwise write go here, each under its own slot.

	// tenancy: privacy fields and tenant key modes
	if tenancyNeedsAdmin(kind, before, after) {
		return true
	}

	// catalog: a locked family
	if kind == KindFamily && (familyLocked(before) || familyLocked(after)) {
		return true
	}

	// evals: a lowered eval_gate
	if evalGateLowered(kind, before, after) {
		return true
	}

	// budgets: an operation's budget_model
	if kind == KindOperation {
		b, okB := BudgetModelOf(before)
		a, okA := BudgetModelOf(after)
		if !okB || !okA || b != a {
			return true
		}
	}

	b, okB := captureView(before)
	a, okA := captureView(after)
	return !okB || !okA || b != a
}

// captureView is the part of a spec that says what may be stored: the
// sensitive flag and every capture setting, as one comparable string. A spec
// that is null or empty has the view of one that sets none of them.
func captureView(spec json.RawMessage) (string, bool) {
	// Anonymous on purpose: only the shared JSON types of this package are named.
	var v struct {
		Sensitive bool `json:"sensitive"`
		Settings  struct {
			Capture *bool `json:"capture"`
		} `json:"settings"`
		Variants []struct {
			Name     string `json:"name"`
			Settings struct {
				Capture *bool `json:"capture"`
			} `json:"settings"`
		} `json:"variants"`
	}
	if t := bytes.TrimSpace(spec); len(t) > 0 && json.Unmarshal(t, &v) != nil {
		return "", false
	}
	show := func(c *bool) string {
		if c == nil {
			return "-"
		}
		return strconv.FormatBool(*c)
	}
	view := []string{strconv.FormatBool(v.Sensitive), show(v.Settings.Capture)}
	for _, vr := range v.Variants {
		if vr.Settings.Capture != nil {
			view = append(view, vr.Name+"="+show(vr.Settings.Capture))
		}
	}
	slices.Sort(view[2:])
	return strings.Join(view, "\x00"), true
}

// validHeaderName reports whether s is an HTTP header name (an RFC 9110 token).
func validHeaderName(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c >= '0' && c <= '9':
		case strings.IndexByte("!#$%&'*+-.^_`|~", c) >= 0:
		default:
			return false
		}
	}
	return true
}

// validMember reports whether s is a lowercase email address, or "@" and a domain.
func validMember(s string) bool {
	local, domain, ok := strings.Cut(s, "@")
	if !ok || !validDomain(domain) {
		return false
	}
	for i := 0; i < len(local); i++ {
		if c := local[i]; c <= ' ' || c >= 0x7f || (c >= 'A' && c <= 'Z') {
			return false
		}
	}
	return true
}

// validDomain reports whether s is a lowercase domain name with at least two labels.
func validDomain(s string) bool {
	labels := strings.Split(s, ".")
	if len(s) > 253 || len(labels) < 2 {
		return false
	}
	for _, l := range labels {
		if l == "" || len(l) > 63 || l[0] == '-' || l[len(l)-1] == '-' {
			return false
		}
		for i := 0; i < len(l); i++ {
			if c := l[i]; !(c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '-') {
				return false
			}
		}
	}
	return true
}

// catalog: the family and catalog source kinds, and the catalog fields of vendors and settings.

// FamilySpec is a family object: operations whose settings name the family run its current model.
type FamilySpec struct {
	CatalogFamily string `json:"catalog_family"`   // the catalog family it follows, "<lab>/<line>", such as "acme/swift"
	Current       string `json:"current"`          // the model of this project it runs now
	Follow        string `json:"follow,omitempty"` // "latest": move to each new release; "" or "off": never by itself
	Locked        bool   `json:"locked,omitempty"` // true: only admin writes, moves or reverts it
}

// CatalogSourceSpec is a catalog_source object: one source's settings. Only the catalog admin project's objects count.
type CatalogSourceSpec struct {
	Kind         string `json:"kind"`                    // seed, modelsdev, litellm, openrouter, vercel, file or vendors
	Location     string `json:"location,omitempty"`      // a mirror URL for a public source; a path under BOBR_CATALOG_DIR for file
	Enabled      *bool  `json:"enabled,omitempty"`       // nil: the source's default
	EverySeconds int    `json:"every_seconds,omitempty"` // 0: the source's default
}

// VendorCatalog binds a vendor to the catalog.
type VendorCatalog struct {
	Provider  string            `json:"provider,omitempty"`  // the catalog provider whose offers this vendor serves, such as "demo-a"
	List      string            `json:"list,omitempty"`      // the lister: "" the one named like the adapter (none when no lister is), "off" none, else a lister's name
	Prices    string            `json:"prices,omitempty"`    // "" or "catalog": prices may come from the catalog; "manual": never written
	Templates []IDTemplate      `json:"templates,omitempty"` // declared id rules, for vendors that serve lab ids verbatim or with a prefix
	Map       map[string]string `json:"map,omitempty"`       // listed id to identity, set by a person; wins over every other rule
}

// IDTemplate renders an identity's model id into the id a vendor lists, for identities of the named labs.
type IDTemplate struct {
	Labs     []string `json:"labs"`
	Template string   `json:"template"` // holds {model} once, such as "acme-{model}"
}

// CatalogSettings is a project's catalog settings.
type CatalogSettings struct {
	Probe             *bool         `json:"probe,omitempty"`                // nil or true: a move first sends one probe call; false: no probe
	Notify            []string      `json:"notify,omitempty"`               // the channels notices go to; none: notices are only kept
	EvalMonthlyCapUSD float64       `json:"eval_monthly_cap_usd,omitempty"` // the most the project's move evals spend in one UTC calendar month; 0 means 100
	Upstream          UpstreamRules `json:"upstream,omitzero"`              // what bobr does with each kind of upstream change; unset is ask
}

func (s *FamilySpec) validate(p *problems) {
	if !ValidIdentity(s.CatalogFamily) || len(s.CatalogFamily) > 256 {
		p.add("catalog_family", "must be a catalog family as <lab>/<line>, got %q", s.CatalogFamily)
	}
	if !ValidName(s.Current) {
		p.add("current", "must be a model name, got %q", s.Current)
	}
	switch s.Follow {
	case "", "latest", "off":
	default:
		p.add("follow", "must be latest or off, got %q", s.Follow)
	}
}

func (s *CatalogSourceSpec) validate(p *problems) {
	switch s.Kind {
	case "file":
		l := s.Location
		if l == "" || l == "." || len(l) > 1024 || path.IsAbs(l) || strings.Contains(l, `\`) || path.Clean(l) != l ||
			slices.Contains(strings.Split(l, "/"), "..") || strings.ContainsFunc(l, func(r rune) bool { return r < 0x20 || r == 0x7f }) {
			p.add("location", "must be a relative path inside BOBR_CATALOG_DIR, with no .., got %q", l)
		}
	case "modelsdev", "litellm", "openrouter", "vercel":
		if s.Location != "" && (len(s.Location) > 2048 || !validOutboundURL(s.Location)) {
			p.add("location", "must be an http or https URL with no user info or fragment, got %q", s.Location)
		}
	case "seed", "vendors":
		if s.Location != "" {
			p.add("location", "must be empty for a %s source", s.Kind)
		}
	default:
		p.add("kind", "must be seed, modelsdev, litellm, openrouter, vercel, file or vendors, got %q", s.Kind)
	}
	if s.EverySeconds != 0 && s.EverySeconds < 60 {
		p.add("every_seconds", "must be 0 or at least 60, got %d", s.EverySeconds)
	}
}

func (c *VendorCatalog) validate(p *problems, field string) {
	if c.Provider != "" && !ValidName(c.Provider) {
		p.add(field+".provider", "must be a provider name, got %q", c.Provider)
	}
	if c.List != "" && c.List != "off" && !ValidName(c.List) {
		p.add(field+".list", "must be off or a lister name, got %q", c.List)
	}
	switch c.Prices {
	case "", "catalog", "manual":
	default:
		p.add(field+".prices", "must be catalog or manual, got %q", c.Prices)
	}
	for i, t := range c.Templates {
		tfield := fmt.Sprintf("%s.templates[%d]", field, i)
		if len(t.Labs) == 0 {
			p.add(tfield+".labs", "must name at least one lab")
		}
		for _, lab := range t.Labs {
			if !ValidName(lab) {
				p.add(tfield+".labs", "%q is not a lab name", lab)
			}
		}
		rest := strings.Replace(t.Template, "{model}", "", 1)
		if len(t.Template) > 256 || strings.Count(t.Template, "{model}") != 1 || strings.ContainsAny(rest, "{}") {
			p.add(tfield+".template", "must hold {model} once, at most 256 bytes, got %q", t.Template)
		}
	}
	if len(c.Map) > 1000 {
		p.add(field+".map", "has more than 1000 entries")
	}
	for _, id := range sortedKeys(c.Map) {
		if !validListedID(id) || !ValidIdentity(c.Map[id]) {
			p.add(field+".map", "%q: must map a listed id to an identity as <lab>/<model>", id)
		}
	}
}

// validListedID reports whether s can be an id a vendor lists: 1 to 256 bytes with no control character or space.
func validListedID(s string) bool {
	if s == "" || len(s) > 256 {
		return false
	}
	for _, r := range s {
		if unicode.IsControl(r) || unicode.IsSpace(r) {
			return false
		}
	}
	return true
}

func (c *CatalogSettings) validate(p *problems, field string) {
	if len(c.Notify) > 20 { // each channel is checked against the ones before it: only on a short list
		p.add(field+".notify", "names more than 20 channels")
	} else {
		for i, ch := range c.Notify {
			if !ValidName(ch) {
				p.add(field+".notify", "%q is not a channel name", ch)
			} else if slices.Contains(c.Notify[:i], ch) {
				p.add(field+".notify", "names %s twice", ch)
			}
		}
	}
	if c.EvalMonthlyCapUSD < 0 || c.EvalMonthlyCapUSD > 1_000_000 {
		p.add(field+".eval_monthly_cap_usd", "must be between 0 and 1000000, got %g", c.EvalMonthlyCapUSD)
	}
	c.Upstream.validate(p, field+".upstream")
}

// familyLocked reports whether a family spec is locked: it is non-empty and either does not decode (as JSON,
// unknown fields allowed) or has "locked": true. A null or empty spec, an object that does not exist on that side,
// is not locked.
func familyLocked(spec json.RawMessage) bool {
	t := bytes.TrimSpace(spec)
	if len(t) == 0 || string(t) == "null" {
		return false
	}
	var v struct {
		Locked bool `json:"locked"`
	}
	if err := json.Unmarshal(t, &v); err != nil {
		return true
	}
	return v.Locked
}

// validCloudName reports whether s is a region, service or project name: 1 to 64 characters of a-z, 0-9, '.', '_'
// and '-', starting with a letter or digit.
func validCloudName(s string) bool {
	if len(s) == 0 || len(s) > 64 {
		return false
	}
	for i := 0; i < len(s); i++ {
		switch c := s[i]; {
		case c >= 'a' && c <= 'z', c >= '0' && c <= '9':
		case i > 0 && (c == '.' || c == '_' || c == '-'):
		default:
			return false
		}
	}
	return true
}

// validQueryName reports whether s is a query parameter name: 1 to 64 characters of A-Z, a-z, 0-9, '.', '_' and '-'.
func validQueryName(s string) bool {
	if len(s) == 0 || len(s) > 64 {
		return false
	}
	for i := 0; i < len(s); i++ {
		switch c := s[i]; {
		case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c >= '0' && c <= '9', c == '.', c == '_', c == '-':
		default:
			return false
		}
	}
	return true
}

// validUnitName reports whether s is a unit name: 1 to 64 characters of a-z, 0-9 and '_'.
func validUnitName(s string) bool {
	if len(s) == 0 || len(s) > 64 {
		return false
	}
	for i := 0; i < len(s); i++ {
		if c := s[i]; !(c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '_') {
			return false
		}
	}
	return true
}
