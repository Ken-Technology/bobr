// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Package respcache is bobr's response cache: an identical chat request for the same project, operation,
// variant, model and tenant gets a stored answer back, at no cost, in whichever API shape the caller used.
package respcache

import (
	"bytes"
	"crypto/hkdf"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"hash"
	"slices"

	"github.com/Ken-Technology/bobr/internal/core"
)

// KeyVersion starts every key's material. Bump it when the normalizer or the scope rules change: every
// entry is then abandoned at once.
const KeyVersion = "bobr-rc-v1"

// secretInfo is the HKDF info string of the cache secret.
const secretInfo = "bobr response cache v1"

// transportExtra are the extra keys that never reach the key: they say how to deliver or bill an answer,
// not what to answer.
var transportExtra = []string{"user", "metadata", "store", "service_tier", "stream_options", "prompt_cache_retention"}

// Keyer computes response cache keys and component hashes, keyed with the cache secret.
type Keyer struct{ secret []byte }

// NewKeyer derives the cache secret from the 32-byte master key (HKDF-SHA256, info "bobr response cache v1").
func NewKeyer(master []byte) (*Keyer, error) {
	if len(master) != 32 {
		return nil, fmt.Errorf("respcache: the master key must be 32 bytes, got %d", len(master))
	}
	secret, err := hkdf.Key(sha256.New, master, nil, secretInfo, 32)
	if err != nil {
		return nil, err
	}
	return &Keyer{secret: secret}, nil
}

// NewMAC returns a new HMAC-SHA256 keyed with the cache secret, for hashes keyed like the cache key (fingerprint marks).
func (k *Keyer) NewMAC() hash.Hash { return hmac.New(sha256.New, k.secret) }

// Scope is the scope of a call: CacheSharedScope for a project-scoped policy, else CacheScopeOfTenant(tenant).
func Scope(pol *core.CachePolicy, tenant string) string {
	if pol.ProjectScope() {
		return core.CacheSharedScope
	}
	return core.CacheScopeOfTenant(tenant)
}

// Key is the base key of a request in a scope: HMAC-SHA256(secret, material), 32 bytes. The material is the
// version, the project, the scope, the operation, the variant, the model name and the canonical request,
// joined with a zero byte.
func (k *Keyer) Key(project, scope string, rs *core.Resolved, req *core.Request) []byte {
	var operation, variant, model string
	if rs != nil {
		operation, variant, model = rs.Operation, rs.Variant, rs.ModelName
	}
	canon := mustMarshal(canonicalFields(rs, req).request())
	m := k.NewMAC()
	for i, f := range []string{KeyVersion, project, scope, operation, variant, model} {
		if i > 0 {
			m.Write([]byte{0})
		}
		m.Write([]byte(f))
	}
	m.Write([]byte{0})
	m.Write(canon)
	return m.Sum(nil)
}

// ComponentHashes computes the five component hashes of a request; the fingerprint step calls it. Each is the
// first 8 bytes of HMAC-SHA256(secret, version 0x00 name 0x00 canonical JSON of the part). They hold no text.
func (k *Keyer) ComponentHashes(rs *core.Resolved, req *core.Request) core.ComponentHashes {
	f := canonicalFields(rs, req)
	var model string
	if rs != nil {
		model = rs.ModelName
	}
	extra := map[string]any{} // {} with no extra key, so an ignored key changes nothing
	if f.extra != nil {
		extra = f.extra
	}
	return core.ComponentHashes{
		System:     k.component("system", f.system),
		Messages:   k.component("messages", f.messages),
		Parameters: k.component("parameters", f.parameters()),
		Extra:      k.component("extra", extra),
		Model:      k.component("model", model),
	}
}

// component is one component hash: the first 8 bytes, big-endian, of the keyed HMAC of name and v's canonical JSON.
func (k *Keyer) component(name string, v any) uint64 {
	m := k.NewMAC()
	m.Write([]byte(KeyVersion))
	m.Write([]byte{0})
	m.Write([]byte(name))
	m.Write([]byte{0})
	m.Write(mustMarshal(v))
	return binary.BigEndian.Uint64(m.Sum(nil)[:8])
}

