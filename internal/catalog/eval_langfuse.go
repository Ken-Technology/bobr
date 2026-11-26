// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package catalog

import (
	"encoding/json"
	"fmt"
	"io"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
)

// bobr eval import langfuse: datasets, dataset runs and scores from a Langfuse project, read by the server
// through Langfuse's public API with keys stored as bobr secrets. Not a Write: an import has no dry run, and
// the server audits each dataset it writes.

// langfuseImportTimeout is how long the CLI and the MCP server wait for an import to answer.
const langfuseImportTimeout = 30 * time.Minute

// langfuseAnswer is LangfuseImportResult.
type langfuseAnswer struct {
	Runs          []core.EvalRun `json:"runs"`
	Results       int            `json:"results"`
	Scores        int            `json:"scores"`
	Datasets      int            `json:"datasets"`
	Cases         int            `json:"cases"`
	SkippedNoCall int            `json:"skipped_no_call"`
	Capped        []string       `json:"capped"`
}

func init() {
	register(Command{
		Path:    []string{"eval", "import", "langfuse"},
		Summary: "Import datasets, dataset runs and scores from a Langfuse project through its public API; needs an admin key",
		Args: []Arg{
			{Name: "url", Kind: ArgString, Required: true, Help: "the Langfuse base URL, like https://langfuse.example.com"},
			{Name: "public-key-secret", Kind: ArgString, Required: true, Help: "the secret that holds the Langfuse public key (bobr secret set <name> --value -)"},
			{Name: "secret-key-secret", Kind: ArgString, Required: true, Help: "the secret that holds the Langfuse secret key"},
			{Name: "op", Kind: ArgString, Required: true, Help: "the operation the imported datasets belong to"},
			{Name: "dataset", Kind: ArgList, Help: "a Langfuse dataset name to import; repeat for more; none imports every dataset"},
			{Name: "since", Kind: ArgString, Help: "import only the runs and scores from this date (2026-10-01) or RFC 3339 time on"},
		},
		Mutates: true,
		Build: func(v Values) (Request, error) {
			body := map[string]any{
				"url": v.String("url"), "public_key_secret": v.String("public-key-secret"),
				"secret_key_secret": v.String("secret-key-secret"), "operation": v.String("op"),
			}
			if datasets := v.List("dataset"); len(datasets) > 0 {
				body["datasets"] = datasets
			}
			if v.Has("since") {
				since, err := spendTime("since", v.String("since"))
				if err != nil {
					return Request{}, err
				}
				body["since"] = since
			}
			// The server reads the whole Langfuse project, page by page, before it answers.
			return Request{Method: "POST", Path: "/admin/v1/eval/import/langfuse", Body: body, Timeout: langfuseImportTimeout}, nil
		},
		Print: func(w io.Writer, body []byte) error {
			var ans langfuseAnswer
			if err := json.Unmarshal(body, &ans); err != nil {
				return err
			}
			out := fmt.Sprintf("imported %d datasets (%d cases), %d runs (%d results), %d scores\n",
				ans.Datasets, ans.Cases, len(ans.Runs), ans.Results, ans.Scores)
			if ans.SkippedNoCall > 0 {
				out += fmt.Sprintf("%d scores had no matching call\n", ans.SkippedNoCall)
			}
			for _, c := range ans.Capped {
				out += "limit reached: " + c + "\n"
			}
			_, err := io.WriteString(w, out+"next: bobr dataset list\n")
			return err
		},
	})
}
