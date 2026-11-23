// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package openai

import (
	"context"

	"github.com/Ken-Technology/bobr/internal/core"
)

// The streaming task replaces this file.

// ChatStream is not supported yet.
func (a *Adapter) ChatStream(ctx context.Context, t core.Target, req *core.Request) (core.Stream, error) {
	return nil, core.ErrUnsupported
}
