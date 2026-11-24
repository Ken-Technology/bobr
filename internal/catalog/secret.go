// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package catalog

import (
	"encoding/json"
	"fmt"
	"io"
	"net/url"
	"text/tabwriter"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
)

func init() {
	register(Command{
		Path:    []string{"secret", "set"},
		Summary: "Store a secret, encrypted, such as a vendor key or the change webhook's signing secret; it is never shown again",
		Args: []Arg{
			{Name: "name", Kind: ArgString, Positional: true, Required: true, Help: "secret name, like hook-secret; a vendor's key_ref or the settings' webhook_secret_ref names it"},
			{Name: "value", Kind: ArgString, Required: true, Stdin: true, Help: "the secret; prefer - to read it from standard input, so it stays out of shell history and the process list"},
		},
		Write: true,
		// A secret typed to an agent over MCP would sit in its transcript and its vendor's logs; the CLI reads it from stdin.
		CLIOnly: true,
		Build: func(v Values) (Request, error) {
			return Request{Method: "PUT", Path: "/admin/v1/secrets/" + url.PathEscape(v.String("name")),
				Body: map[string]string{"value": v.String("value")}}, nil
		},
		// The answer is 204 with no body, or on a dry run 200 {"change": ...}.
		Print: func(w io.Writer, body []byte) error {
			if len(body) == 0 {
				_, err := fmt.Fprintln(w, "secret stored")
				return err
			}
			return printSecretChange(w, body)
		},
	})
	register(Command{
		Path:    []string{"secret", "list"},
		Summary: "List the project's secrets by name, with when each was last set; never their values",
		Build: func(v Values) (Request, error) {
			return Request{Method: "GET", Path: "/admin/v1/secrets"}, nil
		},
		Print: func(w io.Writer, body []byte) error {
			var ans struct {
				Secrets []core.SecretInfo `json:"secrets"`
			}
			if err := json.Unmarshal(body, &ans); err != nil {
				return err
			}
			tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
			fmt.Fprintln(tw, "NAME\tUPDATED")
			for _, s := range ans.Secrets {
				fmt.Fprintf(tw, "%s\t%s\n", s.Name, s.UpdatedAt.UTC().Format(time.RFC3339))
			}
			return tw.Flush()
		},
	})
	register(Command{
		Path:    []string{"secret", "delete"},
		Summary: "Delete a secret that no vendor key_ref and no webhook_secret_ref names",
		Args: []Arg{
			{Name: "name", Kind: ArgString, Positional: true, Required: true, Help: "secret name, from bobr secret list"},
		},
		Write: true,
		Build: func(v Values) (Request, error) {
			return Request{Method: "DELETE", Path: "/admin/v1/secrets/" + url.PathEscape(v.String("name"))}, nil
		},
		Print: printSecretChange,
	})
}

// printSecretChange prints the change of a secret write: {"change": ...}, with ID 0 on a dry run.
func printSecretChange(w io.Writer, body []byte) error {
	var ans struct {
		Change core.Change `json:"change"`
	}
	if err := json.Unmarshal(body, &ans); err != nil {
		return err
	}
	c := ans.Change
	deleted := len(c.After) == 0 || string(c.After) == "null"
	var err error
	switch {
	case c.ID == 0 && deleted:
		_, err = fmt.Fprintf(w, "dry run: secret %s would be deleted; nothing was written\n", c.Name)
	case c.ID == 0:
		_, err = fmt.Fprintf(w, "dry run: secret %s would be version %d; nothing was written\n", c.Name, c.Version)
	default:
		_, err = fmt.Fprintf(w, "secret %s deleted (change %d)\n", c.Name, c.ID)
	}
	return err
}
