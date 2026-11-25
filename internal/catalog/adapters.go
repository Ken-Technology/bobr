// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package catalog

import (
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"text/tabwriter"

	"github.com/Ken-Technology/bobr/internal/core"
)

func init() {
	register(Command{
		Path:    []string{"adapters"},
		Summary: "List the adapters this bobr serves, with their types and auth modes",
		Build: func(Values) (Request, error) {
			return Request{Method: "GET", Path: "/admin/v1/adapters"}, nil
		},
		Print: printAdapters,
	})
}

// printAdapters prints GET /admin/v1/adapters as a table: NAME, TYPES, AUTH and KEY HEADER, with the types and
// auth modes joined by ",". An adapter whose types come from each vendor (mapped) shows (per vendor), and an
// empty key header shows the default, Authorization (Bearer).
func printAdapters(w io.Writer, body []byte) error {
	var adapters []struct {
		Name      string               `json:"name"`
		Types     []core.OperationType `json:"types"`
		Auth      []string             `json:"auth"`
		KeyHeader string               `json:"key_header"`
	}
	if err := json.Unmarshal(body, &adapters); err != nil {
		return err
	}
	tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	fmt.Fprintln(tw, "NAME\tTYPES\tAUTH\tKEY HEADER")
	for _, a := range adapters {
		types := make([]string, len(a.Types))
		for i, t := range a.Types {
			types[i] = string(t)
		}
		typeList := strings.Join(types, ",")
		if typeList == "" {
			typeList = "(per vendor)"
		}
		keyHeader := a.KeyHeader
		if keyHeader == "" {
			keyHeader = "Authorization (Bearer)"
		}
		fmt.Fprintf(tw, "%s\t%s\t%s\t%s\n", a.Name, typeList, strings.Join(a.Auth, ","), keyHeader)
	}
	return tw.Flush()
}
