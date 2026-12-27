// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package catalog

import (
	"encoding/json"
	"fmt"
	"io"
	"net/url"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
)

// The view commands keep named analytics queries: personal ones, shared ones (which need the change role) and the
// built-in presets. A view is not config: saving or deleting one changes no call and has no audit row or dry run.
// Saving one still stores data and deleting one removes it, so MCP lists neither as read-only.

var viewNameArg = Arg{Name: "name", Kind: ArgString, Positional: true, Required: true,
	Help: "the view's name: a-z, 0-9, '.', '_' and '-', like errs"}

func init() {
	register(Command{
		Path:    []string{"view", "list"},
		Summary: "List the saved views: the presets, the shared views and your own",
		Build: func(v Values) (Request, error) {
			return Request{Method: "GET", Path: "/admin/v1/views"}, nil
		},
		Print: printViews,
	})
	register(Command{
		Path:    []string{"view", "show"},
		Summary: "Show one saved view: your own, else the shared one, else the preset of that name",
		Args: []Arg{viewNameArg,
			{Name: "shared", Kind: ArgBool, Help: "show the shared view or the preset, never your own"}},
		Build: func(v Values) (Request, error) {
			return Request{Method: "GET", Path: viewPath(v), Query: viewShared(v)}, nil
		},
	})
	register(Command{
		Path:    []string{"view", "save"},
		Summary: "Save an analytics query as a view, your own or shared with the project; bobr query --view runs it",
		Args: []Arg{viewNameArg,
			{Name: "measure", Kind: ArgString, Required: true, Help: "the measures to compute, separated by commas, like calls,errors,cost_usd"},
			{Name: "by", Kind: ArgString, Help: "up to two dimensions to break the measures down by, separated by commas, like vendor or operation,model"},
			{Name: "where", Kind: ArgString, Help: "only the calls this filter keeps, like 'operation:support.* -status:ok'"},
			{Name: "since", Kind: ArgString, Help: "the start of the window: an RFC 3339 time, or a duration like 1h or 7d that the view keeps relative to now (default: 24 hours before --until)"},
			{Name: "until", Kind: ArgString, Help: "the end of the window: an RFC 3339 time or a duration back from now like 1h or 7d, saved as a fixed time (default: now); needs an RFC 3339 --since"},
			{Name: "interval", Kind: ArgString, Help: "also split the window into UTC buckets: hour, day or week"},
			{Name: "compare", Kind: ArgString, Help: "also answer an earlier window and the change: previous or week"},
			{Name: "order", Kind: ArgString, Help: "what ranks the keys: a measure for lowest first, -measure for highest first, delta:measure for most grown (default: -the first measure)"},
			{Name: "limit", Kind: ArgInt, Help: "the top keys kept, 1 to 50 (default 10); the rest is one _other row"},
			{Name: "calls", Kind: ArgBool, Help: "count one row per call (its last attempt) instead of one row per attempt"},
			{Name: "page", Kind: ArgString, Default: "analytics", Help: "the page the view opens in the web app: analytics, calls or traces"},
			{Name: "shared", Kind: ArgBool, Help: "save it for the whole project, not only you; needs the change role"},
			{Name: "expected-updated-at", Kind: ArgString, Help: "save only over the view you read: its updated_at, as bobr view show --json prints it; refused when the view was saved or deleted since"},
		},
		Build: buildViewSave,
		// It replaces a saved view of the same name, a shared one too, so its MCP tool is destructive.
		Destructive: true,
		Print: func(w io.Writer, body []byte) error {
			var v core.View
			if err := json.Unmarshal(body, &v); err != nil {
				return err
			}
			_, err := fmt.Fprintf(w, "saved view %s (%s)\n", v.Name, viewOwner(v.Owner, "personal"))
			return err
		},
	})
	register(Command{
		Path:    []string{"view", "delete"},
		Summary: "Delete a saved view: your own, or the shared one when --shared is true (needs the change role); presets stay",
		Args: []Arg{viewNameArg,
			{Name: "shared", Kind: ArgBool, Help: "delete the shared view of this name, not your own; needs the change role"}},
		Build: func(v Values) (Request, error) {
			return Request{Method: "DELETE", Path: viewPath(v), Query: viewShared(v)}, nil
		},
		Destructive: true,
		Print: func(w io.Writer, body []byte) error {
			var out struct {
				Name string `json:"name"`
			}
			if err := json.Unmarshal(body, &out); err != nil {
				return err
			}
			_, err := fmt.Fprintf(w, "deleted view %s\n", out.Name)
			return err
		},
	})
}

