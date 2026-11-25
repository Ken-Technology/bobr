// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package catalog

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"strconv"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
)

// outcomeInput is one outcome of POST /v1/outcomes, with only the fields given.
type outcomeInput struct {
	Name       string   `json:"name"`
	Unit       string   `json:"unit,omitempty"`
	Tenant     string   `json:"tenant,omitempty"`
	Entity     string   `json:"entity,omitempty"`
	CallID     string   `json:"call_id,omitempty"`
	Value      *float64 `json:"value,omitempty"`
	At         string   `json:"at,omitempty"`
	ExternalID string   `json:"external_id,omitempty"`
}

func init() {
	// An outcome is data, not a registry change: neither command is a Write. outcome add Mutates.
	register(Command{
		Path:    []string{"outcome", "add"},
		Summary: "Report one business outcome of a unit, tenant, entity or call by hand, for tests and backfills",
		Mutates: true,
		Args: []Arg{
			{Name: "name", Kind: ArgString, Required: true, Help: "the outcome's name, such as reply or booked"},
			{Name: "unit", Kind: ArgString, Help: "the unit it happened to (X-Bobr-Unit)"},
			{Name: "tenant", Kind: ArgString, Help: "the tenant it happened to (X-Bobr-Tenant)"},
			{Name: "entity", Kind: ArgString, Help: "the entity it happened to (X-Bobr-Entity)"},
			{Name: "call", Kind: ArgString, Help: "the call it followed (X-Bobr-Call-Id); bobr fills its unit, tenant and entity"},
			{Name: "value", Kind: ArgFloat, Help: "its value (default 1)"},
			{Name: "at", Kind: ArgString, Help: "when it happened, an RFC 3339 time (default now)"},
			{Name: "external-id", Kind: ArgString, Help: "an id that makes a repeat a no-op, so a retry is safe"},
		},
		Build: func(v Values) (Request, error) {
			o := outcomeInput{Name: v.String("name"), Unit: v.String("unit"), Tenant: v.String("tenant"),
				Entity: v.String("entity"), CallID: v.String("call"), ExternalID: v.String("external-id")}
			set := 0
			for _, s := range []string{o.Unit, o.Tenant, o.Entity, o.CallID} {
				if s != "" {
					set++
				}
			}
			if set != 1 {
				return Request{}, errors.New("set exactly one of --unit, --tenant, --entity and --call")
			}
			if v.Has("value") {
				x := v.Float("value")
				o.Value = &x
			}
			if s := v.String("at"); s != "" {
				if _, err := time.Parse(time.RFC3339, s); err != nil {
					return Request{}, fmt.Errorf("--at must be an RFC 3339 time like 2026-11-24T10:03:00Z, not %q", s)
				}
				o.At = s
			}
			return Request{Method: "POST", Path: "/v1/outcomes", Body: map[string][]outcomeInput{"outcomes": {o}}}, nil
		},
		Print: func(w io.Writer, body []byte) error {
			var ans struct {
				Inserted   int64 `json:"inserted"`
				Duplicates int64 `json:"duplicates"`
			}
			if err := json.Unmarshal(body, &ans); err != nil {
				return err
			}
			_, err := fmt.Fprintf(w, "inserted %d, duplicates %d\n", ans.Inserted, ans.Duplicates)
			return err
		},
	})

	register(Command{
		Path:    []string{"outcome", "list"},
		Summary: "List outcomes, newest first, one page at a time",
		Args: []Arg{
			{Name: "name", Kind: ArgString, Help: "only outcomes of this name"},
			{Name: "unit", Kind: ArgString, Help: "only outcomes of this unit"},
			{Name: "tenant", Kind: ArgString, Help: "only outcomes of this tenant"},
			{Name: "entity", Kind: ArgString, Help: "only outcomes of this entity"},
			{Name: "since", Kind: ArgString, Help: "only outcomes that happened at or after this date (2026-11-01, midnight UTC) or RFC 3339 time"},
			{Name: "limit", Kind: ArgInt, Help: "outcomes per page, 1 to 500 (default 100)"},
			{Name: "cursor", Kind: ArgString, Help: "the next page: the cursor the previous page printed"},
		},
		Build: func(v Values) (Request, error) {
			q := url.Values{}
			for _, k := range []string{"name", "unit", "tenant", "entity", "cursor"} {
				if s := v.String(k); s != "" {
					q.Set(k, s)
				}
			}
			if s := v.String("since"); s != "" {
				t, err := spendTime("since", s)
				if err != nil {
					return Request{}, err
				}
				q.Set("since", t)
			}
			if v.Has("limit") {
				q.Set("limit", strconv.Itoa(v.Int("limit")))
			}
			return Request{Method: "GET", Path: "/admin/v1/outcomes", Query: q}, nil
		},
		Print: printOutcomes,
	})
}

// printOutcomes prints one line per outcome: when it happened, its name, each subject that is set as
// name=value, its value and its external id ("-" for none). Then "next page: --cursor <cursor>" when there
// is a next page. No outcomes prints "no outcomes".
func printOutcomes(w io.Writer, body []byte) error {
	var ans struct {
		Outcomes   []core.Outcome `json:"outcomes"`
		NextCursor string         `json:"next_cursor"`
	}
	if err := json.Unmarshal(body, &ans); err != nil {
		return err
	}
	if len(ans.Outcomes) == 0 {
		_, err := fmt.Fprintln(w, "no outcomes")
		return err
	}
	tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	for _, o := range ans.Outcomes {
		var subjects []string
		for _, s := range []struct{ k, v string }{{"unit", o.Unit}, {"tenant", o.Tenant}, {"entity", o.Entity}, {"call_id", o.CallID}} {
			if s.v != "" {
				subjects = append(subjects, s.k+"="+s.v)
			}
		}
		ext := o.ExternalID
		if ext == "" {
			ext = "-"
		}
		fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\n", o.At.UTC().Format(time.RFC3339Nano), o.Name, strings.Join(subjects, " "),
			strconv.FormatFloat(o.Value, 'g', -1, 64), ext)
	}
	if err := tw.Flush(); err != nil {
		return err
	}
	if ans.NextCursor != "" {
		_, err := fmt.Fprintf(w, "next page: --cursor %s\n", ans.NextCursor)
		return err
	}
	return nil
}
