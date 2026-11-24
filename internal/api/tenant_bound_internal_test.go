// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
)

func TestTenantAllowed(t *testing.T) {
	unbound := core.Principal{Project: "demo", Name: "app", Kind: "key", Role: core.RoleCall}
	for _, tenant := range []string{"", "acme", "beta"} {
		if !tenantAllowed(unbound, tenant) {
			t.Errorf("an unbound key may not act for tenant %q", tenant)
		}
	}
	bound := unbound
	bound.Tenant = "acme"
	for tenant, want := range map[string]bool{"acme": true, "beta": false, "": false} {
		if got := tenantAllowed(bound, tenant); got != want {
			t.Errorf("a key bound to acme, tenant %q: %v, want %v", tenant, got, want)
		}
	}

	// The stubs task 10 fills: nothing is refused yet.
	in := CallInput{Principal: bound, Tenant: "beta"}
	if err := checkTenantBound(&in); err != nil || in.Tenant != "beta" {
		t.Errorf("checkTenantBound = %v, tenant %q", err, in.Tenant)
	}
	if !tenantBoundRoute(Route{Pattern: "GET /admin/v1/tenant-keys", Role: core.RoleRead}, bound) {
		t.Error("tenantBoundRoute refuses a route")
	}

	var rf *core.Refusal
	if !errors.As(error(errTenantBound), &rf) || rf.Status != http.StatusForbidden || rf.Code != "forbidden" || rf.Kind != core.ErrBadRequest {
		t.Errorf("errTenantBound = %+v", errTenantBound)
	}
	if status, code := callErrorStatus(errTenantBound); status != http.StatusForbidden || code != "forbidden" {
		t.Errorf("callErrorStatus(errTenantBound) = %d %s", status, code)
	}
}

// A *core.Refusal whose Status was left out is a bug in the code that built it: the call answers 500 internal in
// every format instead of WriteHeader(0) panicking, and the refusal's code is not answered.
func TestRefusalWithoutStatus(t *testing.T) {
	err := fmt.Errorf("resolve: %w", &core.Refusal{Code: core.CodePickNotAllowed, Kind: core.ErrBadRequest, Message: "m"})
	if status, code := callErrorStatus(err); status != http.StatusInternalServerError || code != "internal" {
		t.Errorf("callErrorStatus = %d %s", status, code)
	}
	a := &API{p: Parts{Log: slog.New(slog.DiscardHandler)}}
	for _, f := range []ErrorFormat{FormatAdmin, FormatOpenAI, FormatAnthropic} {
		w := httptest.NewRecorder()
		a.writeCallError(w, f, &CallResult{Err: err})
		if w.Code != http.StatusInternalServerError || strings.Contains(w.Body.String(), core.CodePickNotAllowed) {
			t.Errorf("format %d: %d %s", f, w.Code, w.Body)
		}
	}
}
