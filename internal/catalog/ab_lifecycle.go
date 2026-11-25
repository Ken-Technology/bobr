// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package catalog

func init() {
	register(Command{
		Path:    []string{"ab", "stop"},
		Summary: "Stop a running experiment; its operation's weights stay as they are",
		Args:    []Arg{{Name: "name", Kind: ArgString, Positional: true, Required: true, Help: "experiment name"}},
		Write:   true,
		Build: func(v Values) (Request, error) {
			return Request{Method: "POST", Path: experimentPath(v.String("name")) + "/stop"}, nil
		},
		Print: printABWrite,
	})
	register(Command{
		Path:    []string{"ab", "conclude"},
		Summary: "Conclude an experiment: ship one variant at 100 and every other at 0; it cannot start again",
		Args: []Arg{
			{Name: "name", Kind: ArgString, Positional: true, Required: true, Help: "experiment name"},
			{Name: "ship", Kind: ArgString, Required: true, Help: "the variant to ship"},
		},
		Write: true,
		Build: func(v Values) (Request, error) {
			return Request{Method: "POST", Path: experimentPath(v.String("name")) + "/conclude", Body: map[string]any{"ship": v.String("ship")}}, nil
		},
		Print: printABWrite,
	})
}