// viewPath is the route of the view the name argument names.
func viewPath(v Values) string {
	return "/admin/v1/views/" + url.PathEscape(v.String("name"))
}

// viewShared is the query shared=true with --shared, else none.
func viewShared(v Values) url.Values {
	if v.Bool("shared") {
		return url.Values{"shared": {"true"}}
	}
	return nil
}

// buildViewSave builds the PUT of a view from the flags given: a --since that is a duration is sent as the view's
// window, so the view keeps covering that long back from now; an RFC 3339 --since is sent as a fixed since. --until
// is sent as a fixed time, so it is refused beside a duration --since: the window would move past it.
// --expected-updated-at is sent as the write's expected_updated_at: the server then replaces only the view that was
// read, and its refusal says what stood in the way.
func buildViewSave(v Values) (Request, error) {
	q := core.QuerySpec{
		Measures: commaList(v.String("measure")),
		By:       commaList(v.String("by")),
		Where:    v.String("where"),
		Interval: v.String("interval"),
		Compare:  v.String("compare"),
		Order:    v.String("order"),
	}
	if v.Bool("calls") {
		q.Grain = core.GrainCalls
	}
	if v.Has("limit") {
		q.Limit = v.Int("limit")
	}
	now := time.Now()
	if v.Has("since") {
		since := v.String("since")
		if _, err := queryTime("since", since, now); err != nil {
			return Request{}, err
		}
		if t, err := time.Parse(time.RFC3339, since); err == nil {
			q.Since = t
		} else {
			q.Window = since
		}
	}
	if v.Has("until") {
		if q.Window != "" {
			return Request{}, fmt.Errorf("--until needs an RFC 3339 --since: a view with --since %s keeps the last %s up to now", q.Window, q.Window)
		}
		until, err := queryTime("until", v.String("until"), now)
		if err != nil {
			return Request{}, err
		}
		if q.Until, err = time.Parse(time.RFC3339, until); err != nil {
			return Request{}, err
		}
	}
	body := struct {
		Page              string         `json:"page"`
		Query             core.QuerySpec `json:"query"`
		ExpectedUpdatedAt *time.Time     `json:"expected_updated_at,omitempty"`
	}{Page: v.String("page"), Query: q}
	if v.Has("expected-updated-at") {
		at, err := time.Parse(time.RFC3339Nano, v.String("expected-updated-at"))
		if err != nil {
			return Request{}, fmt.Errorf("--expected-updated-at takes the updated_at of the view as bobr view show --json prints it, like 2026-11-24T10:20:00.123456Z, got %q",
				v.String("expected-updated-at"))
		}
		body.ExpectedUpdatedAt = &at
	}
	return Request{Method: "PUT", Path: viewPath(v), Query: viewShared(v), Body: body}, nil
}

// viewOwner is "shared" for the owner "", else personal.
func viewOwner(owner, personal string) string {
	if owner == "" {
		return "shared"
	}
	return personal
}

// viewQueryText is a query in one line: its measures, then " by " and the dimensions, " where " and the filter,
// and " last " and the window, each when it has one, like "error_rate by vendor last 24h".
func viewQueryText(q core.QuerySpec) string {
	s := strings.Join(q.Measures, ",")
	if len(q.By) > 0 {
		s += " by " + strings.Join(q.By, ",")
	}
	if q.Where != "" {
		s += " where " + q.Where
	}
	if q.Window != "" {
		s += " last " + q.Window
	}
	return s
}

// printViews prints one line per view: NAME, PAGE, OWNER (shared for a shared view or a preset) and QUERY.
func printViews(w io.Writer, body []byte) error {
	var out struct {
		Views []core.View `json:"views"`
	}
	if err := json.Unmarshal(body, &out); err != nil {
		return err
	}
	tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	fmt.Fprintln(tw, "NAME\tPAGE\tOWNER\tQUERY")
	for _, v := range out.Views {
		fmt.Fprintf(tw, "%s\t%s\t%s\t%s\n", v.Name, v.Page, viewOwner(v.Owner, v.Owner), viewQueryText(v.Query))
	}
	return tw.Flush()
}
