// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package prompts

import "github.com/Ken-Technology/bobr/internal/core"

// renderChat puts chat prompt p into req: p's system messages, filled, become the first system parts, in
// order, before the caller's; p's other messages, filled, keep their order around the "messages"
// placeholder, which takes the caller's messages; with no such placeholder the caller's messages come
// last. Other placeholders are dropped. It builds new slices: req shares its slices with the caller.
//
// vars are the caller's values; Fill has already refused a missing required variable, so a valid prompt
// never fails here. A message whose filled content is empty is kept.
func renderChat(p *core.ResolvedPrompt, vars map[string]string, req *core.Request) error {
	var system []core.ContentPart
	var msgs []core.Message
	placed := false
	for _, m := range p.Messages {
		switch {
		case m.Placeholder == "messages":
			msgs, placed = append(msgs, req.Messages...), true
		case m.Placeholder != "":
			// another placeholder: nothing fills it at the gateway
		case m.Role == core.RoleSystem:
			system = append(system, core.ContentPart{Type: core.PartText, Text: FillTemplate(p, m.Content, vars)})
		default:
			msgs = append(msgs, core.Message{Role: m.Role,
				Content: []core.ContentPart{{Type: core.PartText, Text: FillTemplate(p, m.Content, vars)}}})
		}
	}
	if !placed {
		msgs = append(msgs, req.Messages...)
	}
	req.System = append(system, req.System...)
	req.Messages = msgs
	return nil
}
