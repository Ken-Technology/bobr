// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package core

import (
	"context"
	"math"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

// The call hooks. The pipeline calls them in one fixed order: resolve, prompt fill, response cache
// lookup, cache plan, admit (once per attempt), route, observe. A workstream replaces a hook's
// no-op in wire.go and never edits the pipeline. A hook may be called from many goroutines at
// once, one call each.

// PromptUse is the prompt version a call ran with.
type PromptUse struct {
	Name    string
	Version int64
}

// PromptFiller fills a bound prompt into the request before anything reads it.
type PromptFiller interface {
	// Fill may rewrite req, which is nil for a call that is not a chat. It replaces a slice
	// instead of writing into it: req shares its slices with the caller's request. reported is
	// X-Bobr-Prompt as the caller sent it, "" for none. An error refuses the call with one refused
	// row: an error wrapping ErrInvalid answers 400, ErrNotFound 404. The operation's thinking level
	// wins over one Fill sets; the max tokens and temperature Fill sets win over the operation's.
	Fill(ctx context.Context, r *Resolved, req *Request, reported string) (PromptUse, error)
}

// CacheControl is what the caller asked of the response cache (X-Bobr-Cache-Control).
type CacheControl struct {
	NoCache   bool          // no-cache: do not answer from the cache; the answer may replace the entry
	NoStore   bool          // no-store: do not store the answer
	HasMaxAge bool          // the caller sent a max-age, 0 included: without one any age answers
	MaxAge    time.Duration // max-age: only an entry younger than this answers, when HasMaxAge; 0 means none does
}

// CacheQuery is one call as the response cache sees it.
type CacheQuery struct {
	CallID, Project, Tenant string
	Resolved                *Resolved
	Request                 *Request // as it will be sent, after the prompt fill; nil for a call that is not a chat
	Control                 CacheControl
}

// CacheLookup is the response cache's answer for one call.
type CacheLookup struct {
	Status       CacheStatus // "" counts as off
	Reason       string      // a short code saying why, for bypass, refresh or a miss it will not store
	Key          string      // opaque; set when the answer may be stored
	Response     *Response   // the stored answer, on a hit
	StoredAt     time.Time   // when it was stored, on a hit
	SourceCallID string      // the call whose answer it is, on a hit
	SavedUSD     float64     // what that call cost, on a hit
}

// ResponseCache answers a call from a stored answer.
type ResponseCache interface {
	// Lookup never fails a call and may wait for an identical call in flight. After a miss or a
	// refresh the pipeline calls Fill exactly once.
	Lookup(ctx context.Context, q CacheQuery) CacheLookup
	// Fill stores resp when the cache's rules allow (nil: the call failed) and wakes waiters. It
	// never blocks. row is the row of the attempt that answered; zero when none did.
	Fill(q CacheQuery, l CacheLookup, resp *Response, row CallRow)
}

// PlanInput is one call as the cache planner sees it.
type PlanInput struct {
	CallID, Project, Tenant, Entity, UnitKey string
	Resolved                                 *Resolved
}

// CachePlanner sets a call's vendor prompt-cache plan.
type CachePlanner interface {
	// Plan may set cache hints and PromptCacheKey on req, copying any slice it changes, and
	// SessionID on h, and may wait until ctx's deadline at most. req is nil for a call that is not
	// a chat. done, when not nil, is called once when the call ends, with its last attempt (zero
	// when none ran).
	Plan(ctx context.Context, in PlanInput, req *Request, h *RouteHints) (planID int64, done func(last Attempt))
}

// BudgetMark says how a budget acted on one attempt.
type BudgetMark struct {
	Action    string     // BudgetRerouted, BudgetSwitched, BudgetOver, BudgetBlocked or BudgetExempt
	Budget    string     // the budget's name
	Bucket    string     // the bucket, such as "tenant=t1"; "" for a budget with no split
	Used      float64    // the share of the limit used: 0.83 for 83%
	Remaining float64    // left in the bucket, in the budget's metric (dollars for usd)
	ResetsAt  *time.Time // when the window resets; nil for a total window
}

// FormatBudgetHeader is the X-Bobr-Budget value for m, an RFC 8941 dictionary, for example
// name="b1", bucket="tenant=t1", used=0.83, remaining=51.2, resets=1764547200, action=over.
// bucket is left out when empty and resets when ResetsAt is nil. Strings escape " and \ and turn
// any byte outside printable ASCII into '?'. Decimals have at most 3 fraction digits and always
// one, so 51 is 51.0. A nil m is "".
func FormatBudgetHeader(m *BudgetMark) string {
	if m == nil {
		return ""
	}
	var b strings.Builder
	b.WriteString("name=" + sfString(m.Budget))
	if m.Bucket != "" {
		b.WriteString(", bucket=" + sfString(m.Bucket))
	}
	b.WriteString(", used=" + sfDecimal(m.Used))
	b.WriteString(", remaining=" + sfDecimal(m.Remaining))
	if m.ResetsAt != nil {
		b.WriteString(", resets=" + strconv.FormatInt(m.ResetsAt.Unix(), 10))
	}
	action := sfString(m.Action)
	if sfToken(m.Action) {
		action = m.Action
	}
	b.WriteString(", action=" + action)
	return b.String()
}

// sfString is s as an RFC 8941 string: quoted, " and \ escaped, any byte outside printable ASCII as '?'.
func sfString(s string) string {
	b := make([]byte, 0, len(s)+2)
	b = append(b, '"')
	for i := 0; i < len(s); i++ {
		switch c := s[i]; {
		case c == '"' || c == '\\':
			b = append(b, '\\', c)
		case c < 0x20 || c > 0x7e:
			b = append(b, '?')
		default:
			b = append(b, c)
		}
	}
	return string(append(b, '"'))
}

// sfDecimal is x as an RFC 8941 decimal: rounded to 3 fraction digits, trailing zeros cut to one,
// and the integer part kept to its 12 digits. NaN counts as 0.
func sfDecimal(x float64) string {
	const most = 999_999_999_999.999
	if math.IsNaN(x) {
		x = 0
	}
	x = min(max(x, -most), most)
	s := strings.TrimRight(strconv.FormatFloat(x, 'f', 3, 64), "0")
	if strings.HasSuffix(s, ".") {
		s += "0"
	}
	if s == "-0.0" {
		s = "0.0"
	}
	return s
}

// sfToken reports whether s is an RFC 8941 token: a letter or '*', then token characters, ':' or '/'.
func sfToken(s string) bool {
	if s == "" || !(s[0] == '*' || 'a' <= s[0]|0x20 && s[0]|0x20 <= 'z') {
		return false
	}
	for i := 1; i < len(s); i++ {
		c := s[i]
		if !('0' <= c && c <= '9' || 'a' <= c|0x20 && c|0x20 <= 'z' || strings.IndexByte("!#$%&'*+-.^_`|~:/", c) >= 0) {
			return false
		}
	}
	return true
}

// AdmitInput is one attempt about to be sent, as an admitter sees it. Target holds no key.
type AdmitInput struct {
	CallID, Project, Tenant, Caller, Entity, UnitKey, Run string
	Resolved                                              *Resolved
	Target                                                Target
	Request                                               *Request // as it will be sent to this target; nil for a call that is not a chat
	InputTokens, MaxTokens                                int      // as in RouteHints; MaxTokens is Request's when set: the route entry's max_tokens caps it

	HoldFor time.Duration // how long this attempt's money in flight may wait for its ledger row: 0 means 10 minutes, above 25 hours counts as 25 hours
}

// Admission is an admitter's answer for one attempt.
type Admission struct {
	Refused *VendorError          // non-nil: the attempt is not sent and is reported with this error, usually kind budget
	Budget  *BudgetMark           // copied onto the attempt, sent or not
	Settle  func(costUSD float64) // nil, or called exactly once after the attempt with its priced cost, 0 when unbilled
}

// Admitter decides whether an attempt may spend money, before it is sent. The router's gate has already
// let the attempt through when Admit runs, so a refused attempt still counts against the gate's
// requests-per-minute limit for its model and vendor.
type Admitter interface {
	Admit(ctx context.Context, in AdmitInput) Admission
}

// TraceContext is the W3C trace context a call arrived with.
type TraceContext struct {
	TraceID  string // 32 lowercase hex; the call id without dashes when the caller sent none
	ParentID string // 16 lowercase hex; "" when the caller sent no traceparent
	Sampled  bool   // the caller's sampled flag; true when the caller sent none
	State    string // tracestate as received, at most 512 bytes
}

// maxTraceState is the most bytes of tracestate a call keeps.
const maxTraceState = 512

// ParseTraceParent reads a W3C traceparent of version 00 and its tracestate. A malformed
// traceparent (wrong length, uppercase hex, an all-zero trace or parent id, another version)
// gives the zero TraceContext. tracestate is kept only with a valid traceparent, at most 512
// bytes and plain text.
func ParseTraceParent(traceparent, tracestate string) TraceContext {
	// 00-<32 hex>-<16 hex>-<2 hex>
	p := traceparent
	if len(p) != 55 || p[:3] != "00-" || p[35] != '-' || p[52] != '-' {
		return TraceContext{}
	}
	trace, parent, flags := p[3:35], p[36:52], p[53:55]
	if !lowerHex(trace) || !lowerHex(parent) || !lowerHex(flags) ||
		trace == strings.Repeat("0", 32) || parent == strings.Repeat("0", 16) {
		return TraceContext{}
	}
	f, _ := strconv.ParseUint(flags, 16, 8)
	tc := TraceContext{TraceID: trace, ParentID: parent, Sampled: f&1 == 1}
	if len(tracestate) <= maxTraceState && utf8.ValidString(tracestate) &&
		!strings.ContainsFunc(tracestate, func(r rune) bool { return r < 0x20 || r == 0x7f }) {
		tc.State = tracestate
	}
	return tc
}

// lowerHex reports whether s is only lowercase hex digits.
func lowerHex(s string) bool {
	for i := 0; i < len(s); i++ {
		if c := s[i]; !('0' <= c && c <= '9' || 'a' <= c && c <= 'f') {
			return false
		}
	}
	return true
}

// The bounds of X-Bobr-Cache-Control.
const (
	maxCacheControl = 256
	maxCacheMaxAge  = 31536000 // a year, in seconds
)

// ParseCacheControl reads X-Bobr-Cache-Control: comma-separated no-cache, no-store and
// max-age=<seconds>, in any case, with spaces around them. It ignores a directive it does not
// know, a max-age that is not a whole number from 0 to 31536000, and a value over 256 bytes.
func ParseCacheControl(v string) CacheControl {
	var cc CacheControl
	if len(v) > maxCacheControl {
		return cc
	}
	for d := range strings.SplitSeq(v, ",") {
		name, value, hasValue := strings.Cut(strings.ToLower(strings.TrimSpace(d)), "=")
		name, value = strings.TrimSpace(name), strings.TrimSpace(value)
		switch {
		case name == "no-cache" && !hasValue:
			cc.NoCache = true
		case name == "no-store" && !hasValue:
			cc.NoStore = true
		case name == "max-age" && hasValue:
			if secs, ok := wholeSeconds(value); ok {
				cc.HasMaxAge, cc.MaxAge = true, time.Duration(secs)*time.Second
			}
		}
	}
	return cc
}

// wholeSeconds reads a max-age value: digits only, at most maxCacheMaxAge.
func wholeSeconds(s string) (int64, bool) {
	if s == "" || len(s) > 10 {
		return 0, false
	}
	var n int64
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return 0, false
		}
		n = n*10 + int64(s[i]-'0')
	}
	return n, n <= maxCacheMaxAge
}

