// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package core

import "testing"

// TestPayerOf checks that the operator pays for every attempt until tenant keys exist.
func TestPayerOf(t *testing.T) {
	if payer, keyID := PayerOf(RouteVendor{Vendor: "fake-a"}); payer != "operator" || keyID != "" {
		t.Errorf("PayerOf(fake-a) = %q, %q; want operator and no key id", payer, keyID)
	}
}
