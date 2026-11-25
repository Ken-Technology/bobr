// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package auth_test

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/Ken-Technology/bobr/internal/adapter/auth"
	"github.com/Ken-Technology/bobr/internal/core"
)

func TestAdaptersAuthApply(t *testing.T) {
	ctx := context.Background()
	sign := func(t *testing.T, target core.Target) (http.Header, error) {
		t.Helper()
		req, err := http.NewRequest("POST", "https://vendor.example.com/v1/x", nil)
		if err != nil {
			t.Fatal(err)
		}
		err = auth.Apply(ctx, http.DefaultClient, req, target)
		return req.Header, err
	}
	for _, tc := range []struct {
		name        string
		target      core.Target
		header, val string
	}{
		{"openai", core.Target{Adapter: "openai", APIKey: "k"}, "Authorization", "Bearer k"},
		{"header mode by name", core.Target{Adapter: "openai", APIKey: "k", VendorSpec: core.VendorSpec{Auth: core.AuthHeader}}, "Authorization", "Bearer k"},
		{"anthropic", core.Target{Adapter: "anthropic", APIKey: "k"}, "x-api-key", "k"},
		{"key_header", core.Target{Adapter: "openai", APIKey: "k", KeyHeader: "X-Judge-Key"}, "X-Judge-Key", "k"},
	} {
		h, err := sign(t, tc.target)
		if err != nil {
			t.Fatalf("%s: %v", tc.name, err)
		}
		if len(h) != 1 || h.Get(tc.header) != tc.val {
			t.Errorf("%s: headers %v, want %s: %s", tc.name, h, tc.header, tc.val)
		}
	}

	if h, err := sign(t, core.Target{Adapter: "openai"}); err != nil || len(h) != 0 {
		t.Errorf("empty key: headers %v, err %v", h, err)
	}

	h, err := sign(t, core.Target{Adapter: "openai", APIKey: "sk-secret-77", VendorSpec: core.VendorSpec{Auth: "test_unknown_mode"}})
	if err == nil || err.Error() != "auth mode test_unknown_mode is not built" || strings.Contains(err.Error(), "sk-secret-77") || len(h) != 0 {
		t.Errorf("unknown mode: err %v, headers %v", err, h)
	}

	var gotClient *http.Client
	var gotTarget core.Target
	auth.Register("test_signer_mode", func(_ context.Context, client *http.Client, req *http.Request, t core.Target) error {
		gotClient, gotTarget = client, t
		req.Header.Set("X-Signed", "yes")
		return nil
	})
	client := &http.Client{}
	target := core.Target{Vendor: "fake-a", Adapter: "openai", APIKey: "k", VendorSpec: core.VendorSpec{Auth: "test_signer_mode"}}
	req, _ := http.NewRequest("POST", "https://vendor.example.com/v1/x", nil)
	if err := auth.Apply(ctx, client, req, target); err != nil {
		t.Fatal(err)
	}
	if gotClient != client || gotTarget.Vendor != "fake-a" || gotTarget.APIKey != "k" || req.Header.Get("X-Signed") != "yes" ||
		req.Header.Get("Authorization") != "" {
		t.Errorf("signer: client %p (want %p), target %+v, headers %v", gotClient, client, gotTarget, req.Header)
	}

	for _, mode := range []string{"", core.AuthHeader, "test_signer_mode"} {
		func() {
			defer func() {
				if recover() == nil {
					t.Errorf("Register(%q) did not panic", mode)
				}
			}()
			auth.Register(mode, func(context.Context, *http.Client, *http.Request, core.Target) error { return nil })
		}()
	}
}
