// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package catalog

import (
	"encoding/json"
	"fmt"
	"io"
	"net/url"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
)

// bobr batch repoll: an abandoned or cancelled vendor batch polled again. Unlike the job commands, it is an
// audited write with a required reason and a dry run.
func init() {
	register(Command{
		Path:        []string{"batch", "repoll"},
		Summary:     "Poll an abandoned or cancelled vendor batch again and take its billed answers",
		Args:        []Arg{{Name: "chunk", Kind: ArgString, Positional: true, Required: true, Help: "the chunk id, from bobr batch explain"}},
		Write:       true,
		NeedsReason: true,
		ReasonHelp:  "why the vendor batch is polled again; it is stored on the job's repoll event",
		Build: func(v Values) (Request, error) {
			return Request{Method: "POST", Path: "/admin/v1/batch/chunks/" + url.PathEscape(v.String("chunk")) + "/repoll"}, nil
		},
		Print: printRepoll,
	})
}

// printRepoll prints "chunk <id>: <state>, next poll <time>", with "(dry run)" on a dry run.
func printRepoll(w io.Writer, body []byte) error {
	var ans struct {
		core.BatchChunk
		DryRun bool `json:"dry_run"`
	}
	if err := json.Unmarshal(body, &ans); err != nil {
		return err
	}
	next := "not set"
	if ans.NextPollAt != nil {
		next = ans.NextPollAt.UTC().Format(time.RFC3339)
	}
	line := fmt.Sprintf("chunk %s: %s, next poll %s", ans.ID, ans.State, next)
	if ans.DryRun {
		line += " (dry run)"
	}
	_, err := fmt.Fprintln(w, line)
	return err
}
