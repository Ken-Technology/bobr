// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package core

import (
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestValidName(t *testing.T) {
	for _, s := range []string{"a", "0", "chat.summarize", "my_op-2", "a.b_c-d", strings.Repeat("a", 128)} {
		if !ValidName(s) {
			t.Errorf("ValidName(%q) = false, want true", s)
		}
	}
	for _, s := range []string{"", "-a", ".a", "_a", "A", "aB", "a b", "a/b", "a:b", "é", strings.Repeat("a", 129)} {
		if ValidName(s) {
			t.Errorf("ValidName(%q) = true, want false", s)
		}
	}
}

func TestDecodeSpec(t *testing.T) {
	const (
		vendor   = `{"adapter":"openai","base_url":"https://api.example.com/v1"}`
		model    = `{"types":["chat"],"route":[{"vendors":[{"vendor":"v1","vendor_model":"vm-1"}]}]}`
		op       = `{"group":"g1","type":"chat"}`
		override = `{"tenant":"t1","operation":"op1","settings":{"max_tokens":10}}`
	)
	tests := []struct {
		name    string
		kind    Kind
		spec    string
		wantErr string // "" means valid
	}{
		// Every kind decodes into its own struct.
		{"vendor ok", KindVendor, vendor, ""},
		{"vendor anthropic http", KindVendor, `{"adapter":"anthropic","base_url":"http://localhost:9000","key_ref":"k","headers":{"h":"v"}}`, ""},
		{"model ok", KindModel, model, ""},
		{"group ok", KindGroup, `{"settings":{"model":"m1","thinking":"low"},"owners":["a@example.com"]}`, ""},
		{"group empty", KindGroup, `{}`, ""},
		{"operation ok", KindOperation, op, ""},
		{"override ok", KindOverride, override, ""},
		{"settings ok", KindSettings, `{"defaults":{"model":"m1"},"change_webhook_url":"https://example.com/hook","capture_days":7}`, ""},

		// Decoding.
		{"unknown kind", Kind("no_such_kind"), `{}`, "unknown kind"},
		{"unknown field", KindVendor, `{"adapter":"openai","base_url":"https://x.example","extra":1}`, "unknown field"},
		{"unknown nested field", KindGroup, `{"settings":{"modle":"m1"}}`, "unknown field"},
		{"not an object", KindGroup, `[]`, "JSON object"},
		{"null", KindGroup, `null`, "JSON object"},
		{"empty", KindGroup, ``, "JSON object"},
		{"trailing data", KindGroup, `{} {}`, "after the JSON object"},
		{"wrong type", KindOperation, `{"group":"g1","type":"chat","variants":"a"}`, "cannot unmarshal"},

		// Vendor: adapter in {openai, anthropic} and an http(s) base_url.
		{"vendor bad adapter", KindVendor, `{"adapter":"gemini","base_url":"https://x.example"}`, "adapter"},
		{"vendor no adapter", KindVendor, `{"base_url":"https://x.example"}`, "adapter"},
		{"vendor no base_url", KindVendor, `{"adapter":"openai"}`, "base_url"},
		{"vendor ftp base_url", KindVendor, `{"adapter":"openai","base_url":"ftp://x.example"}`, "base_url"},
		{"vendor relative base_url", KindVendor, `{"adapter":"openai","base_url":"/v1"}`, "base_url"},
		{"vendor base_url with user info", KindVendor, `{"adapter":"openai","base_url":"https://u:p@x.example/v1"}`, "base_url"},
		{"vendor base_url with a query", KindVendor, `{"adapter":"openai","base_url":"https://x.example/v1?a=1"}`, "base_url"},
		{"vendor base_url with an empty query", KindVendor, `{"adapter":"openai","base_url":"https://x.example/v1?"}`, "base_url"},
		{"vendor base_url with a fragment", KindVendor, `{"adapter":"openai","base_url":"https://x.example/v1#"}`, "base_url"},
		{"settings webhook with a fragment", KindSettings, `{"change_webhook_url":"https://example.com/hook#"}`, "change_webhook_url"},
		{"settings webhook with user info", KindSettings, `{"change_webhook_url":"https://u@example.com/hook"}`, "change_webhook_url"},
		// A webhook receiver may take its token in the query; a vendor's base_url may not have one.
		{"settings webhook with a query", KindSettings, `{"change_webhook_url":"https://example.com/hook?token=abc"}`, ""},
		{"settings webhook with an empty query", KindSettings, `{"change_webhook_url":"https://example.com/hook?"}`, ""},
		// A literal address that is always refused fails when it is saved, not at the first call.
		{"vendor base_url at the metadata address", KindVendor, `{"adapter":"openai","base_url":"http://169.254.169.254/v1"}`, "metadata"},
		{"vendor base_url at a link-local IPv6", KindVendor, `{"adapter":"openai","base_url":"http://[fe80::1%25eth0]:8080/v1"}`, "base_url"},
		{"vendor base_url at the unspecified address", KindVendor, `{"adapter":"openai","base_url":"http://0.0.0.0:8080/v1"}`, "base_url"},
		{"vendor base_url at a mapped metadata address", KindVendor, `{"adapter":"openai","base_url":"http://[::ffff:169.254.169.254]/v1"}`, "base_url"},
		{"vendor base_url at Alibaba's metadata address", KindVendor, `{"adapter":"openai","base_url":"http://100.100.100.200/v1"}`, "base_url"},
		{"vendor base_url at the IPv6 metadata address", KindVendor, `{"adapter":"openai","base_url":"http://[fd00:ec2::254]/v1"}`, "base_url"},
		{"settings webhook at the metadata address", KindSettings, `{"change_webhook_url":"http://169.254.169.254/hook?x=1"}`, "change_webhook_url"},
		{"vendor base_url at loopback", KindVendor, `{"adapter":"openai","base_url":"http://127.0.0.1:9000/v1"}`, ""},
		{"vendor base_url at a private address", KindVendor, `{"adapter":"openai","base_url":"http://10.0.0.5/v1"}`, ""},

		// Settings.vendors: vendor names, each once. Whether the model routes to them is checked by the store and the resolver.
		{"vendors ok", KindOperation, `{"group":"g1","type":"chat","settings":{"model":"m1","vendors":["v2","v1"]}}`, ""},
		{"vendors bad name", KindGroup, `{"settings":{"vendors":["V 1"]}}`, "settings.vendors[0]"},
		{"vendors twice", KindOverride, `{"tenant":"t1","group":"g1","settings":{"vendors":["v1","v1"]}}`, "listed twice"},
		{"vendors on a variant", KindOperation, `{"group":"g1","type":"chat","variants":[{"name":"a","weight":1,"settings":{"vendors":[""]}}]}`, "variants[0].settings.vendors[0]"},

		// Variant weights: at most a million each, so their sum never wraps around and passes as above 0.
		{"variant weight at the cap", KindOperation, `{"group":"g1","type":"chat","variants":[{"name":"a","weight":1000000},{"name":"b","weight":1}]}`, ""},
		{"variant weight above the cap", KindOperation, `{"group":"g1","type":"chat","variants":[{"name":"a","weight":1000001}]}`, "variants[0].weight: must be at most 1000000"},
		{"variant weights that wrap", KindOperation, `{"group":"g1","type":"chat","variants":[{"name":"a","weight":9223372036854775807},{"name":"b","weight":9223372036854775807},{"name":"c","weight":3}]}`, "variants[0].weight: must be at most 1000000"},

		// Route vendor: its own capabilities and timeout. Price: the long cache write and the unit kind.
		{"route vendor capabilities and timeout", KindModel, `{"types":["chat"],"route":[{"vendors":[{"vendor":"v1","vendor_model":"x","capabilities":{"thinking_levels":["low"]},"timeout_ms":30000}]}]}`, ""},
		{"route vendor bad thinking level", KindModel, `{"types":["chat"],"route":[{"vendors":[{"vendor":"v1","vendor_model":"x","capabilities":{"thinking_levels":["huge"]}}]}]}`, "route[0].vendors[0].capabilities.thinking_levels[0]"},
		{"route vendor negative timeout", KindModel, `{"types":["chat"],"route":[{"vendors":[{"vendor":"v1","vendor_model":"x","timeout_ms":-1}]}]}`, "timeout_ms"},
		{"route vendor stream bounds", KindModel, `{"types":["chat"],"route":[{"vendors":[{"vendor":"v1","vendor_model":"x","timeout_ms":30000,"first_token_ms":3000,"idle_ms":10000}]}]}`, ""},
		{"route vendor first token bound with no timeout", KindModel, `{"types":["chat"],"route":[{"vendors":[{"vendor":"v1","vendor_model":"x","first_token_ms":3600000}]}]}`, ""},
		{"route vendor negative first token bound", KindModel, `{"types":["chat"],"route":[{"vendors":[{"vendor":"v1","vendor_model":"x","first_token_ms":-1}]}]}`, "route[0].vendors[0].first_token_ms: must be >= 0"},
		{"route vendor first answer bound", KindModel, `{"types":["chat"],"route":[{"vendors":[{"vendor":"v1","vendor_model":"x","timeout_ms":30000,"first_token_ms":1000,"first_answer_ms":3000}]}]}`, ""},
		{"route vendor negative first answer bound", KindModel, `{"types":["chat"],"route":[{"vendors":[{"vendor":"v1","vendor_model":"x","first_answer_ms":-1}]}]}`, "route[0].vendors[0].first_answer_ms: must be >= 0"},
		{"route vendor non-integer first answer bound", KindModel, `{"types":["chat"],"route":[{"vendors":[{"vendor":"v1","vendor_model":"x","first_answer_ms":2.5}]}]}`, "first_answer_ms"},
		{"route vendor negative idle bound", KindModel, `{"types":["chat"],"route":[{"vendors":[{"vendor":"v1","vendor_model":"x","idle_ms":-5}]}]}`, "route[0].vendors[0].idle_ms: must be >= 0"},
		// A write refuses a stream bound above MaxTimeoutMS, a first_token_ms or first_answer_ms at or above timeout_ms,
		// or a first_token_ms at or above first_answer_ms (the store's checks); a model stored with one, or whose
		// timeout_ms was lowered under it, still loads.
		{"route vendor first token bound above an hour", KindModel, `{"types":["chat"],"route":[{"vendors":[{"vendor":"v1","vendor_model":"x","first_token_ms":3600001}]}]}`, ""},
		{"route vendor first token bound past timeout", KindModel, `{"types":["chat"],"route":[{"vendors":[{"vendor":"v1","vendor_model":"x","timeout_ms":2000,"first_token_ms":5000}]}]}`, ""},
		{"route vendor first answer bound past timeout", KindModel, `{"types":["chat"],"route":[{"vendors":[{"vendor":"v1","vendor_model":"x","timeout_ms":2000,"first_answer_ms":5000}]}]}`, ""},
		{"route vendor first token bound past first answer", KindModel, `{"types":["chat"],"route":[{"vendors":[{"vendor":"v1","vendor_model":"x","first_token_ms":5000,"first_answer_ms":2000}]}]}`, ""},
		{"route vendor idle bound above an hour", KindModel, `{"types":["chat"],"route":[{"vendors":[{"vendor":"v1","vendor_model":"x","idle_ms":3600001}]}]}`, ""},
		{"route vendor non-integer first token bound", KindModel, `{"types":["chat"],"route":[{"vendors":[{"vendor":"v1","vendor_model":"x","first_token_ms":1.5}]}]}`, "first_token_ms"},
		{"route vendor retry budget", KindModel, `{"types":["chat"],"route":[{"vendors":[{"vendor":"v1","vendor_model":"x","on":{"server_error":"retry"},"retry_ms":120000}]}]}`, ""},
		// A write refuses retry_ms above MaxRetryMS (the store's check); a model stored with more before still loads.
		{"route vendor retry budget above the write bound", KindModel, `{"types":["chat"],"route":[{"vendors":[{"vendor":"v1","vendor_model":"x","on":{"circuit_open":"retry"},"retry_ms":3600000}]}]}`, ""},
		{"route vendor negative retry budget", KindModel, `{"types":["chat"],"route":[{"vendors":[{"vendor":"v1","vendor_model":"x","on":{"server_error":"retry"},"retry_ms":-1}]}]}`, "route[0].vendors[0].retry_ms: must be >= 0"},
		{"route vendor retry budget with no retry rule", KindModel, `{"types":["chat"],"route":[{"vendors":[{"vendor":"v1","vendor_model":"x","on":{"server_error":"next_tier"},"retry_ms":1000}]}]}`, "route[0].vendors[0].retry_ms: needs an on rule that says retry"},
		// Route vendor request caps: max_tokens 0 to 1,000,000 (0 or absent: no bound), reasoning a thinking level.
		{"route vendor max_tokens 0", KindModel, `{"types":["chat"],"route":[{"vendors":[{"vendor":"v1","vendor_model":"x","max_tokens":0}]}]}`, ""},
		{"route vendor caps", KindModel, `{"types":["chat"],"route":[{"vendors":[{"vendor":"v1","vendor_model":"x","max_tokens":1000000,"reasoning":"high"}]},{"vendors":[{"vendor":"v2","vendor_model":"x","max_tokens":1,"reasoning":"none"}]}]}`, ""},
		{"route vendor max_tokens above the cap", KindModel, `{"types":["chat"],"route":[{"vendors":[{"vendor":"v1","vendor_model":"x","max_tokens":1000001}]}]}`, "route[0].vendors[0].max_tokens: must be from 0 (no bound) to 1000000"},
		{"route vendor negative max_tokens", KindModel, `{"types":["chat"],"route":[{"vendors":[{"vendor":"v1","vendor_model":"x","max_tokens":-1}]}]}`, "route[0].vendors[0].max_tokens: must be from 0 (no bound) to 1000000"},
		{"route vendor bad reasoning", KindModel, `{"types":["chat"],"route":[{"vendors":[{"vendor":"v1","vendor_model":"x","reasoning":"huge"}]}]}`, `route[0].vendors[0].reasoning: unknown thinking level "huge"`},
		// A route vendor's body: named fields of any JSON value, on a live lane only.
		{"route vendor body", KindModel, `{"types":["chat"],"route":[{"vendors":[{"vendor":"v1","vendor_model":"x","body":{"provider":{"ignore":["p1"],"max_price":{"prompt":0.15}},"flag":null}}]}]}`, ""},
		{"route vendor body empty name", KindModel, `{"types":["chat"],"route":[{"vendors":[{"vendor":"v1","vendor_model":"x","body":{"":1}}]}]}`, "route[0].vendors[0].body: a field name must not be empty"},
		{"route vendor body on batch", KindModel, `{"types":["chat"],"route":[{"vendors":[{"vendor":"v1","vendor_model":"x","lane":"batch","body":{"provider":{"sort":"price"}}}]}]}`, "route[0].vendors[0].body: applies to live calls only"},
		// A route vendor's max_input_tokens: at least 1, absent for no limit. 0 is refused, not read as no limit.
		{"route vendor max_input_tokens", KindModel, `{"types":["chat"],"route":[{"vendors":[{"vendor":"v1","vendor_model":"x","max_input_tokens":2400}]},{"vendors":[{"vendor":"v2","vendor_model":"x","max_input_tokens":1}]}]}`, ""},
		{"route vendor max_input_tokens 0", KindModel, `{"types":["chat"],"route":[{"vendors":[{"vendor":"v1","vendor_model":"x","max_input_tokens":0}]}]}`, "route[0].vendors[0].max_input_tokens: must be at least 1; leave it out for no limit"},
		{"route vendor negative max_input_tokens", KindModel, `{"types":["chat"],"route":[{"vendors":[{"vendor":"v1","vendor_model":"x","max_input_tokens":-2400}]}]}`, "route[0].vendors[0].max_input_tokens: must be at least 1; leave it out for no limit"},
		{"route vendor fractional max_input_tokens", KindModel, `{"types":["chat"],"route":[{"vendors":[{"vendor":"v1","vendor_model":"x","max_input_tokens":2400.5}]}]}`, "max_input_tokens"},
		// A vendor batch line is never checked against it, so a lane batch entry refuses it; flex and sync take it.
		{"route vendor max_input_tokens on a batch lane entry", KindModel, `{"types":["chat"],"route":[{"vendors":[{"vendor":"v1","vendor_model":"x","lane":"batch","max_input_tokens":2400}]}]}`, "route[0].vendors[0].max_input_tokens: applies to live calls only; a lane batch entry's vendor batch lines are never checked against it"},
		{"route vendor max_input_tokens on a flex lane entry", KindModel, `{"types":["chat"],"route":[{"vendors":[{"vendor":"v1","vendor_model":"x","lane":"flex","max_input_tokens":2400}]}]}`, ""},
		// Chat and evaluation calls read it, at every entry: an evaluation model takes it on an entry that serves the
		// type itself and on a via chat one. A model of another type refuses it.
		{"route vendor max_input_tokens on an embedding model", KindModel, `{"types":["embedding"],"route":[{"vendors":[{"vendor":"v1","vendor_model":"x","max_input_tokens":2400}]}]}`, "route[0].vendors[0].max_input_tokens: applies to chat and evaluation calls only, and the model's types include neither"},
		{"route vendor max_input_tokens on an ocr model", KindModel, `{"types":["ocr"],"route":[{"vendors":[{"vendor":"v1","vendor_model":"x","via":"chat","max_input_tokens":2400}]}]}`, "route[0].vendors[0].max_input_tokens: applies to chat and evaluation calls only, and the model's types include neither"},
		{"route vendor max_input_tokens on an evaluation model", KindModel, `{"types":["evaluation"],"route":[{"vendors":[{"vendor":"v1","vendor_model":"x","max_input_tokens":2400}]},{"vendors":[{"vendor":"v2","vendor_model":"x","via":"chat","max_input_tokens":1}]}]}`, ""},
		{"route vendor max_input_tokens on a chat and evaluation model", KindModel, `{"types":["chat","evaluation"],"route":[{"vendors":[{"vendor":"v1","vendor_model":"x","max_input_tokens":2400}]}]}`, ""},
		{"route vendor max_input_tokens 0 on an evaluation model", KindModel, `{"types":["evaluation"],"route":[{"vendors":[{"vendor":"v1","vendor_model":"x","max_input_tokens":0}]}]}`, "route[0].vendors[0].max_input_tokens: must be at least 1; leave it out for no limit"},
		{"route vendor max_input_tokens on an evaluation model's batch lane entry", KindModel, `{"types":["evaluation"],"route":[{"vendors":[{"vendor":"v1","vendor_model":"x","lane":"batch","max_input_tokens":2400}]}]}`, "route[0].vendors[0].max_input_tokens: applies to live calls only; a lane batch entry's vendor batch lines are never checked against it"},
		// A route vendor's rate_limit names a rate limit at entry; the store checks it exists. Like max_input_tokens it is
		// read on chat and evaluation calls only, and never on a lane batch entry.
		{"route vendor rate_limit", KindModel, `{"types":["chat"],"route":[{"vendors":[{"vendor":"v1","vendor_model":"x","rate_limit":"per-entry"},{"vendor":"v2","vendor_model":"x","lane":"flex","rate_limit":"per-entry"}]}]}`, ""},
		{"route vendor bad rate_limit name", KindModel, `{"types":["chat"],"route":[{"vendors":[{"vendor":"v1","vendor_model":"x","rate_limit":"Per Entry"}]}]}`, `route[0].vendors[0].rate_limit: must be a rate limit name, got "Per Entry"`},
		{"route vendor rate_limit not a string", KindModel, `{"types":["chat"],"route":[{"vendors":[{"vendor":"v1","vendor_model":"x","rate_limit":600}]}]}`, "rate_limit"},
		{"route vendor rate_limit on a batch lane entry", KindModel, `{"types":["chat"],"route":[{"vendors":[{"vendor":"v1","vendor_model":"x","lane":"batch","rate_limit":"per-entry"}]}]}`, "route[0].vendors[0].rate_limit: applies to live calls only; a lane batch entry's vendor batch lines are never counted"},
		{"route vendor rate_limit on an embedding model", KindModel, `{"types":["embedding"],"route":[{"vendors":[{"vendor":"v1","vendor_model":"x","rate_limit":"per-entry"}]}]}`, "route[0].vendors[0].rate_limit: applies to chat and evaluation calls only, and the model's types include neither"},
		{"route vendor rate_limit on a pool tier", KindModel, `{"types":["chat"],"route":[{"vendors":[{"vendor":"v1","vendor_model":"x","rate_limit":"per-entry"},{"vendor":"v2","vendor_model":"x"}],"pool":{}},{"vendors":[{"vendor":"v3","vendor_model":"x","rate_limit":"per-entry"}]}]}`, "route[0].vendors[0].rate_limit: not supported on pool tiers: a pool has its own queue and slot accounting"},
		{"route vendor rate_limit on an evaluation model", KindModel, `{"types":["evaluation"],"route":[{"vendors":[{"vendor":"v1","vendor_model":"x","rate_limit":"per-entry"}]},{"vendors":[{"vendor":"v2","vendor_model":"x","via":"chat","rate_limit":"per-entry"}]}]}`, ""},
		// The caps shape chat requests only: a model with no chat type refuses them.
		{"route vendor max_tokens on an embedding model", KindModel, `{"types":["embedding"],"route":[{"vendors":[{"vendor":"v1","vendor_model":"x","max_tokens":3000}]}]}`, "route[0].vendors[0].max_tokens: applies to chat calls only, and the model's types include no chat"},
		{"route vendor reasoning on an evaluation model", KindModel, `{"types":["evaluation"],"route":[{"vendors":[{"vendor":"v1","vendor_model":"x","via":"chat","reasoning":"low"}]}]}`, "route[0].vendors[0].reasoning: applies to chat calls only, and the model's types include no chat"},
		{"route vendor caps on a chat and evaluation model", KindModel, `{"types":["chat","evaluation"],"route":[{"vendors":[{"vendor":"v1","vendor_model":"x","max_tokens":3000,"reasoning":"low"}]}]}`, ""},
		// An entry's own reasoning, mapped by the capabilities that apply there, needs a thinking budget under its
		// own max_tokens: a vendor refuses a budget at or above max tokens.
		{"route vendor reasoning budget over max_tokens", KindModel, `{"types":["chat"],"capabilities":{"thinking_levels":["low","high"],"thinking_budgets":{"low":1024,"high":4096}},"route":[{"vendors":[{"vendor":"v1","vendor_model":"x","max_tokens":3000,"reasoning":"high"}]}]}`, "route[0].vendors[0].reasoning: level high has a thinking budget of 4096 tokens, at or above the entry's max_tokens 3000"},
		{"route vendor reasoning budget at max_tokens", KindModel, `{"types":["chat"],"capabilities":{"thinking_levels":["low","high"],"thinking_budgets":{"low":1024,"high":4096}},"route":[{"vendors":[{"vendor":"v1","vendor_model":"x","max_tokens":4096,"reasoning":"high"}]}]}`, "route[0].vendors[0].reasoning: level high"},
		{"route vendor reasoning mapped over max_tokens", KindModel, `{"types":["chat"],"capabilities":{"thinking_levels":["low","high"],"thinking_budgets":{"low":1024,"high":4096}},"route":[{"vendors":[{"vendor":"v1","vendor_model":"x","max_tokens":3000,"reasoning":"medium"}]}]}`, "route[0].vendors[0].reasoning: level high"},
		{"route vendor reasoning budget by its own capabilities", KindModel, `{"types":["chat"],"capabilities":{"thinking_levels":["low","high"],"thinking_budgets":{"low":1024,"high":4096}},"route":[{"vendors":[{"vendor":"v1","vendor_model":"x","max_tokens":3000,"reasoning":"high","capabilities":{"thinking_levels":["high"],"thinking_budgets":{"high":2048}}}]}]}`, ""},
		{"route vendor reasoning budget under max_tokens", KindModel, `{"types":["chat"],"capabilities":{"thinking_levels":["low","high"],"thinking_budgets":{"low":1024,"high":4096}},"route":[{"vendors":[{"vendor":"v1","vendor_model":"x","max_tokens":4097,"reasoning":"high"},{"vendor":"v2","vendor_model":"x","max_tokens":1025,"reasoning":"low"},{"vendor":"v3","vendor_model":"x","reasoning":"high"}]}]}`, ""},
		// The route's reserve for its last tier: 0 to 600000, on a route of at least two tiers with sync entries.
		{"reserve on two tiers", KindModel, `{"types":["chat"],"reserve_ms":3000,"route":[{"vendors":[{"vendor":"v1","vendor_model":"x"}]},{"vendors":[{"vendor":"v2","vendor_model":"x"}]}]}`, ""},
		{"reserve at the cap", KindModel, `{"types":["chat"],"reserve_ms":600000,"route":[{"vendors":[{"vendor":"v1","vendor_model":"x"}]},{"vendors":[{"vendor":"v2","vendor_model":"x"}]}]}`, ""},
		{"reserve above the cap", KindModel, `{"types":["chat"],"reserve_ms":600001,"route":[{"vendors":[{"vendor":"v1","vendor_model":"x"}]},{"vendors":[{"vendor":"v2","vendor_model":"x"}]}]}`, "reserve_ms: must be from 0 to 600000"},
		{"reserve negative", KindModel, `{"types":["chat"],"reserve_ms":-1,"route":[{"vendors":[{"vendor":"v1","vendor_model":"x"}]},{"vendors":[{"vendor":"v2","vendor_model":"x"}]}]}`, "reserve_ms: must be from 0 to 600000"},
		{"reserve on one tier", KindModel, `{"types":["chat"],"reserve_ms":3000,"route":[{"vendors":[{"vendor":"v1","vendor_model":"x"},{"vendor":"v2","vendor_model":"x"}]}]}`, "reserve_ms: needs a route of at least two tiers"},
		{"reserve with a batch-only tier", KindModel, `{"types":["chat"],"reserve_ms":3000,"route":[{"vendors":[{"vendor":"v1","vendor_model":"x"}]},{"vendors":[{"vendor":"v2","vendor_model":"x","lane":"batch"}]}]}`, "reserve_ms: needs a route of at least two tiers"},
		{"reserve with a flex-only tier", KindModel, `{"types":["chat"],"reserve_ms":3000,"route":[{"vendors":[{"vendor":"v1","vendor_model":"x"}]},{"vendors":[{"vendor":"v2","vendor_model":"x","lane":"flex"}]}]}`, "reserve_ms: needs a route of at least two tiers with sync entries"},
		{"reserve with a flex entry beside a sync one", KindModel, `{"types":["chat"],"reserve_ms":3000,"route":[{"vendors":[{"vendor":"v1","vendor_model":"x"}]},{"vendors":[{"vendor":"v2","vendor_model":"x","lane":"flex"},{"vendor":"v3","vendor_model":"x"}]}]}`, ""},
		{"no reserve on one tier", KindModel, `{"types":["chat"],"reserve_ms":0,"route":[{"vendors":[{"vendor":"v1","vendor_model":"x"}]}]}`, ""},
		{"price unit kind ok", KindModel, `{"types":["rerank"],"price":{"per_unit":0.002,"unit_kind":"request","cache_write_long":2},"route":[{"vendors":[{"vendor":"v1","vendor_model":"x"}]}]}`, ""},
		{"price unit kind item", KindModel, `{"types":["ocr"],"price":{"per_unit":0.01,"unit_kind":"item"},"route":[{"vendors":[{"vendor":"v1","vendor_model":"x"}]}]}`, ""},
		{"price unit kind vendor_unit", KindModel, `{"types":["image"],"route":[{"vendors":[{"vendor":"v1","vendor_model":"x","price":{"per_unit":0.04,"unit_kind":"vendor_unit"}}]}]}`, ""},
		{"price unknown unit kind", KindModel, `{"types":["rerank"],"price":{"per_unit":1,"unit_kind":"minute"},"route":[{"vendors":[{"vendor":"v1","vendor_model":"x"}]}]}`, "price.unit_kind"},
		{"price negative long cache write", KindModel, `{"types":["chat"],"price":{"cache_write_long":-1},"route":[{"vendors":[{"vendor":"v1","vendor_model":"x"}]}]}`, "prices must be >= 0"},
		{"route vendor on a new kind", KindModel, `{"types":["chat"],"route":[{"vendors":[{"vendor":"v1","vendor_model":"x","on":{"context_length":"stop","unavailable":"next_tier"}}]}]}`, ""},

		// Vendor: key_ref is a secret name, key_header a header name, headers never carry the key, max_tokens_field.
		{"vendor key_ref ok", KindVendor, `{"adapter":"openai","base_url":"https://x.example","key_ref":"openai.key-1"}`, ""},
		{"vendor bad key_ref", KindVendor, `{"adapter":"openai","base_url":"https://x.example","key_ref":"Open AI"}`, "key_ref"},
		{"vendor key_header ok", KindVendor, `{"adapter":"openai","base_url":"https://x.example","key_header":"api-key","headers":{"X-Region":"eu"}}`, ""},
		{"vendor bad key_header", KindVendor, `{"adapter":"openai","base_url":"https://x.example","key_header":"api key"}`, "key_header"},
		{"vendor bad header name", KindVendor, `{"adapter":"openai","base_url":"https://x.example","headers":{"a b":"v"}}`, "headers"},
		{"vendor key in headers", KindVendor, `{"adapter":"openai","base_url":"https://x.example","headers":{"authorization":"Bearer k"}}`, "carries the vendor key"},
		{"vendor key_header in headers", KindVendor, `{"adapter":"openai","base_url":"https://x.example","key_header":"api-key","headers":{"Api-Key":"k"}}`, "carries the vendor key"},
		{"vendor authorization header with key_header", KindVendor, `{"adapter":"openai","base_url":"https://x.example","key_header":"api-key","headers":{"Authorization":"Basic x"}}`, ""},
		// The anthropic adapter's default key header is x-api-key, not Authorization.
		{"vendor anthropic key in headers", KindVendor, `{"adapter":"anthropic","base_url":"https://x.example","headers":{"X-Api-Key":"k"}}`, "carries the vendor key"},
		{"vendor anthropic authorization header", KindVendor, `{"adapter":"anthropic","base_url":"https://x.example","headers":{"Authorization":"Basic x"}}`, ""},
		{"vendor anthropic key_header", KindVendor, `{"adapter":"anthropic","base_url":"https://x.example","key_header":"api-key","headers":{"x-api-key":"v"}}`, ""},
		{"vendor openai x-api-key header", KindVendor, `{"adapter":"openai","base_url":"https://x.example","headers":{"x-api-key":"v"}}`, ""},
		// bobr sets the X-Bobr-* headers itself: a vendor's headers could otherwise reset the hop count.
		{"vendor hop header", KindVendor, `{"adapter":"openai","base_url":"https://x.example","headers":{"x-bobr-hop":"0"}}`, "X-Bobr-* headers"},
		{"vendor bobr header in another case", KindVendor, `{"adapter":"openai","base_url":"https://x.example","headers":{"X-BOBR-Tenant":"t"}}`, "X-Bobr-* headers"},
		{"vendor header that only starts like bobr's", KindVendor, `{"adapter":"openai","base_url":"https://x.example","headers":{"X-Bobrx":"v"}}`, ""},
		{"vendor max_completion_tokens", KindVendor, `{"adapter":"openai","base_url":"https://x.example","max_tokens_field":"max_completion_tokens"}`, ""},
		{"vendor max_tokens_field spelled out", KindVendor, `{"adapter":"openai","base_url":"https://x.example","max_tokens_field":"max_tokens"}`, "max_tokens_field"},
		{"vendor bad max_tokens_field", KindVendor, `{"adapter":"openai","base_url":"https://x.example","max_tokens_field":"max_output_tokens"}`, "max_tokens_field"},
		{"vendor anthropic max_completion_tokens", KindVendor, `{"adapter":"anthropic","base_url":"https://x.example","max_tokens_field":"max_completion_tokens"}`, "max_tokens_field"},

		// Model: at least one type, at least one tier with one vendor, weights >= 0.
		{"model no types", KindModel, `{"types":[],"route":[{"vendors":[{"vendor":"v1","vendor_model":"x"}]}]}`, "types"},
		{"model unknown type", KindModel, `{"types":["poem"],"route":[{"vendors":[{"vendor":"v1","vendor_model":"x"}]}]}`, "unknown type"},
		{"model no route", KindModel, `{"types":["chat"]}`, "route"},
		{"model empty tier", KindModel, `{"types":["chat"],"route":[{"vendors":[]}]}`, "needs at least one vendor"},
		{"model negative weight", KindModel, `{"types":["chat"],"route":[{"vendors":[{"vendor":"v1","vendor_model":"x","weight":-1}]}]}`, "weight"},
		{"model zero weight", KindModel, `{"types":["chat"],"route":[{"vendors":[{"vendor":"v1","vendor_model":"x","weight":0}]}]}`, ""},
		{"model no vendor name", KindModel, `{"types":["chat"],"route":[{"vendors":[{"vendor_model":"x"}]}]}`, "vendor"},
		{"model no vendor_model", KindModel, `{"types":["chat"],"route":[{"vendors":[{"vendor":"v1"}]}]}`, "vendor_model"},
		// vendor_model and service_tier reach the vendor: plain text, no control characters.
		{"model vendor_model with a control character", KindModel, `{"types":["chat"],"route":[{"vendors":[{"vendor":"v1","vendor_model":"x\u0001y"}]}]}`, "route[0].vendors[0].vendor_model: must be valid UTF-8 with no control characters"},
		{"model service_tier with a newline", KindModel, `{"types":["chat"],"route":[{"vendors":[{"vendor":"v1","vendor_model":"x","service_tier":"flex\n"}]}]}`, "route[0].vendors[0].service_tier: must be valid UTF-8 with no control characters"},
		{"model vendor_model and service_tier as text", KindModel, `{"types":["chat"],"route":[{"vendors":[{"vendor":"v1","vendor_model":"org/x y:1","service_tier":"flex"}]}]}`, ""},
		// follow and batch are gone: a family object follows a family, and lane replaces batch.
		{"model follow is gone", KindModel, `{"follow":"latest","types":["chat"],"route":[{"vendors":[{"vendor":"v1","vendor_model":"x"}]}]}`, "unknown field"},
		{"route vendor batch is gone", KindModel, `{"types":["chat"],"route":[{"vendors":[{"vendor":"v1","vendor_model":"x","batch":true}]}]}`, "unknown field"},
		{"model catalog ok", KindModel, `{"catalog":"acme/swift-3","types":["chat"],"route":[{"vendors":[{"vendor":"v1","vendor_model":"x"}]}]}`, ""},
		{"model catalog too long", KindModel, `{"catalog":"` + strings.Repeat("a", 257) + `","types":["chat"],"route":[{"vendors":[{"vendor":"v1","vendor_model":"x"}]}]}`, "catalog: must be at most 256 bytes"},

		// Lanes: "" (sync), sync, flex or batch, and each vendor at most once per lane in the whole route.
		{"route vendor lanes ok", KindModel, `{"types":["chat"],"route":[{"vendors":[{"vendor":"v1","vendor_model":"x","lane":"sync"},{"vendor":"v2","vendor_model":"x","lane":"flex"},{"vendor":"v3","vendor_model":"x","lane":"batch"}]}]}`, ""},
		{"route vendor bad lane", KindModel, `{"types":["chat"],"route":[{"vendors":[{"vendor":"v1","vendor_model":"x","lane":"fast"}]}]}`, `route[0].vendors[0].lane: must be sync, flex or batch, got "fast"`},
		{"route vendor twice in sync", KindModel, `{"types":["chat"],"route":[{"vendors":[{"vendor":"v1","vendor_model":"x"},{"vendor":"v1","vendor_model":"y","lane":"sync"}]}]}`, "route[0].vendors[1]: vendor v1 is in lane sync twice"},
		{"route vendor twice in sync across tiers", KindModel, `{"types":["chat"],"route":[{"vendors":[{"vendor":"v1","vendor_model":"x"}]},{"vendors":[{"vendor":"v1","vendor_model":"y"}]}]}`, "route[1].vendors[0]: vendor v1 is in lane sync twice"},
		{"route vendor twice in batch", KindModel, `{"types":["chat"],"route":[{"vendors":[{"vendor":"v1","vendor_model":"x","lane":"batch"},{"vendor":"v1","vendor_model":"y","lane":"batch"}]}]}`, "vendor v1 is in lane batch twice"},
		{"route vendor in sync and in batch", KindModel, `{"types":["chat"],"route":[{"vendors":[{"vendor":"v1","vendor_model":"x"},{"vendor":"v1","vendor_model":"x","lane":"batch","price":{"input":0.5,"output":2}}]}]}`, ""},
		// Speed: fast only, on the sync lane, with the entry's own price (the vendor's fast-mode rate), on a chat
		// model. Whether the vendor's adapter can send it needs the vendor: the store checks that.
		{"route vendor fast", KindModel, `{"types":["chat"],"route":[{"vendors":[{"vendor":"v1","vendor_model":"x","speed":"fast","price":{"input":8,"output":40}}]}]}`, ""},
		{"route vendor fast on the sync lane", KindModel, `{"types":["chat"],"route":[{"vendors":[{"vendor":"v1","vendor_model":"x","lane":"sync","speed":"fast","price":{"input":8,"output":40}}]}]}`, ""},
		{"route vendor bad speed", KindModel, `{"types":["chat"],"route":[{"vendors":[{"vendor":"v1","vendor_model":"x","speed":"turbo","price":{"input":8}}]}]}`, `route[0].vendors[0].speed: must be fast, got "turbo"`},
		{"route vendor fast with no price", KindModel, `{"types":["chat"],"price":{"input":4,"output":20},"route":[{"vendors":[{"vendor":"v1","vendor_model":"x","speed":"fast"}]}]}`, "route[0].vendors[0].speed: a fast entry needs its own price, the vendor's fast-mode rate"},
		{"route vendor fast on batch", KindModel, `{"types":["chat"],"route":[{"vendors":[{"vendor":"v1","vendor_model":"x","lane":"batch","speed":"fast","price":{"input":8}}]}]}`, "route[0].vendors[0].speed: fast mode serves live calls only, so it takes the sync lane, not batch"},
		{"route vendor fast on flex", KindModel, `{"types":["chat"],"route":[{"vendors":[{"vendor":"v1","vendor_model":"x","lane":"flex","speed":"fast","price":{"input":8}}]}]}`, "takes the sync lane, not flex"},
		{"route vendor fast on an embedding model", KindModel, `{"types":["embedding"],"route":[{"vendors":[{"vendor":"v1","vendor_model":"x","speed":"fast","price":{"input":8}}]}]}`, "route[0].vendors[0].speed: applies to chat calls only, and the model's types include no chat"},
		// A batch-only model is a valid spec: a live call on it fails when it resolves, not when it is written.
		{"route batch only", KindModel, `{"types":["chat"],"route":[{"vendors":[{"vendor":"v1","vendor_model":"x","lane":"batch"}]}]}`, ""},
		{"model bad capability level", KindModel, `{"types":["chat"],"capabilities":{"thinking_levels":["huge"]},"route":[{"vendors":[{"vendor":"v1","vendor_model":"x"}]}]}`, "thinking_levels"},
		{"model negative price", KindModel, `{"types":["chat"],"price":{"input":-1},"route":[{"vendors":[{"vendor":"v1","vendor_model":"x"}]}]}`, "price"},
		{"model negative limits", KindModel, `{"types":["chat"],"route":[{"vendors":[{"vendor":"v1","vendor_model":"x","limits":{"rpm":-1}}]}]}`, "limits"},
		{"model on ok", KindModel, `{"types":["chat"],"route":[{"vendors":[{"vendor":"v1","vendor_model":"x","on":{"timeout":"retry"}}]}]}`, ""},
		{"model on unknown kind", KindModel, `{"types":["chat"],"route":[{"vendors":[{"vendor":"v1","vendor_model":"x","on":{"oops":"retry"}}]}]}`, "unknown error kind"},
		{"model on unknown action", KindModel, `{"types":["chat"],"route":[{"vendors":[{"vendor":"v1","vendor_model":"x","on":{"timeout":"panic"}}]}]}`, "unknown action"},

		// Operation: group and a known type; unique variant names, weights >= 0, sum > 0.
		{"operation no group", KindOperation, `{"type":"chat"}`, "group"},
		{"operation bad group name", KindOperation, `{"group":"G 1","type":"chat"}`, "group"},
		{"operation no type", KindOperation, `{"group":"g1"}`, "type"},
		{"operation unknown type", KindOperation, `{"group":"g1","type":"poem"}`, "unknown type"},
		{"operation variants ok", KindOperation, `{"group":"g1","type":"chat","variants":[{"name":"a","weight":90},{"name":"b","weight":10}]}`, ""},
		{"operation variant zero weight", KindOperation, `{"group":"g1","type":"chat","variants":[{"name":"a","weight":100},{"name":"b","weight":0}]}`, ""},
		{"operation duplicate variant", KindOperation, `{"group":"g1","type":"chat","variants":[{"name":"a","weight":1},{"name":"a","weight":1}]}`, "duplicate"},
		{"operation unnamed variant", KindOperation, `{"group":"g1","type":"chat","variants":[{"weight":1}]}`, "name"},
		{"operation negative variant weight", KindOperation, `{"group":"g1","type":"chat","variants":[{"name":"a","weight":2},{"name":"b","weight":-1}]}`, "weight"},
		{"operation variant weights sum 0", KindOperation, `{"group":"g1","type":"chat","variants":[{"name":"a","weight":0}]}`, "more than 0"},

		// Override: at most one of operation and group, at least one of tenant and entity.
		{"override group and entity", KindOverride, `{"entity":"e1","group":"g1","settings":{}}`, ""},
		{"override both targets", KindOverride, `{"tenant":"t1","operation":"op1","group":"g1","settings":{}}`, "at most one"},
		{"override no target", KindOverride, `{"tenant":"t1","settings":{}}`, ""},
		{"override no tenant or entity", KindOverride, `{"operation":"op1","settings":{}}`, "tenant"},
		// A tenant or entity a call can never carry: calls trim X-Bobr-Tenant and X-Bobr-Entity.
		{"override tenant leading space", KindOverride, `{"tenant":" acme","settings":{}}`, "tenant: must be at most 256 bytes of plain text, with no space at either end"},
		{"override tenant trailing tab", KindOverride, `{"tenant":"acme\t","settings":{}}`, "tenant: must be at most 256 bytes"},
		{"override entity trailing space", KindOverride, `{"tenant":"acme","entity":"e1 ","settings":{}}`, "entity: must be at most 256 bytes"},
		{"override tenant control character", KindOverride, `{"tenant":"a\u0000b","settings":{}}`, "tenant: must be at most 256 bytes"},
		{"override tenant 257 bytes", KindOverride, `{"tenant":"` + strings.Repeat("t", 257) + `","settings":{}}`, "tenant: must be at most 256 bytes"},
		{"override tenant inner space", KindOverride, `{"tenant":"acme corp","settings":{}}`, ""},

		// Thinking must be on the ladder or empty, at every level.
		{"thinking empty", KindOperation, `{"group":"g1","type":"chat","settings":{"thinking":""}}`, ""},
		{"thinking max", KindOperation, `{"group":"g1","type":"chat","settings":{"thinking":"max"}}`, ""},
		{"thinking bad in operation", KindOperation, `{"group":"g1","type":"chat","settings":{"thinking":"extreme"}}`, "thinking"},
		{"thinking bad in variant", KindOperation, `{"group":"g1","type":"chat","variants":[{"name":"a","weight":1,"settings":{"thinking":"High"}}]}`, "thinking"},
		{"thinking bad in group", KindGroup, `{"settings":{"thinking":"extreme"}}`, "thinking"},
		{"thinking bad in override", KindOverride, `{"tenant":"t1","group":"g1","settings":{"thinking":"extreme"}}`, "thinking"},
		{"thinking bad in settings", KindSettings, `{"defaults":{"thinking":"extreme"}}`, "thinking"},

		// Other settings checks.
		{"settings bad model name", KindGroup, `{"settings":{"model":"Not A Name"}}`, "model"},
		{"settings negative max_tokens", KindGroup, `{"settings":{"max_tokens":-1}}`, "max_tokens"},
		{"settings negative temperature", KindGroup, `{"settings":{"temperature":-0.1}}`, "temperature"},
		{"settings prompt without name", KindGroup, `{"settings":{"prompt":{"label":"prod"}}}`, "prompt.name"},
		{"settings negative cache ttl", KindGroup, `{"settings":{"cache":{"response":true,"ttl_seconds":-1}}}`, "ttl_seconds"},
		{"settings bad webhook", KindSettings, `{"change_webhook_url":"not a url"}`, "change_webhook_url"},
		{"settings webhook secret ok", KindSettings, `{"change_webhook_url":"https://example.com/hook","webhook_secret_ref":"hook.key"}`, ""},
		{"settings bad webhook secret", KindSettings, `{"webhook_secret_ref":"Hook Key"}`, "webhook_secret_ref"},
		{"settings negative capture_days", KindSettings, `{"capture_days":-1}`, "capture_days"},

		// Settings members: a lowercase email or @domain, and a role of read, change or admin.
		{"members ok", KindSettings, `{"members":{"ana@example.com":"admin","@example.com":"read","bo.b+x@mail.example.org":"change"}}`, ""},
		{"members uppercase email", KindSettings, `{"members":{"Ana@example.com":"read"}}`, "members"},
		{"members no at", KindSettings, `{"members":{"example.com":"read"}}`, "members"},
		{"members bad domain", KindSettings, `{"members":{"@localhost":"read"}}`, "members"},
		{"members two ats", KindSettings, `{"members":{"a@b@example.com":"read"}}`, "members"},
		{"members space", KindSettings, `{"members":{"a b@example.com":"read"}}`, "members"},
		{"members call role", KindSettings, `{"members":{"@example.com":"call"}}`, "role"},
		{"members unknown role", KindSettings, `{"members":{"@example.com":"owner"}}`, "role"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := DecodeSpec(tc.kind, json.RawMessage(tc.spec))
			if tc.wantErr == "" {
				if err != nil {
					t.Fatalf("DecodeSpec: %v", err)
				}
				if got == nil {
					t.Fatal("DecodeSpec returned nil with no error")
				}
				return
			}
			if err == nil {
				t.Fatalf("DecodeSpec = %#v, want an error containing %q", got, tc.wantErr)
			}
			if got != nil {
				t.Errorf("DecodeSpec returned %#v with an error", got)
			}
			if !strings.Contains(err.Error(), tc.wantErr) {
				t.Errorf("error %q does not contain %q", err, tc.wantErr)
			}
		})
	}
}

