// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package catalog

import (
	"encoding/json"
	"fmt"
	"io"
	"net/url"
	"slices"
	"text/tabwriter"

	"github.com/Ken-Technology/bobr/internal/core"
)

func init() {
	register(Command{
		Path:    []string{"override", "add"},
		Summary: "Add a scope override: settings for one tenant or entity, on an operation or a group",
		Args: slices.Concat(
			[]Arg{
				{Name: "name", Kind: ArgString, Positional: true, Required: true, Help: "override name, like t1-small-2"},
				{Name: "tenant", Kind: ArgString, Help: "the tenant the override applies to (X-Bobr-Tenant)"},
				{Name: "entity", Kind: ArgString, Help: "the entity the override applies to (X-Bobr-Entity)"},
				{Name: "op", Kind: ArgString, Help: "the operation the override applies to; set this or --group"},
				{Name: "group", Kind: ArgString, Help: "the group the override applies to; set this or --op"},
			},
			settingsArgs,
		),
		Write: true,
		Build: func(v Values) (Request, error) {
			settings, err := settingsFrom(v)
			if err != nil {
				return Request{}, err
			}
			spec := core.OverrideSpec{Tenant: v.String("tenant"), Entity: v.String("entity"), Operation: v.String("op"),
				Group: v.String("group"), Settings: settings}
			return putObject(core.KindOverride, v.String("name"), spec, true), nil
		},
		Print: printSettingsWrite,
	})
	register(Command{
		Path:    []string{"override", "list"},
		Summary: "List the scope overrides",
		Build: func(v Values) (Request, error) {
			return Request{Method: "GET", Path: "/admin/v1/objects/" + string(core.KindOverride)}, nil
		},
		Print: printOverrides,
	})
	register(Command{
		Path:    []string{"override", "delete"},
		Summary: "Delete a scope override",
		Args:    []Arg{{Name: "name", Kind: ArgString, Positional: true, Required: true, Help: "override name"}},
		Write:   true,
		Build: func(v Values) (Request, error) {
			return Request{Method: "DELETE", Path: "/admin/v1/objects/" + string(core.KindOverride) + "/" + url.PathEscape(v.String("name"))}, nil
		},
		Print: printWrite,
	})
}

// printOverrides prints one line per override: its name, tenant, entity, what it applies to and its settings as JSON.
func printOverrides(w io.Writer, body []byte) error {
	var objs []core.Object
	if err := json.Unmarshal(body, &objs); err != nil {
		return err
	}
	tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	fmt.Fprintln(tw, "NAME\tTENANT\tENTITY\tAPPLIES TO\tSETTINGS")
	for _, o := range objs {
		var spec core.OverrideSpec
		if err := json.Unmarshal(o.Spec, &spec); err != nil {
			return err
		}
		target := "group " + spec.Group
		if spec.Operation != "" {
			target = "operation " + spec.Operation
		}
		settings, err := json.Marshal(spec.Settings)
		if err != nil {
			return err
		}
		fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\n", o.Name, spec.Tenant, spec.Entity, target, settings)
	}
	return tw.Flush()
}
