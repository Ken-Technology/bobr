// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Package auth signs vendor requests by the vendor's auth mode.
package auth

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"sync"

	"github.com/Ken-Technology/bobr/internal/core"
)

// Signer signs req for t. client is the outbound client, for a mode that must fetch a token first.
// The key is t.APIKey; an error never holds it.
type Signer func(ctx context.Context, client *http.Client, req *http.Request, t core.Target) error

// signers holds the signer of each registered auth mode. Registration happens in init funcs; reads at any time.
var signers = struct {
	mu sync.RWMutex
	m  map[string]Signer
}{m: map[string]Signer{}}

// Register adds the signer of an auth mode. A mode's file calls it from init(), next to core.RegisterAuth.
// It panics on "", "header" and a mode registered twice.
func Register(mode string, s Signer) {
	if mode == "" || mode == core.AuthHeader {
		panic(fmt.Sprintf("auth.Register: cannot register auth mode %q", mode))
	}
	signers.mu.Lock()
	defer signers.mu.Unlock()
	if _, ok := signers.m[mode]; ok {
		panic(fmt.Sprintf("auth.Register: auth mode %s is registered twice", mode))
	}
	signers.m[mode] = s
}

// Apply signs req by t.VendorSpec.Auth ("" means header).
func Apply(ctx context.Context, client *http.Client, req *http.Request, t core.Target) error {
	mode := t.VendorSpec.Auth
	if mode == "" || mode == core.AuthHeader {
		header(req, t)
		return nil
	}
	signers.mu.RLock()
	s, ok := signers.m[mode]
	signers.mu.RUnlock()
	if !ok {
		return fmt.Errorf("auth mode %s is not built", mode)
	}
	return s(ctx, client, req, t)
}

// header is the header mode: no header without a key; the vendor's key_header with the bare key when set; else
// the adapter's KeyHeader, where "" or Authorization sends "Bearer <key>" and another header the bare key.
func header(req *http.Request, t core.Target) {
	if t.APIKey == "" {
		return
	}
	if t.KeyHeader != "" {
		req.Header.Set(t.KeyHeader, t.APIKey)
		return
	}
	info, _ := core.LookupAdapter(t.Adapter)
	if name := info.KeyHeader; name != "" && !strings.EqualFold(name, "Authorization") {
		req.Header.Set(name, t.APIKey)
		return
	}
	req.Header.Set("Authorization", "Bearer "+t.APIKey)
}
