// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package batch

import (
	"net/http"

	"github.com/Ken-Technology/bobr/internal/adapter/openai"
	"github.com/Ken-Technology/bobr/internal/core"
)

// The batch adapter of OpenAI's Batch API and the APIs shaped like it.
func init() {
	registerAdapter("openai", func(hc *http.Client) core.BatchAdapter { return openai.NewBatch(hc) })
}
