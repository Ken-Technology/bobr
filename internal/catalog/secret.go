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
		Print: printSecretPut("secret stored"),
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

// printSecretPut prints the answer of a secret write, {"vendors": [...], "warning": ...} with the change on a dry
// run: stored, or what the dry run would write, then "warn: <warning>" when there is one. A server from before the
// answer had a body answers 204 with none.
func printSecretPut(stored string) func(io.Writer, []byte) error {
	return func(w io.Writer, body []byte) error {
		var ans struct {
			Change  *core.Change `json:"change"`
			Warning string       `json:"warning"`
		}
		if len(body) > 0 {
			if err := json.Unmarshal(body, &ans); err != nil {
				return err
			}
		}
		var err error
		if c := ans.Change; c != nil {
			_, err = fmt.Fprintf(w, "dry run: secret %s would be version %d; nothing was written\n", c.Name, c.Version)
		} else {
			_, err = fmt.Fprintln(w, stored)
		}
		if err == nil && ans.Warning != "" {
			_, err = fmt.Fprintln(w, "warn: "+ans.Warning)
		}
		return err
	}
}

// printSecretChange prints the change of a secret delete: {"change": ...}, with ID 0 on a dry run.
func printSecretChange(w io.Writer, body []byte) error {
	var ans struct {
		Change core.Change `json:"change"`
	}
	if err := json.Unmarshal(body, &ans); err != nil {
		return err
	}
	c := ans.Change
	var err error
	if c.ID == 0 {
		_, err = fmt.Fprintf(w, "dry run: secret %s would be deleted; nothing was written\n", c.Name)
	} else {
		_, err = fmt.Fprintf(w, "secret %s deleted (change %d)\n", c.Name, c.ID)
	}
	return err
}
