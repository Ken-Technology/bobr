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
		Path:    []string{"status"},
		Summary: "Show whether bobr serves your project, and its last change. Liveness probes use GET /healthz, which does not read the database",
		Build: func(v Values) (Request, error) {
			return Request{Method: "GET", Path: "/admin/v1/status"}, nil
		},
		Print: func(w io.Writer, body []byte) error {
			var s struct {
				Ready        bool   `json:"ready"`
				Version      string `json:"version"`
				Project      string `json:"project"`
				LastChangeID int64  `json:"last_change_id"`
			}
			if err := json.Unmarshal(body, &s); err != nil {
				return err
			}
			_, err := fmt.Fprintf(w, "ready: %t\nproject: %s\nversion: %s\nlast change: %d\n", s.Ready, s.Project, s.Version, s.LastChangeID)
			return err
		},
	})
}
