// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package traces

import (
	"strconv"
	"strings"

	"github.com/Ken-Technology/bobr/internal/analytics"
	"github.com/Ken-Technology/bobr/internal/core"
)

// The session filter: the call filter's grammar (analytics.ParseWhereWith) over the session keys, and its SQL
// over the session list's statement. Observability task 48.

// SessionKeys are the session list's filter keys.
var SessionKeys = analytics.Keys{Names: []string{"cost", "environment", "tag", "user"},
	Aliases: map[string]string{"env": "environment"}, Numeric: []string{"cost"}}

// ParseSessionWhere reads the session list's q. An unknown key's error lists the keys.
func ParseSessionWhere(q string) ([]core.Filter, error) {
	return analytics.ParseWhereWith(q, SessionKeys)
}

// SessionWhereSQL turns parsed session filters into one SQL condition over the session line aliased s, with the
// CTE t holding the sessions' traces in the window (the statement of the store's ListSessions); the filters
// ANDed, TRUE for none. user and cost read the session's line; environment and tag hold when a trace of the
// session in t has that environment ("" reads as default) or tag. Negate wraps the whole condition in NOT (...).
// Parameters are appended to args, numbered after the ones already there. A key it does not know is an error.
func SessionWhereSQL(filters []core.Filter, args *[]any) (string, error) {
	if len(filters) == 0 {
		return "TRUE", nil
	}
	conds := make([]string, 0, len(filters))
	for _, f := range filters {
		negate := f.Negate
		f.Negate = false
		c, err := sessionFilterSQL(f, args)
		if err != nil {
			return "", err
		}
		if negate {
			c = "NOT (" + c + ")"
		}
		conds = append(conds, c)
	}
	return strings.Join(conds, " AND "), nil
}

// sessionFilterSQL is the condition of one session filter, without its negation.
func sessionFilterSQL(f core.Filter, args *[]any) (string, error) {
	const inSession = "EXISTS (SELECT 1 FROM t WHERE t.session_id = s.session_id AND "
	switch f.Key {
	case "user":
		return analytics.ColumnFilterSQL("s.user_id", "text", f, args)
	case "cost":
		return analytics.ColumnFilterSQL("s.cost_usd", "numeric", f, args)
	case "environment":
		c, err := analytics.ColumnFilterSQL("CASE WHEN t.environment = '' THEN 'default' ELSE t.environment END", "text", f, args)
		if err != nil {
			return "", err
		}
		return inSession + c + ")", nil
	case "tag":
		if f.Op != core.FilterEq {
			c, err := analytics.ColumnFilterSQL("v.x", "text", f, args)
			if err != nil {
				return "", err
			}
			return "EXISTS (SELECT 1 FROM t, unnest(t.tags) AS v(x) WHERE t.session_id = s.session_id AND " + c + ")", nil
		}
		if len(f.Values) == 0 {
			return "", core.Errorf(core.ErrInvalid, "tag needs a value")
		}
		*args = append(*args, f.Values)
		return inSession + "t.tags && $" + strconv.Itoa(len(*args)) + "::text[])", nil
	}
	return "", core.Errorf(core.ErrInvalid, "unknown key %s", f.Key)
}
