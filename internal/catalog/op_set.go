// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package catalog

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/Ken-Technology/bobr/internal/core"
)

func init() {
	register(Command{
		Path:    []string{"op", "set"},
		Summary: "Switch an operation's model, vendor order, thinking level, max tokens or temperature, or mark it sensitive",
		Args: slices.Concat(
			[]Arg{{Name: "name", Kind: ArgString, Positional: true, Required: true, Help: "operation name, like support.reply"}},
			settingsArgs,
			[]Arg{
				{Name: "vendors", Kind: ArgList, Help: "the vendor order, one per tier of the model's route, like fake-b,fake-a; an empty value clears it"},
				{Name: "sensitive", Kind: ArgBool, Help: "never store the texts of this operation's calls; --sensitive=false stores them again; needs the admin role"},
			},
		),
		Write:       true,
		NeedsReason: true,
		Build: func(v Values) (Request, error) {
			if !slices.ContainsFunc([]string{"model", "thinking", "max-tokens", "temperature", "sensitive", "vendors"}, v.Has) {
				return Request{}, errors.New("give at least one of --model, --thinking, --max-tokens, --temperature, --sensitive, --vendors")
			}
			// A merge patch: only the settings given change, and the rest of the operation stays. An empty
			// value or 0 is left out of it, so a patch of only those would change nothing. --vendors '' is
			// a null, which clears the order, and --sensitive=false is a value.
			b, err := json.Marshal(settingsFrom(v))
			if err != nil {
				return Request{}, err
			}
			settings := map[string]any{}
			var fields map[string]json.RawMessage
			if err := json.Unmarshal(b, &fields); err != nil {
				return Request{}, err
			}
			for k, x := range fields {
				settings[k] = x
			}
			if v.Has("vendors") {
				order, err := vendorOrder(v.List("vendors"))
				if err != nil {
					return Request{}, err
				}
				settings["vendors"] = order // nil clears it
			}
			patch := map[string]any{}
			if len(settings) > 0 {
				patch["settings"] = settings
			}
			if v.Has("sensitive") {
				patch["sensitive"] = v.Bool("sensitive")
			}
			if len(patch) == 0 {
				return Request{}, errors.New("give a value for at least one of --model, --thinking, --max-tokens, --temperature, --sensitive, --vendors: an empty value or 0 changes nothing")
			}
			return Request{Method: "PATCH", Path: objectPath(core.KindOperation, v.String("name")), Body: map[string]any{"patch": patch}}, nil
		},
		Print: printWrite,
	})
}

// vendorOrder reads --vendors: vendor names, comma-separated, in one value or more. No name at all,
// as an empty value gives, is nil, which clears the order.
func vendorOrder(values []string) ([]string, error) {
	var order []string
	for _, value := range values {
		if strings.TrimSpace(value) == "" {
			continue
		}
		for _, name := range strings.Split(value, ",") {
			if name = strings.TrimSpace(name); name == "" {
				return nil, fmt.Errorf("--vendors %q holds an empty vendor name", value)
			}
			order = append(order, name)
		}
	}
	return order, nil
}
