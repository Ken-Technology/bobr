// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package catalog

import (
	"slices"

	"github.com/Ken-Technology/bobr/internal/core"
)

func init() {
	register(Command{
		Path:    []string{"op", "add"},
		Summary: "Add an operation: one named kind of AI call an app makes",
		Args: slices.Concat(
			[]Arg{
				{Name: "name", Kind: ArgString, Positional: true, Required: true, Help: "operation name, like support.reply"},
				{Name: "group", Kind: ArgString, Required: true, Help: "the group the operation belongs to"},
				{Name: "type", Kind: ArgString, Default: "chat", Help: "the operation type: chat, embedding, rerank, ..."},
			},
			settingsArgs,
			[]Arg{{Name: "sensitive", Kind: ArgBool, Help: "never store the texts of this operation's calls"}},
		),
		Write: true,
		Build: func(v Values) (Request, error) {
			settings, err := settingsFrom(v)
			if err != nil {
				return Request{}, err
			}
			spec := core.OperationSpec{Group: v.String("group"), Type: core.OperationType(v.String("type")),
				Sensitive: v.Bool("sensitive"), Settings: settings}
			return putObject(core.KindOperation, v.String("name"), spec, true), nil
		},
		Print: printSettingsWrite,
	})
	register(Command{
		Path:    []string{"op", "show"},
		Summary: "Show an operation and its config",
		Args:    []Arg{{Name: "name", Kind: ArgString, Positional: true, Required: true, Help: "operation name"}},
		Build: func(v Values) (Request, error) {
			return getObject(core.KindOperation, v.String("name")), nil
		},
		Print: printObject,
	})
}