func TestDecodeSpecTypes(t *testing.T) {
	cases := map[Kind]struct {
		spec string
		want any
	}{
		KindVendor:    {`{"adapter":"openai","base_url":"https://x.example"}`, &VendorSpec{Adapter: "openai", BaseURL: "https://x.example"}},
		KindModel:     {`{"types":["chat"],"route":[{"vendors":[{"vendor":"v1","vendor_model":"x"}]}]}`, &ModelSpec{Types: []OperationType{TypeChat}, Route: []Tier{{Vendors: []RouteVendor{{Vendor: "v1", VendorModel: "x"}}}}}},
		KindGroup:     {`{"owners":["o"]}`, &GroupSpec{Owners: []string{"o"}}},
		KindOperation: {`{"group":"g1","type":"embedding"}`, &OperationSpec{Group: "g1", Type: TypeEmbedding}},
		KindOverride:  {`{"tenant":"t","group":"g1","settings":{"max_tokens":5}}`, &OverrideSpec{Tenant: "t", Group: "g1", Settings: Settings{MaxTokens: 5}}},
		KindSettings:  {`{"capture_days":3}`, &SettingsSpec{CaptureDays: 3}},

		KindExperiment: {`{"operation":"op1","primary":{"metric":"cost_per_call"}}`, &ExperimentSpec{Operation: "op1", Primary: MetricRef{Metric: "cost_per_call"}}},

		// catalog: family, catalog_source
		KindFamily:        {`{"catalog_family":"acme/swift","current":"m1"}`, &FamilySpec{CatalogFamily: "acme/swift", Current: "m1"}},
		KindCatalogSource: {`{"kind":"seed"}`, &CatalogSourceSpec{Kind: "seed"}},

		// prompts: prompt, prompt_labels
		KindPrompt:       {`{"type":"text","text":"Hi {{name}}"}`, &PromptSpec{Type: "text", Text: "Hi {{name}}"}},
		KindPromptLabels: {`{"labels":{"production":1}}`, &PromptLabelsSpec{Labels: map[string]int64{"production": 1}}},

		// evals: rubric, judge, suite
		KindRubric: {`{"criteria":[{"name":"c1","question":"q","choices":[{"key":"yes","score":1},{"key":"no","score":0}],"ordinal":false}]}`,
			&RubricSpec{Criteria: []Criterion{{Name: "c1", Question: "q", Choices: []Choice{{Key: "yes", Score: 1}, {Key: "no", Score: 0}}}}}},
		KindJudge: {`{"rubric":"r1","kind":"classify","model":"m1"}`, &JudgeSpec{Rubric: "r1", Kind: JudgeClassify, Model: "m1"}},
		KindSuite: {`{"operation":"o1","dataset":"d1","scorers":[{"name":"s1","type":"regex","pattern":"x"}]}`,
			&SuiteSpec{Operation: "o1", Dataset: "d1", Scorers: []ScorerSpec{{Name: "s1", Type: ScorerRegex, Pattern: "x"}}}},

		// budgets: budget
		KindBudget: {`{"match":{"group":["g1"]},"limit":5}`, &BudgetSpec{Match: BudgetScope{Group: []string{"g1"}}, Limit: 5}},

		// observability: alert
		KindAlert: {`{"measure":"calls","window":"1h","condition":{"op":"<","value":1}}`,
			&AlertSpec{Measure: "calls", Window: "1h", Condition: Condition{Op: "<", Value: 1}}},

		// rate limits: rate_limit
		KindRateLimit: {`{"match":{"group":["g1"]},"rpm":5}`, &RateLimitSpec{Match: RateLimitScope{Group: []string{"g1"}}, RPM: 5}},
	}
	for _, kind := range AllKinds {
		tc, ok := cases[kind]
		if !ok {
			t.Fatalf("no case for kind %s", kind)
		}
		got, err := DecodeSpec(kind, json.RawMessage(tc.spec))
		if err != nil {
			t.Fatalf("%s: %v", kind, err)
		}
		if !reflect.DeepEqual(got, tc.want) {
			t.Errorf("%s: got %#v, want %#v", kind, got, tc.want)
		}
	}
}

