// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package promptcache

import (
	"context"
	"encoding/binary"
	"encoding/hex"
	"hash"
	"slices"
	"strconv"
	"strings"

	"github.com/Ken-Technology/bobr/internal/core"
)

// The cache hint lifetimes a plan sets, in seconds. The Anthropic adapter sends "5m" up to 300 seconds
// and "1h" above.
const (
	applyShortSeconds = 300
	applyLongSeconds  = 3600
)

// applyMACDomain starts every keyed hash of the apply step, so its keys never equal another part's hashes.
const applyMACDomain = "bobr-plan-v1\x00"

// PlanApplier applies a plan to a call: breakpoints, then the affinity key.
type PlanApplier struct {
	newMAC func() hash.Hash
}

var _ Applier = (*PlanApplier)(nil)

// NewApplier builds the apply step. newMAC gives a keyed hash for the tenant, entity, session and split
// keys (the cache keyer's NewMAC).
func NewApplier(newMAC func() hash.Hash) *PlanApplier { return &PlanApplier{newMAC: newMAC} }

// Apply sets the plan's cache hints and affinity key on req and returns the plan's id when it changed
// req, else 0. It applies nothing to a call whose operation turned plans off, to a sensitive call or to a
// zero-retention call. It adds no hint when the caller sent one, and no key when the caller sent one. It
// copies every slice it changes, because req shares its slices with the caller. It never sets h.
func (a *PlanApplier) Apply(_ context.Context, in core.PlanInput, plan *core.CachePlanRecord, fp *core.Fingerprint, req *core.Request, h *core.RouteHints) int64 {
	if plan == nil || req == nil || in.Resolved == nil || !in.Resolved.Settings.Cache.PlanOn() ||
		in.Resolved.Sensitive || (in.Resolved.Privacy != nil && in.Resolved.Privacy.ZDR) {
		return 0
	}
	changed := false
	if len(plan.Plan.Breakpoints) > 0 && !applyHasHint(req) {
		changed = applyBreakpoints(req, plan.Plan)
	}
	if req.PromptCacheKey == "" {
		sessionID := ""
		if h != nil {
			sessionID = h.SessionID
		}
		if key := AffinityKey(a.newMAC, plan.Plan, in, fp, sessionID); key != "" {
			req.PromptCacheKey = key
			changed = true
		}
	}
	if !changed {
		return 0
	}
	return plan.ID
}

// applyHasHint reports whether the caller marked any tool, system part or message part, or, in Anthropic's
// format, turned on automatic caching with a top-level cache_control (kept in Extra; the adapter sends it as is).
func applyHasHint(req *core.Request) bool {
	if _, top := req.Extra["cache_control"]; top && req.Format == "anthropic" {
		return true
	}
	for _, t := range req.Tools {
		if t.Cache != nil {
			return true
		}
	}
	for _, p := range req.System {
		if p.Cache != nil {
			return true
		}
	}
	for _, m := range req.Messages {
		for _, p := range m.Content {
			if p.Cache != nil {
				return true
			}
		}
	}
	return false
}

// applyBreakpoints puts a hint at each of the plan's positions that exists in req, cloning each slice
// before its first change, and reports whether it put any.
func applyBreakpoints(req *core.Request, plan core.CachePlan) bool {
	ttl := applyShortSeconds
	if plan.TTL == core.CacheTTLLong {
		ttl = applyLongSeconds
	}
	var toolsCopied, systemCopied, messagesCopied bool
	contentCopied := map[int]bool{}
	changed := false
	for _, pos := range plan.Breakpoints {
		switch {
		case pos == "tools":
			if len(req.Tools) == 0 {
				continue
			}
			if !toolsCopied {
				req.Tools, toolsCopied = slices.Clone(req.Tools), true
			}
			req.Tools[len(req.Tools)-1].Cache = &core.CacheHint{TTLSeconds: ttl}
		case pos == "system":
			if len(req.System) == 0 {
				continue
			}
			if !systemCopied {
				req.System, systemCopied = slices.Clone(req.System), true
			}
			req.System[len(req.System)-1].Cache = &core.CacheHint{TTLSeconds: ttl}
		case strings.HasPrefix(pos, "message:"):
			i, ok := applyMessageIndex(pos, len(req.Messages))
			if !ok || len(req.Messages[i].Content) == 0 {
				continue
			}
			if !messagesCopied {
				req.Messages, messagesCopied = slices.Clone(req.Messages), true
			}
			if !contentCopied[i] {
				req.Messages[i].Content, contentCopied[i] = slices.Clone(req.Messages[i].Content), true
			}
			content := req.Messages[i].Content
			content[len(content)-1].Cache = &core.CacheHint{TTLSeconds: ttl}
		default:
			continue
		}
		changed = true
	}
	return changed
}

// applyMessageIndex is the index of a "message:N" position among n messages: N-1 when N is positive,
// n+N when negative; ok is false when the position does not parse or is out of range.
func applyMessageIndex(pos string, n int) (int, bool) {
	v, err := strconv.Atoi(strings.TrimPrefix(pos, "message:"))
	if err != nil || v == 0 {
		return 0, false
	}
	i := v - 1
	if v < 0 {
		i = n + v
	}
	return i, i >= 0 && i < n
}

// AffinityKey is the prompt-cache key a plan gives a call, "" when it gives none. Exported for explain and
// the simulator's what-ifs (tasks 18 and 19), which must name the same keys.
//
// The key is "bobr-sig-" and the fingerprint's signature in hex, or "bobr-ten-", "bobr-ent-" or
// "bobr-ses-" and a keyed hash of the tenant, entity or session: no name goes to a vendor as text. With
// a split above 1 it ends in "-n", n from a keyed hash of the unit key (else the call id) modulo the split.
func AffinityKey(newMAC func() hash.Hash, plan core.CachePlan, in core.PlanInput, fp *core.Fingerprint, sessionID string) string {
	var key string
	switch plan.Affinity {
	case "signature":
		if fp == nil || fp.Signature == 0 {
			return ""
		}
		var b [8]byte
		binary.BigEndian.PutUint64(b[:], fp.Signature)
		key = "bobr-sig-" + hex.EncodeToString(b[:])
	case "tenant":
		if in.Tenant == "" {
			return ""
		}
		key = "bobr-ten-" + hex.EncodeToString(applyMAC(newMAC, "tenant", in.Tenant))
	case "entity":
		if in.Entity == "" {
			return ""
		}
		key = "bobr-ent-" + hex.EncodeToString(applyMAC(newMAC, "entity", in.Entity))
	case "session":
		if sessionID == "" {
			return ""
		}
		key = "bobr-ses-" + hex.EncodeToString(applyMAC(newMAC, "session", sessionID))
	default: // "" and "none"
		return ""
	}
	if plan.AffinitySplit > 1 {
		unit := in.UnitKey
		if unit == "" {
			unit = in.CallID
		}
		n := binary.BigEndian.Uint64(applyMAC(newMAC, "split", unit)) % uint64(plan.AffinitySplit)
		key += "-" + strconv.FormatUint(n, 10)
	}
	return key
}

// applyMAC is the first 8 bytes of the keyed hash of "bobr-plan-v1", kind and value, joined by zero bytes.
func applyMAC(newMAC func() hash.Hash, kind, value string) []byte {
	m := newMAC()
	m.Write([]byte(applyMACDomain + kind + "\x00" + value))
	return m.Sum(nil)[:8]
}
