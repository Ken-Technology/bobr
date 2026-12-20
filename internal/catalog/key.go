// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package catalog

import (
	"cmp"
	"encoding/json"
	"fmt"
	"io"
	"net/url"
	"strings"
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
			{Name: "tenant", Kind: ArgString, Help: "bind the key to this tenant: it calls only as this tenant (call and change keys only)"},
			{Name: "grant", Kind: ArgList, Help: "an extra right: tenant_keys lets the key set and revoke tenant keys; tenant_data lets it delete a tenant's data and its sessions' scores (unbound keys only); budget-limits:<budget> lets it set that budget's bucket_limits; rate-limits:<rate limit> lets it set that rate limit's bucket_limits; prompts:<prompt or prefix/> lets it push, set and label those prompts, locked ones included; repeat for several (call and change keys only)"},
		},
		Write: true,
		Build: func(v Values) (Request, error) {
			body := map[string]any{"name": v.String("name"), "role": v.String("role")}
			if t := v.String("tenant"); t != "" {
				body["tenant"] = t
			}
			if g := v.List("grant"); len(g) > 0 {
				body["grants"] = g
			}
			return Request{Method: "POST", Path: "/admin/v1/keys", Body: body}, nil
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
	register(Command{
		Path: []string{"key", "rename"},
		Summary: "Rename an API key; it keeps working, and the budgets, the quota and the spend of its calls follow " +
			"the new name",
		Args: []Arg{
			{Name: "id", Kind: ArgString, Positional: true, Required: true, Help: "the key's id, from bobr key list"},
			{Name: "to", Kind: ArgString, Positional: true, Required: true, Help: "its new name, like ci-runner: a-z, 0-9, '.', '_' and '-'; never a name another key has or had"},
		},
		Write: true,
		Build: func(v Values) (Request, error) {
			return Request{Method: "POST", Path: "/admin/v1/keys/" + url.PathEscape(v.String("id")) + "/rename",
				Body: map[string]string{"to": v.String("to")}}, nil
		},
		Print: printKeyRename,
	})
	register(Command{
		Path:    []string{"key", "revoke-many"},
		Summary: "Revoke several API keys at once, in one change set; they stop working at once",
		Args: []Arg{
			{Name: "id", Kind: ArgList, Required: true, Help: "a key's id, from bobr key list; repeat for each key"},
		},
		Write: true,
		Build: func(v Values) (Request, error) {
			return Request{Method: "POST", Path: "/admin/v1/keys/revoke", Body: map[string]any{"ids": v.List("id")}}, nil
		},
		PrintArgs: printKeyBatch,
	})
	register(Command{
		Path:    []string{"key", "set-role"},
		Summary: "Give several API keys one role, in one change set; the role holds from each key's next request",
		Args: []Arg{
			{Name: "id", Kind: ArgList, Required: true, Help: "a key's id, from bobr key list; repeat for each key"},
			{Name: "role", Kind: ArgString, Required: true, Help: "call, read, change or admin"},
		},
		Write: true,
		Build: func(v Values) (Request, error) {
			return Request{Method: "POST", Path: "/admin/v1/keys/update", Body: map[string]any{"ids": v.List("id"), "role": v.String("role")}}, nil
		},
		PrintArgs: printKeyBatch,
	})
}

// printKeys prints the keys as a table; REVOKED is "-" for a live key, TENANT and GRANTS "-" for a key with none,
// LAST USED "-" for a key with no last use.
func printKeys(w io.Writer, body []byte) error {
	var keys []core.APIKey
	if err := json.Unmarshal(body, &keys); err != nil {
		return err
	}
	tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	fmt.Fprintln(tw, "ID\tNAME\tROLE\tPREFIX\tCREATED\tREVOKED\tTENANT\tGRANTS\tLAST USED")
	for _, k := range keys {
		revoked, used := "-", "-"
		if k.RevokedAt != nil {
			revoked = k.RevokedAt.UTC().Format(time.RFC3339)
		}
		if k.LastUsedAt != nil {
			used = k.LastUsedAt.UTC().Format(time.RFC3339)
		}
		fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\t%s\t%s\t%s\t%s\n", k.ID, k.Name, k.Role, k.Prefix, k.CreatedAt.UTC().Format(time.RFC3339), revoked,
			cmp.Or(k.Tenant, "-"), cmp.Or(strings.Join(k.Grants, ","), "-"), used)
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
		binding := ""
		if ans.APIKey.Tenant != "" {
			binding += ", bound to tenant " + ans.APIKey.Tenant
		}
		if len(ans.APIKey.Grants) > 0 {
			binding += ", grants " + strings.Join(ans.APIKey.Grants, ",")
		}
		_, err = fmt.Fprintf(w, "Created key %s with role %s%s.\nKey (shown once):\n%s\n", ans.APIKey.Name, ans.APIKey.Role, binding, ans.Key)
	default:
		_, err = fmt.Fprintf(w, "key %s is revoked\n", ans.Name)
	}
	return err
}

