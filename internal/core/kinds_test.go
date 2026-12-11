// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package core

import (
	"slices"
	"testing"
)

// TestKindLists checks the shared kind lists: no kind is in both lists or twice in one, and every kind a change key
// may write is a registry kind.
func TestKindLists(t *testing.T) {
	seen := map[Kind]string{}
	for _, l := range []struct {
		name  string
		kinds []Kind
	}{{"AllKinds", AllKinds}, {"ChangeOnlyKinds", ChangeOnlyKinds}} {
		for _, k := range l.kinds {
			if in, ok := seen[k]; ok {
				t.Errorf("kind %s is in %s and in %s", k, in, l.name)
			}
			seen[k] = l.name
		}
	}
	for k := range changeRoleKinds {
		if !slices.Contains(AllKinds, k) {
			t.Errorf("changeRoleKinds holds %s, which is not in AllKinds", k)
		}
	}
	if got := JoinKinds(AllKinds[:2], ChangeOnlyKinds[:1]); got != string(AllKinds[0])+", "+string(AllKinds[1])+", "+string(ChangeOnlyKinds[0]) {
		t.Errorf("JoinKinds = %q", got)
	}
	for k, want := range map[Kind]string{KindPrompt: "a prompt change", KindOrigin: "an origin change",
		KindOverride: "an override change", KindKey: "a key change"} {
		if got := AKindChange(k); got != want {
			t.Errorf("AKindChange(%s) = %q, want %q", k, got, want)
		}
	}
}

// TestNeedsAdminByKind checks that NeedsAdmin answers by kind as it did before the kinds became a list: a write that
// changes nothing about storing needs admin on vendor, settings, key and secret only.
func TestNeedsAdminByKind(t *testing.T) {
	for _, c := range []struct {
		kind Kind
		want bool
	}{
		{KindSettings, true},
		{KindVendor, true},
		{KindModel, false},
		{KindGroup, false},
		{KindOperation, false},
		{KindOverride, false},
		{KindKey, true},
		{KindSecret, true},
	} {
		if got := NeedsAdmin(c.kind, nil, []byte(`{}`)); got != c.want {
			t.Errorf("NeedsAdmin(%s) = %v, want %v", c.kind, got, c.want)
		}
	}
}
