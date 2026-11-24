// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package catalog

import (
	"encoding/json"
	"fmt"
	"io"

	"github.com/Ken-Technology/bobr/internal/core"
)

func init() {
	register(Command{
		Path:    []string{"whoami"},
		Summary: "Show who the caller is: the key's name, its project and its role",
		Build: func(v Values) (Request, error) {
			return Request{Method: "GET", Path: "/admin/v1/me"}, nil
		},
		Print: printMe,
	})
}

// printMe prints "<name> (<kind>) in project <project>, role <role>".
func printMe(w io.Writer, body []byte) error {
	var p core.Principal
	if err := json.Unmarshal(body, &p); err != nil {
		return err
	}
	_, err := fmt.Fprintf(w, "%s (%s) in project %s, role %s\n", p.Name, p.Kind, p.Project, p.Role)
	return err
}
