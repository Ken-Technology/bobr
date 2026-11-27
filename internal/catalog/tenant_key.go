// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package catalog

import (
	"encoding/json"
	"fmt"
	"io"
	"net/url"
	"strconv"
	"text/tabwriter"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
)

// tenant-key: a tenant's own vendor keys. set carries the key, so it is CLI-only: a key typed into an agent ends up
// in its transcript and its vendor's logs. The others carry no key and are MCP tools too.

func init() {
	register(Command{
		Path:    []string{"tenant-key", "set"},
		Summary: "Store a tenant's own key for a vendor; bobr checks it with the vendor unless --no-verify and never shows it again",
		Args: []Arg{
			{Name: "tenant", Kind: ArgString, Positional: true, Required: true, Help: "the tenant, as calls send it in X-Bobr-Tenant"},
			{Name: "vendor", Kind: ArgString, Positional: true, Required: true, Help: "the vendor object the key is for"},
			{Name: "value", Kind: ArgString, Required: true, Stdin: true, Help: "the key; prefer - to read it from standard input, so it stays out of shell history and the process list"},
			{Name: "no-verify", Kind: ArgBool, Help: "store the key without checking it with the vendor; it is stored unverified"},
			{Name: "mode", Kind: ArgString, Help: "fallback (the default: the operator's key serves when this key fails) or exclusive (this key or an error); left out, a replaced key keeps its mode"},
			{Name: "zdr", Kind: ArgString, Help: "account: the tenant's own account with this vendor keeps no data"},
			{Name: "no-training", Kind: ArgString, Help: "account: the tenant's own account is not used for training"},
			{Name: "region", Kind: ArgList, Help: "a region where the tenant's account processes data, like eu-west-1; repeat for several"},
			{Name: "evidence", Kind: ArgString, Help: "why the tenant's account has these properties, such as a contract and its section"},
		},
		Write:   true,
		CLIOnly: true, // a key typed into an agent ends up in its transcript: never an MCP tool
		Build:   buildTenantKeySet,
		Print:   printTenantKeyWrite,
	})
	register(Command{
		Path:    []string{"tenant-key", "mode"},
		Summary: "Choose what a tenant's calls do when its key for a vendor fails: fallback to the operator's key, or exclusive",
		Args: []Arg{
			{Name: "tenant", Kind: ArgString, Positional: true, Required: true, Help: "the tenant, as calls send it in X-Bobr-Tenant"},
			{Name: "vendor", Kind: ArgString, Positional: true, Required: true, Help: "the vendor object the key is for"},
			{Name: "mode", Kind: ArgString, Positional: true, Required: true, Help: "fallback or exclusive"},
		},
		Write: true, // carries no key, so it is the MCP tool tenant_key_mode
		Build: func(v Values) (Request, error) {
			path, err := tenantKeyPath(v)
			if err != nil {
				return Request{}, err
			}
			return Request{Method: "PATCH", Path: path, Body: map[string]string{"mode": v.String("mode")}}, nil
		},
		Print: printTenantKeyMode,
	})
	register(Command{
		Path:    []string{"tenant-key", "list"},
		Summary: "List live tenant keys, one tenant's or the project's, with their health; never the keys themselves",
		Args: []Arg{
			{Name: "tenant", Kind: ArgString, Positional: true, Help: "only this tenant's keys"},
			{Name: "vendor", Kind: ArgString, Help: "only keys for this vendor"},
			{Name: "limit", Kind: ArgInt, Help: "keys per page, 1 to 500 (default 100)"},
			{Name: "cursor", Kind: ArgString, Help: "the next cursor a previous page printed"},
		},
		Build: func(v Values) (Request, error) {
			q := url.Values{}
			for _, k := range []string{"vendor", "cursor"} {
				if s := v.String(k); s != "" {
					q.Set(k, s)
				}
			}
			if v.Has("limit") {
				q.Set("limit", strconv.Itoa(v.Int("limit")))
			}
			path := "/admin/v1/tenant-keys"
			if t := v.String("tenant"); t != "" {
				seg, err := pathSegment("tenant", t)
				if err != nil {
					return Request{}, err
				}
				path = "/admin/v1/tenants/" + seg + "/keys"
			}
			return Request{Method: "GET", Path: path, Query: q}, nil
		},
		Print: printTenantKeys,
	})
	register(Command{
		Path:    []string{"tenant-key", "revoke"},
		Summary: "Revoke a tenant's key for a vendor and shred it; the tenant's calls stop using it at once",
		Args: []Arg{
			{Name: "tenant", Kind: ArgString, Positional: true, Required: true, Help: "the tenant, as calls send it in X-Bobr-Tenant"},
			{Name: "vendor", Kind: ArgString, Positional: true, Required: true, Help: "the vendor object the key is for"},
		},
		Write: true,
		Build: func(v Values) (Request, error) {
			path, err := tenantKeyPath(v)
			if err != nil {
				return Request{}, err
			}
			return Request{Method: "DELETE", Path: path}, nil
		},
		Print: printTenantKeyWrite,
	})
}

