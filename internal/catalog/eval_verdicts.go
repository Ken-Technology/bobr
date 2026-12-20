// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package catalog

import (
	"fmt"
	"io"

	"github.com/Ken-Technology/bobr/internal/core"
)

// printVerdicts writes each candidate's result, right after the run's first line: its sentence, then the lines that
// kept it from passing. Nothing when vs is empty.
func printVerdicts(w io.Writer, vs []core.RunVerdict) error {
	for _, v := range vs {
		if _, err := fmt.Fprintf(w, "result: %s\n", v.Sentence); err != nil {
			return err
		}
		for _, r := range v.Reasons {
			if r.Effect != core.EffectBlocks && r.Effect != core.EffectFails {
				continue
			}
			if _, err := fmt.Fprintf(w, "  why: %s\n", r.Text); err != nil {
				return err
			}
		}
	}
	return nil
}
