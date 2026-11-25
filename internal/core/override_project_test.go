// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package core

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

// TestOverrideProjectWide: an override may name neither an operation nor a group, and then applies to its tenant
// or entity across the project. It still needs a tenant or an entity, and may not name both targets.
func TestOverrideProjectWide(t *testing.T) {
	got, err := DecodeSpec(KindOverride, json.RawMessage(`{"tenant":"t-eu","settings":{"privacy":{"regions":["eu"]}}}`))
	if err != nil {
		t.Fatalf("a project-wide override: %v", err)
	}
	want := &OverrideSpec{Tenant: "t-eu", Settings: Settings{Privacy: &PrivacyNeed{Regions: []string{"eu"}}}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("decoded %+v, want %+v", got, want)
	}
	if _, err := DecodeSpec(KindOverride, json.RawMessage(`{"entity":"e1","settings":{"max_tokens":5}}`)); err != nil {
		t.Errorf("a project-wide entity override: %v", err)
	}
	for spec, msg := range map[string]string{
		`{"tenant":"t-eu","operation":"support.reply","group":"support","settings":{}}`: "set at most one of operation and group",
		`{"settings":{"privacy":{"zdr":true}}}`:                                         "set at least one of tenant and entity",
		`{"group":"support","settings":{}}`:                                             "set at least one of tenant and entity",
	} {
		// DecodeSpec's errors carry no kind; the store answers each as ErrInvalid.
		if _, err := DecodeSpec(KindOverride, json.RawMessage(spec)); err == nil || !strings.Contains(err.Error(), msg) {
			t.Errorf("%s: %v, want %q", spec, err, msg)
		}
	}
}