func TestDecodeSpecListsEveryProblem(t *testing.T) {
	_, err := DecodeSpec(KindVendor, json.RawMessage(`{"adapter":"x","base_url":"y"}`))
	if err == nil || !strings.Contains(err.Error(), "adapter") || !strings.Contains(err.Error(), "base_url") {
		t.Fatalf("error %v should name adapter and base_url", err)
	}
}

func TestAuditKindsAreNotObjectKinds(t *testing.T) {
	for _, k := range []Kind{KindKey, KindSecret} {
		if slices.Contains(AllKinds, k) {
			t.Errorf("AllKinds holds %s; export and apply must skip it", k)
		}
		if _, err := DecodeSpec(k, json.RawMessage(`{}`)); err == nil {
			t.Errorf("DecodeSpec(%s) succeeded; it is not an object kind", k)
		}
	}
}

func TestCaptureOn(t *testing.T) {
	no := false
	tests := []struct {
		sensitive bool
		capture   *bool
		want      bool
	}{
		{false, nil, true},
		{false, &yes, true},
		{false, &no, false},
		{true, nil, false},
		{true, &yes, false},
	}
	for _, tc := range tests {
		r := &Resolved{Sensitive: tc.sensitive, Settings: Settings{Capture: tc.capture}}
		if got := r.CaptureOn(); got != tc.want {
			t.Errorf("sensitive=%v capture=%v: CaptureOn() = %v, want %v", tc.sensitive, tc.capture, got, tc.want)
		}
	}
}