// tenantKeyPath is the route of one tenant's key for one vendor, each part path-escaped: a tenant may hold a slash.
func tenantKeyPath(v Values) (string, error) {
	tenant, err := pathSegment("tenant", v.String("tenant"))
	if err != nil {
		return "", err
	}
	vendor, err := pathSegment("vendor", v.String("vendor"))
	if err != nil {
		return "", err
	}
	return "/admin/v1/tenants/" + tenant + "/keys/" + vendor, nil
}

// pathSegment is name path-escaped as one segment. An empty name, "." or ".." is refused: Go's server cleans a dot
// segment out of the path and redirects there, so the request would reach another route (/admin/v1/tenants/../keys
// is /admin/v1/keys, the API keys). Escaping the dots does not help: the URL standard reads %2e%2e as "..".
func pathSegment(what, name string) (string, error) {
	if name == "" || name == "." || name == ".." {
		return "", fmt.Errorf("%s must not be empty, . or ..", what)
	}
	return url.PathEscape(name), nil
}

// buildTenantKeySet builds the PUT: the key and verify, the mode only when --mode is given, and the privacy claims
// only when a claim flag is given, each left out when not given. The server checks the values.
func buildTenantKeySet(v Values) (Request, error) {
	body := map[string]any{"key": v.String("value"), "verify": !v.Bool("no-verify")}
	if v.Has("mode") {
		body["mode"] = v.String("mode")
	}
	privacy := map[string]any{}
	for _, f := range []struct{ flag, field string }{{"zdr", "zdr"}, {"no-training", "no_training"}, {"evidence", "evidence"}} {
		if v.Has(f.flag) {
			privacy[f.field] = v.String(f.flag)
		}
	}
	if v.Has("region") {
		privacy["regions"] = v.List("region")
	}
	if len(privacy) > 0 {
		body["privacy"] = privacy
	}
	path, err := tenantKeyPath(v)
	if err != nil {
		return Request{}, err
	}
	return Request{Method: "PUT", Path: path, Body: body}, nil
}

// tenantKeyAnswer is the answer of a set, a mode change or a revoke.
type tenantKeyAnswer struct {
	TenantKey *core.TenantKey `json:"tenant_key"`
	Change    *core.Change    `json:"change"`
}

