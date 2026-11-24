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
		Path:    []string{"key", "list"},
		Summary: "List the project's API keys, revoked ones included, oldest first",
		Build: func(v Values) (Request, error) {
			return Request{Method: "GET", Path: "/admin/v1/keys"}, nil
		},
		Print: printKeys,
	})
	register(Command{
		Path:    []string{"key", "create"},
		Summary: "Create an API key with one role; the key is shown this once",
		Args: []Arg{
			{Name: "name", Kind: ArgString, Positional: true, Required: true, Help: "key name, like ci; never reused in the project"},
			{Name: "role", Kind: ArgString, Required: true, Help: "call, read, change or admin"},
		},
		Write: true,
		Build: func(v Values) (Request, error) {
			return Request{Method: "POST", Path: "/admin/v1/keys",
				Body: map[string]string{"name": v.String("name"), "role": v.String("role")}}, nil
		},
		Print: printKeyWrite,
	})
	register(Command{
		Path:    []string{"key", "revoke"},
		Summary: "Revoke an API key; it stops working at once",
		Args: []Arg{
			{Name: "id", Kind: ArgString, Positional: true, Required: true, Help: "the key's id, from bobr key list"},
		},
		Write: true,
		Build: func(v Values) (Request, error) {
			return Request{Method: "DELETE", Path: "/admin/v1/keys/" + url.PathEscape(v.String("id"))}, nil
		},
		Print: printKeyWrite,
	})
}

// printKeys prints the keys as a table; REVOKED is "-" for a live key.
func printKeys(w io.Writer, body []byte) error {
	var keys []core.APIKey
	if err := json.Unmarshal(body, &keys); err != nil {
		return err
	}
	tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	fmt.Fprintln(tw, "ID\tNAME\tROLE\tPREFIX\tCREATED\tREVOKED")
	for _, k := range keys {
		revoked := "-"
		if k.RevokedAt != nil {
			revoked = k.RevokedAt.UTC().Format(time.RFC3339)
		}
		fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\t%s\n", k.ID, k.Name, k.Role, k.Prefix, k.CreatedAt.UTC().Format(time.RFC3339), revoked)
	}
	return tw.Flush()
}

// printKeyWrite prints the answer of key create or key revoke: the new key (shown once), the revoked key,
// or a dry run's change.
func printKeyWrite(w io.Writer, body []byte) error {
	var ans struct {
		Key    string       `json:"key"`     // create
		APIKey *core.APIKey `json:"api_key"` // create
		Change *core.Change `json:"change"`  // a dry run
		Name   string       `json:"name"`    // revoke answers the key itself
	}
	if err := json.Unmarshal(body, &ans); err != nil {
		return err
	}
	var err error
	switch {
	case ans.Change != nil && len(ans.Change.After) > 0:
		var after struct {
			Role core.Role4Key `json:"role"`
		}
		if err := json.Unmarshal(ans.Change.After, &after); err != nil {
			return err
		}
		_, err = fmt.Fprintf(w, "dry run: key %s would be created with role %s; nothing was written\n", ans.Change.Name, after.Role)
	case ans.Change != nil:
		_, err = fmt.Fprintf(w, "dry run: key %s would be revoked; nothing was written\n", ans.Change.Name)
	case ans.APIKey != nil:
		_, err = fmt.Fprintf(w, "Created key %s with role %s.\nKey (shown once):\n%s\n", ans.APIKey.Name, ans.APIKey.Role, ans.Key)
	default:
		_, err = fmt.Fprintf(w, "key %s is revoked\n", ans.Name)
	}
	return err
}
