// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package catalog

import (
	"encoding/json"
	"errors"
	"slices"

	"github.com/Ken-Technology/bobr/internal/core"
)

func init() {
	register(Command{
		Path:    []string{"op", "set"},
		Summary: "Switch an operation's model, thinking level, max tokens or temperature",
		Args: slices.Concat(
			[]Arg{{Name: "name", Kind: ArgString, Positional: true, Required: true, Help: "operation name, like support.reply"}},
			settingsArgs,
		),
		Write:       true,
		NeedsReason: true,
		Build: func(v Values) (Request, error) {
			if !v.Has("model") && !v.Has("thinking") && !v.Has("max-tokens") && !v.Has("temperature") {
				return Request{}, errors.New("give at least one of --model, --thinking, --max-tokens, --temperature")
			}
			// A merge patch: only the settings given change, and the rest of the operation stays. An empty
			// value or 0 is left out of it, so a patch of only those would change nothing.
			settings := settingsFrom(v)
			if b, err := json.Marshal(settings); err != nil || string(b) == "{}" {
				return Request{}, errors.New("give a value for at least one of --model, --thinking, --max-tokens, --temperature: an empty value or 0 changes nothing")
			}
			body := map[string]any{"patch": map[string]any{"settings": settings}}
			return Request{Method: "PATCH", Path: objectPath(core.KindOperation, v.String("name")), Body: body}, nil
		},
		Print: printWrite,
	})
}
