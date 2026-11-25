// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package prompts

import (
	"slices"
	"strings"

	"github.com/Ken-Technology/bobr/internal/core"
)

// The project settings' prompts block: which prompts only an admin may change (locked) and which label moves run
// the checks (protected_labels). A settings write needs admin, so only an admin changes either list.

// locked reports whether name is locked: listed exactly, or under a listed prefix ending in "/".
func locked(settings *core.PromptSettings, name string) bool {
	if settings == nil {
		return false
	}
	for _, entry := range settings.Locked {
		if entry == name || (strings.HasSuffix(entry, "/") && strings.HasPrefix(name, entry)) {
			return true
		}
	}
	return false
}

// protected reports whether moving label is checked: listed, or "production" when settings is nil or its list is
// empty. A stored empty list reads back as none (omitempty), so both mean the default; to protect no label, list
// one nobody uses.
func protected(settings *core.PromptSettings, label string) bool {
	if settings == nil || len(settings.ProtectedLabels) == 0 {
		return label == core.DefaultPromptLabel
	}
	return slices.Contains(settings.ProtectedLabels, label)
}
