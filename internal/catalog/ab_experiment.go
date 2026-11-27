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
	"strconv"
	"strings"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
)

func init() {
	register(Command{
		Path:    []string{"ab", "start"},
		Summary: "Start an experiment, optionally setting its operation's weights",
		Args: []Arg{
			{Name: "name", Kind: ArgString, Positional: true, Required: true, Help: "experiment name"},
			{Name: "weights", Kind: ArgString, Help: "variant weights, such as default=90,concise=10; variants not named keep theirs"},
		},
		Write: true,
		Build: func(v Values) (Request, error) {
			req := Request{Method: "POST", Path: experimentPath(v.String("name")) + "/start"}
			if v.Has("weights") {
				w, err := parseWeights(v.String("weights"))
				if err != nil {
					return Request{}, err
				}
				req.Body = map[string]any{"weights": w}
			}
			return req, nil
		},
		Print: printABWrite,
	})
	register(Command{
		Path:    []string{"ab", "ramp"},
		Summary: "Change a running experiment's weights, which starts a new phase",
		Args: []Arg{
			{Name: "name", Kind: ArgString, Positional: true, Required: true, Help: "experiment name"},
			{Name: "weights", Kind: ArgString, Required: true, Help: "variant weights, such as default=50,concise=50; variants not named keep theirs"},
		},
		Write: true,
		Build: func(v Values) (Request, error) {
			w, err := parseWeights(v.String("weights"))
			if err != nil {
				return Request{}, err
			}
			return Request{Method: "POST", Path: experimentPath(v.String("name")) + "/ramp", Body: map[string]any{"weights": w}}, nil
		},
		Print: printABWrite,
	})
	register(Command{
		Path:    []string{"ab", "show"},
		Summary: "Show an experiment with its phases and events",
		Args:    []Arg{{Name: "name", Kind: ArgString, Positional: true, Required: true, Help: "experiment name"}},
		Build: func(v Values) (Request, error) {
			return Request{Method: "GET", Path: experimentPath(v.String("name"))}, nil
		},
		Print: printExperiment,
	})
}

// experimentPath is the path of one experiment.
func experimentPath(name string) string {
	return "/admin/v1/experiments/" + url.PathEscape(name)
}

// parseWeights reads comma-separated name=weight pairs, such as default=90,concise=10. Each name is a variant
// name, each weight a whole number of at least 0, and no name comes twice. An error names the bad part.
func parseWeights(s string) (map[string]int, error) {
	out := map[string]int{}
	for _, part := range strings.Split(s, ",") {
		name, value, ok := strings.Cut(part, "=")
		name, value = strings.TrimSpace(name), strings.TrimSpace(value)
		switch {
		case !ok:
			return nil, fmt.Errorf("--weights: %q is not name=weight, such as default=90", part)
		case !core.ValidName(name):
			return nil, fmt.Errorf("--weights: %q is not a variant name", name)
		}
		n, err := strconv.Atoi(value)
		if err != nil || n < 0 {
			return nil, fmt.Errorf("--weights: the weight in %q must be a whole number of 0 or more", part)
		}
		if _, dup := out[name]; dup {
			return nil, fmt.Errorf("--weights: %s is named twice", name)
		}
		out[name] = n
	}
	return out, nil
}

// printABWrite prints an ABWriteResult, one line per change in order: "<kind> <name> is now version N (change
// C)", or on a dry run "dry run: <kind> <name> would be version N; nothing was written". With no change it
// prints "nothing changed".
func printABWrite(w io.Writer, body []byte) error {
	var ans struct {
		Objects []core.Object `json:"objects"`
		Changes []core.Change `json:"changes"`
	}
	if err := json.Unmarshal(body, &ans); err != nil {
		return err
	}
	if len(ans.Changes) == 0 {
		_, err := fmt.Fprintln(w, "nothing changed")
		return err
	}
	for _, c := range ans.Changes {
		var err error
		if c.ID == 0 {
			_, err = fmt.Fprintf(w, "dry run: %s %s would be version %d; nothing was written\n", c.Kind, c.Name, c.Version)
		} else {
			_, err = fmt.Fprintf(w, "%s %s is now version %d (change %d)\n", c.Kind, c.Name, c.Version, c.ID)
		}
		if err != nil {
			return err
		}
	}
	return printWarnings(w, body)
}

// printExperiment prints an experiment: its state, operation, control and unit on one line, then one line per
// phase with its weights by variant name, then one line per event.
func printExperiment(w io.Writer, body []byte) error {
	var d core.ExperimentDetail
	if err := json.Unmarshal(body, &d); err != nil {
		return err
	}
	spec := d.Spec.WithDefaults()
	if _, err := fmt.Fprintf(w, "experiment %s is %s: operation %s, control %s, unit %s\n",
		d.Name, spec.State, spec.Operation, spec.Control, spec.Unit); err != nil {
		return err
	}
	for _, p := range d.Phases {
		var weights []string
		for _, name := range slices.Sorted(maps.Keys(p.Weights)) {
			weights = append(weights, fmt.Sprintf("%s %d", name, p.Weights[name]))
		}
		if _, err := fmt.Fprintf(w, "phase %d since %s: %s\n", p.Number, p.Start.UTC().Format(time.RFC3339), strings.Join(weights, ", ")); err != nil {
			return err
		}
	}
	for _, e := range d.Events {
		line := fmt.Sprintf("%s %s in phase %d", e.At.UTC().Format(time.RFC3339), e.Type, e.Phase)
		if e.Kind != "" {
			line += fmt.Sprintf(": %s %s", e.Kind, e.Name)
		}
		if e.Detail != "" {
			line += ", " + e.Detail
		}
		if _, err := fmt.Fprintln(w, line); err != nil {
			return err
		}
	}
	return nil
}
