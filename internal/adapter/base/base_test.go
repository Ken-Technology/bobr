// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package base_test

import (
	"context"
	"errors"
	"testing"

	"github.com/Ken-Technology/bobr/internal/adapter/base"
	"github.com/Ken-Technology/bobr/internal/core"
)

// speechOnly is an adapter of a vendor that serves none of the chat family: Base plus its name.
type speechOnly struct{ base.Base }

func (speechOnly) Name() string { return "speech-only" }

var _ core.Adapter = speechOnly{}

func TestAdaptersBase(t *testing.T) {
	ctx, ad := context.Background(), speechOnly{}
	_, chat := ad.Chat(ctx, core.Target{}, &core.Request{})
	_, stream := ad.ChatStream(ctx, core.Target{}, &core.Request{})
	_, embed := ad.Embed(ctx, core.Target{}, &core.EmbedRequest{})
	_, rerank := ad.Rerank(ctx, core.Target{}, &core.RerankRequest{})
	for name, err := range map[string]error{"Chat": chat, "ChatStream": stream, "Embed": embed, "Rerank": rerank} {
		if !errors.Is(err, core.ErrUnsupported) {
			t.Errorf("%s: %v, want core.ErrUnsupported", name, err)
		}
	}
}
