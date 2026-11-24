// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Package base holds what adapters share.
package base

import (
	"context"

	"github.com/Ken-Technology/bobr/internal/core"
)

// Base answers core.ErrUnsupported to the four chat-family methods of core.Adapter.
// Embed it in an adapter that serves only the newer types, and write Name and those types' methods.
type Base struct{}

func (Base) Chat(context.Context, core.Target, *core.Request) (*core.Response, error) {
	return nil, core.ErrUnsupported
}

func (Base) ChatStream(context.Context, core.Target, *core.Request) (core.Stream, error) {
	return nil, core.ErrUnsupported
}

func (Base) Embed(context.Context, core.Target, *core.EmbedRequest) (*core.EmbedResponse, error) {
	return nil, core.ErrUnsupported
}

func (Base) Rerank(context.Context, core.Target, *core.RerankRequest) (*core.RerankResponse, error) {
	return nil, core.ErrUnsupported
}