// CallEnd is what the pipeline knows when one call has ended.
type CallEnd struct {
	CallID, Project string
	Trace           TraceContext
	Resolved        *Resolved // nil when resolution failed
	StartedAt       time.Time // when the pipeline began, before resolve
	EndedAt         time.Time // when the pipeline ended; for a stream, after its last chunk
	FirstChunkAt    time.Time // streams: when the first chunk with content went out; zero otherwise
	Rows            []CallRow // every row the call recorded, in order
	// MaxTokens is the max tokens each attempt sent, after its route entry's cap, by row id; a row that sent
	// none, or no chat request, is absent. nil when not known, as on a replay.
	MaxTokens map[string]int
	// LeftOut is each route entry the call left out before routing because its input estimate was over the entry's
	// max_input_tokens (RouteVendor.OverInput); nil for none.
	LeftOut []RouteVendor
	// RateLeftOut is each route entry the call left out because the bucket of the rate limit at entry it names
	// (RouteVendor.RateLimit) held no request for the call, at its start or at the entry's try; nil for none.
	RateLeftOut []RouteVendor
}

// CallObserver hears about every call once, after its last row. CallEnded must return at once:
// anything slow goes to a queue it drops from when full.
type CallObserver interface {
	CallEnded(e CallEnd)
}
