// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package core

import (
	"encoding/json"
	"reflect"
	"testing"
)

// ReadSkippedPrivacy reads an object DecodeSpec refuses for its privacy requirement only: unknown fields around it
// are allowed, and the requirement itself must decode strictly and validate, or the object is unreadable.
func TestReadSkippedPrivacy(t *testing.T) {
	eu := &PrivacyNeed{Regions: []string{"eu"}}
	for _, c := range []struct {
		kind Kind
		spec string
		want SkippedPrivacy
	}{
		// What a newer bobr or a rollback leaves: a field this binary does not know, beside a requirement it does.
		{KindOverride, `{"tenant":"t-eu","settings":{"privacy":{"regions":["eu"]},"from_a_newer_bobr":1},"field_from_a_newer_bobr":"x"}`,
			SkippedPrivacy{Match: OverrideSpec{Tenant: "t-eu"}, Need: eu}},
		{KindOverride, `{"entity":"e1","operation":"support.reply","group":"support","settings":{"privacy":{"zdr":true}},"x":1}`,
			SkippedPrivacy{Match: OverrideSpec{Entity: "e1", Operation: "support.reply", Group: "support"}, Need: &PrivacyNeed{ZDR: true}}},
		{KindGroup, `{"settings":{"privacy":{"no_training":true}},"x":1}`, SkippedPrivacy{Need: &PrivacyNeed{NoTraining: true}}},
		{KindSettings, `{"defaults":{"privacy":{"zdr":true}},"x":1}`, SkippedPrivacy{Need: &PrivacyNeed{ZDR: true}}},
		// No requirement: nothing to narrow, and nothing unreadable.
		{KindOverride, `{"tenant":"t1","settings":{"max_tokens":5},"x":1}`, SkippedPrivacy{Match: OverrideSpec{Tenant: "t1"}}},
		{KindGroup, `{"settings":{"privacy":null},"x":1}`, SkippedPrivacy{}},
		{KindSettings, `{"members":{"a@example.com":"admin"},"x":1}`, SkippedPrivacy{}},
		// The requirement does not read: a field it does not know may narrow it, or a value is not one it accepts.
		{KindOverride, `{"tenant":"t-eu","settings":{"privacy":{"regions":["eu"],"hipaa":true}}}`,
			SkippedPrivacy{Match: OverrideSpec{Tenant: "t-eu"}, Unreadable: true}},
		{KindGroup, `{"settings":{"privacy":{"regions":["EU West"]}}}`, SkippedPrivacy{Unreadable: true}},
		{KindSettings, `{"defaults":{"privacy":"zdr"}}`, SkippedPrivacy{Unreadable: true}},
		// The match does not read either: the override reaches every call.
		{KindOverride, `{"tenant":["t-eu"],"settings":{"privacy":{"regions":["eu"]}}}`, SkippedPrivacy{Unreadable: true}},
		{KindOverride, `{"tenant":"t-eu","settings":[]}`, SkippedPrivacy{Unreadable: true}},
		{KindOverride, `null`, SkippedPrivacy{Unreadable: true}},
	} {
		got, ok := ReadSkippedPrivacy(c.kind, "x", json.RawMessage(c.spec))
		c.want.Kind, c.want.Name = c.kind, "x"
		if !ok || !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s %s:\n got %+v %v\nwant %+v", c.kind, c.spec, got, ok, c.want)
		}
	}
	for _, kind := range []Kind{KindVendor, KindModel, KindOperation, KindExperiment, KindBudget} {
		if got, ok := ReadSkippedPrivacy(kind, "x", json.RawMessage(`{"settings":{"privacy":{"zdr":true}}}`)); ok {
			t.Errorf("%s: %+v, want not ok", kind, got)
		}
	}
}
