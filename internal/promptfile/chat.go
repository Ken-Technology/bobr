// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package promptfile

import (
	"errors"

	"github.com/Ken-Technology/bobr/internal/core"
)

// Chat prompt files are not built yet: prompts task 06 replaces this file whole and keeps the signatures.

var errChatNotBuilt = errors.New("chat prompt files are not built yet")

// parseChat reads the body of a chat prompt file into messages. Stub: an error.
func parseChat(body string) ([]core.PromptMessage, error) {
	return nil, errChatNotBuilt
}

// writeChat writes messages as the body of a chat prompt file. Stub: an error.
func writeChat(messages []core.PromptMessage) (string, error) {
	return "", errChatNotBuilt
}
