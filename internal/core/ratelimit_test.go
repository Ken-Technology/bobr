// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package core

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
)

func TestRateLimitSpecDecodes(t *testing.T) {
	got, err := DecodeSpec(KindRateLimit, json.RawMessage(
		`{"match":{"group":["support"]},"split_by":["tenant"],"rpm":60,"bucket_limits":{"acme":600,"staff":0},"wait_ms":30000}`))
	if err != nil {
		t.Fatal(err)
	}
	s := got.(*RateLimitSpec).Defaults()
	if s.RPM != 60 || s.BucketLimits["acme"] != 600 || s.WaitMS != 30000 || s.Mode != RateLimitEnforce || s.NoTenant != RateLimitSkip {
		t.Fatalf("spec %+v", s)
	}
}

// Each bad spec is refused with its own message.
func TestRateLimitSpecRefused(t *testing.T) {
	many := map[string]int{}
	for i := range MaxRateLimitBucketKeys + 1 {
		many[fmt.Sprintf("t%d", i)] = 1
	}
	manyJSON, _ := json.Marshal(many)
	for _, tc := range []struct{ spec, want string }{
		{`{}`, "rpm: must be above 0"},
		{`{"rpm":0}`, "rpm: must be above 0"},
		{`{"rpm":10,"split_by":["vendor"]}`, `split_by: unknown dimension "vendor"; use group, model, operation or tenant`},
		{`{"rpm":10,"split_by":["tenant","model"]}`, "split_by: names at most one dimension, got 2"},
		{`{"rpm":10,"bucket_limits":{"acme":5}}`, "bucket_limits: needs exactly one split_by dimension, got 0"},
		{`{"rpm":10,"split_by":["tenant"],"bucket_limits":{"acme":-1}}`, `bucket_limits: the limit of "acme" must be 0 (not limited) or more`},
		{`{"rpm":10,"split_by":["tenant"],"bucket_limits":{"a,b":5}}`, `bucket_limits: key "a,b" must be 1 to 128 printable characters with no comma`},
		{`{"rpm":10,"split_by":["tenant"],"bucket_limits":` + string(manyJSON) + `}`, "bucket_limits: may hold at most 10000 keys, got 10001"},
		{`{"rpm":10,"wait_ms":120001}`, "wait_ms: must be 0 to 120000, got 120001"},
		{`{"rpm":10,"no_tenant":"count"}`, "no_tenant: needs split_by [tenant]"},
		{`{"rpm":10,"split_by":["tenant"],"no_tenant":"drop"}`, `no_tenant: must be skip or count, got "drop"`},
		{`{"rpm":10,"mode":"shadow"}`, `mode: must be enforce or observe, got "shadow"`},
		{`{"rpm":10,"at":"vendor"}`, `at: must be call or entry, got "vendor"`},
		{`{"rpm":10,"at":"entry","wait_ms":1000}`, "wait_ms: must be 0 with at entry: a full bucket leaves the entry out, and the call moves on at once"},
		{`{"rpm":10,"at":"entry","mode":"observe"}`, "mode: must be enforce with at entry"},
		{`{"rpm":1.5,"at":"entry"}`, "rpm"},
		{`{"rpm":-600,"at":"entry"}`, "rpm: must be above 0"},
		{`{"rpm":10,"at":"entry","split_by":["tenant"],"bucket_limits":{"acme":-1}}`, `bucket_limits: the limit of "acme" must be 0 (not limited) or more`},
		{`{"rpm":10,"at":"entry","split_by":["tenant"],"bucket_limits":{"acme":2.5}}`, "bucket_limits"},
		{`{"rpm":10,"match":{"group":["g1"]},"exclude":{"group":["g1"]}}`, "match.group: match.group and exclude.group both name g1"},
		{`{"rpm":10,"match":{"vendor":["v1"]}}`, `unknown field "vendor"`},
		{`{"rpm":10,"note":"` + strings.Repeat("x", 501) + `"}`, "note: at most 500 characters"},
	} {
		_, err := DecodeSpec(KindRateLimit, json.RawMessage(tc.spec))
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%.60s: error %v, want it to contain %q", tc.spec, err, tc.want)
		}
	}
}

