// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package catalog

import (
	"net/url"
	"testing"
)

func TestCallsListPayerFlag(t *testing.T) {
	c, _, ok := Find([]string{"calls", "list"})
	if !ok {
		t.Fatal("calls list not found")
	}
	req, err := c.Prepare(Values{"payer": "tenant"})
	if err != nil {
		t.Fatal(err)
	}
	if got := req.Query.Encode(); got != "payer=tenant" {
		t.Fatalf("--payer tenant: query = %s, want payer=tenant", got)
	}
	if req, err = c.Prepare(Values{}); err != nil || req.Query.Has("payer") {
		t.Fatalf("no --payer: query = %s, %v", req.Query.Encode(), err)
	}
}

func TestSpendPayerTenantFlags(t *testing.T) {
	c, _, ok := Find([]string{"spend"})
	if !ok {
		t.Fatal("spend not found")
	}
	req, err := c.Prepare(Values{"by": "tenant", "payer": "tenant", "tenant": "acme"})
	if err != nil {
		t.Fatal(err)
	}
	want := url.Values{"by": {"tenant"}, "payer": {"tenant"}, "tenant": {"acme"}}
	if got := req.Query.Encode(); got != want.Encode() {
		t.Fatalf("query = %s, want %s", got, want.Encode())
	}
	if req, err = c.Prepare(Values{}); err != nil || req.Query.Encode() != "by=group" {
		t.Fatalf("no flags: query = %s, %v", req.Query.Encode(), err)
	}
}
