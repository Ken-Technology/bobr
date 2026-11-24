// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package prompts

import "github.com/Ken-Technology/bobr/internal/core"

// Chat prompts are not built yet: prompts task 06 replaces this file. The signature stays.

// renderChat puts chat prompt p into req: vars are the caller's values (Fill has already refused a missing
// required variable). Stub: an error wrapping core.ErrInvalid, "chat prompts are not built yet".
func renderChat(p *core.ResolvedPrompt, vars map[string]string, req *core.Request) error {
	return core.Errorf(core.ErrInvalid, "chat prompts are not built yet")
}