// Bucket names the call's bucket and its requests a minute, and says whether the limit counts it.
func TestRateLimitBucket(t *testing.T) {
	s := RateLimitSpec{Match: RateLimitScope{Group: []string{"support"}}, Exclude: RateLimitScope{Operation: []string{"support.free"}},
		SplitBy: []BudgetDim{BudgetDimTenant}, RPM: 60, BucketLimits: map[string]int{"big": 600, "staff": 0}}.Defaults()
	for _, tc := range []struct {
		call    RateLimitCall
		bucket  string
		rpm     int
		counted bool
	}{
		{RateLimitCall{Group: "support", Operation: "support.reply", Tenant: "acme"}, "tenant=acme", 60, true},
		{RateLimitCall{Group: "support", Operation: "support.reply", Tenant: "big"}, "tenant=big", 600, true},
		{RateLimitCall{Group: "support", Operation: "support.reply", Model: "small-1", Tenant: "acme"}, "tenant=acme", 60, true},
		{RateLimitCall{Group: "support", Operation: "support.reply", Tenant: "staff"}, "", 0, false}, // bucket_limits 0: not limited
		{RateLimitCall{Group: "support", Operation: "support.reply"}, "", 0, false},                  // no tenant, no_tenant skip
		{RateLimitCall{Group: "support", Operation: "support.free", Tenant: "acme"}, "", 0, false},   // excluded
		{RateLimitCall{Group: "drafts", Operation: "drafts.write", Tenant: "acme"}, "", 0, false},    // not matched
	} {
		b, rpm, ok := s.Bucket(tc.call)
		if b != tc.bucket || rpm != tc.rpm || ok != tc.counted {
			t.Errorf("%+v: got %q %d %v, want %q %d %v", tc.call, b, rpm, ok, tc.bucket, tc.rpm, tc.counted)
		}
	}
	s.NoTenant = RateLimitCount
	if b, rpm, ok := s.Bucket(RateLimitCall{Group: "support", Operation: "support.reply"}); b != "tenant=" || rpm != 60 || !ok {
		t.Errorf("no tenant, count: got %q %d %v", b, rpm, ok)
	}
	one := RateLimitSpec{RPM: 5}.Defaults()
	if b, rpm, ok := one.Bucket(RateLimitCall{Operation: "x"}); b != "" || rpm != 5 || !ok {
		t.Errorf("no split_by: got %q %d %v", b, rpm, ok)
	}
	byModel := RateLimitSpec{SplitBy: []BudgetDim{BudgetDimModel}, RPM: 5, BucketLimits: map[string]int{"big-1": 50}}.Defaults()
	if b, rpm, ok := byModel.Bucket(RateLimitCall{Model: "big-1", Tenant: "acme"}); b != "model=big-1" || rpm != 50 || !ok {
		t.Errorf("split by model: got %q %d %v", b, rpm, ok)
	}
	if b, rpm, ok := byModel.Bucket(RateLimitCall{Model: "small-1"}); b != "model=small-1" || rpm != 5 || !ok {
		t.Errorf("split by model, no tenant: got %q %d %v", b, rpm, ok)
	}
}

// An exclude takes out only the calls every one of its set fields selects, as match does; an empty one takes out none.
func TestRateLimitBucketExcludeFieldsAreAND(t *testing.T) {
	s := RateLimitSpec{Match: RateLimitScope{Group: []string{"support"}},
		Exclude: RateLimitScope{Operation: []string{"support.free"}, Tenant: []string{"staff"}}, RPM: 60}.Defaults()
	for _, tc := range []struct {
		call    RateLimitCall
		counted bool
	}{
		{RateLimitCall{Group: "support", Operation: "support.free", Tenant: "staff"}, false}, // both fields select it
		{RateLimitCall{Group: "support", Operation: "support.free", Tenant: "acme"}, true},   // only operation selects it
		{RateLimitCall{Group: "support", Operation: "support.reply", Tenant: "staff"}, true}, // only tenant selects it
		{RateLimitCall{Group: "support", Operation: "support.reply", Tenant: "acme"}, true},  // neither selects it
	} {
		if _, _, ok := s.Bucket(tc.call); ok != tc.counted {
			t.Errorf("%+v: counted %v, want %v", tc.call, ok, tc.counted)
		}
	}
	empty := RateLimitSpec{Match: RateLimitScope{Group: []string{"support"}}, RPM: 60}.Defaults()
	if b, rpm, ok := empty.Bucket(RateLimitCall{Group: "support", Operation: "support.free", Tenant: "staff"}); b != "" || rpm != 60 || !ok {
		t.Errorf("empty exclude: got %q %d %v, want it counted", b, rpm, ok)
	}
}

// A rate limit at entry decodes with its split, overrides and no_tenant; at call is the same as no at.
func TestRateLimitSpecAt(t *testing.T) {
	got, err := DecodeSpec(KindRateLimit, json.RawMessage(
		`{"split_by":["tenant"],"rpm":600,"bucket_limits":{"acme":1200,"staff":0},"no_tenant":"count","at":"entry"}`))
	if err != nil {
		t.Fatal(err)
	}
	if s := got.(*RateLimitSpec); !s.AtEntry() || s.RPM != 600 || s.BucketLimits["acme"] != 1200 {
		t.Fatalf("spec %+v", s)
	}
	for _, spec := range []string{`{"rpm":10}`, `{"rpm":10,"at":"call","wait_ms":1000,"mode":"observe"}`} {
		got, err := DecodeSpec(KindRateLimit, json.RawMessage(spec))
		if err != nil {
			t.Fatalf("%s: %v", spec, err)
		}
		if got.(*RateLimitSpec).AtEntry() {
			t.Fatalf("%s: at entry", spec)
		}
	}
}

// Defaults fills mode and no_tenant and keeps what is set.
func TestRateLimitDefaults(t *testing.T) {
	s := RateLimitSpec{RPM: 1}.Defaults()
	if s.Mode != RateLimitEnforce || s.NoTenant != RateLimitSkip {
		t.Fatalf("defaults %+v", s)
	}
	s = RateLimitSpec{RPM: 1, Mode: RateLimitObserve, NoTenant: RateLimitCount}.Defaults()
	if s.Mode != RateLimitObserve || s.NoTenant != RateLimitCount {
		t.Fatalf("set values %+v", s)
	}
}

// The header names the limit, its bucket when it has one, its rate and what it did.
func TestFormatRateLimitHeader(t *testing.T) {
	if got := FormatRateLimitHeader(&RateLimitMark{Action: RateLimitWaited, Name: "all", RPM: 5}); got != `name="all", rpm=5, action=waited` {
		t.Fatalf("got %q", got)
	}
	m := &RateLimitMark{Action: RateLimitRefused, Name: "per-tenant", Bucket: `tenant=a"b`, RPM: 60}
	if got := FormatRateLimitHeader(m); got != `name="per-tenant", bucket="tenant=a\"b", rpm=60, action=refused` {
		t.Fatalf("got %q", got)
	}
	if FormatRateLimitHeader(nil) != "" {
		t.Fatal("nil mark")
	}
}
