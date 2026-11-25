// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package core

import (
	"encoding/json"
	"testing"
)

func TestNeedsAdminTenancy(t *testing.T) {
	const (
		model     = `{"types":["chat"],"route":[{"vendors":[{"vendor":"v1","vendor_model":"x"}]}]}`
		modelZDR  = `{"types":["chat"],"route":[{"vendors":[{"vendor":"v1","vendor_model":"x","privacy":{"zdr":"account","evidence":"contract"}}]}]}`
		modelZDR2 = `{"route":[{"vendors":[{"privacy":{"evidence":"contract","zdr":"account"},"vendor_model":"x","vendor":"v1"}]}],"types":["chat"]}`
		op        = `{"group":"g1","type":"chat","settings":{"model":"m1"}}`
		opZDR     = `{"group":"g1","type":"chat","settings":{"model":"m1","privacy":{"zdr":true}}}`
		opVariant = `{"group":"g1","type":"chat","variants":[{"name":"a","weight":1,"settings":{"privacy":{"zdr":true}}},{"name":"b","weight":1}]}`
	)
	tests := []struct {
		name          string
		kind          Kind
		before, after string
		want          bool
	}{
		{"a model route entry gains privacy", KindModel, model, modelZDR, true},
		{"a model route entry loses privacy", KindModel, modelZDR, model, true},
		{"a model created with a claim", KindModel, ``, modelZDR, true},
		{"a model with a claim deleted", KindModel, modelZDR, `null`, true},
		{"a model claim written again in another key order", KindModel, modelZDR, modelZDR2, false},
		{"a model gains an entry with no claim", KindModel, model,
			`{"types":["chat"],"route":[{"vendors":[{"vendor":"v1","vendor_model":"x"}]},{"vendors":[{"vendor":"v2","vendor_model":"y"}]}]}`, false},
		{"a model created with no claim", KindModel, ``, model, false},
		{"an operation's privacy set", KindOperation, op, opZDR, false},
		{"an operation's privacy changed", KindOperation, opZDR, `{"group":"g1","type":"chat","settings":{"model":"m1","privacy":{"no_training":true}}}`, true},
		{"an operation's privacy dropped", KindOperation, opZDR, op, true},
		{"a variant's privacy set", KindOperation, op, opVariant, false},
		{"a variant's privacy changed", KindOperation, opVariant,
			`{"group":"g1","type":"chat","variants":[{"name":"a","weight":1,"settings":{"privacy":{"regions":["eu"]}}},{"name":"b","weight":1}]}`, true},
		{"variants reordered, privacy kept", KindOperation, opVariant,
			`{"group":"g1","type":"chat","variants":[{"name":"b","weight":3},{"name":"a","weight":1,"settings":{"model":"m2","privacy":{"zdr":true}}}]}`, false},
		{"a group's privacy set", KindGroup, `{}`, `{"settings":{"privacy":{"zdr":true}}}`, false},
		{"an override's privacy changed", KindOverride, `{"tenant":"t1","group":"g1","settings":{"privacy":{"zdr":true}}}`,
			`{"tenant":"t1","group":"g1","settings":{"privacy":{"zdr":true,"no_training":true}}}`, false},
		{"an override created with privacy", KindOverride, ``, `{"tenant":"t1","group":"g1","settings":{"privacy":{"zdr":true}}}`, false},
		{"only max_tokens changed", KindOperation, opZDR, `{"group":"g1","type":"chat","settings":{"model":"m1","max_tokens":5,"privacy":{"zdr":true}}}`, false},
		{"only tenant_keys changed", KindOperation, op, `{"group":"g1","type":"chat","settings":{"model":"m1","tenant_keys":"required"}}`, false},
		{"tenant_keys on a group", KindGroup, `{}`, `{"settings":{"tenant_keys":"off"}}`, false},
		{"the capture rule still holds", KindOperation, op, `{"group":"g1","type":"chat","sensitive":true,"settings":{"model":"m1"}}`, true},
		{"a model spec that does not decode", KindModel, model, `{"route":"x"}`, true},
		{"an operation privacy that is not an object", KindOperation, op, `{"group":"g1","type":"chat","settings":{"model":"m1","privacy":"zdr"}}`, true},
		{"an operation spec that does not decode", KindOperation, op, `{"variants":{"name":"a"}}`, true},
		{"an operation spec that is not JSON", KindOperation, op, `{"settings":`, true},
	}
	for _, tc := range tests {
		if got := NeedsAdmin(tc.kind, json.RawMessage(tc.before), json.RawMessage(tc.after)); got != tc.want {
			t.Errorf("%s: NeedsAdmin = %v, want %v", tc.name, got, tc.want)
		}
	}
}

// TestTenancyNeedsAdminKinds: the rule answers only for the kinds a change key may write; the rest need admin anyway.
func TestTenancyNeedsAdminKinds(t *testing.T) {
	zdr := json.RawMessage(`{"privacy":{"zdr":"account"}}`)
	for _, kind := range []Kind{KindVendor, KindSettings, KindKey, KindSecret, KindPick, KindTenantKey} {
		if tenancyNeedsAdmin(kind, nil, zdr) {
			t.Errorf("tenancyNeedsAdmin(%s) = true; only model, group, operation and override answer", kind)
		}
	}
	if !tenancyNeedsAdmin(KindModel, nil, json.RawMessage(`{"route":5}`)) {
		t.Error("a model spec that does not decode does not need admin")
	}
}