func TestDefaultActionsCoverEveryErrorKind(t *testing.T) {
	kinds := []ErrorKind{ErrRateLimit, ErrServer, ErrTimeout, ErrEmptyOutput, ErrBadOutput, ErrBilling,
		ErrRefused, ErrAuth, ErrBadRequest, ErrCanceled, ErrCircuitOpen, ErrLimited, ErrContextLength, ErrUnavailable,
		ErrBudget, ErrExpired, ErrPrivacy}
	if len(DefaultActions) != len(kinds) {
		t.Errorf("DefaultActions has %d kinds, want %d", len(DefaultActions), len(kinds))
	}
	for _, k := range kinds {
		if _, ok := DefaultActions[k]; !ok {
			t.Errorf("DefaultActions has no action for %s", k)
		}
	}
}

func TestNewErrorKindsMoveOn(t *testing.T) {
	for _, k := range []ErrorKind{ErrContextLength, ErrUnavailable, ErrBudget, ErrExpired, ErrPrivacy} {
		if DefaultActions[k] != ActionNextVendor {
			t.Errorf("%s: %s, want next_vendor", k, DefaultActions[k])
		}
	}
}

func TestKnownType(t *testing.T) {
	if !KnownType(TypeChat) || !KnownType(TypeExternal) || KnownType("") || KnownType("embed") {
		t.Fatal("KnownType is wrong for chat, external, the empty type or embed")
	}
}

