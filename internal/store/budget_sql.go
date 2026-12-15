// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store

import (
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/Ken-Technology/bobr/internal/core"
)

// The budget SQL builder: from a validated spec and a window, the WHERE clause, the amount expression and
// the bucket columns of the ledger rows a budget counts, built once and written two ways. The store runs
// the parameterized form; explain prints the literal form, with every value quoted by Postgres's rules,
// and nothing runs it on anyone's behalf.
//
// It computes what the Go helpers task 02 counts with compute (core.BudgetSpec.MatchesRow, RowAmount and
// BucketOfRow), so the counter and the ledger agree row by row. Bucket names are built in Go from the
// grouped columns (budgetBucket), not in SQL: whether a value may name a bucket (core.ValidBucketValue)
// has no exact Postgres form.

// budgetQuery is the scope, amount and bucket columns of one budget over one window.
type budgetQuery struct {
	where  []string         // each with $n placeholders, ANDed
	args   []any            // the value of each $n
	amount string           // the amount expression of the spec's metric
	dims   []string         // the column of each split_by dimension, in core.BudgetDims order: its name in a result
	exprs  []string         // the value of each column of dims: the column, or its value mapped to current names
	split  []core.BudgetDim // the dimension of each column of dims
}

// budgetDimColumn is the calls column of each dimension.
var budgetDimColumn = map[core.BudgetDim]string{
	core.BudgetDimGroup: "grp", core.BudgetDimModel: "model", core.BudgetDimOperation: "operation",
	core.BudgetDimTenant: "tenant", core.BudgetDimVendor: "vendor",
}

// budgetPayer is the row's payer as MatchesRow reads it: "" counts as operator.
const budgetPayer = `COALESCE(NULLIF(payer, ''), 'operator')`

// notSentKinds are the error kinds of attempts bobr refused before sending, which a calls budget does not count.
var notSentKinds = []core.ErrorKind{core.ErrBudget, core.ErrLimited, core.ErrCircuitOpen, core.ErrPrivacy}

// newBudgetQuery builds the query of spec (with its defaults filled) over the project's rows started in
// [start, end), the trusted ones or the untrusted ones. A zero end has no upper bound.
func newBudgetQuery(project string, spec core.BudgetSpec, start, end time.Time, trusted bool) *budgetQuery {
	spec = spec.Defaults()
	q := &budgetQuery{}
	q.add("project = $%d", project)
	if trusted {
		q.where = append(q.where, "trusted")
	} else {
		q.where = append(q.where, "NOT trusted")
	}
	q.add("started_at >= $%d", start.UTC())
	if !end.IsZero() {
		q.add("started_at < $%d", end.UTC())
	}

	// The payer rule: match.payer, or operator alone when match names no payer.
	payers := spec.Match.Payer
	if len(payers) == 0 {
		payers = []string{core.PayerOperator}
	}
	q.add(budgetPayer+" = ANY($%d)", sortedCopy(payers))
	// Former names: each renamed field matches the names whose rows count as its values (Preimage), so a row
	// written under a former name is selected exactly when MatchesRow, which maps it first, selects it.
	for _, f := range scopeColumns(spec.Match, spec.FormerNames) {
		if f.col != budgetPayer { // the payer rule above already holds match.payer
			q.add(f.col+" = ANY($%d)", f.values)
		}
	}
	// An exclude drops a row only when every field it sets selects the row, as MatchesRow reads it.
	if ex := scopeColumns(spec.Exclude, spec.FormerNames); len(ex) > 0 {
		parts := make([]string, len(ex))
		for i, f := range ex {
			q.args = append(q.args, f.values)
			parts[i] = fmt.Sprintf("%s = ANY($%d)", f.col, len(q.args))
		}
		q.where = append(q.where, "NOT ("+strings.Join(parts, " AND ")+")")
	}
	// An exempt entry drops the rows on its models that started before its until, as MatchesRow reads it
	// (ExemptAt): the until to the microsecond, as Postgres keeps a row's start.
	for _, e := range spec.Exempt {
		q.args = append(q.args, spec.FormerNames.Preimage("model", e.Models), e.Until.UTC().Truncate(time.Microsecond))
		q.where = append(q.where, fmt.Sprintf("NOT (model = ANY($%d) AND started_at < $%d)", len(q.args)-1, len(q.args)))
	}

	switch spec.Metric {
	case core.BudgetTokens:
		q.amount = "(input_tokens + cache_read_tokens + cache_write_tokens + cache_write_long_tokens + reasoning_tokens + output_tokens)"
	case core.BudgetCalls:
		kinds := make([]string, len(notSentKinds))
		for i, k := range notSentKinds {
			kinds[i], _ = quoteString(string(k)) // constants without a NUL: never fails
		}
		// A row that names no vendor, such as a response-cache hit, was sent to none.
		q.amount = "(CASE WHEN vendor <> '' AND (status = 'ok' OR (status = 'error' AND error_kind NOT IN (" + strings.Join(kinds, ", ") + "))) THEN 1 ELSE 0 END)"
	default:
		q.amount = "cost_usd"
	}
	// The counter skips a row that adds nothing (countRows), so no bucket holds only such rows.
	q.where = append(q.where, q.amount+" > 0")

	// A split column whose field has former names is mapped to current names, so the rows of a former name
	// fall in the current name's bucket, as BucketOfRow puts them: the current name at the former name's place
	// in one list, else the column as it is.
	for _, d := range core.BudgetDims {
		if !slices.Contains(spec.SplitBy, d) {
			continue
		}
		col, expr := budgetDimColumn[d], budgetDimColumn[d]
		if formers, currents := spec.FormerNames.Pairs(d.FieldOf()); len(formers) > 0 {
			q.args = append(q.args, formers, currents)
			expr = fmt.Sprintf("COALESCE(($%d::text[])[array_position($%d::text[], %s)], %s)", len(q.args), len(q.args)-1, col, col)
		}
		q.dims = append(q.dims, col)
		q.exprs = append(q.exprs, expr)
		q.split = append(q.split, d)
	}
	return q
}

