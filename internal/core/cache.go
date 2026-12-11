// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package core

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"
)

// The cache workstream's shared names: bobr's own response cache and the prediction of each vendor's
// prompt cache. Every type, constant and interface here is final; the helpers are small and pure, and
// nothing else has a body.

// ---- Defaults ----

const (
	DefaultCacheTTL             = 7 * 24 * time.Hour  // CachePolicy.TTLSeconds 0
	DefaultCacheMaxTTL          = 30 * 24 * time.Hour // SettingsSpec.CacheMaxTTLSeconds 0
	DefaultCacheMaxBytes        = int64(1) << 30      // SettingsSpec.CacheMaxBytes 0
	DefaultCacheHotShare        = 0.80
	DefaultCacheWarmShare       = 0.50
	DefaultCacheFingerprintDays = 14
	MaxCacheFingerprintDays     = 90
	MaxCacheBuckets             = 20
	MaxCacheIgnoreFields        = 32
	MaxCacheHoldMS              = 60000
	MaxCacheNotify              = 8

	CacheScopeTenant  = "tenant"
	CacheScopeProject = "project"
	CachePlanAuto     = "auto"
	CachePlanOff      = "off"
	CacheTTLShort     = "short" // a breakpoint or plan lifetime: the vendor's default
	CacheTTLLong      = "long"  // the vendor's longer lifetime, priced as cache_write_long
	CacheSharedScope  = "p"     // the scope column of an entry every tenant of the project shares
)

// ResponseOn reports whether the response cache is on. Nil-safe, like every CachePolicy method.
func (c *CachePolicy) ResponseOn() bool { return c != nil && c.Response }

// TTL is TTLSeconds as a duration, DefaultCacheTTL when 0.
func (c *CachePolicy) TTL() time.Duration {
	if c == nil || c.TTLSeconds == 0 {
		return DefaultCacheTTL
	}
	return saturatedSeconds(c.TTLSeconds)
}

// saturatedSeconds is n seconds as a duration. A count too large for a time.Duration (about 292 years)
// gives the largest duration instead of wrapping to a negative one, which would read as expired.
func saturatedSeconds(n int) time.Duration {
	if int64(n) > math.MaxInt64/int64(time.Second) {
		return math.MaxInt64
	}
	return time.Duration(n) * time.Second
}

// ProjectScope reports whether entries are shared by every tenant of the project.
func (c *CachePolicy) ProjectScope() bool { return c != nil && c.Scope == CacheScopeProject }

// PlanOn reports whether prompt-cache plans apply: Plan is not "off".
func (c *CachePolicy) PlanOn() bool { return c == nil || c.Plan != CachePlanOff }

// PredictOn reports whether fingerprints are recorded: Predict is nil or true.
func (c *CachePolicy) PredictOn() bool { return c == nil || c.Predict == nil || *c.Predict }

// Hold is HoldMS as a duration.
func (c *CachePolicy) Hold() time.Duration {
	if c == nil {
		return 0
	}
	return time.Duration(c.HoldMS) * time.Millisecond
}

// validate checks the cache block of a Settings at field, after its ttl_seconds check.
func (c *CachePolicy) validate(p *problems, field string) {
	switch c.Scope {
	case "", CacheScopeTenant, CacheScopeProject:
	default:
		p.add(field+".scope", "must be tenant or project, got %q", c.Scope)
	}
	if c.Buckets != 0 && (c.Buckets < 2 || c.Buckets > MaxCacheBuckets) {
		p.add(field+".buckets", "must be 0, or 2 to 20, got %d", c.Buckets)
	}
	if len(c.IgnoreFields) > MaxCacheIgnoreFields {
		p.add(field+".ignore_fields", "at most 32 names, got %d", len(c.IgnoreFields))
	}
	for i, name := range c.IgnoreFields {
		f := fmt.Sprintf("%s.ignore_fields[%d]", field, i)
		if !validIgnoreField(name) {
			p.add(f, "must be a field name of 1 to 64 letters, digits, '_' or '-', got %q", name)
		} else if slices.Contains(c.IgnoreFields[:i], name) {
			p.add(f, "field %s is listed twice", name)
		}
	}
	switch c.Plan {
	case "", CachePlanAuto, CachePlanOff:
	default:
		p.add(field+".plan", "must be auto or off, got %q", c.Plan)
	}
	if c.HoldMS < 0 || c.HoldMS > MaxCacheHoldMS {
		p.add(field+".hold_ms", "must be 0 to 60000, got %d", c.HoldMS)
	}
}

// validIgnoreField reports whether s is 1 to 64 ASCII letters, digits, '_' or '-'.
func validIgnoreField(s string) bool {
	if s == "" || len(s) > 64 {
		return false
	}
	for i := 0; i < len(s); i++ {
		if c := s[i]; !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '_' || c == '-') {
			return false
		}
	}
	return true
}

// CacheScopeOfTenant is the scope column of an entry for one tenant: "t:" + tenant.
func CacheScopeOfTenant(tenant string) string { return "t:" + tenant }

// CacheLimits is the project's cache settings with every 0 replaced by its default.
type CacheLimits struct {
	MaxBytes        int64
	MaxTTL          time.Duration
	HotShare        float64
	WarmShare       float64
	FingerprintDays int
	Notify          []string
}

// CacheLimits reads s's cache fields with their defaults. Nil-safe.
func (s *SettingsSpec) CacheLimits() CacheLimits {
	l := CacheLimits{MaxBytes: DefaultCacheMaxBytes, MaxTTL: DefaultCacheMaxTTL, HotShare: DefaultCacheHotShare,
		WarmShare: DefaultCacheWarmShare, FingerprintDays: DefaultCacheFingerprintDays}
	if s == nil {
		return l
	}
	if s.CacheMaxBytes != 0 {
		l.MaxBytes = s.CacheMaxBytes
	}
	if s.CacheMaxTTLSeconds != 0 {
		l.MaxTTL = saturatedSeconds(s.CacheMaxTTLSeconds)
	}
	if s.CacheHotShare != 0 {
		l.HotShare = s.CacheHotShare
	}
	if s.CacheWarmShare != 0 {
		l.WarmShare = s.CacheWarmShare
	}
	if s.CacheFingerprintDays != 0 {
		l.FingerprintDays = s.CacheFingerprintDays
	}
	l.Notify = slices.Clone(s.CacheNotify)
	return l
}

