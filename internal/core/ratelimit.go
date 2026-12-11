// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package core

import (
	"context"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

// rate limits: a rate_limit object caps how many calls a minute one slice of traffic makes, per bucket, and lets a
// call wait a little for room. The call path reads live rate limits from the snapshot (Snapshot.RateLimits), never
// from the database.

// KindRateLimit is the registry kind of a rate limit. Only admin writes it, except the grant rate-limits:<name>,
// which lets a key set its bucket_limits.
const KindRateLimit Kind = "rate_limit"

const (
	MaxRateLimitsPerProject = 100    // live rate_limit objects per project
	MaxRateLimitBucketKeys  = 10000  // keys of one rate limit's bucket_limits
	MaxRateLimitWaitMS      = 120000 // the most wait_ms may be: two minutes
	maxRateLimitNote        = 500    // characters of note
)

// RateLimitMode is what a rate limit does with a full bucket.
type RateLimitMode string

const (
	RateLimitEnforce RateLimitMode = "enforce" // the call waits up to wait_ms, then is refused
	RateLimitObserve RateLimitMode = "observe" // the call goes ahead; the limit only counts and reports
)

// RateLimitNoTenant is what a limit split by tenant does with a call that names no tenant.
type RateLimitNoTenant string

const (
	RateLimitSkip  RateLimitNoTenant = "skip"  // not counted
	RateLimitCount RateLimitNoTenant = "count" // counted in bucket "tenant="
)

// rateLimitDims are the dimensions a rate limit may split by, in the order of error messages.
var rateLimitDims = []BudgetDim{BudgetDimGroup, BudgetDimModel, BudgetDimOperation, BudgetDimTenant}

// RateLimitScope selects calls. Values in a field are OR, fields are AND. An empty field selects all.
type RateLimitScope struct {
	Group     []string `json:"group,omitempty"`
	Operation []string `json:"operation,omitempty"`
	Model     []string `json:"model,omitempty"` // the model the call resolved to
	Tenant    []string `json:"tenant,omitempty"`
}

// RateLimitSpec is the spec of a rate_limit object: requests a minute per bucket, and how long a call may wait.
type RateLimitSpec struct {
	Match        RateLimitScope    `json:"match,omitzero"`
	Exclude      RateLimitScope    `json:"exclude,omitzero"`
	SplitBy      []BudgetDim       `json:"split_by,omitempty"`      // zero or one of group, model, operation, tenant
	RPM          int               `json:"rpm"`                     // requests a minute per bucket; above 0
	BucketLimits map[string]int    `json:"bucket_limits,omitempty"` // the bare split_by value to its own rpm; 0: not limited
	WaitMS       int               `json:"wait_ms,omitempty"`       // how long a call may wait for room; 0 to 120000
	NoTenant     RateLimitNoTenant `json:"no_tenant,omitempty"`     // skip (default) or count; only with split_by [tenant]
	Mode         RateLimitMode     `json:"mode,omitempty"`          // enforce (default) or observe
	Note         string            `json:"note,omitempty"`          // free text
}

// RateLimitCall is what a rate limit matches and buckets a call by.
type RateLimitCall struct{ Group, Operation, Model, Tenant string }

// Defaults returns a copy with mode enforce and no_tenant skip filled.
func (s RateLimitSpec) Defaults() RateLimitSpec {
	if s.Mode == "" {
		s.Mode = RateLimitEnforce
	}
	if s.NoTenant == "" {
		s.NoTenant = RateLimitSkip
	}
	return s
}

func (s *RateLimitSpec) validate(p *problems) {
	if s.RPM <= 0 {
		p.add("rpm", "must be above 0, got %d", s.RPM)
	}
	if len(s.SplitBy) > 1 {
		p.add("split_by", "names at most one dimension, got %d", len(s.SplitBy))
	}
	for _, d := range s.SplitBy {
		if !slices.Contains(rateLimitDims, d) {
			p.add("split_by", "unknown dimension %q; use group, model, operation or tenant", d)
		}
	}
	if len(s.BucketLimits) > 0 {
		if len(s.SplitBy) != 1 {
			p.add("bucket_limits", "needs exactly one split_by dimension, got %d", len(s.SplitBy))
		}
		if len(s.BucketLimits) > MaxRateLimitBucketKeys {
			p.add("bucket_limits", "may hold at most %d keys, got %d", MaxRateLimitBucketKeys, len(s.BucketLimits))
		} else {
			for _, k := range sortedKeys(s.BucketLimits) {
				if k == "" || !ValidBucketValue(k) {
					p.add("bucket_limits", "key %q must be 1 to %d printable characters with no comma", k, MaxBucketValue)
				}
				if s.BucketLimits[k] < 0 {
					p.add("bucket_limits", "the limit of %q must be 0 (not limited) or more", k)
				}
			}
		}
	}
	if s.WaitMS < 0 || s.WaitMS > MaxRateLimitWaitMS {
		p.add("wait_ms", "must be 0 to %d, got %d", MaxRateLimitWaitMS, s.WaitMS)
	}
	switch s.NoTenant {
	case "", RateLimitSkip:
	case RateLimitCount:
		if !slices.Equal(s.SplitBy, []BudgetDim{BudgetDimTenant}) {
			p.add("no_tenant", "needs split_by [tenant]")
		}
	default:
		p.add("no_tenant", "must be skip or count, got %q", s.NoTenant)
	}
	switch s.Mode {
	case "", RateLimitEnforce, RateLimitObserve:
	default:
		p.add("mode", "must be enforce or observe, got %q", s.Mode)
	}
	if utf8.RuneCountInString(s.Note) > maxRateLimitNote {
		p.add("note", "at most %d characters", maxRateLimitNote)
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
}

// fields lists the scope's fields in JSON order.
func (s *RateLimitScope) fields() []scopeField {
	return []scopeField{{"group", s.Group}, {"operation", s.Operation}, {"model", s.Model}, {"tenant", s.Tenant}}
}

// field returns the values of the field with this JSON name.
func (s *RateLimitScope) field(name string) []string {
	for _, f := range s.fields() {
		if f.name == name {
			return f.values
		}
	}
	return nil
}

func (s *RateLimitScope) validate(p *problems, field string) {
	for _, f := range s.fields() {
		name := field + "." + f.name
		for _, v := range f.values {
			switch {
			case f.name == "tenant" && !ValidBucketValue(v):
				p.add(name, "%q must be at most %d printable characters with no comma", v, MaxBucketValue)
			case f.name != "tenant" && !ValidName(v):
				p.add(name, "%q is not a %s name", v, f.name)
			}
		}
	}
}

// selects reports whether the scope selects c: every non-empty field holds c's value.
func (s *RateLimitScope) selects(c RateLimitCall) bool {
	return (len(s.Group) == 0 || slices.Contains(s.Group, c.Group)) &&
		(len(s.Operation) == 0 || slices.Contains(s.Operation, c.Operation)) &&
		(len(s.Model) == 0 || slices.Contains(s.Model, c.Model)) &&
		(len(s.Tenant) == 0 || slices.Contains(s.Tenant, c.Tenant))
}

// excludes reports whether any field of the scope holds c's value. An empty scope excludes nothing.
func (s *RateLimitScope) excludes(c RateLimitCall) bool {
	return slices.Contains(s.Group, c.Group) || slices.Contains(s.Operation, c.Operation) ||
		slices.Contains(s.Model, c.Model) || slices.Contains(s.Tenant, c.Tenant)
}

// Bucket answers the call's bucket ("" with no split_by, else "<dimension>=<value>"), its requests a minute, and
// whether the limit counts the call at all: false when match does not select it, exclude takes it out, it names
// no tenant on a limit split by tenant with no_tenant skip, or its bucket_limits value is 0. Call it on a spec with
// defaults filled, as the snapshot holds it.
func (s RateLimitSpec) Bucket(c RateLimitCall) (bucket string, rpm int, counted bool) {
	if !s.Match.selects(c) || s.Exclude.excludes(c) {
		return "", 0, false
	}
	if len(s.SplitBy) == 0 {
		return "", s.RPM, true
	}
	dim := s.SplitBy[0]
	var value string
	switch dim {
	case BudgetDimGroup:
		value = c.Group
	case BudgetDimModel:
		value = c.Model
	case BudgetDimOperation:
		value = c.Operation
	case BudgetDimTenant:
		value = c.Tenant
		if value == "" && s.NoTenant != RateLimitCount {
			return "", 0, false
		}
	}
	rpm = s.RPM
	if v, ok := s.BucketLimits[value]; ok {
		if v == 0 {
			return "", 0, false
		}
		rpm = v
	}
	return string(dim) + "=" + value, rpm, true
}

// CodeRateLimited is the code of a call a rate limit refused: HTTP 429, error kind limited.
const CodeRateLimited = "rate_limited"

// The actions of a RateLimitMark.
const (
	RateLimitWaited   = "waited"   // the call waited for room, then went ahead
	RateLimitRefused  = "refused"  // the call was refused with 429 rate_limited
	RateLimitObserved = "observed" // an observe limit was full; the call went ahead
)

// RateLimitMark says how a rate limit acted on a call: the X-Bobr-Rate-Limit header.
type RateLimitMark struct {
	Action string // RateLimitWaited, RateLimitRefused or RateLimitObserved
	Name   string // the rate limit
	Bucket string // "tenant=acme"; "" for a limit with no split_by
	RPM    int    // the bucket's requests a minute
}

// RateLimitInput is one call as the rate limiter sees it.
type RateLimitInput struct {
	Project string
	Snap    *Snapshot // the snapshot the call resolved on; its RateLimits are the limits in force
	Call    RateLimitCall
}

// RateLimitTake is the rate limiter's answer for one call.
type RateLimitTake struct {
	Waited time.Duration  // how long the call waited for room; 0 for none
	Mark   *RateLimitMark // nil when no limit waited, refused or would have acted
	Err    error          // a *Refusal (429 rate_limited) or a canceled *VendorError; nil to go ahead
}

// RateLimiter takes one request from each rate limit that counts a call, after the response cache and before the
// cache plan. It never reads the database and waits at most until ctx ends.
type RateLimiter interface {
	Take(ctx context.Context, in RateLimitInput) RateLimitTake
}

// FormatRateLimitHeader is the X-Bobr-Rate-Limit value for m, an RFC 8941 dictionary, for example
// name="per-tenant", bucket="tenant=acme", rpm=60, action=waited. bucket is left out when empty. A nil m is "".
func FormatRateLimitHeader(m *RateLimitMark) string {
	if m == nil {
		return ""
	}
	var b strings.Builder
	b.WriteString("name=" + sfString(m.Name))
	if m.Bucket != "" {
		b.WriteString(", bucket=" + sfString(m.Bucket))
	}
	b.WriteString(", rpm=" + strconv.Itoa(m.RPM))
	action := sfString(m.Action)
	if sfToken(m.Action) {
		action = m.Action
	}
	b.WriteString(", action=" + action)
	return b.String()
}
