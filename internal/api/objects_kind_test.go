// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
)

// TestObjectKindNamesEveryKind checks that the error for an unknown kind names every kind of core.AllKinds, so a new
// kind shows up there with no edit.
func TestObjectKindNamesEveryKind(t *testing.T) {
	r := httptest.NewRequest("GET", "/admin/v1/objects/vendors", nil)
	r.SetPathValue("kind", "vendors")
	_, err := objectKind(r)
	if err == nil {
		t.Fatal("objectKind(vendors): no error")
	}
	if want := `unknown kind "vendors"; an object kind is one of ` + core.JoinKinds(core.AllKinds); err.Error() != want {
		t.Errorf("objectKind(vendors): %q, want %q", err, want)
	}
	for _, k := range core.AllKinds {
		if !strings.Contains(err.Error(), string(k)) {
			t.Errorf("objectKind(vendors): %q does not name %s", err, k)
		}
	}
	for _, k := range core.AllKinds {
		r.SetPathValue("kind", string(k))
		if got, err := objectKind(r); got != k || err != nil {
			t.Errorf("objectKind(%s) = %q, %v", k, got, err)
		}
	}
}
