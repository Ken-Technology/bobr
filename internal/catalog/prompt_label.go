// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package catalog

import (
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"net/url"
	"slices"

	"github.com/Ken-Technology/bobr/internal/core"
)

func init() {
	register(Command{
		Path:    []string{"prompt", "label", "set"},
		Summary: "Point a prompt's label at a version; a protected label runs the checks first",
		Args: []Arg{
			{Name: "name", Kind: ArgString, Positional: true, Required: true, Help: "prompt name, like support/reply-system"},
			{Name: "label", Kind: ArgString, Positional: true, Required: true, Help: "the label to move, like production"},
			{Name: "version", Kind: ArgInt, Required: true, Help: "the version the label names after the move"},
			{Name: "force", Kind: ArgBool, Help: "move the label even when a check fails; needs the admin role"},
		},
		Write: true,
		Build: func(v Values) (Request, error) {
			return Request{Method: "PUT", Path: promptPath(v.String("name")) + "/labels/" + url.PathEscape(v.String("label")),
				Body: map[string]any{"version": v.Int("version"), "force": v.Bool("force")}}, nil
		},
		Print: printPromptLabel,
	})
}

// printPromptLabel prints a label move: "<name>: <label> now names v<N> (change <id>)", the no_change line the
// server's message gives ("<name>: <label> already names v<N>"), or "dry run: <label> of <name> would name v<N>;
// nothing was written"; then "warn: <check>: <message>" for each warning.
func printPromptLabel(w io.Writer, body []byte) error {
	var a struct {
		writeAnswer
		Warnings []core.CheckResult `json:"warnings"`
	}
	if err := json.Unmarshal(body, &a); err != nil {
		return err
	}
	name := a.Object.Name
	if a.unchanged() {
		if _, err := fmt.Fprintf(w, "%s: %s\n", name, a.Error.Message); err != nil {
			return err
		}
	} else {
		label, version, err := movedLabel(a.Change)
		if err != nil {
			return err
		}
		if a.Change.ID == 0 {
			_, err = fmt.Fprintf(w, "dry run: %s of %s would name v%d; nothing was written\n", label, name, version)
		} else {
			_, err = fmt.Fprintf(w, "%s: %s now names v%d (change %d)\n", name, label, version, a.Change.ID)
		}
		if err != nil {
			return err
		}
	}
	for _, c := range a.Warnings {
		if _, err := fmt.Fprintf(w, "warn: %s: %s\n", c.Name, c.Message); err != nil {
			return err
		}
	}
	return nil
}

// movedLabel finds the label a change of a prompt_labels object moved: the first label, by name, whose version
// after differs from before.
func movedLabel(c core.Change) (string, int64, error) {
	var before, after core.PromptLabelsSpec
	if !absent(c.Before) {
		if err := json.Unmarshal(c.Before, &before); err != nil {
			return "", 0, err
		}
	}
	if !absent(c.After) {
		if err := json.Unmarshal(c.After, &after); err != nil {
			return "", 0, err
		}
	}
	for _, l := range slices.Sorted(maps.Keys(after.Labels)) {
		if v, ok := before.Labels[l]; !ok || v != after.Labels[l] {
			return l, after.Labels[l], nil
		}
	}
	return "", 0, fmt.Errorf("change %d of prompt_labels %s moves no label", c.ID, c.Name)
}
