// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package openai

import (
	"context"

	"github.com/Ken-Technology/bobr/internal/core"
)

// The embeddings task replaces this file.

// Embed is not supported yet.
func (a *Adapter) Embed(ctx context.Context, t core.Target, req *core.EmbedRequest) (*core.EmbedResponse, error) {
	return nil, core.ErrUnsupported
}

// Rerank is not supported yet.
func (a *Adapter) Rerank(ctx context.Context, t core.Target, req *core.RerankRequest) (*core.RerankResponse, error) {
	return nil, core.ErrUnsupported
}
