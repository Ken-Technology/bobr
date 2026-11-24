// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package anthropic

import (
	"context"

	"github.com/Ken-Technology/bobr/internal/core"
)

// ChatStream is not built yet.
func (a *Adapter) ChatStream(ctx context.Context, t core.Target, req *core.Request) (core.Stream, error) {
	return nil, core.ErrUnsupported
}