// dimSelect is the dims as a select list: each column, or its mapped value under the column's name.
func (q *budgetQuery) dimSelect() []string {
	out := make([]string, len(q.dims))
	for i, col := range q.dims {
		out[i] = col
		if q.exprs[i] != col {
			out[i] = q.exprs[i] + " AS " + col
		}
	}
	return out
}

// add appends one condition holding one $n, and its value.
func (q *budgetQuery) add(cond string, v any) {
	q.args = append(q.args, v)
	q.where = append(q.where, fmt.Sprintf(cond, len(q.args)))
}

// scopeColumn is one field a scope sets: its column (or the payer expression) and its values, sorted.
type scopeColumn struct {
	col    string
	values []string
}

// scopeColumns lists the fields s sets, in JSON order. The values of a renamed field are the names whose rows
// count as them (core.BudgetFormerNames.Preimage): each value that is no former name, and each former name of
// a value.
func scopeColumns(s core.BudgetScope, former core.BudgetFormerNames) []scopeColumn {
	var out []scopeColumn
	for _, f := range []struct {
		field, col string
		values     []string
	}{
		{"vendor", "vendor", s.Vendor}, {"model", "model", s.Model}, {"group", "grp", s.Group},
		{"operation", "operation", s.Operation}, {"tenant", "tenant", s.Tenant}, {"payer", budgetPayer, s.Payer},
		{"caller", "caller", s.Caller},
	} {
		if len(f.values) > 0 {
			out = append(out, scopeColumn{f.col, former.Preimage(f.field, f.values)})
		}
	}
	return out
}

func sortedCopy(v []string) []string { return slices.Sorted(slices.Values(v)) }

// whereSQL is the conditions joined.
func (q *budgetQuery) whereSQL() string { return strings.Join(q.where, "\n  AND ") }

// sum is the total of every row in scope, one number: what UntrustedSpend runs. It leaves no row out for
// its bucket.
func (q *budgetQuery) sum() (string, []any) {
	return "SELECT COALESCE(sum(" + q.amount + "), 0)::float8 AS spent\nFROM calls\nWHERE " + q.whereSQL(), q.args
}

// grouped is the sum per bucket column values: each row holds the dims columns, then spent, an exact
// numeric. With no split it is one row, whose spent is NULL when no row is in scope. A mapped column groups
// by its mapped value, so a former name and its current name are one row.
func (q *budgetQuery) grouped() (string, []any) {
	cols := append(q.dimSelect(), "sum("+q.amount+")::numeric AS spent")
	sql := "SELECT " + strings.Join(cols, ", ") + "\nFROM calls\nWHERE " + q.whereSQL()
	if len(q.dims) > 0 {
		sql += "\nGROUP BY " + strings.Join(q.exprs, ", ")
	}
	return sql, q.args
}

// total is the query explain prints: the sum of every bucket, one number. With a split it sums the
// grouped query's rows whose values may name a bucket: at most core.MaxBucketValue characters, none a
// comma, a control, a format, a private use or a separator character but the space.
func (q *budgetQuery) total() (string, []any) {
	if len(q.dims) == 0 {
		return q.sum()
	}
	inner, args := q.grouped()
	args = slices.Clone(args)
	args = append(args, nonBucketClass())
	cond := make([]string, 0, 2*len(q.dims))
	for _, c := range q.dims {
		cond = append(cond, fmt.Sprintf("char_length(g.%s) <= %d", c, core.MaxBucketValue), fmt.Sprintf("g.%s !~ $%d", c, len(args)))
	}
	return "SELECT COALESCE(sum(g.spent), 0)::float8 AS spent\nFROM (\n" + inner + "\n) g\nWHERE " + strings.Join(cond, " AND "), args
}

