// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package catalog

import (
	"encoding/json"
	"fmt"
	"io"
	"net/url"

	"github.com/Ken-Technology/bobr/internal/core"
)

// bobr eval rescore: score a run's kept outputs again with the suite's scorers as they are now.

func init() {
	register(Command{
		Path:    []string{"eval", "rescore"},
		Summary: "Score a run's kept outputs again with the suite's current scorers in a new run, calling no candidate",
		Args: []Arg{
			{Name: "run", Kind: ArgString, Positional: true, Required: true, Help: "the run id, from bobr eval list"},
			{Name: "fresh", Kind: ArgBool, Help: "ask every judge again, reusing no earlier verdict"},
			{Name: "dry-run", Kind: ArgBool, Help: "show what the rescore would score, and start nothing"},
		},
		Mutates: true,
		Build: func(v Values) (Request, error) {
			body := struct {
				Fresh bool `json:"fresh,omitempty"`
			}{v.Bool("fresh")}
			req := Request{Method: "POST", Path: evalRunsPath(v.String("run"), "rescore"), Body: body}
			if v.Bool("dry-run") {
				req.Query = url.Values{"dry_run": {"true"}}
			}
			return req, nil
		},
		PrintArgs: func(w io.Writer, v Values, body []byte) error {
			if v.Bool("dry-run") {
				return printEvalPreview(w, body)
			}
			var r core.EvalRun
			if err := json.Unmarshal(body, &r); err != nil {
				return err
			}
			_, err := fmt.Fprintf(w, "rescore run %s started from %s\nnext: bobr eval show %s\n", r.ID, r.ParentRun, r.ID)
			return err
		},
	})
}
