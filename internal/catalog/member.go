// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package catalog

import (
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
		ToolAnswer: func(body []byte) ([]byte, error) {
			rows, err := memberRows(body)
			return toolList("members", rows, err)
		},
	})
}

// memberRow is one member as bobr member list prints it and the member_list tool answers it.
type memberRow struct {
	Who  string `json:"who"`
	Role string `json:"role"`
}

// memberRows reads the members of the settings object, sorted by who.
func memberRows(body []byte) ([]memberRow, error) {
	spec, err := settingsSpec(body)
	if err != nil {
		return nil, err
	}
	rows := make([]memberRow, 0, len(spec.Members))
	for _, who := range slices.Sorted(maps.Keys(spec.Members)) {
		rows = append(rows, memberRow{Who: who, Role: fmt.Sprint(spec.Members[who])})
	}
	return rows, nil
}

// membersPatch is the PATCH of the settings object that merges members into its members: a nil role removes one.
func membersPatch(members map[string]any) Request {
	return Request{Method: "PATCH", Path: objectPath(core.KindSettings, settingsName),
		Body: map[string]any{"patch": map[string]any{"members": members}}}
}

// printMembers prints one line per member of the settings object, sorted by who.
func printMembers(w io.Writer, body []byte) error {
	rows, err := memberRows(body)
	if err != nil {
		return err
	}
	tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	fmt.Fprintln(tw, "WHO\tROLE")
	for _, r := range rows {
		fmt.Fprintf(tw, "%s\t%s\n", r.Who, r.Role)
	}
	return tw.Flush()
}
