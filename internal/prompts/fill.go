// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package prompts

import (
	"bytes"
	"context"
	"encoding/json"
	"maps"
	"strconv"
	"strings"

	"github.com/Ken-Technology/bobr/internal/core"
)

// varsKey is the body field that carries a call's variables on the OpenAI and Anthropic routes (the OpenAI
// client's extra_body). Their decoders leave it in Request.Extra; the fill step takes it out.
const varsKey = "bobr_variables"

// Filler is the prompt fill step: it renders the call's prompt with the caller's variables into the request,
// and reports the prompt version the call ran with.
type Filler struct{}

var _ core.PromptFiller = Filler{}

// Fill fills the prompt of a chat call into req and returns the prompt version for every row of the call.
//
// The prompt is a draft on ctx (WithDraft), else the bound prompt in r.Prompt. Its variables come from
// req.Variables or from bobr_variables in req.Extra, never both; bobr_variables always leaves req.Extra, so no
// vendor receives it. A text prompt becomes the first system part. A missing required variable or a bad value is
// an error wrapping core.ErrInvalid, returned with the prompt's use so the refused row names it. A bound prompt
// the snapshot lacks is an error wrapping core.ErrNotFound, naming the call's settings when they bind it
// (r.PromptFromOverride), else the operation. With no prompt, X-Bobr-Prompt (reported) may name
// the version the app rendered itself; a header that does not match is ignored. A call that is not a chat
// (req nil) ignores any binding.
//
// Values are never logged and never scanned for template syntax.
func (Filler) Fill(ctx context.Context, r *core.Resolved, req *core.Request, reported string) (core.PromptUse, error) {
	if req == nil {
		return core.PromptUse{}, nil
	}
	raw := takeVariables(req)
	if raw != nil && req.Variables != nil {
		return core.PromptUse{}, core.Errorf(core.ErrInvalid,
			"variables are set twice: send them as variables or as bobr_variables, not both")
	}

	p := draftFrom(ctx)
	if p == nil {
		p = r.Prompt
	}
	if p == nil {
		if ref := r.Settings.Prompt; ref != nil {
			if r.PromptFromOverride { // the snapshot holds only labelled, newest and bound versions
				return core.PromptUse{}, core.Errorf(core.ErrNotFound,
					"the call's settings bind prompt %s, which this server cannot serve: it does not exist, failed to load, "+
						"or is an older version that no label or binding holds", core.PromptKey(*ref))
			}
			return core.PromptUse{}, core.Errorf(core.ErrNotFound,
				"operation %s binds prompt %s, which this server cannot serve: it does not exist or failed to load",
				r.Operation, core.PromptKey(*ref))
		}
		return reportedUse(reported, r.PromptLatest), nil
	}

	use := core.PromptUse{Name: p.Name, Version: p.Version}
	vars := req.Variables
	if raw != nil {
		var err error
		if vars, err = core.ParseVariables(raw); err != nil {
			return use, core.Errorf(core.ErrInvalid, "%s: %s", who(p), err.Error())
		}
	}
	req.Variables = vars // kept on the request, so a captured call holds them; no adapter encodes them
	if missing := Missing(p, vars); len(missing) > 0 {
		return use, missingError(p, missing)
	}

	switch p.Type {
	case "text":
		// A new slice: req shares its System with the caller's request.
		req.System = append([]core.ContentPart{{Type: core.PartText, Text: FillTemplate(p, p.Text, vars)}}, req.System...)
	case "chat":
		if err := renderChat(p, vars, req); err != nil {
			return use, err
		}
	default:
		return use, core.Errorf(core.ErrInvalid, "prompt %s has unknown type %q", p.Name, p.Type)
	}
	return use, nil
}

// takeVariables takes bobr_variables out of req.Extra and returns its value: nil when it is absent or JSON
// null. req.Extra becomes a new map without the key, nil when nothing is left; the map req held is the
// caller's too, so it is never written.
func takeVariables(req *core.Request) json.RawMessage {
	v, ok := req.Extra[varsKey]
	if !ok {
		return nil
	}
	extra := maps.Clone(req.Extra)
	delete(extra, varsKey)
	if len(extra) == 0 {
		extra = nil
	}
	req.Extra = extra
	if t := bytes.TrimSpace(v); len(t) == 0 || string(t) == "null" {
		return nil
	}
	return v
}

// reportedUse reads X-Bobr-Prompt, "<name>@<version>": the use it names when the version is decimal digits of
// at least 1 and at most the newest version latest holds for name; the zero use otherwise.
func reportedUse(reported string, latest map[string]int64) core.PromptUse {
	i := strings.LastIndexByte(reported, '@')
	if i < 0 {
		return core.PromptUse{}
	}
	name, digits := reported[:i], reported[i+1:]
	if digits == "" || strings.Trim(digits, "0123456789") != "" {
		return core.PromptUse{}
	}
	v, err := strconv.ParseInt(digits, 10, 64)
	newest, ok := latest[name]
	if err != nil || !ok || v < 1 || v > newest {
		return core.PromptUse{}
	}
	return core.PromptUse{Name: name, Version: v}
}