// validateCache checks the settings' cache fields.
func (s *SettingsSpec) validateCache(p *problems) {
	if s.CacheMaxBytes < 0 {
		p.add("cache_max_bytes", "must be >= 0")
	}
	if s.CacheMaxTTLSeconds < 0 {
		p.add("cache_max_ttl_seconds", "must be >= 0")
	}
	hotOK := s.CacheHotShare >= 0 && s.CacheHotShare <= 1
	if !hotOK {
		p.add("cache_hot_share", "must be 0 to 1, got %g", s.CacheHotShare)
	}
	if s.CacheWarmShare < 0 || s.CacheWarmShare > 1 {
		p.add("cache_warm_share", "must be 0 to 1, got %g", s.CacheWarmShare)
	} else if l := s.CacheLimits(); hotOK && l.WarmShare > l.HotShare {
		p.add("cache_warm_share", "must be at most cache_hot_share (%g), got %g", l.HotShare, l.WarmShare)
	}
	if s.CacheFingerprintDays < 0 || s.CacheFingerprintDays > MaxCacheFingerprintDays {
		p.add("cache_fingerprint_days", "must be 0 to 90, got %d", s.CacheFingerprintDays)
	}
	if len(s.CacheNotify) > MaxCacheNotify {
		p.add("cache_notify", "at most 8 channels, got %d", len(s.CacheNotify))
	}
	for i, ch := range s.CacheNotify {
		f := fmt.Sprintf("cache_notify[%d]", i)
		if !ValidName(ch) {
			p.add(f, "must be a channel name, got %q", ch)
		} else if slices.Contains(s.CacheNotify[:i], ch) {
			p.add(f, "channel %s is listed twice", ch)
		}
	}
}

// ---- Vendor prompt-cache rules (spec 4.2) ----

const (
	PromptCacheAuto        = "auto"        // every block of a finished prompt is cached
	PromptCacheBreakpoints = "breakpoints" // only at marked positions
	PromptCacheNone        = "none"
	ReadableAtEnd          = "end"
	ReadableAtFirstByte    = "first_byte"
	AffinityPromptCacheKey = "prompt_cache_key" // the body field
	AffinityNone           = "none"
	AffinityHeaderPrefix   = "header:" // "header:<name>" sends the key in that header too
)

// PromptCacheRules is how a vendor's own prompt cache behaves. The seconds are what the vendor
// really keeps, for the simulator; what goes on the wire stays the adapter's.
type PromptCacheRules struct {
	Mode           string `json:"mode"`                       // auto | breakpoints | none
	BlockTokens    int    `json:"block_tokens,omitempty"`     // granularity in auto mode
	MinTokens      int    `json:"min_tokens,omitempty"`       // the shortest prefix cached
	TTLSeconds     int    `json:"ttl_seconds,omitempty"`      // the default lifetime
	LongTTLSeconds int    `json:"long_ttl_seconds,omitempty"` // the longer lifetime priced as cache_write_long; 0: none
	MaxBreakpoints int    `json:"max_breakpoints,omitempty"`  // breakpoint mode
	LookbackBlocks int    `json:"lookback_blocks,omitempty"`  // breakpoint mode
	ReadableAt     string `json:"readable_at,omitempty"`      // end | first_byte; "" means end
	Affinity       string `json:"affinity,omitempty"`         // prompt_cache_key | header:<name> | none; "" means none
	OverflowRPM    int    `json:"overflow_rpm,omitempty"`     // calls a minute per affinity key above which the vendor spreads them; 0: none
}

// Validate checks r as a route vendor's prompt_cache_rules are checked; the error wraps ErrInvalid.
// A nil r is valid: it means the adapter's defaults.
func (r *PromptCacheRules) Validate() error {
	if r == nil {
		return nil
	}
	var p problems
	r.validate(&p, "prompt_cache_rules")
	if len(p) > 0 {
		return Errorf(ErrInvalid, "%s", strings.Join(p, "; "))
	}
	return nil
}

func (r *PromptCacheRules) validate(p *problems, field string) {
	switch r.Mode {
	case PromptCacheAuto, PromptCacheBreakpoints, PromptCacheNone:
	default:
		p.add(field+".mode", "must be auto, breakpoints or none, got %q", r.Mode)
	}
	for _, n := range []struct {
		name  string
		value int
	}{
		{"block_tokens", r.BlockTokens}, {"min_tokens", r.MinTokens}, {"ttl_seconds", r.TTLSeconds},
		{"long_ttl_seconds", r.LongTTLSeconds}, {"max_breakpoints", r.MaxBreakpoints},
		{"lookback_blocks", r.LookbackBlocks}, {"overflow_rpm", r.OverflowRPM},
	} {
		if n.value < 0 {
			p.add(field+"."+n.name, "must be >= 0")
		}
	}
	if r.LongTTLSeconds > 0 && r.LongTTLSeconds < r.TTLSeconds {
		p.add(field+".long_ttl_seconds", "must be 0 or at least ttl_seconds (%d), got %d", r.TTLSeconds, r.LongTTLSeconds)
	}
	switch r.ReadableAt {
	case "", ReadableAtEnd, ReadableAtFirstByte:
	default:
		p.add(field+".readable_at", "must be end or first_byte, got %q", r.ReadableAt)
	}
	switch a := r.Affinity; {
	case a == "", a == AffinityPromptCacheKey, a == AffinityNone:
	case strings.HasPrefix(a, AffinityHeaderPrefix) && len(a) <= len(AffinityHeaderPrefix)+64 &&
		validHeaderName(strings.TrimPrefix(a, AffinityHeaderPrefix)):
		if name := strings.TrimPrefix(a, AffinityHeaderPrefix); reservedAffinityHeader(name) {
			p.add(field+".affinity", "must not send the key in %s, a header that carries a vendor key or that bobr sets itself", name)
		}
	default:
		p.add(field+".affinity", "must be prompt_cache_key, none or header:<name>, got %q", a)
	}
}

