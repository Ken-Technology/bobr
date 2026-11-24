// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package prompts

import (
	"slices"

	"github.com/Ken-Technology/bobr/internal/core"
)

// Locks are not built yet: prompts task 08 replaces this file. The signatures stay, and protected keeps its
// behavior.

// locked reports whether settings lock prompt name. Stub: false.
func locked(settings *core.PromptSettings, name string) bool {
	return false
}

// protected reports whether label is protected: in settings.ProtectedLabels, or production when settings or its
// list is nil.
func protected(settings *core.PromptSettings, label string) bool {
	if settings == nil || settings.ProtectedLabels == nil {
		return label == core.DefaultPromptLabel
	}
	return slices.Contains(settings.ProtectedLabels, label)
}
