// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"fmt"
	"net/http"
	"slices"
	"strings"

	"github.com/Ken-Technology/bobr/internal/core"
)

// prompts: the grant prompts:<entry> lets a key below admin write new versions of the prompts entry covers and move
// their labels, locked ones included (core.PromptsGrantCovers). It opens three routes: the push, the label move and
// a PUT of a prompt. promptsGrantRoute lets a key below the route's role (a call key) reach them, pushPrompts refuses
// a push such a key makes with a prompt the grant does not cover or a prune, and the prompt guard's lock rule lets a
// covered write through (core.PutObject.ActorGrants, set only on the writes the grant opens). A delete, a revert, a
// forced push and every other route stay as they are.

const (
	promptsPushPattern  = "POST /admin/v1/prompts/push"
	promptsLabelPattern = "PUT /admin/v1/prompts/{name}/labels/{label}"
	objectPutPattern    = "PUT /admin/v1/objects/{kind}/{name}"
)

// promptsGrantRoute returns rt with its Role lowered to p.Role when p holds a prompts grant for what the request
// writes: any prompts grant for the push (pushPrompts then checks each prompt), and one covering {name} for the
// label move and for a PUT of kind prompt. Otherwise it returns rt.
func promptsGrantRoute(r *http.Request, rt Route, p core.Principal) Route {
	var ok bool
	switch rt.Pattern {
	case promptsPushPattern:
		ok = slices.ContainsFunc(p.Grants, func(g string) bool { return strings.HasPrefix(g, core.GrantPromptsPrefix) })
	case promptsLabelPattern:
		ok = core.PromptsGrantCovers(p.Grants, r.PathValue("name"))
	case objectPutPattern:
		ok = r.PathValue("kind") == string(core.KindPrompt) && core.PromptsGrantCovers(p.Grants, r.PathValue("name"))
	}
	if !ok {
		return rt
	}
	rt.Role = p.Role // rt is a copy: the route table is never changed
	return rt
}

// promptsGrantPushRefusal is the 403 message for a push by a key below change, which reached the push route on a
// prompts grant, or "": it may not prune, and every prompt it pushes must be one its grants cover.
func promptsGrantPushRefusal(p core.Principal, body pushBody) string {
	if body.PrunePrefix != "" {
		return "a prompts grant does not cover a prune: deleting prompts needs the change role"
	}
	for _, pp := range body.Prompts {
		if !core.PromptsGrantCovers(p.Grants, pp.Name) {
			return fmt.Sprintf("prompt %s is outside this key's prompts grants; writing it needs the change role", pp.Name)
		}
	}
	return ""
}
