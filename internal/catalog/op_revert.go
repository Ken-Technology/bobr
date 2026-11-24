// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package catalog

import "github.com/Ken-Technology/bobr/internal/core"

func init() {
	register(Command{
		Path:    []string{"op", "revert"},
		Summary: "Undo an operation's newest change",
		Args:    []Arg{{Name: "name", Kind: ArgString, Positional: true, Required: true, Help: "operation name"}},
		Write:   true,
		Build: func(v Values) (Request, error) {
			return Request{Method: "POST", Path: objectPath(core.KindOperation, v.String("name")) + "/revert"}, nil
		},
		Print: printWrite,
	})
}
