// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package mcp

import (
	"context"

	"github.com/Ken-Technology/bobr/internal/catalog"
)

// Doer makes one admin API call and returns the status and the body. err means there was no answer.
type Doer interface {
	Do(ctx context.Context, req catalog.Request) (status int, body []byte, err error)
}

// DoerFunc lets a function be a Doer.
type DoerFunc func(ctx context.Context, req catalog.Request) (int, []byte, error)

// Do calls f.
func (f DoerFunc) Do(ctx context.Context, req catalog.Request) (int, []byte, error) {
	return f(ctx, req)
}
