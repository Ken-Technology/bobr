// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package traces

import (
	"encoding/json"
	"strconv"
	"strings"

	"github.com/Ken-Technology/bobr/internal/analytics"
	"github.com/Ken-Technology/bobr/internal/core"
)

// The trace filter: the call filter's grammar (analytics.ParseWhereWith) over the trace keys, and its SQL over
// the traces table. internal/traces/testdata/where.json holds the test vectors.

// Keys are the trace filter's keys: the trace list's q, the delete and export filters, and the where of the
// traces grain.
var Keys = analytics.Keys{Names: core.TraceFilterKeys, Aliases: core.TraceFilterAliases,
	Numeric: core.TraceNumericFilterKeys, Bool: core.TraceBoolFilterKeys, Prefix: core.TraceMetaPrefix}

// ParseWhere reads the trace filter. An unknown key's error lists the keys.
func ParseWhere(q string) ([]core.Filter, error) { return analytics.ParseWhereWith(q, Keys) }

// traceText are the trace keys over one text column of traces.
var traceText = map[string]string{"name": "name", "user": "user_id", "session": "session_id", "tenant": "tenant",
	"release": "release", "trace_id": "trace_id", "status": "status"}

// traceLists are the trace keys over one text[] column of traces: a trace matches when any element does.
var traceLists = map[string]string{"tag": "tags", "operation": "operations", "model": "models", "tool": "tools",
	"agent": "agents", "step": "names", "failed": "failed_steps"}

// traceNumbers are the numeric trace keys over one column of traces.
var traceNumbers = map[string]string{"cost": "cost_usd", "duration": "duration_ms", "steps": "spans", "calls": "calls"}

// WhereSQL turns parsed trace filters into one SQL condition over the traces table aliased alias (not "", and
// not s or v, which its subqueries use), the filters ANDed, TRUE for none. Its parameters are appended to args,
// numbered after the ones already there; no value is ever written into the SQL text. A key it does not know is
// an error.
//
// A list key (tag, operation, model, tool, agent, step, failed) matches when any element of the trace's list
// does: eq is t.<col> && $n::text[], which the GIN index serves; prefix tests each element. meta.<key> eq is
// t.metadata @> {"<key>": "<value>"} per value. environment "" reads as default. type looks for a span of the
// trace with that type. Negate wraps the whole condition in NOT (...).
func WhereSQL(alias string, filters []core.Filter, args *[]any) (string, error) {
	if alias == "" || alias == "s" || alias == "v" {
		return "", core.Errorf(core.ErrInvalid, "the trace filter needs a table alias other than s and v, got %q", alias)
	}
	if len(filters) == 0 {
		return "TRUE", nil
	}
	conds := make([]string, 0, len(filters))
	for _, f := range filters {
		negate := f.Negate
		f.Negate = false
		c, err := filterSQL(alias, f, args)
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

// filterSQL is the condition of one trace filter, without its negation.
func filterSQL(t string, f core.Filter, args *[]any) (string, error) {
	param := func(v any) string {
		*args = append(*args, v)
		return "$" + strconv.Itoa(len(*args))
	}
	col := func(c string) string { return t + "." + c }
	meta, isMeta := strings.CutPrefix(f.Key, core.TraceMetaPrefix)
	switch {
	case traceText[f.Key] != "":
		return analytics.ColumnFilterSQL(col(traceText[f.Key]), "text", f, args)
	case f.Key == "environment":
		return analytics.ColumnFilterSQL("CASE WHEN "+col("environment")+" = '' THEN 'default' ELSE "+col("environment")+" END",
			"text", f, args)
	case traceLists[f.Key] != "" && f.Op == core.FilterEq:
		if len(f.Values) == 0 {
			return "", core.Errorf(core.ErrInvalid, "%s needs a value", f.Key)
		}
		return col(traceLists[f.Key]) + " && " + param(f.Values) + "::text[]", nil
	case traceLists[f.Key] != "":
		c, err := analytics.ColumnFilterSQL("v.x", "text", f, args)
		if err != nil {
			return "", err
		}
		return "EXISTS (SELECT 1 FROM unnest(" + col(traceLists[f.Key]) + ") AS v(x) WHERE " + c + ")", nil
	case isMeta && meta != "" && f.Op == core.FilterEq:
		if len(f.Values) == 0 {
			return "", core.Errorf(core.ErrInvalid, "%s needs a value", f.Key)
		}
		ors := make([]string, len(f.Values))
		for i, v := range f.Values {
			doc, _ := json.Marshal(map[string]string{meta: v}) // a map of strings always marshals
			ors[i] = col("metadata") + " @> " + param(string(doc)) + "::jsonb"
		}
		return "(" + strings.Join(ors, " OR ") + ")", nil
	case isMeta && meta != "" && f.Op == core.FilterPrefix:
		return analytics.ColumnFilterSQL("coalesce("+col("metadata")+" ->> "+param(meta)+"::text, '')", "text", f, args)
	case isMeta && meta != "":
		return "", core.Errorf(core.ErrInvalid, "%s takes no >, >=, < or <=", f.Key)
	case f.Key == "type":
		c, err := analytics.ColumnFilterSQL("s.type", "text", f, args)
		if err != nil {
			return "", err
		}
		return "EXISTS (SELECT 1 FROM spans s WHERE s.project = " + col("project") + " AND s.trace_id = " + col("trace_id") +
			" AND " + c + ")", nil
	case f.Key == "sensitive":
		return analytics.ColumnFilterSQL(col("sensitive"), "boolean", f, args)
	case traceNumbers[f.Key] != "":
		return analytics.ColumnFilterSQL(col(traceNumbers[f.Key]), "numeric", f, args)
	case f.Key == "tokens":
		sum := []string{col("input_tokens"), col("cache_read_tokens"), col("cache_write_tokens"), col("reasoning_tokens"),
			col("output_tokens")}
		return analytics.ColumnFilterSQL("("+strings.Join(sum, " + ")+")", "numeric", f, args)
	}
	return "", core.Errorf(core.ErrInvalid, "unknown key %s", f.Key)
}
