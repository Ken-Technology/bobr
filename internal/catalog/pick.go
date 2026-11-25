// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package catalog

import (
	"encoding/json"
	"fmt"
	"io"
	"net/url"
	"strconv"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
)

// pickScopeArgs are the arguments that name a stored pick's scope: an operation or a group, and a tenant, an entity
// or both. The server checks the rules.
func pickScopeArgs(only bool) []Arg {
	help := func(full, filter string) string {
		if only {
			return filter
		}
		return full
	}
	return []Arg{
		{Name: "op", Kind: ArgString, Help: help("the operation the pick is for", "only picks for this operation")},
		{Name: "group", Kind: ArgString, Help: help("the group the pick is for, instead of an operation", "only picks for this group")},
		{Name: "tenant", Kind: ArgString, Help: help("the tenant, as calls send it in X-Bobr-Tenant", "only picks for this tenant")},
		{Name: "entity", Kind: ArgString, Help: help("the entity, as calls send it in X-Bobr-Entity", "only picks for this entity")},
	}
}

// pickQuery is the query of the scope arguments that are set; op is the query operation.
func pickQuery(v Values) url.Values {
	q := url.Values{}
	for _, k := range [][2]string{{"op", "operation"}, {"group", "group"}, {"tenant", "tenant"}, {"entity", "entity"}} {
		if s := v.String(k[0]); s != "" {
			q.Set(k[1], s)
		}
	}
	return q
}

func init() {
	register(Command{
		Path:    []string{"pick", "set"},
		Summary: "Store a model pick for a tenant, an entity or both, on an operation or a group; it must be in the allow-list",
		Args: append(pickScopeArgs(false),
			Arg{Name: "model", Kind: ArgString, Required: true, Help: "the model to pick; the operation's own model or one in its allow-list"}),
		Write: true,
		Build: func(v Values) (Request, error) {
			body := map[string]string{}
			for _, k := range [][2]string{{"op", "operation"}, {"group", "group"}, {"tenant", "tenant"}, {"entity", "entity"}, {"model", "model"}} {
				if s := v.String(k[0]); s != "" {
					body[k[1]] = s
				}
			}
			return Request{Method: "PUT", Path: "/admin/v1/picks", Body: body}, nil
		},
		Print: printPickWrite,
	})
	register(Command{
		Path:    []string{"pick", "list"},
		Summary: "List stored picks",
		Args: append(pickScopeArgs(true),
			Arg{Name: "limit", Kind: ArgInt, Help: "picks per page, 1 to 500 (default 100)"},
			Arg{Name: "cursor", Kind: ArgString, Help: "the next cursor a previous page printed"}),
		Build: func(v Values) (Request, error) {
			q := pickQuery(v)
			if v.Has("limit") {
				q.Set("limit", strconv.Itoa(v.Int("limit")))
			}
			if s := v.String("cursor"); s != "" {
				q.Set("cursor", s)
			}
			return Request{Method: "GET", Path: "/admin/v1/picks", Query: q}, nil
		},
		Print: printPicks,
	})
	register(Command{
		Path:    []string{"pick", "delete"},
		Summary: "Delete a stored pick; calls go back to the operation's model or a wider pick",
		Args:    pickScopeArgs(false),
		Write:   true,
		Build: func(v Values) (Request, error) {
			return Request{Method: "DELETE", Path: "/admin/v1/picks", Query: pickQuery(v)}, nil
		},
		Print: printPickWrite,
	})
}

// pickScopeText is "operation support.pickable, tenant t2, entity e9" or "group support, ...", the empty parts left out.
func pickScopeText(p core.Pick) string {
	var parts []string
	for _, f := range [][2]string{{"operation", p.Operation}, {"group", p.Group}, {"tenant", p.Tenant}, {"entity", p.Entity}} {
		if f[1] != "" {
			parts = append(parts, f[0]+" "+f[1])
		}
	}
	return strings.Join(parts, ", ")
}

// printPickWrite prints the answer of pick set or pick delete: a set, an unchanged set, a delete, or a dry run of
// either (a change with ID 0).
func printPickWrite(w io.Writer, body []byte) error {
	var ans struct {
		Pick   *core.Pick   `json:"pick"`
		Change *core.Change `json:"change"`
	}
	if err := json.Unmarshal(body, &ans); err != nil {
		return err
	}
	if ans.Pick == nil {
		return fmt.Errorf("the answer holds no pick: %s", body)
	}
	scope, model := pickScopeText(*ans.Pick), ans.Pick.Model
	var err error
	switch ch := ans.Change; {
	case ch == nil:
		_, err = fmt.Fprintf(w, "Pick unchanged: %s already picks %s.\n", scope, model)
	case ch.ID == 0 && len(ch.After) == 0:
		_, err = fmt.Fprintf(w, "dry run: the pick of %s for %s would be deleted; nothing was written\n", model, scope)
	case ch.ID == 0:
		_, err = fmt.Fprintf(w, "dry run: %s would pick %s; nothing was written\n", scope, model)
	case len(ch.After) == 0:
		_, err = fmt.Fprintf(w, "Deleted pick: %s no longer picks %s.\n", scope, model)
	default:
		_, err = fmt.Fprintf(w, "Set pick: %s picks %s.\n", scope, model)
	}
	return err
}

// printPicks prints a page of stored picks as a table, or "no stored picks", then the next cursor when there is one.
func printPicks(w io.Writer, body []byte) error {
	var ans struct {
		Picks      []core.Pick `json:"picks"`
		NextCursor string      `json:"next_cursor"`
	}
	if err := json.Unmarshal(body, &ans); err != nil {
		return err
	}
	if len(ans.Picks) == 0 {
		if _, err := fmt.Fprintln(w, "no stored picks"); err != nil {
			return err
		}
	} else {
		dash := func(s string) string {
			if s == "" {
				return "-"
			}
			return s
		}
		tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
		fmt.Fprintln(tw, "SCOPE\tTENANT\tENTITY\tMODEL\tSET_BY\tSET_AT")
		for _, p := range ans.Picks {
			scope := "operation " + p.Operation
			if p.Operation == "" {
				scope = "group " + p.Group
			}
			fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\t%s\n", scope, dash(p.Tenant), dash(p.Entity), p.Model, p.SetBy,
				p.SetAt.UTC().Format(time.RFC3339))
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