// printTenantKeyWrite prints the answer of tenant-key set or revoke, or of their dry runs. The answer never holds a
// key, so neither does what it prints.
func printTenantKeyWrite(w io.Writer, body []byte) error {
	var ans tenantKeyAnswer
	if err := json.Unmarshal(body, &ans); err != nil {
		return err
	}
	k := ans.TenantKey
	if k == nil {
		k = &core.TenantKey{}
	}
	var err error
	switch {
	case ans.Change != nil && ans.Change.ID == 0 && len(ans.Change.After) == 0:
		_, err = fmt.Fprintf(w, "dry run: tenant key %s for %s on %s would be revoked; nothing was written\n", k.ID, k.Tenant, k.Vendor)
	case ans.Change != nil && ans.Change.ID == 0:
		_, err = fmt.Fprintf(w, "dry run: the key for %s on %s would be set (hint %s, verified %s); nothing was written\n",
			k.Tenant, k.Vendor, k.Hint, k.Verified)
	case k.RevokedAt != nil:
		_, err = fmt.Fprintf(w, "Revoked tenant key %s for %s on %s.\n", k.ID, k.Tenant, k.Vendor)
	default:
		_, err = fmt.Fprintf(w, "Set tenant key %s for %s on %s: hint %s, verified %s, mode %s.\n",
			k.ID, k.Tenant, k.Vendor, k.Hint, k.Verified, k.Mode)
	}
	return err
}

// printTenantKeyMode prints the answer of tenant-key mode: changed, already so, or a dry run.
func printTenantKeyMode(w io.Writer, body []byte) error {
	var ans tenantKeyAnswer
	if err := json.Unmarshal(body, &ans); err != nil {
		return err
	}
	k := ans.TenantKey
	if k == nil {
		k = &core.TenantKey{}
	}
	var err error
	switch {
	case ans.Change != nil && ans.Change.ID == 0:
		_, err = fmt.Fprintf(w, "dry run: the key for %s on %s would move to mode %s; nothing was written\n", k.Tenant, k.Vendor, k.Mode)
	case ans.Change != nil:
		_, err = fmt.Fprintf(w, "Tenant key %s for %s on %s is now in mode %s.\n", k.ID, k.Tenant, k.Vendor, k.Mode)
	default:
		_, err = fmt.Fprintf(w, "Tenant key %s for %s on %s is already in mode %s.\n", k.ID, k.Tenant, k.Vendor, k.Mode)
	}
	return err
}

// printTenantKeys prints one page of keys as a table, "-" for what is missing (the three health columns when the
// answer has no health), then the next cursor when there is one.
func printTenantKeys(w io.Writer, body []byte) error {
	var ans struct {
		Keys []struct {
			core.TenantKey
			Health *core.KeyHealth `json:"health"`
		} `json:"keys"`
		NextCursor string `json:"next_cursor"`
	}
	if err := json.Unmarshal(body, &ans); err != nil {
		return err
	}
	if len(ans.Keys) == 0 {
		if _, err := fmt.Fprintln(w, "no tenant keys"); err != nil {
			return err
		}
	} else {
		tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
		fmt.Fprintln(tw, "TENANT\tVENDOR\tID\tHINT\tVERIFIED\tMODE\tCREATED\tLAST_OK\tLAST_ERROR\tCALLS_30D")
		for _, k := range ans.Keys {
			lastOK, lastError, calls := "-", "-", "-"
			if h := k.Health; h != nil {
				if h.LastOKAt != nil {
					lastOK = h.LastOKAt.UTC().Format(time.RFC3339)
				}
				if h.LastErrorAt != nil {
					lastError = string(h.LastErrorKind) + " " + h.LastErrorAt.UTC().Format(time.RFC3339)
				}
				calls = strconv.FormatInt(h.Calls30d, 10)
			}
			created := "-"
			if !k.CreatedAt.IsZero() {
				created = k.CreatedAt.UTC().Format(time.RFC3339)
			}
			fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\t%s\t%s\t%s\t%s\t%s\n", dash(k.Tenant), dash(k.Vendor), dash(k.ID), dash(k.Hint),
				dash(k.Verified), dash(string(k.Mode)), created, lastOK, lastError, calls)
		}
		if err := tw.Flush(); err != nil {
			return err
		}
	}
	if ans.NextCursor != "" {
		_, err := fmt.Fprintf(w, "next cursor: %s\n", ans.NextCursor)
		return err
	}
	return nil
}
