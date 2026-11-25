// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package core

import "testing"

// TestPayerOf checks that an entry on a tenant key is paid by the tenant, with that key's id, and every other
// entry by the operator.
func TestPayerOf(t *testing.T) {
	if payer, keyID := PayerOf(RouteVendor{Vendor: "fake-a"}); payer != "operator" || keyID != "" {
		t.Errorf("PayerOf(fake-a) = %q, %q; want operator and no key id", payer, keyID)
	}
	if payer, keyID := PayerOf(RouteVendor{Vendor: "fake-k", Credential: "tk_1"}); payer != PayerTenant || keyID != "tk_1" {
		t.Errorf("PayerOf(fake-k on tk_1) = %q, %q; want tenant and tk_1", payer, keyID)
	}
}
