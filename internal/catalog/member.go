// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package catalog

import (
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"slices"
	"text/tabwriter"

	"github.com/Ken-Technology/bobr/internal/core"
)

// The member commands set who may sign in to the web app, and with which role: the members of the
// project's settings object. Each write is a merge patch of that object, so the other settings stay.

var whoArg = Arg{Name: "who", Kind: ArgString, Positional: true, Required: true,
	Help: "a lowercase email, like ana@example.com, or @ and a domain, like @example.com"}

func init() {
	register(Command{
		Path:    []string{"member", "set"},
		Summary: "Let a person, or everyone of an email domain, sign in to the web app with a role",
		Args: []Arg{whoArg,
			{Name: "role", Kind: ArgString, Required: true, Help: "read, change or admin"}},
		Write:       true,
		NeedsReason: true,
		Build: func(v Values) (Request, error) {
			return membersPatch(map[string]any{v.String("who"): v.String("role")}), nil
		},
		Print: printWrite,
	})
	register(Command{
		Path:        []string{"member", "delete"},
		Summary:     "Remove a member: the person or domain can no longer sign in with that entry",
		Args:        []Arg{whoArg},
		Write:       true,
		NeedsReason: true,
		Build: func(v Values) (Request, error) {
			return membersPatch(map[string]any{v.String("who"): nil}), nil
		},
		Print: printWrite,
	})
	register(Command{
		Path:    []string{"member", "list"},
		Summary: "List the members: who may sign in to the web app, and with which role",
		Build: func(v Values) (Request, error) {
			return getObject(core.KindSettings, settingsName), nil
		},
		Print: printMembers,
	})
}

// membersPatch is the PATCH of the settings object that merges members into its members: a nil role removes one.
func membersPatch(members map[string]any) Request {
	return Request{Method: "PATCH", Path: objectPath(core.KindSettings, settingsName),
		Body: map[string]any{"patch": map[string]any{"members": members}}}
}

// printMembers prints one line per member of the settings object, sorted by who.
func printMembers(w io.Writer, body []byte) error {
	var o core.Object
	if err := json.Unmarshal(body, &o); err != nil {
		return err
	}
	var spec core.SettingsSpec
	if err := json.Unmarshal(o.Spec, &spec); err != nil {
		return err
	}
	tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	fmt.Fprintln(tw, "WHO\tROLE")
	for _, who := range slices.Sorted(maps.Keys(spec.Members)) {
		fmt.Fprintf(tw, "%s\t%s\n", who, spec.Members[who])
	}
	return tw.Flush()
}