// reservedAffinityHeader reports whether an affinity key must not go in the header name: one that
// carries a vendor key (the adapters' defaults), one bobr sets itself (X-Bobr-*), or one the HTTP
// client writes. A vendor's own key_header and headers are not visible here, so the adapter wrapper
// that sends the affinity header (promptcache.AffinityHeaders) never uses the header that carries the
// vendor key, and replaces any other header of that name the target already sets.
func reservedAffinityHeader(name string) bool {
	switch name = strings.ToLower(name); name {
	case "authorization", "x-api-key", "api-key", "host", "content-length":
		return true
	}
	return strings.HasPrefix(name, "x-bobr-")
}

// DefaultPromptCacheRules returns a new copy of the rules of an adapter's vendors: "anthropic" and
// "openai" as below, {Mode: "none"} for any other adapter.
func DefaultPromptCacheRules(adapter string) *PromptCacheRules {
	switch adapter {
	case "anthropic":
		return &PromptCacheRules{Mode: PromptCacheBreakpoints, MinTokens: 1024, TTLSeconds: 300, LongTTLSeconds: 3600,
			MaxBreakpoints: 4, LookbackBlocks: 20, ReadableAt: ReadableAtFirstByte, Affinity: AffinityNone}
	case "openai":
		return &PromptCacheRules{Mode: PromptCacheAuto, BlockTokens: 128, MinTokens: 1024, TTLSeconds: 300,
			ReadableAt: ReadableAtEnd, Affinity: AffinityPromptCacheKey, OverflowRPM: 15}
	}
	return &PromptCacheRules{Mode: PromptCacheNone}
}

// CacheRules is rv's rules, else DefaultPromptCacheRules(adapter), as a value.
func (rv RouteVendor) CacheRules(adapter string) PromptCacheRules {
	if rv.PromptCacheRules != nil {
		return *rv.PromptCacheRules
	}
	return *DefaultPromptCacheRules(adapter)
}

// ---- Fingerprints (spec 4.1) ----

// ComponentHashes are the five keyed hashes of a request's parts (spec 3.3): each the first 8 bytes
// of an HMAC-SHA256 keyed like the response cache key. They hold no text.
type ComponentHashes struct {
	System     uint64 `json:"system"`
	Messages   uint64 `json:"messages"`
	Parameters uint64 `json:"parameters"`
	Extra      uint64 `json:"extra"`
	Model      uint64 `json:"model"`
}

// componentHashesLen is the length of ComponentHashes.Bytes.
const componentHashesLen = 40

// Bytes is h as 40 bytes, big-endian, in field order: the parts and key_parts columns.
func (h ComponentHashes) Bytes() []byte {
	b := make([]byte, 0, componentHashesLen)
	for _, v := range h.values() {
		b = binary.BigEndian.AppendUint64(b, v)
	}
	return b
}

// ParseComponentHashes reads the form Bytes writes; any other length is ErrInvalid.
func ParseComponentHashes(b []byte) (ComponentHashes, error) {
	if len(b) != componentHashesLen {
		return ComponentHashes{}, Errorf(ErrInvalid, "component hashes must be %d bytes, got %d", componentHashesLen, len(b))
	}
	u := func(i int) uint64 { return binary.BigEndian.Uint64(b[i*8:]) }
	return ComponentHashes{System: u(0), Messages: u(1), Parameters: u(2), Extra: u(3), Model: u(4)}, nil
}

// Differs names the components that differ, in field order: "system", "messages", "parameters", "extra", "model".
func (h ComponentHashes) Differs(o ComponentHashes) []string {
	names := [5]string{"system", "messages", "parameters", "extra", "model"}
	a, b := h.values(), o.values()
	out := []string{}
	for i := range names {
		if a[i] != b[i] {
			out = append(out, names[i])
		}
	}
	return out
}

// values is h's fields in field order.
func (h ComponentHashes) values() [5]uint64 {
	return [5]uint64{h.System, h.Messages, h.Parameters, h.Extra, h.Model}
}

// Mark is one point of a prompt's running keyed hash.
type Mark struct {
	Offset  int    `json:"offset"`             // bytes of the serialization up to here
	Hash    uint64 `json:"hash"`               // the first 8 bytes of the running HMAC at Offset
	PartEnd bool   `json:"part_end,omitempty"` // the mark ends a part
}

// markLen is the length of one mark in MarksBytes.
const markLen = 13

// MarksBytes is m as 13 bytes per mark, big-endian: the offset as a uint32, the hash as a uint64,
// then 1 when the mark ends a part and 0 when not. It is the marks column of call_prefixes. An offset
// must be 0 to 4294967295; a prompt is far shorter.
func MarksBytes(m []Mark) []byte {
	b := make([]byte, 0, markLen*len(m))
	for _, k := range m {
		b = binary.BigEndian.AppendUint32(b, uint32(k.Offset))
		b = binary.BigEndian.AppendUint64(b, k.Hash)
		if k.PartEnd {
			b = append(b, 1)
		} else {
			b = append(b, 0)
		}
	}
	return b
}

// ParseMarks reads the form MarksBytes writes. A length that is not a multiple of 13, or a last byte
// of a mark other than 0 or 1, is ErrInvalid.
func ParseMarks(b []byte) ([]Mark, error) {
	if len(b)%markLen != 0 {
		return nil, Errorf(ErrInvalid, "marks must be a multiple of %d bytes, got %d", markLen, len(b))
	}
	m := make([]Mark, 0, len(b)/markLen)
	for i := 0; i < len(b); i += markLen {
		end := b[i+12]
		if end > 1 {
			return nil, Errorf(ErrInvalid, "mark %d: the part end byte must be 0 or 1, got %d", i/markLen, end)
		}
		m = append(m, Mark{Offset: int(binary.BigEndian.Uint32(b[i:])), Hash: binary.BigEndian.Uint64(b[i+4:]), PartEnd: end == 1})
	}
	return m, nil
}

