// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package batch

import (
	"net/http"

	"github.com/Ken-Technology/bobr/internal/adapter/anthropic"
	"github.com/Ken-Technology/bobr/internal/core"
)

// The batch adapter of Anthropic's Message Batches API.
func init() {
	registerAdapter("anthropic", func(hc *http.Client) core.BatchAdapter { return anthropic.NewBatch(hc) })
}
