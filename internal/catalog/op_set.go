// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package catalog

import (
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
			// A merge patch: only the settings given change, and the rest of the operation stays.
			body := map[string]any{"patch": map[string]any{"settings": settingsFrom(v)}}
			return Request{Method: "PATCH", Path: objectPath(core.KindOperation, v.String("name")), Body: body}, nil
		},
		Print: printWrite,
	})
}