// Breakpoint is one cache hint a call sent: the mark it ends at and its lifetime class.
type Breakpoint struct {
	Mark int    `json:"mark"` // index into Fingerprint.Marks
	TTL  string `json:"ttl"`  // CacheTTLShort | CacheTTLLong
}

// Fingerprint is the shape of one chat call's prompt, never its text: one row of call_prefixes.
type Fingerprint struct {
	CallID      string          `json:"call_id"`
	Project     string          `json:"project"`
	Operation   string          `json:"operation"`
	Variant     string          `json:"variant"`
	StartedAt   time.Time       `json:"started_at"`
	PromptBytes int             `json:"prompt_bytes"`
	Signature   uint64          `json:"signature"` // the static prefix's identity: the mark at the end of the system parts
	Affinity    uint64          `json:"affinity"`  // keyed hash of the affinity key sent; 0 when none
	Breakpoints []Breakpoint    `json:"breakpoints"`
	Parts       ComponentHashes `json:"parts"`
	Marks       []Mark          `json:"marks"`
}

// PrefixCall is a fingerprint with what the ledger holds of the call's last attempt: one call of the simulator's input.
type PrefixCall struct {
	Fingerprint
	AttemptAt   time.Time `json:"attempt_at"` // the attempt's started_at
	Vendor      string    `json:"vendor"`
	VendorModel string    `json:"vendor_model"`
	Lane        string    `json:"lane"`
	Status      string    `json:"status"`
	LatencyMS   int64     `json:"latency_ms"`
	TTFTMS      int64     `json:"ttft_ms"`
	Usage       Usage     `json:"usage"`
	CachePlanID int64     `json:"cache_plan_id"`
	Tenant      string    `json:"tenant,omitempty"`
	Entity      string    `json:"entity,omitempty"`
	SessionID   string    `json:"session_id,omitempty"`
}

// PrefixQuery selects fingerprinted calls of one operation.
type PrefixQuery struct {
	Project, Operation string
	Variant, Vendor    string    // "" means all
	Since, Until       time.Time // started_at in [Since, Until)
	Limit              int       // the newest Limit calls when more match; 0 means 50000
}

// PromptTokenRatio is what the ledger reported against the bytes fingerprinted, for one operation and model.
type PromptTokenRatio struct {
	Operation, Model          string
	PromptBytes, PromptTokens int64
}

// ---- Response cache entries ----

// CacheEntry is one row of response_cache, its answer still sealed.
type CacheEntry struct {
	Key          []byte
	BaseKey      []byte // the key without its bucket slot; equal to Key when the operation has no buckets
	Project      string
	Scope        string // CacheScopeOfTenant(tenant), or CacheSharedScope
	Operation    string
	Variant      string
	Parts        ComponentHashes
	Answer       []byte // sealed
	SizeBytes    int
	SourceCallID string
	SourceTenant string // the tenant of the call that wrote it, "" for none: a tenant purge finds its project-scope entries by it
	Vendor       string
	VendorModel  string
	CostUSD      float64
	Tokens       int64
	LatencyMS    int64
	CreatedAt    time.Time
	ExpiresAt    time.Time
	Hits         int64
	LastHitAt    *time.Time
	Sensitive    bool // not a column: PutCacheEntries refuses an entry that has it
}

// CacheHitCount is the hits one process counted for an entry since its last write. (The contract named it
// CacheHit, which is already the CacheStatus constant "hit".)
type CacheHitCount struct {
	Key       []byte
	Hits      int64
	LastHitAt time.Time
}

// CachePurgeFilter selects what a purge deletes: exactly one of the three.
type CachePurgeFilter struct {
	Operation string `json:"operation,omitempty"`
	Tenant    string `json:"tenant,omitempty"`
	All       bool   `json:"all,omitempty"`
}

// CacheEntryStat is a project's entries and bytes for one operation.
type CacheEntryStat struct {
	Operation      string
	Entries, Bytes int64
}

// CacheCallStat is the ledger's count of one operation's calls with one cache status and reason.
type CacheCallStat struct {
	Operation, Status, Reason string
	Calls                     int64
	SavedUSD                  float64 // the sum of saved_usd
	SavedMS                   int64   // the source attempts' latency minus the hits' own, summed over hits
}

// ---- Plans (spec 4.6) ----

// CachePlan is what bobr does to an operation variant's calls for the vendor's cache.
type CachePlan struct {
	TTL           string   `json:"ttl,omitempty"`         // CacheTTLShort | CacheTTLLong; "" means short
	Breakpoints   []string `json:"breakpoints,omitempty"` // up to 4: "tools", "system", "message:N" (N from the start, or from the end when negative)
	Affinity      string   `json:"affinity,omitempty"`    // "none" | "signature" | "tenant" | "entity" | "session"; "" means none
	AffinitySplit int      `json:"affinity_split"`        // 1 (or 0) means no split; k sub-keys otherwise
	WarmFirst     bool     `json:"warm_first,omitempty"`  // shown, never chosen: on when the operation sets hold_ms
}

// The bounds of a CachePlan.
const (
	maxPlanBreakpoints   = 4
	maxPlanMessageIndex  = 1000
	maxPlanAffinitySplit = 64
)