// fields is a request's keyed fields in canonical form: decoded JSON values, nil when unset.
type fields struct {
	system, messages, responseFormat, maxTokens, temperature, topP, stop, thinking any
	extra                                                                          map[string]any
}

// request is the canonical request: an object of the fields that are set. Maps marshal with sorted keys.
func (f fields) request() map[string]any {
	out := f.parameters()
	if f.system != nil {
		out["system"] = f.system
	}
	if f.messages != nil {
		out["messages"] = f.messages
	}
	if f.extra != nil {
		out["extra"] = f.extra
	}
	return out
}

// parameters is the object of response_format, max_tokens, temperature, top_p, stop and thinking, each when set.
func (f fields) parameters() map[string]any {
	out := map[string]any{}
	for name, v := range map[string]any{"response_format": f.responseFormat, "max_tokens": f.maxTokens,
		"temperature": f.temperature, "top_p": f.topP, "stop": f.stop, "thinking": f.thinking} {
		if v != nil {
			out[name] = v
		}
	}
	return out
}

// canonicalFields reads the keyed fields of req. Left out: stream, prompt_cache_key, session_id, the inbound
// format, every part's cache hint, the transport extra keys and the policy's ignore_fields. Text is never
// rewritten.
func canonicalFields(rs *core.Resolved, req *core.Request) fields {
	var f fields
	if req == nil {
		return f
	}
	if len(req.System) > 0 {
		f.system = withoutHints(canonical(req.System))
	}
	if len(req.Messages) > 0 {
		msgs := canonical(req.Messages)
		if list, ok := msgs.([]any); ok {
			for _, m := range list {
				if obj, ok := m.(map[string]any); ok {
					obj["content"] = withoutHints(obj["content"])
				}
			}
		}
		f.messages = msgs
	}
	if req.ResponseFormat != nil {
		f.responseFormat = canonical(req.ResponseFormat)
	}
	if req.MaxTokens != 0 {
		f.maxTokens = canonical(req.MaxTokens)
	}
	if req.Temperature != nil {
		f.temperature = canonical(*req.Temperature)
	}
	if req.TopP != nil {
		f.topP = canonical(*req.TopP)
	}
	if len(req.Stop) > 0 {
		f.stop = canonical(req.Stop)
	}
	thinking := req.Thinking
	if rs != nil && rs.Settings.Thinking != core.ThinkingUnset {
		thinking = rs.Settings.Thinking
	}
	if thinking != core.ThinkingUnset {
		f.thinking = string(thinking)
	}
	var ignore []string
	if rs != nil && rs.Settings.Cache != nil {
		ignore = rs.Settings.Cache.IgnoreFields
	}
	for name, raw := range req.Extra {
		if slices.Contains(transportExtra, name) || slices.Contains(ignore, name) {
			continue
		}
		if f.extra == nil {
			f.extra = map[string]any{}
		}
		f.extra[name] = canonicalRaw(raw)
	}
	return f
}

// withoutHints removes the cache key of every content part in a decoded list of parts.
func withoutHints(parts any) any {
	if list, ok := parts.([]any); ok {
		for _, p := range list {
			if obj, ok := p.(map[string]any); ok {
				delete(obj, "cache")
			}
		}
	}
	return parts
}

// canonical marshals v and decodes it with UseNumber into any, so marshalling it again sorts every key.
func canonical(v any) any {
	b, err := json.Marshal(v)
	if err != nil {
		return fmt.Sprintf("unmarshalable %T", v) // the request types always marshal
	}
	return canonicalRaw(b)
}

// canonicalRaw decodes JSON with UseNumber; a value that is not JSON stays as its text.
func canonicalRaw(b []byte) any {
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.UseNumber()
	var v any
	if err := dec.Decode(&v); err != nil {
		return string(b)
	}
	return v
}

// mustMarshal marshals a decoded JSON value, which always marshals.
func mustMarshal(v any) []byte {
	b, err := json.Marshal(v)
	if err != nil {
		return []byte("null")
	}
	return b
}
