// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package catalog

import (
	"encoding/json"
	"fmt"
	"io"
)

func init() {
	register(Command{
		Path:    []string{"thinking", "mismatches"},
		Summary: "List each operation, variant and override that asks for a thinking level its model lacks, with what is sent",
		Build: func(Values) (Request, error) {
			return Request{Method: "GET", Path: "/admin/v1/thinking/mismatches"}, nil
		},
		Print: printThinkingMismatches,
	})
}

// printThinkingMismatches prints each mismatch's sentence, one per line, or one line saying there is none.
func printThinkingMismatches(w io.Writer, body []byte) error {
	var ans struct {
		Mismatches []struct {
			Message string `json:"message"`
		} `json:"mismatches"`
	}
	if err := json.Unmarshal(body, &ans); err != nil {
		return err
	}
	if len(ans.Mismatches) == 0 {
		_, err := fmt.Fprintln(w, "no setting asks for a thinking level its model lacks")
		return err
	}
	for _, m := range ans.Mismatches {
		if _, err := fmt.Fprintln(w, m.Message); err != nil {
			return err
		}
	}
	return nil
}
