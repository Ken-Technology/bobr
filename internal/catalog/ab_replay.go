// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package catalog

import (
	"encoding/json"
	"fmt"
	"io"
	"strconv"
	"strings"
)

// abReplayRequest is the body of POST /admin/v1/experiments/{name}/replay: phase and sample are left out when not given.
type abReplayRequest struct {
	Suite  string `json:"suite"`
	Phase  *int   `json:"phase,omitempty"`
	Sample *int   `json:"sample,omitempty"`
}

// abReplayAnswer is the part of the replay's answer the printer reads.
type abReplayAnswer struct {
	RunID      string         `json:"run_id"`
	Dataset    string         `json:"dataset"`
	Phase      int            `json:"phase"`
	Cases      map[string]int `json:"cases"`
	Candidates []string       `json:"candidates"`
	Changed    []string       `json:"changed"`
	CapUSD     float64        `json:"cap_usd"`
}

func init() {
	register(Command{
		Path:    []string{"ab", "replay"},
		Summary: "Replay a phase's arms on the same captured inputs as an eval run of a suite; the phase's report shows the newest replay",
		Args: []Arg{
			{Name: "name", Kind: ArgString, Positional: true, Required: true, Help: "experiment name"},
			{Name: "suite", Kind: ArgString, Required: true, Help: "the eval suite to run, on the experiment's operation"},
			{Name: "phase", Kind: ArgInt, Help: "the phase to replay; the newest when left out"},
			{Name: "sample", Kind: ArgInt, Help: "how many captured calls to replay, split evenly across the arms, 1 to 1000 (default 50)"},
		},
		Write: true,
		Build: func(v Values) (Request, error) {
			body := abReplayRequest{Suite: v.String("suite")}
			if v.Has("phase") {
				n := v.Int("phase")
				body.Phase = &n
			}
			if v.Has("sample") {
				n := v.Int("sample")
				body.Sample = &n
			}
			return Request{Method: "POST", Path: experimentPath(v.String("name")) + "/replay", Body: body}, nil
		},
		Print: printABReplay,
	})
}

// printABReplay prints a replay on one line, such as "run 0193..., dataset ab.draft-concise.p2-1764000000, phase 2:
// 20 cases (default 10, concise 10), cap 2 USD", then one line per arm whose settings changed since the phase.
func printABReplay(w io.Writer, body []byte) error {
	var r abReplayAnswer
	if err := json.Unmarshal(body, &r); err != nil {
		return err
	}
	total, arms := 0, []string{}
	for _, c := range r.Candidates {
		arm := strings.TrimPrefix(c, "variant:")
		total += r.Cases[arm]
		arms = append(arms, fmt.Sprintf("%s %d", arm, r.Cases[arm]))
	}
	head := "run " + r.RunID
	if r.RunID == "" {
		head = "dry run"
	}
	if _, err := fmt.Fprintf(w, "%s, dataset %s, phase %d: %d cases (%s), cap %s USD\n", head, r.Dataset, r.Phase, total,
		strings.Join(arms, ", "), strconv.FormatFloat(r.CapUSD, 'f', -1, 64)); err != nil {
		return err
	}
	for _, arm := range r.Changed {
		if _, err := fmt.Fprintf(w, "%s changed since phase %d; the replay ran its current settings\n", arm, r.Phase); err != nil {
			return err
		}
	}
	return nil
}