func TestErrorf(t *testing.T) {
	err := Errorf(ErrInvalid, "model %s has no route", "m1")
	if !errors.Is(err, ErrInvalid) || errors.Is(err, ErrNotFound) || err.Error() != "model m1 has no route" {
		t.Fatalf("Errorf: %v", err)
	}
}

func TestEffectiveRoute(t *testing.T) {
	a := RouteVendor{Vendor: "a", VendorModel: "a-1", Weight: 3, TimeoutMS: 5}
	b := RouteVendor{Vendor: "b", VendorModel: "b-1", Price: &Price{Input: 9}}
	c := RouteVendor{Vendor: "c", VendorModel: "c-1"}
	route := []Tier{{Vendors: []RouteVendor{a, b}}, {Vendors: []RouteVendor{c}}}

	got, err := EffectiveRoute("m1", route, nil)
	if err != nil || !reflect.DeepEqual(got, route) {
		t.Fatalf("no vendors: %+v %v", got, err)
	}
	// The vendors in the order given, one per tier, each with its own route settings.
	got, err = EffectiveRoute("m1", route, []string{"c", "a"})
	want := []Tier{{Vendors: []RouteVendor{c}}, {Vendors: []RouteVendor{a}}}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("c then a: %+v %v", got, err)
	}
	if !reflect.DeepEqual(route, []Tier{{Vendors: []RouteVendor{a, b}}, {Vendors: []RouteVendor{c}}}) {
		t.Fatal("EffectiveRoute changed the model's route")
	}
	_, err = EffectiveRoute("m1", route, []string{"a", "nope"})
	if !errors.Is(err, ErrInvalid) || err.Error() != "vendors names nope, which is not in the route of model m1" {
		t.Fatalf("a vendor outside the route: %v", err)
	}
}

