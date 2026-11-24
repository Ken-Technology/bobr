// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package anthropic

import "github.com/Ken-Technology/bobr/internal/core"

// cache.go - the prompt-caching task replaces this file. Keep these signatures.

// cacheControl is the cache_control of a block or tool that carries h, or nil for none.
// This release sends no cache markers.
func cacheControl(h *core.CacheHint) *wireCache { return nil }

// finishCache runs last in wireEncode, after every block and tool is built.
// This release does nothing.
func finishCache(req *core.Request, w *wireRequest) {}