// Validate checks p's values; the error wraps ErrInvalid and names the lever.
func (p CachePlan) Validate() error {
	var msgs []string
	bad := func(format string, args ...any) { msgs = append(msgs, fmt.Sprintf(format, args...)) }
	switch p.TTL {
	case "", CacheTTLShort, CacheTTLLong:
	default:
		bad("plan: ttl must be short or long, got %q", p.TTL)
	}
	if len(p.Breakpoints) > maxPlanBreakpoints {
		bad("plan: at most 4 breakpoints, got %d", len(p.Breakpoints))
	}
	for i, b := range p.Breakpoints {
		if !validPlanBreakpoint(b) {
			bad("plan: breakpoint %q must be tools, system or message:N", b)
		} else if slices.Contains(p.Breakpoints[:i], b) {
			bad("plan: breakpoint %s is listed twice", b)
		}
	}
	switch p.Affinity {
	case "", "none", "signature", "tenant", "entity", "session":
	default:
		bad("plan: affinity must be none, signature, tenant, entity or session, got %q", p.Affinity)
	}
	if p.AffinitySplit < 0 || p.AffinitySplit > maxPlanAffinitySplit {
		bad("plan: affinity_split must be 0 to 64, got %d", p.AffinitySplit)
	}
	if len(msgs) > 0 {
		return Errorf(ErrInvalid, "%s", strings.Join(msgs, "; "))
	}
	return nil
}

// validPlanBreakpoint reports whether b is "tools", "system" or "message:N", N a non-zero whole number
// from -1000 to 1000 written plainly (no sign but "-", no leading zero), so each position has one spelling.
func validPlanBreakpoint(b string) bool {
	if b == "tools" || b == "system" {
		return true
	}
	s, ok := strings.CutPrefix(b, "message:")
	if !ok {
		return false
	}
	n, err := strconv.Atoi(s)
	return err == nil && n != 0 && n >= -maxPlanMessageIndex && n <= maxPlanMessageIndex && strconv.Itoa(n) == s
}

// CacheLeverResult is one row of the levers table a plan was chosen from.
type CacheLeverResult struct {
	Lever     string  `json:"lever"` // ttl | breakpoints | affinity | affinity_split | warm_first
	Value     string  `json:"value"`
	ReadShare float64 `json:"read_share"`
	USDDay    float64 `json:"usd_day"` // simulated input cost a day
}

// CachePlanRecord is one row of cache_plans.
type CachePlanRecord struct {
	ID                int64              `json:"id"`
	Project           string             `json:"project"`
	Operation         string             `json:"operation"`
	Variant           string             `json:"variant"`
	Plan              CachePlan          `json:"plan"`
	ExpectedReadShare float64            `json:"expected_read_share"`
	SavingUSDDay      float64            `json:"saving_usd_day"`
	Levers            []CacheLeverResult `json:"levers"`
	Reason            string             `json:"reason"`
	Active            bool               `json:"active"`
	CreatedAt         time.Time          `json:"created_at"`
	EndedAt           *time.Time         `json:"ended_at,omitempty"`
	EndReason         string             `json:"end_reason,omitempty"` // replaced | reverted | off | no_model
}

// ---- Predictions, tiers, calibrations (spec 4.4, 4.5, 4.9) ----

// CacheTier grades how well an operation's prompts hit the vendor's cache.
type CacheTier string

const (
	TierHot     CacheTier = "hot"
	TierWarm    CacheTier = "warm"
	TierCold    CacheTier = "cold"
	TierNone    CacheTier = "none"    // its vendors have no prompt cache, or its prompts are under the minimum
	TierUnknown CacheTier = "unknown" // under 50 calls in 7 days
)

// CachePrediction is one row of cache_predictions. A nil share is not written yet.
type CachePrediction struct {
	Project        string    `json:"project"`
	Operation      string    `json:"operation"`
	Variant        string    `json:"variant"`
	Vendor         string    `json:"vendor"`
	VendorModel    string    `json:"vendor_model"`
	Day            time.Time `json:"day"` // UTC midnight
	Calls          int64     `json:"calls"`
	PredictedRead  *float64  `json:"predicted_read"`
	PredictedWrite *float64  `json:"predicted_write"`
	ModeledRead    *float64  `json:"modeled_read"`
	AchievedRead   *float64  `json:"achieved_read"`
	AchievedWrite  *float64  `json:"achieved_write"`
	Tier           CacheTier `json:"tier"`
	PlanID         int64     `json:"plan_id"`
	CalibrationID  int64     `json:"calibration_id"`
	ComputedAt     time.Time `json:"computed_at"`
}

// CachePredictionQuery selects prediction rows, or the ledger's daily sums, of a project.
// ListCachePredictions reads the rows whose day is in [Since, Until). DailyCacheUsage sums the attempts
// whose started_at is in [Since, Until), so a window may start or end inside a day, and groups them by
// UTC day.
type CachePredictionQuery struct {
	Project, Operation, Variant string // Operation and Variant "" mean all
	Since, Until                time.Time
}

// DailyCacheUsage is the ledger's prompt tokens of the successful attempts of one operation, variant,
// vendor, vendor model, lane and plan (the calls' cache_plan_id; 0 for none) on one UTC day.
type DailyCacheUsage struct {
	Operation, Variant, Vendor, VendorModel, Lane string
	PlanID                                        int64
	Day                                           time.Time
	Calls                                         int64
	InputTokens, CacheReadTokens                  int64
	CacheWriteTokens, CacheWriteLongTokens        int64
}

// CacheCalibration is one row of cache_calibrations: a vendor model's fitted cache.
type CacheCalibration struct {
	ID          int64     `json:"id"`
	Project     string    `json:"project"`
	Vendor      string    `json:"vendor"`
	VendorModel string    `json:"vendor_model"`
	Replicas    int       `json:"replicas"`
	Stickiness  float64   `json:"stickiness"`
	Error       float64   `json:"error"`
	Calls       int64     `json:"calls"`
	WindowStart time.Time `json:"window_start"`
	WindowEnd   time.Time `json:"window_end"`
	ComputedAt  time.Time `json:"computed_at"`
}

// LanePrediction is one lane's predicted share of a run (spec 4.9).
type LanePrediction struct {
	Lane         string   `json:"lane"` // LaneSync | LaneFlex | LaneBatch
	Calls        int      `json:"calls"`
	ReadShare    float64  `json:"read_share"`
	WriteShare   float64  `json:"write_share"`
	PromptTokens int64    `json:"prompt_tokens"`
	ReadTokens   int64    `json:"read_tokens"`
	WriteTokens  int64    `json:"write_tokens"`
	InputCostUSD *float64 `json:"input_cost_usd"` // nil when the price table has no price for this lane
	Estimate     bool     `json:"estimate"`       // the batch factor is the 0.5 default
}

