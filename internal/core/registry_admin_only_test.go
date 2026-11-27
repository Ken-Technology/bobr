// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package core

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"
)

// adminOnlySpec is a settings spec whose admin_only holds names.
func adminOnlySpec(t *testing.T, names []string) json.RawMessage {
	t.Helper()
	b, err := json.Marshal(map[string]any{"admin_only": names})
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// Valid names decode in order, a name that matches no object included.
func TestSettingsAdminOnlyValid(t *testing.T) {
	got, err := DecodeSpec(KindSettings, json.RawMessage(`{"admin_only":["support.private","billing"]}`))
	if err != nil {
		t.Fatal(err)
	}
	if s := got.(*SettingsSpec); !slices.Equal(s.AdminOnly, []string{"support.private", "billing"}) {
		t.Fatalf("admin_only %q", s.AdminOnly)
	}
	got, err = DecodeSpec(KindSettings, json.RawMessage(`{"admin_only":["future.op"]}`))
	if err != nil {
		t.Fatalf("a name that matches nothing: %v", err)
	}
	if s := got.(*SettingsSpec); !slices.Equal(s.AdminOnly, []string{"future.op"}) {
		t.Fatalf("admin_only %q", s.AdminOnly)
	}
}

// A name that is not an object name is refused, naming the entry and the name.
func TestSettingsAdminOnlyBadName(t *testing.T) {
	_, err := DecodeSpec(KindSettings, json.RawMessage(`{"admin_only":["Support Private"]}`))
	if err == nil {
		t.Fatal("decoded a bad name")
	}
	if msg := err.Error(); !strings.Contains(msg, "admin_only[0]") || !strings.Contains(msg, "Support Private") {
		t.Fatalf("error %q, want admin_only[0] and the name", msg)
	}
	for _, bad := range []string{"", "-lead", strings.Repeat("a", 129)} {
		if _, err := DecodeSpec(KindSettings, adminOnlySpec(t, []string{"ok", bad})); err == nil ||
			!strings.Contains(err.Error(), "admin_only[1]") {
			t.Fatalf("name %q: %v, want an error naming admin_only[1]", bad, err)
		}
	}
}

// At most 200 names.
func TestSettingsAdminOnlyCap(t *testing.T) {
	names := make([]string, 0, MaxAdminOnly+1)
	for i := range MaxAdminOnly {
		names = append(names, fmt.Sprintf("op-%d", i))
	}
	if _, err := DecodeSpec(KindSettings, adminOnlySpec(t, names)); err != nil {
		t.Fatalf("%d names: %v", len(names), err)
	}
	names = append(names, "one-more")
	_, err := DecodeSpec(KindSettings, adminOnlySpec(t, names))
	if err == nil {
		t.Fatalf("%d names decoded", len(names))
	}
	if msg := err.Error(); !strings.Contains(msg, "admin_only") || !strings.Contains(msg, "200") {
		t.Fatalf("error %q, want admin_only and 200", msg)
	}
}

// A spec without the field encodes back without it, so existing exports do not change.
func TestSettingsAdminOnlyOmitted(t *testing.T) {
	got, err := DecodeSpec(KindSettings, json.RawMessage(`{"capture_days":7}`))
	if err != nil {
		t.Fatal(err)
	}
	b, err := json.Marshal(got)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(b), "admin_only") {
		t.Fatalf("encoded %s, want no admin_only", b)
	}
	b, err = json.Marshal(SettingsSpec{AdminOnly: []string{}})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(b), "admin_only") {
		t.Fatalf("an empty list encoded as %s, want no admin_only", b)
	}
}

// Past the cap the names are not checked one by one, so a long list of bad names gives one problem, not one each.
func TestSettingsAdminOnlyCapStopsNameChecks(t *testing.T) {
	names := make([]string, MaxAdminOnly+1) // every name "" is bad
	_, err := DecodeSpec(KindSettings, adminOnlySpec(t, names))
	if err == nil {
		t.Fatalf("%d bad names decoded", len(names))
	}
	if msg := err.Error(); !strings.Contains(msg, "at most 200") || strings.Contains(msg, "admin_only[") {
		t.Fatalf("error %.300q, want only the cap problem", msg)
	}
}