// A live call runs on sync entries only: flex and batch entries are left out, and a tier with none left is dropped.
func TestEffectiveRouteKeepsSyncEntries(t *testing.T) {
	v1 := RouteVendor{Vendor: "v1", VendorModel: "m-1"}
	v1batch := RouteVendor{Vendor: "v1", VendorModel: "m-1", Lane: LaneBatch, Price: &Price{Input: 0.5}}
	v2flex := RouteVendor{Vendor: "v2", VendorModel: "m-1", Lane: LaneFlex}
	route := []Tier{{Vendors: []RouteVendor{v1, v1batch}}, {Vendors: []RouteVendor{v2flex}}}

	got, err := EffectiveRoute("m1", route, nil)
	if want := []Tier{{Vendors: []RouteVendor{v1}}}; err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("sync only: %+v %v", got, err)
	}
	got, err = EffectiveRoute("m1", route, []string{"v1"})
	if want := []Tier{{Vendors: []RouteVendor{v1}}}; err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("vendors v1: %+v %v", got, err)
	}
	// v2 serves only the flex lane, so a vendor order cannot name it.
	if _, err = EffectiveRoute("m1", route, []string{"v2"}); !errors.Is(err, ErrInvalid) ||
		err.Error() != "vendors names v2, which is not in the sync route of model m1" {
		t.Fatalf("vendors v2: %v", err)
	}
	if !reflect.DeepEqual(route, []Tier{{Vendors: []RouteVendor{v1, v1batch}}, {Vendors: []RouteVendor{v2flex}}}) {
		t.Fatal("EffectiveRoute changed the model's route")
	}

	_, err = EffectiveRoute("m1", []Tier{{Vendors: []RouteVendor{v1batch}}}, nil)
	if !errors.Is(err, ErrInvalid) || err.Error() != "model m1 has no sync route entry" {
		t.Fatalf("batch only: %v", err)
	}

	// With no other lane the route is returned as it is.
	plain := []Tier{{Vendors: []RouteVendor{v1}}, {Vendors: []RouteVendor{{Vendor: "v2", VendorModel: "m-1", Lane: LaneSync}}}}
	if got, err = EffectiveRoute("m1", plain, nil); err != nil || len(got) != 2 || &got[0] != &plain[0] {
		t.Fatalf("sync lanes only: %+v %v, want the same slice", got, err)
	}
}