// ---- Alerts (spec 4.11) ----

// CacheAlertType is the kind of a cache alert.
type CacheAlertType string

const (
	AlertBelowPrediction CacheAlertType = "cache.below_prediction"
	AlertTierChanged     CacheAlertType = "cache.tier_changed"
	AlertPlanChanged     CacheAlertType = "cache.plan_changed"
	AlertPlanReverted    CacheAlertType = "cache.plan_reverted"
)

// CacheAlert is one row of cache_alerts: at most one per project, type, operation, variant, vendor and day.
type CacheAlert struct {
	ID        int64                         `json:"id"`
	Project   string                        `json:"project"`
	Type      CacheAlertType                `json:"type"`
	Operation string                        `json:"operation"`
	Variant   string                        `json:"variant"`
	Vendor    string                        `json:"vendor"` // "" for an event that is not per vendor, such as cache.tier_changed
	Day       time.Time                     `json:"day"`
	Body      json.RawMessage               `json:"body"` // the notification's Data: never text, keys or headers
	CreatedAt time.Time                     `json:"created_at"`
	Delivered map[string]CacheAlertDelivery `json:"delivered"`
}

// CacheAlertDelivery is what one channel answered.
type CacheAlertDelivery struct {
	State string    `json:"state"` // sent | not_found | failed
	Error string    `json:"error,omitempty"`
	At    time.Time `json:"at"`
}

// ---- Explain (spec 4.10) ----

// CacheMissCause says why a call read less of the vendor's prompt cache than it could have.
type CacheMissCause string

const (
	CauseFirstCall     CacheMissCause = "first_call"
	CauseExpired       CacheMissCause = "expired"
	CauseInFlight      CacheMissCause = "in_flight"
	CauseOtherVendor   CacheMissCause = "other_vendor"
	CauseOtherReplica  CacheMissCause = "other_replica"
	CauseBelowMinimum  CacheMissCause = "below_minimum"
	CausePrefixChanged CacheMissCause = "prefix_changed"
	CauseNoCache       CacheMissCause = "no_cache"
	CauseHit           CacheMissCause = "hit"
)

// CacheExplanation is one call's cache outcome, with positions and counts, never text.
type CacheExplanation struct {
	CallID        string                   `json:"call_id"`
	ResponseCache ResponseCacheExplanation `json:"response_cache"`
	PromptCache   *PromptCacheExplanation  `json:"prompt_cache,omitempty"` // nil when the call has no fingerprint
}

// ResponseCacheExplanation is what bobr's own response cache did for a call.
type ResponseCacheExplanation struct {
	Status  CacheStatus        `json:"status"`
	Reason  string             `json:"reason,omitempty"`
	Nearest *CacheNearestEntry `json:"nearest,omitempty"` // on a miss
}

// CacheNearestEntry is the stored entry nearest a missed call in its scope, operation and variant.
type CacheNearestEntry struct {
	SourceCallID string    `json:"source_call_id"`
	StoredAt     time.Time `json:"stored_at"`
	Differs      []string  `json:"differs"` // ComponentHashes.Differs
}

// PromptCacheExplanation is what the vendor's prompt cache read for a call, against what the model says it could.
type PromptCacheExplanation struct {
	Vendor          string         `json:"vendor"`
	ReadTokens      int64          `json:"read_tokens"`
	ModeledTokens   int64          `json:"modeled_tokens"`
	PreviousCallID  string         `json:"previous_call_id,omitempty"` // the previous ok call sharing the longest prefix, preferring one this call could have read
	SharedTokens    int64          `json:"shared_tokens"`
	FirstDifference int            `json:"first_difference"` // byte offset where the prompts part ways; -1 when none
	Cause           CacheMissCause `json:"cause"`
}

// ---- Service inputs and outputs ----

// CacheStatsInput selects the window of GET /admin/v1/cache/stats.
type CacheStatsInput struct {
	Project, Operation string // Operation "" means every operation
	Since, Until       time.Time
}

// CacheStats is the response cache's numbers per operation over a window.
type CacheStats struct {
	Since      time.Time             `json:"since"`
	Until      time.Time             `json:"until"`
	Operations []CacheOperationStats `json:"operations"`
}

// CacheOperationStats is one operation's response cache numbers.
type CacheOperationStats struct {
	Operation     string           `json:"operation"`
	Calls         int64            `json:"calls"`
	Statuses      map[string]int64 `json:"statuses"` // per cache status: off, hit, miss, partial, bypass, refresh
	HitRate       float64          `json:"hit_rate"` // hits / (hits + misses + refreshes); 0 when none
	BypassReasons map[string]int64 `json:"bypass_reasons"`
	SavedUSD      float64          `json:"saved_usd"`
	SavedMS       int64            `json:"saved_ms"`
	Entries       int64            `json:"entries"`
	Bytes         int64            `json:"bytes"`
}

// CachePurgeInput is one purge of the response cache.
type CachePurgeInput struct {
	Project string
	Filter  CachePurgeFilter
	DryRun  bool
	Audit   Audit
}

// CachePurgeResult is what a purge deleted, or on a dry run would delete.
type CachePurgeResult struct {
	Deleted  int64 `json:"deleted"`
	ChangeID int64 `json:"change_id"` // 0 on a dry run
}

// CacheReportInput selects the window of the prediction report.
type CacheReportInput struct {
	Project, Operation string
	Since, Until       time.Time
}

// CacheReport is the prediction report.
type CacheReport struct {
	Rows []CacheReportRow `json:"rows"`
}

