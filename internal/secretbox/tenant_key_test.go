// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package secretbox

import (
	"bytes"
	"crypto/rand"
	"testing"
)

// TestTenantKeyAAD: a tenant key sealed in the tenant_keys box opens only in a box of that purpose, with the AAD
// of its own project, tenant, vendor and id.
func TestTenantKeyAAD(t *testing.T) {
	if got := TenantKeyAAD("p", "t", "v", "tk_1"); !bytes.Equal(got, []byte("p\x00t\x00v\x00tk_1")) {
		t.Fatalf("TenantKeyAAD = %q", got)
	}
	master := make([]byte, 32)
	if _, err := rand.Read(master); err != nil {
		t.Fatal(err)
	}
	box, err := New(master, PurposeTenantKeys)
	if err != nil {
		t.Fatal(err)
	}
	sealed, err := box.Seal([]byte("sk-tenant"), TenantKeyAAD("p", "t", "v", "tk_1"))
	if err != nil {
		t.Fatal(err)
	}
	if plain, err := box.Open(sealed, TenantKeyAAD("p", "t", "v", "tk_1")); err != nil || string(plain) != "sk-tenant" {
		t.Fatalf("Open = %q, %v", plain, err)
	}
	if _, err := box.Open(sealed, TenantKeyAAD("p", "t2", "v", "tk_1")); err == nil {
		t.Error("the key opens with another tenant's AAD")
	}
	secrets, err := New(master, PurposeSecrets)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := secrets.Open(sealed, TenantKeyAAD("p", "t", "v", "tk_1")); err == nil {
		t.Error("the key opens in the secrets box")
	}
}
