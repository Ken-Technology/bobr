// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package catalog

import (
	"slices"

	"github.com/Ken-Technology/bobr/internal/core"
)

func init() {
	register(Command{
		Path:    []string{"group", "add"},
		Summary: "Add a group: operations that share settings and owners",
		Args: slices.Concat(
			[]Arg{{Name: "name", Kind: ArgString, Positional: true, Required: true, Help: "group name, like support"}},
			settingsArgs,
			[]Arg{{Name: "owner", Kind: ArgList, Help: "an owner of the group, like a team or an email; repeat for more"}},
		),
		Write: true,
		Build: func(v Values) (Request, error) {
			settings, err := settingsFrom(v)
			if err != nil {
				return Request{}, err
			}
			spec := core.GroupSpec{Settings: settings, Owners: v.List("owner")}
			return putObject(core.KindGroup, v.String("name"), spec, true), nil
		},
		Print: printSettingsWrite,
	})
}