// CacheReportRow sums one operation, variant and vendor over the window.
type CacheReportRow struct {
	Operation      string     `json:"operation"`
	Variant        string     `json:"variant"`
	Vendor         string     `json:"vendor"`
	VendorModel    string     `json:"vendor_model"`
	Calls          int64      `json:"calls"`
	PredictedRead  *float64   `json:"predicted_read"`
	PredictedWrite *float64   `json:"predicted_write"`
	ModeledRead    *float64   `json:"modeled_read"`
	AchievedRead   *float64   `json:"achieved_read"`
	AchievedWrite  *float64   `json:"achieved_write"`
	Tier           CacheTier  `json:"tier"`
	Error30d       *float64   `json:"error_30d"`
	PlanID         int64      `json:"plan_id"`
	CalibrationID  int64      `json:"calibration_id"`
	ComputedAt     *time.Time `json:"computed_at"`
}

// CacheRefreshInput is the window a refresh recomputes.
type CacheRefreshInput struct {
	Project, Operation string
	Since, Until       time.Time
}

// CacheRefreshResult is what a refresh wrote.
type CacheRefreshResult struct {
	Rows   int `json:"rows"`   // prediction rows written
	Alerts int `json:"alerts"` // alerts claimed
}

// CacheAlertsInput selects alert events.
type CacheAlertsInput struct {
	Project, Operation string
	Since              time.Time
	Limit              int // 0 means 100
}

// CacheCalibrateInput is one calibration request.
type CacheCalibrateInput struct {
	Project, Vendor string
	Since, Until    time.Time
	DryRun          bool
}

// CacheSimulateInput is one simulation request: plans replayed on a window of recorded calls.
type CacheSimulateInput struct {
	Project, Operation, Variant string
	Since, Until                time.Time
	Plans                       []CachePlan
}

// CacheSimulateResult is the baseline and each plan's simulated run.
type CacheSimulateResult struct {
	Calls    int64               `json:"calls"`
	Baseline CacheSimulatedRun   `json:"baseline"`
	Plans    []CacheSimulatedRun `json:"plans"`
}

// CacheSimulatedRun is one simulated run of the window.
type CacheSimulatedRun struct {
	Plan            *CachePlan `json:"plan,omitempty"` // nil for the baseline
	ReadShare       float64    `json:"read_share"`
	WriteShare      float64    `json:"write_share"`
	InputCostUSDDay float64    `json:"input_cost_usd_day"`
	AddedWaitMS     int64      `json:"added_wait_ms"`
}

// CachePredictInput is one run to predict, per lane.
type CachePredictInput struct {
	Project, Operation, Variant string
	Requests                    []*Request
	Lanes                       []string // LaneSync, LaneFlex, LaneBatch
}

// ---- Store interfaces: one per table, all embedded in CacheStore ----

// ResponseCacheStore is the response_cache table. Every read pins project and scope as well as the key.
type ResponseCacheStore interface {
	// GetCacheEntry reads one entry; ErrNotFound when there is none.                        (task 02)
	GetCacheEntry(ctx context.Context, project, scope string, key []byte) (*CacheEntry, error)
	// PutCacheEntries inserts or replaces entries by key, in one transaction. An entry with
	// Sensitive set is left out, and the error then wraps ErrInvalid and says how many.     (task 02)
	// An entry whose operation the store holds as sensitive now, or that a purge made after
	// it was filled selects, is left out with no error.
	PutCacheEntries(ctx context.Context, entries []CacheEntry) error
	// DeleteCacheEntry deletes one entry (one that failed to open). With createdAt set, it deletes
	// the entry only while it is the row created then, so an answer written over that row since
	// stays; a zero createdAt deletes whatever entry is under key.                           (task 02)
	DeleteCacheEntry(ctx context.Context, project string, key []byte, createdAt time.Time) error
	// AddCacheHits adds hit counts and moves last_hit_at forward; a missing key is skipped.  (task 02)
	AddCacheHits(ctx context.Context, hits []CacheHitCount) error

	// PurgeCacheEntries deletes the project's entries the filter selects, or with dryRun counts
	// them, and when it deletes it writes one change row of kind cache in the same transaction.
	// A tenant filter selects the tenant's entries and the project-scope entries whose source call
	// was that tenant's, so none of the tenant's text is left.                               (task 04)
	PurgeCacheEntries(ctx context.Context, project string, f CachePurgeFilter, dryRun bool, a Audit) (deleted int64, change *Change, err error)
	// DeleteExpiredCacheEntries deletes every entry whose expires_at is before now.          (task 04)
	DeleteExpiredCacheEntries(ctx context.Context, now time.Time) (int64, error)
	// CacheBytesByProject sums size_bytes per project.                                      (task 04)
	CacheBytesByProject(ctx context.Context) (map[string]int64, error)
	// EvictCacheEntries deletes a project's least recently used entries until it holds at most target bytes. (task 04)
	EvictCacheEntries(ctx context.Context, project string, target int64) (int64, error)
	// CacheEntryStats sums entries and bytes per operation ("" means every operation).       (task 04)
	CacheEntryStats(ctx context.Context, project, operation string) ([]CacheEntryStat, error)
	// CacheCallStats counts the ledger's calls by operation, cache status and reason.        (task 04)
	CacheCallStats(ctx context.Context, project, operation string, since, until time.Time) ([]CacheCallStat, error)

	// ListCacheSlots reads the entries under one base key, without their answers, and the rows
	// under it that do not decode, as listed: each with its key and created_at, without its
	// component hashes.                                                                      (task 05)
	ListCacheSlots(ctx context.Context, project, scope string, baseKey []byte) (slots, broken []CacheEntry, err error)

	// NearestCacheEntries reads up to limit entries of one scope, operation and variant,
	// newest first, without their answers.                                                  (task 19)
	NearestCacheEntries(ctx context.Context, project, scope, operation, variant string, limit int) ([]CacheEntry, error)
}