func TestLaneOf(t *testing.T) {
	for lane, want := range map[string]string{"": LaneSync, LaneSync: LaneSync, LaneFlex: LaneFlex, LaneBatch: LaneBatch} {
		if got := (RouteVendor{Lane: lane}).LaneOf(); got != want {
			t.Errorf("LaneOf(%q) = %q, want %q", lane, got, want)
		}
	}
}

func TestNeedsAdmin(t *testing.T) {
	const op = `{"group":"g1","type":"chat","settings":{"model":"m1"}}`
	tests := []struct {
		name          string
		kind          Kind
		before, after string
		want          bool
	}{
		{"vendor write", KindVendor, ``, `{"adapter":"openai","base_url":"https://x.example"}`, true},
		{"settings write", KindSettings, `{}`, `{"capture_days":7}`, true},
		{"key and secret writes", KindKey, ``, `{"name":"ci","role":"read"}`, true},
		{"model write", KindModel, ``, `{"types":["chat"],"route":[]}`, false},
		{"operation model switch", KindOperation, op, `{"group":"g1","type":"chat","settings":{"model":"m2","thinking":"low"}}`, false},
		{"operation create, nothing about storing", KindOperation, `null`, op, false},
		{"operation delete, nothing about storing", KindOperation, op, ``, false},
		{"sensitive switched off", KindOperation, `{"group":"g1","type":"chat","sensitive":true}`, `{"group":"g1","type":"chat"}`, true},
		{"sensitive switched on", KindOperation, op, `{"group":"g1","type":"chat","sensitive":true}`, true},
		{"sensitive kept", KindOperation, `{"group":"g1","type":"chat","sensitive":true}`, `{"group":"g1","type":"chat","sensitive":true,"settings":{"model":"m2"}}`, false},
		{"a sensitive operation deleted", KindOperation, `{"group":"g1","type":"chat","sensitive":true}`, `null`, true},
		{"capture set on an operation", KindOperation, op, `{"group":"g1","type":"chat","settings":{"model":"m1","capture":true}}`, true},
		{"capture set on a variant", KindOperation, op, `{"group":"g1","type":"chat","variants":[{"name":"a","weight":1,"settings":{"capture":false}}]}`, true},
		{"capture kept on a variant", KindOperation,
			`{"group":"g1","type":"chat","variants":[{"name":"a","weight":1,"settings":{"capture":false}},{"name":"b","weight":1}]}`,
			`{"group":"g1","type":"chat","variants":[{"name":"b","weight":2},{"name":"a","weight":1,"settings":{"capture":false,"model":"m2"}}]}`, false},
		{"capture set on a group", KindGroup, `{}`, `{"settings":{"capture":false}}`, true},
		{"capture changed on an override", KindOverride, `{"tenant":"t1","group":"g1","settings":{"capture":false}}`, `{"tenant":"t1","group":"g1","settings":{"capture":true}}`, true},
		{"override without capture", KindOverride, ``, `{"tenant":"t1","group":"g1","settings":{"model":"m2"}}`, false},
		{"a spec that does not decode", KindOperation, op, `{"sensitive":"yes"}`, true},
	}
	for _, tc := range tests {
		if got := NeedsAdmin(tc.kind, json.RawMessage(tc.before), json.RawMessage(tc.after)); got != tc.want {
			t.Errorf("%s: NeedsAdmin = %v, want %v", tc.name, got, tc.want)
		}
	}
}

