// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package tenancy_test

import (
	"testing"

	"github.com/Ken-Technology/bobr/internal/server/servertest"
	"github.com/Ken-Technology/bobr/internal/tenancy"
)

// TestServerWiresHTTPVerifier: a server built by server.Build checks tenant keys with HTTPVerifier, on its own
// outbound client.
func TestServerWiresHTTPVerifier(t *testing.T) {
	kv := servertest.Start(t).Parts.KeyVerifier
	v, ok := kv.(tenancy.HTTPVerifier)
	if !ok {
		t.Fatalf("Parts.KeyVerifier is %T, want tenancy.HTTPVerifier", kv)
	}
	if v.Client == nil {
		t.Error("the verifier has no client")
	}
}
