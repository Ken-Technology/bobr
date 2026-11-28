// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package catalog

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strconv"
	"text/tabwriter"

	"github.com/Ken-Technology/bobr/internal/core"
)

func init() {
	register(Command{
		Path: []string{"prompt", "check"},
		Summary: "Run the promotion checks on moving a label to a version, writing nothing; exits 7 when a check " +
			"that counts fails, 8 on an answer the CLI cannot read",
		Args: []Arg{
			{Name: "name", Kind: ArgString, Positional: true, Required: true, Help: "prompt name, like support/reply-system"},
			{Name: "version", Kind: ArgInt, Positional: true, Required: true, Help: "the version to check"},
			{Name: "label", Kind: ArgString, Default: "production", Help: "the label it would move"},
		},
		Build: func(v Values) (Request, error) {
			version, err := positiveInt(v, "version")
			if err != nil {
				return Request{}, err
			}
			return Request{Method: "POST", Path: promptPath(v.String("name")) + "/check",
				Body: map[string]any{"version": version, "label": v.String("label")}}, nil
		},
		Print: printPromptCheck,
		Exit:  promptCheckExit,
	})
}

// positiveInt reads an int argument of 1 or more. A positional word reaches Values as the CLI typed it, a
// string; a flag or an MCP argument is already a number.
func positiveInt(v Values, name string) (int, error) {
	n := v.Int(name)
	if s, ok := v[name].(string); ok {
		var err error
		if n, err = strconv.Atoi(s); err != nil {
			n = 0
		}
	}
	if n < 1 {
		return 0, errors.New("the " + name + " must be a whole number, 1 or more")
	}
	return n, nil
}

// promptCheckAnswer is the part of a check answer (CheckPromptResult) the CLI reads.
type promptCheckAnswer struct {
	Label       string             `json:"label"`
	FromVersion int64              `json:"from_version"`
	Version     int64              `json:"version"`
	OK          *bool              `json:"ok"`
	Checks      []core.CheckResult `json:"checks"`
}

// printPromptCheck prints one line per check, "ok", "FAIL" or (a failed advisory result) "warn", its name and its
// message, then a summary: "all checks pass", "all checks that count pass; <k> advisory warnings" or "<n> of <m>
// checks fail". An answer with no checks says why when it can: the label already names the version.
func printPromptCheck(w io.Writer, body []byte) error {
	var a promptCheckAnswer
	if err := json.Unmarshal(body, &a); err != nil {
		return err
	}
	if len(a.Checks) == 0 {
		var err error
		if a.Version > 0 && a.FromVersion == a.Version {
			_, err = fmt.Fprintf(w, "%s already names v%d; nothing to check\n", a.Label, a.Version)
		} else {
			_, err = fmt.Fprintln(w, "no checks ran")
		}
		return err
	}
	tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	failed, warned := 0, 0
	for _, c := range a.Checks {
		status := "ok"
		switch {
		case c.OK:
		case c.Advisory:
			status = "warn"
			warned++
		default:
			status = "FAIL"
			failed++
		}
		if _, err := fmt.Fprintf(tw, "%-4s\t%s\t%s\n", status, c.Name, c.Message); err != nil {
			return err
		}
	}
	if err := tw.Flush(); err != nil {
		return err
	}
	var err error
	switch {
	case failed > 0:
		_, err = fmt.Fprintf(w, "%d of %d checks fail\n", failed, len(a.Checks))
	case warned == 1:
		_, err = fmt.Fprintln(w, "all checks that count pass; 1 advisory warning")
	case warned > 0:
		_, err = fmt.Fprintf(w, "all checks that count pass; %d advisory warnings\n", warned)
	default:
		_, err = fmt.Fprintln(w, "all checks pass")
	}
	return err
}

// promptCheckExit is 7 (cli.ExitCheckFailed, exitCheckFailed here) when the answer's ok is false: a check that
// counts failed; 0 when it is true; and 8 (exitUndecided) for an answer with no ok, which this CLI cannot read.
func promptCheckExit(body []byte) int {
	var a promptCheckAnswer
	switch {
	case json.Unmarshal(body, &a) != nil || a.OK == nil:
		return exitUndecided
	case !*a.OK:
		return exitCheckFailed
	}
	return 0
}