// printKeyBatch prints the answer of key revoke-many or key set-role (set-role has --role): a line per key named,
// saying whether it changed, then the change set when there is one. A dry run prints one line of what would change.
func printKeyBatch(w io.Writer, v Values, body []byte) error {
	var ans struct {
		ChangeSet *core.ChangeSet `json:"change_set"`
		Keys      []core.APIKey   `json:"keys"`
		Changes   []core.Change   `json:"changes"`
	}
	if err := json.Unmarshal(body, &ans); err != nil {
		return err
	}
	role, setRole := v.String("role"), v.Has("role")
	if v.Bool("dry-run") {
		var err error
		if setRole {
			_, err = fmt.Fprintf(w, "dry run: would change %s to %s; nothing was written\n", plural(len(ans.Changes), "key"), role)
		} else {
			_, err = fmt.Fprintf(w, "dry run: would revoke %s; nothing was written\n", plural(len(ans.Changes), "key"))
		}
		return err
	}
	changed := make(map[string]core.Change, len(ans.Changes))
	for _, ch := range ans.Changes {
		changed[ch.Name] = ch
	}
	var b strings.Builder
	for _, k := range ans.Keys {
		ch, ok := changed[k.Name]
		switch {
		case setRole && ok:
			var before, after struct {
				Role core.Role4Key `json:"role"`
			}
			if err := json.Unmarshal(ch.Before, &before); err != nil {
				return err
			}
			if err := json.Unmarshal(ch.After, &after); err != nil {
				return err
			}
			fmt.Fprintf(&b, "key %s: %s -> %s\n", k.Name, before.Role, after.Role)
		case setRole:
			fmt.Fprintf(&b, "key %s is already %s\n", k.Name, k.Role)
		case ok:
			fmt.Fprintf(&b, "revoked key %s (%s)\n", k.Name, k.ID)
		default:
			fmt.Fprintf(&b, "key %s was already revoked\n", k.Name)
		}
	}
	if ans.ChangeSet != nil {
		fmt.Fprintf(&b, "change set %d\n", ans.ChangeSet.ID)
	}
	_, err := io.WriteString(w, b.String())
	return err
}

// printKeyRename prints the answer of key rename: the rename and its change set, or its one change. A dry run, whose
// changes have id 0, says what it would write.
func printKeyRename(w io.Writer, body []byte) error {
	var ans struct {
		ChangeSet *core.ChangeSet `json:"change_set"`
		Key       core.APIKey     `json:"key"`
		Changes   []core.Change   `json:"changes"`
	}
	if err := json.Unmarshal(body, &ans); err != nil {
		return err
	}
	if len(ans.Changes) == 0 {
		return fmt.Errorf("the rename answered no change")
	}
	from, to := ans.Changes[0].RenamedFrom, ans.Key.Name
	var err error
	switch {
	case ans.Changes[0].ID == 0:
		_, err = fmt.Fprintf(w, "dry run: renaming key %s to %s would write %s; nothing was written\n", from, to, plural(len(ans.Changes), "change"))
	case ans.ChangeSet != nil:
		_, err = fmt.Fprintf(w, "renamed key %s to %s (change set %d, %s)\n", from, to, ans.ChangeSet.ID, plural(len(ans.Changes), "change"))
	default:
		_, err = fmt.Fprintf(w, "renamed key %s to %s (change %d)\n", from, to, ans.Changes[0].ID)
	}
	return err
}