// PrefixStore is the call_prefixes table.
type PrefixStore interface {
	// PutFingerprints inserts fingerprints; a call id already stored is skipped.             (task 07)
	PutFingerprints(ctx context.Context, fps []Fingerprint) error
	// PrefixCalls reads fingerprinted calls joined to their last attempt, oldest first.     (task 07)
	PrefixCalls(ctx context.Context, q PrefixQuery) ([]PrefixCall, error)
	// DeleteFingerprintsBefore deletes a project's fingerprints started before t.            (task 07)
	DeleteFingerprintsBefore(ctx context.Context, project string, before time.Time) (int64, error)
	// PromptTokenRatios sums prompt bytes and the prompt tokens vendors reported since t.    (task 07)
	PromptTokenRatios(ctx context.Context, project string, since time.Time) ([]PromptTokenRatio, error)

	// GetFingerprint reads one call's fingerprint joined to its last attempt; ErrNotFound when none. (task 19)
	GetFingerprint(ctx context.Context, project, callID string) (*PrefixCall, error)
	// PreviousPrefixCalls reads up to limit calls of one operation started before t whose last attempt is ok,
	// newest first. (task 19)
	PreviousPrefixCalls(ctx context.Context, project, operation string, before time.Time, limit int) ([]PrefixCall, error)
}

// PredictionStore is the cache_predictions table, and the ledger's daily sums it is scored on.
type PredictionStore interface {
	// PutCachePredictions upserts rows on (project, operation, variant, vendor, vendor_model, day,
	// plan_id), keeping a share already written when the new row's is nil.                 (task 16)
	PutCachePredictions(ctx context.Context, rows []CachePrediction) error
	// ListCachePredictions reads rows, oldest day first.                                    (task 16)
	ListCachePredictions(ctx context.Context, q CachePredictionQuery) ([]CachePrediction, error)
	// DailyCacheUsage sums the ledger's successful attempts per operation, variant, vendor, vendor model, lane, plan and UTC day. (task 16)
	DailyCacheUsage(ctx context.Context, q CachePredictionQuery) ([]DailyCacheUsage, error)
}

// CacheCalibrationStore is the cache_calibrations table.
type CacheCalibrationStore interface {
	// PutCacheCalibration inserts a fit and returns its id.                                (task 17)
	PutCacheCalibration(ctx context.Context, c CacheCalibration) (int64, error)
	// ListCacheCalibrations reads the newest fit per vendor and vendor model of a project. (task 17)
	ListCacheCalibrations(ctx context.Context, project string) ([]CacheCalibration, error)
}

// PlanStore is the cache_plans table.
type PlanStore interface {
	// ActiveCachePlans reads every active plan of every project.                            (task 12)
	ActiveCachePlans(ctx context.Context) ([]CachePlanRecord, error)

	// CachePlanHistory reads a variant's plans, newest first ("" variant: every variant).   (task 21)
	CachePlanHistory(ctx context.Context, project, operation, variant string, limit int) ([]CachePlanRecord, error)
	// ActivateCachePlan ends the variant's active plan with endReason and inserts rec as the
	// active one, in one transaction, and returns the new id.                              (task 21)
	ActivateCachePlan(ctx context.Context, rec CachePlanRecord, endReason string) (int64, error)
	// EndCachePlan ends the variant's active plan with reason, at t.                        (task 21)
	EndCachePlan(ctx context.Context, project, operation, variant, reason string, at time.Time) error
}

// CacheAlertStore is the cache_alerts table.
type CacheAlertStore interface {
	// ClaimCacheAlert inserts ev unless its (project, type, operation, variant, vendor, day) exists:
	// ON CONFLICT DO NOTHING RETURNING id. claimed is false when it existed.               (task 22)
	ClaimCacheAlert(ctx context.Context, ev CacheAlert) (id int64, claimed bool, err error)
	// SetCacheAlertDelivered stores what each channel answered.                            (task 22)
	SetCacheAlertDelivered(ctx context.Context, id int64, delivered map[string]CacheAlertDelivery) error
	// ListCacheAlerts reads a project's events, newest first.                              (task 22)
	ListCacheAlerts(ctx context.Context, project, operation string, since time.Time, limit int) ([]CacheAlert, error)
}

// CacheStore is every store method of the cache workstream; core.Store embeds it.
type CacheStore interface {
	ResponseCacheStore
	PrefixStore
	PredictionStore
	CacheCalibrationStore
	PlanStore
	CacheAlertStore
}

// ---- Services: one api.Parts field each, read by the admin routes ----

// CacheAdmin serves the response cache's stats and purge (task 04).
type CacheAdmin interface {
	Stats(ctx context.Context, in CacheStatsInput) (*CacheStats, error)
	Purge(ctx context.Context, in CachePurgeInput) (*CachePurgeResult, error)
}

// CacheReporter serves the prediction report and recomputes a window (task 16).
type CacheReporter interface {
	Report(ctx context.Context, in CacheReportInput) (*CacheReport, error)
	Refresh(ctx context.Context, in CacheRefreshInput) (*CacheRefreshResult, error)
}

// CacheAlerts lists alert events (task 22).
type CacheAlerts interface {
	List(ctx context.Context, in CacheAlertsInput) ([]CacheAlert, error)
}

// CacheCalibrator lists and computes vendor fits (task 17).
type CacheCalibrator interface {
	List(ctx context.Context, project string) ([]CacheCalibration, error)
	Calibrate(ctx context.Context, in CacheCalibrateInput) ([]CacheCalibration, error)
}

// CacheSimulator simulates plans on a window of recorded calls (task 18).
type CacheSimulator interface {
	Simulate(ctx context.Context, in CacheSimulateInput) (*CacheSimulateResult, error)
}

// CachePlans lists and computes plans (task 21).
type CachePlans interface {
	Active(ctx context.Context, project, operation string) ([]CachePlanRecord, error)
	History(ctx context.Context, project, operation, variant string) ([]CachePlanRecord, error)
	Compute(ctx context.Context, project, operation, variant string) ([]CachePlanRecord, error)
}

// CachePredictor predicts one run's share per lane (task 20); the batch workstream reads it.
type CachePredictor interface {
	Predict(ctx context.Context, in CachePredictInput) ([]LanePrediction, error)
}

// CacheExplainer explains one call's cache outcome, with positions and counts, never text (task 19).
type CacheExplainer interface {
	Explain(ctx context.Context, project, callID string) (*CacheExplanation, error)
}