// budgetBucket names the bucket of one grouped row, from the values of its dims columns in order; ok is
// false when a value may not name a bucket, as core.BudgetSpec.BucketOfRow says. The query already mapped
// each value to its current name, so the spec's former names are not applied a second time.
func budgetBucket(spec core.BudgetSpec, split []core.BudgetDim, values []string) (string, bool) {
	spec.FormerNames = nil
	var r core.CallRow
	for i, d := range split {
		switch d {
		case core.BudgetDimGroup:
			r.Group = values[i]
		case core.BudgetDimModel:
			r.Model = values[i]
		case core.BudgetDimOperation:
			r.Operation = values[i]
		case core.BudgetDimTenant:
			r.Tenant = values[i]
		case core.BudgetDimVendor:
			r.Vendor = values[i]
		}
	}
	return spec.BucketOfRow(r)
}

// nonBucketClass is a Postgres regular expression matching one character no bucket value holds: the comma,
// and every assigned character unicode.IsPrint refuses (controls, format and private use characters, and
// separators but the ASCII space). Unassigned code points, which IsPrint also refuses, are left out: they
// take hundreds of ranges. Built once.
var nonBucketClass = sync.OnceValue(func() string {
	var b strings.Builder
	b.WriteString("[,")
	esc := func(r rune) string {
		if r > 0xFFFF {
			return fmt.Sprintf(`\U%08X`, r)
		}
		return fmt.Sprintf(`\u%04X`, r)
	}
	tables := []*unicode.RangeTable{unicode.Cc, unicode.Cf, unicode.Co, unicode.Zs, unicode.Zl, unicode.Zp}
	in := func(r rune) bool { return r != ' ' && !unicode.IsPrint(r) && unicode.IsOneOf(tables, r) }
	for r := rune(1); r <= unicode.MaxRune; r++ { // Postgres text never holds NUL
		if !in(r) {
			continue
		}
		lo := r
		for r+1 <= unicode.MaxRune && in(r+1) {
			r++
		}
		b.WriteString(esc(lo))
		if r > lo {
			b.WriteString("-" + esc(r))
		}
	}
	b.WriteString("]")
	return b.String()
})

// literal returns sql with each $n replaced by its argument written as a Postgres literal, for printing.
// Quoted strings in sql are copied as they are.
func literal(sql string, args []any) (string, error) {
	var b strings.Builder
	for i := 0; i < len(sql); i++ {
		c := sql[i]
		switch {
		case c == '\'':
			j := i + 1
			for j < len(sql) {
				if sql[j] == '\'' {
					if j+1 < len(sql) && sql[j+1] == '\'' {
						j += 2
						continue
					}
					break
				}
				j++
			}
			if j >= len(sql) {
				return "", errors.New("the query has an unterminated string")
			}
			b.WriteString(sql[i : j+1])
			i = j
		case c == '$' && i+1 < len(sql) && sql[i+1] >= '0' && sql[i+1] <= '9':
			j := i + 1
			for j < len(sql) && sql[j] >= '0' && sql[j] <= '9' {
				j++
			}
			n, _ := strconv.Atoi(sql[i+1 : j])
			if n < 1 || n > len(args) {
				return "", fmt.Errorf("the query names $%d but has %d arguments", n, len(args))
			}
			v, err := quoteValue(args[n-1])
			if err != nil {
				return "", err
			}
			if strings.HasPrefix(sql[j:], "::text[]") { // the query casts it already
				v = strings.TrimSuffix(v, "::text[]")
			}
			b.WriteString(v)
			i = j - 1
		default:
			b.WriteByte(c)
		}
	}
	return b.String(), nil
}

// quoteValue writes one argument as a Postgres literal: a string quoted, a number as it is, a time as a
// timestamptz in UTC, a text list as an array.
func quoteValue(v any) (string, error) {
	switch x := v.(type) {
	case string:
		return quoteString(x)
	case []string:
		items := make([]string, len(x))
		for i, s := range x {
			q, err := quoteString(s)
			if err != nil {
				return "", err
			}
			items[i] = q
		}
		if len(items) == 0 {
			return "'{}'::text[]", nil
		}
		return "ARRAY[" + strings.Join(items, ", ") + "]::text[]", nil
	case float64:
		return strconv.FormatFloat(x, 'f', -1, 64), nil
	case int:
		return strconv.Itoa(x), nil
	case int64:
		return strconv.FormatInt(x, 10), nil
	case bool:
		return strconv.FormatBool(x), nil
	case time.Time:
		return "'" + x.UTC().Format(time.RFC3339Nano) + "'::timestamptz", nil
	}
	return "", fmt.Errorf("no literal form for a %T", v)
}

// quoteString is s as a standard SQL string literal: each ' doubled, between quotes. Postgres reads it as
// written with standard_conforming_strings on, its default, so a backslash stays a backslash. A NUL,
// which Postgres text never holds, is refused.
func quoteString(s string) (string, error) {
	if strings.ContainsRune(s, 0) {
		return "", errors.New("a value holds a NUL byte")
	}
	return "'" + strings.ReplaceAll(s, "'", "''") + "'", nil
}