func TestVendorErrorMessage(t *testing.T) {
	var err error = &VendorError{Kind: ErrRateLimit, HTTPStatus: 429, Message: "slow down"}
	if got, want := err.Error(), "vendor error: rate_limit (HTTP 429): slow down"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
	err = &VendorError{Kind: ErrTimeout}
	if got, want := err.Error(), "vendor error: timeout"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

var uuidV7 = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-7[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$`)

func TestNewID(t *testing.T) {
	seen := map[string]bool{}
	prev := ""
	for i := 0; i < 1000; i++ {
		id := NewID()
		if !uuidV7.MatchString(id) {
			t.Fatalf("NewID() = %q, not a UUIDv7", id)
		}
		if seen[id] {
			t.Fatalf("NewID() repeated %q", id)
		}
		seen[id] = true
		// The first 15 hex digits hold the time, down to 1/4096 ms.
		if prefix := strings.ReplaceAll(id, "-", "")[:16]; prefix[:12]+prefix[13:] < prev {
			t.Fatalf("NewID() went back in time: %q after %q", id, prev)
		} else {
			prev = prefix[:12] + prefix[13:]
		}
	}
}

func TestNewIDTime(t *testing.T) {
	at := time.Date(2026, 3, 4, 5, 6, 7, 500_000_000, time.UTC)
	id := newID(at)
	ms := at.UnixMilli()
	want := []byte{byte(ms >> 40), byte(ms >> 32), byte(ms >> 24), byte(ms >> 16), byte(ms >> 8), byte(ms)}
	if got := strings.ReplaceAll(id, "-", "")[:12]; got != hex.EncodeToString(want) {
		t.Errorf("time bits = %s, want %x", got, want)
	}
	if newID(at) >= newID(at.Add(time.Microsecond)) {
		t.Error("an ID made 1µs later does not sort after")
	}
}

func TestValidateSettings(t *testing.T) {
	err := ValidateSettings(Settings{MaxTokens: -1})
	if !errors.Is(err, ErrInvalid) || err.Error() != "settings.max_tokens: must be >= 0" {
		t.Fatalf("ValidateSettings(max_tokens -1) = %v", err)
	}
	if err := ValidateSettings(Settings{Model: "small-2"}); err != nil {
		t.Fatalf("ValidateSettings(model small-2) = %v", err)
	}
}

// A long vendor order is checked in time linear in its length: a change key can send one of about a million
// names, and a check of each name against the ones before it took minutes of CPU.
func TestValidateSettingsLongVendorOrder(t *testing.T) {
	vendors := make([]string, 100_000)
	for i := range vendors {
		vendors[i] = fmt.Sprintf("v%d", i)
	}
	start := time.Now()
	err := ValidateSettings(Settings{Vendors: vendors})
	if took := time.Since(start); took > 5*time.Second {
		t.Fatalf("checking %d vendors took %v", len(vendors), took)
	}
	if err != nil {
		t.Fatalf("ValidateSettings(%d distinct vendors) = %v", len(vendors), err)
	}
	err = ValidateSettings(Settings{Vendors: []string{"a", "b", "a"}})
	if err == nil || err.Error() != "settings.vendors[2]: vendor a is listed twice" {
		t.Fatalf("ValidateSettings(a, b, a) = %v", err)
	}
}
