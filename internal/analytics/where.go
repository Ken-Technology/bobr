// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package analytics

import (
	"maps"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/Ken-Technology/bobr/internal/core"
)

// The filter grammar of a query's where, the call list's q, the CLI's --where, alerts and saved views. The rules
// are the doc comment of core.Filter; internal/analytics/testdata/where.json holds the test vectors.

// boolFilterKeys take true or false.
var boolFilterKeys = []string{"stream", "trusted", "tagged"}

// wholeFilterKeys are the numeric keys whose column holds whole numbers; cost is the only one with decimals.
var wholeFilterKeys = []string{"latency", "ttft", "tokens", "attempt", "tier"}

// tokenColumns are the six token columns the tokens key sums.
var tokenColumns = []string{"input_tokens", "cache_read_tokens", "cache_write_tokens", "cache_write_long_tokens",
	"reasoning_tokens", "output_tokens"}

// maxNumberLen is the longest number a filter takes: a cost goes to Postgres as written, and a numeric with
// thousands of digits overflows there. A ledger cost has at most 18 digits.
const maxNumberLen = 40

var (
	decimalNumber = regexp.MustCompile(`^[+-]?([0-9]+(\.[0-9]*)?|\.[0-9]+)$`)
	wholeNumber   = regexp.MustCompile(`^[+-]?[0-9]+$`)
	identifier    = regexp.MustCompile(`^[a-z_]+$`)
)

// Keys is the key set of one use of the filter grammar.
type Keys struct {
	Names   []string          // every key (aliases not included)
	Aliases map[string]string // alias -> key
	Numeric []string          // keys that take >, >=, < and <= and need a number, in the order messages name them
	Whole   []string          // the numeric keys that take whole numbers only
	Bool    []string          // keys that take true or false
	Prefix  string            // "<Prefix><name>" with a non-empty name is a key too ("meta."); "" for none
}

// callKeys is the key set of the call filter: the catalog's dimensions (filter-only included) and its aliases.
var callKeys = Keys{Names: dimensionNames(), Aliases: core.FilterAliases, Numeric: core.NumericFilterKeys,
	Whole: wholeFilterKeys, Bool: boolFilterKeys}

func dimensionNames() []string {
	names := make([]string, len(core.Dimensions))
	for i, d := range core.Dimensions {
		names[i] = d.Name
	}
	return names
}

// has reports whether name, aliases resolved, is a key of k.
func (k Keys) has(name string) bool {
	rest, ok := strings.CutPrefix(name, k.Prefix)
	return slices.Contains(k.Names, name) || k.Prefix != "" && ok && rest != ""
}

// unknown is the error of an unknown key: it lists every key and alias, and <Prefix><key>, sorted.
func (k Keys) unknown(key string) error {
	list := slices.Concat(k.Names, slices.Collect(maps.Keys(k.Aliases)))
	if k.Prefix != "" {
		list = append(list, k.Prefix+"<key>")
	}
	slices.Sort(list)
	return invalid("unknown key %s; the keys are %s", key, strings.Join(list, ", "))
}

// compareMessage is the error of a comparison on a key that takes none: "only cost, latency and tier take ...".
func (k Keys) compareMessage() string {
	switch n := len(k.Numeric); n {
	case 0:
		return "no key takes >, >=, < or <="
	case 1:
		return "only " + k.Numeric[0] + " takes >, >=, < and <="
	default:
		return "only " + strings.Join(k.Numeric[:n-1], ", ") + " and " + k.Numeric[n-1] + " take >, >=, < and <="
	}
}

// ParseWhere reads the filter grammar of spec 3.6 into filters, over the calls keys. An empty string gives no
// filters. Every error wraps core.ErrInvalid.
func ParseWhere(s string) ([]core.Filter, error) { return ParseWhereWith(s, callKeys) }

// ParseWhereWith reads the filter grammar of spec 3.6 over the given keys. ParseWhere is ParseWhereWith over the
// calls keys. An empty string gives no filters. Every error wraps core.ErrInvalid. Text Postgres cannot hold (a
// NUL byte, bytes that are not UTF-8) is refused here.
func ParseWhereWith(s string, keys Keys) ([]core.Filter, error) {
	if strings.ContainsRune(s, 0) || !utf8.ValidString(s) {
		return nil, invalid("a filter holds a NUL byte or text that is not UTF-8")
	}
	terms, err := splitTerms(s)
	if err != nil {
		return nil, err
	}
	out := make([]core.Filter, 0, len(terms))
	for _, t := range terms {
		f, err := parseTerm(t, keys)
		if err != nil {
			return nil, err
		}
		out = append(out, f)
	}
	return out, nil
}

func invalid(format string, args ...any) error {
	return core.Errorf(core.ErrInvalid, format, args...)
}

// splitTerms splits s on the spaces and tabs outside double quotes. Each term keeps its quotes and escapes.
func splitTerms(s string) ([]string, error) {
	var terms []string
	var cur strings.Builder
	quoted, escaped := false, false
	for _, r := range s {
		switch {
		case escaped:
			escaped = false
		case quoted && r == '\\':
			escaped = true
		case r == '"':
			quoted = !quoted
		case !quoted && (r == ' ' || r == '\t'):
			if cur.Len() > 0 {
				terms = append(terms, cur.String())
				cur.Reset()
			}
			continue
		}
		cur.WriteRune(r)
	}
	if quoted {
		return nil, invalid("unclosed quote")
	}
	if cur.Len() > 0 {
		terms = append(terms, cur.String())
	}
	return terms, nil
}

// item is one comma item of a value: its text with the quotes taken off, and whether it ends in a "*" outside
// quotes (a prefix).
type item struct {
	text   string
	prefix bool
	empty  bool // nothing at all was written, not even ""
}

// splitItems splits a value on the commas outside double quotes, taking the quotes and their escapes off.
func splitItems(v string) []item {
	var out []item
	var cur strings.Builder
	quoted, escaped, written, star := false, false, false, false
	flush := func() {
		text := cur.String()
		if star {
			text = text[:len(text)-1]
		}
		out = append(out, item{text: text, prefix: star, empty: !written})
		cur.Reset()
		written, star = false, false
	}
	for _, r := range v {
		switch {
		case escaped:
			escaped = false
			if r != '"' && r != '\\' {
				cur.WriteRune('\\') // only \" and \\ are escapes; any other backslash is kept as written
			}
			cur.WriteRune(r)
			star = false
		case quoted && r == '\\':
			escaped = true
		case r == '"':
			quoted, written, star = !quoted, true, false
		case !quoted && r == ',':
			flush()
		default:
			cur.WriteRune(r)
			written, star = true, !quoted && r == '*'
		}
	}
	flush()
	return out
}

// parseTerm reads one key:value term over keys.
func parseTerm(t string, keys Keys) (core.Filter, error) {
	var f core.Filter
	body := t
	if strings.HasPrefix(body, "-") {
		f.Negate, body = true, body[1:]
	}
	key, value, ok := strings.Cut(body, ":")
	if !ok || strings.Contains(key, `"`) {
		return f, invalid("%s is not key:value", t)
	}
	name := key
	if alias, ok := keys.Aliases[key]; ok {
		name = alias
	}
	if !keys.has(name) {
		return f, keys.unknown(key)
	}
	f.Key = name
	if value == "" {
		return f, invalid("%s needs a value", key)
	}

	numeric := slices.Contains(keys.Numeric, name)
	for _, c := range []struct{ sign, op string }{{">=", core.FilterGte}, {"<=", core.FilterLte}, {">", core.FilterGt}, {"<", core.FilterLt}} {
		rest, ok := strings.CutPrefix(value, c.sign)
		if !ok {
			continue
		}
		if !numeric {
			return f, invalid("%s", keys.compareMessage())
		}
		if err := checkNumber(key, slices.Contains(keys.Whole, name), rest); err != nil {
			return f, err
		}
		f.Op, f.Values = c.op, []string{rest}
		return f, nil
	}

	items := splitItems(value)
	prefixes := 0
	for _, it := range items {
		if it.empty {
			return f, invalid("%s needs a value", key)
		}
		if it.prefix {
			prefixes++
		}
	}
	if prefixes > 0 && prefixes < len(items) {
		return f, invalid("%s mixes exact and prefix values", key)
	}
	f.Op = core.FilterEq
	if prefixes > 0 {
		f.Op = core.FilterPrefix
	}
	f.Values = make([]string, len(items))
	for i, it := range items {
		f.Values[i] = it.text
		switch {
		case numeric && it.prefix:
			return f, invalid("%s takes a number", key)
		case numeric:
			if err := checkNumber(key, slices.Contains(keys.Whole, name), it.text); err != nil {
				return f, err
			}
		case slices.Contains(keys.Bool, name) && (it.prefix || it.text != "true" && it.text != "false"):
			return f, invalid("%s takes true or false", key)
		}
	}
	return f, nil
}

// checkNumber checks one value of a numeric key: a decimal number, or a whole number when whole.
func checkNumber(key string, whole bool, v string) error {
	if len(v) > maxNumberLen || !decimalNumber.MatchString(v) {
		return invalid("%s takes a number", key)
	}
	if whole {
		if !wholeNumber.MatchString(v) {
			return invalid("%s takes a whole number", key)
		}
		if _, err := strconv.ParseInt(v, 10, 64); err != nil {
			return invalid("%s takes a number", key)
		}
	}
	return nil
}

// WhereSQL turns parsed filters into one SQL condition on the ledger columns. alias is the table alias ("r"),
// or "" for bare column names. Its parameters are appended to args and numbered after the ones already there.
// Task 14 calls it from the Postgres ListCalls.
//
// Per filter: eq is col = ANY($n) with one array parameter of the column's type (text, bigint, numeric or
// boolean); prefix is (col LIKE $n ESCAPE '\' OR ...), each value with \, % and _ escaped and % added; gt, gte,
// lt and lte are col > $n and so on; Negate wraps the condition in NOT (...). prompt is name@version, or ""
// for a row with no prompt, as the prompt dimension groups it; tagged is run <> ” (true) or run = ” (false),
// tokens the sum of the six token columns. A cost goes as text cast to numeric, so it compares to the
// nano-dollar. Filters are joined with AND; no filters give TRUE.
func WhereSQL(alias string, filters []core.Filter, args *[]any) (string, error) {
	if len(filters) == 0 {
		return "TRUE", nil
	}
	conds := make([]string, 0, len(filters))
	for _, f := range filters {
		c, err := filterSQL(alias, f, args)
		if err != nil {
			return "", err
		}
		if f.Negate {
			c = "NOT (" + c + ")"
		}
		conds = append(conds, c)
	}
	return strings.Join(conds, " AND "), nil
}

// filterColumn is the SQL of a filter key over alias, and its type: "text", "bigint", "numeric" or "boolean".
func filterColumn(alias, key string) (string, string, error) {
	col := func(name string) string {
		if alias == "" {
			return name
		}
		return alias + "." + name
	}
	switch key {
	case "prompt":
		// The prompt dimension's own expression (core.Dimensions), so a by prompt key filters back to its rows.
		return "(CASE WHEN " + col("prompt_name") + " = '' THEN '' ELSE " + col("prompt_name") + " || '@' || " +
			col("prompt_version") + "::text END)", "text", nil
	case "call_id":
		return col("call_id") + "::text", "text", nil
	case "tokens":
		sum := make([]string, len(tokenColumns))
		for i, c := range tokenColumns {
			sum[i] = col(c)
		}
		return "(" + strings.Join(sum, " + ") + ")", "bigint", nil
	case "cost":
		return col("cost_usd"), "numeric", nil
	case "latency", "ttft", "attempt", "tier", "model_version":
		d, _ := core.DimensionByName(key)
		return col(d.Column), "bigint", nil
	case "stream", "trusted":
		return col(key), "boolean", nil
	}
	d, ok := core.DimensionByName(key)
	if !ok || !identifier.MatchString(d.Column) {
		return "", "", callKeys.unknown(key)
	}
	return col(d.Column), "text", nil
}

// filterSQL is the condition of one filter, without its negation.
func filterSQL(alias string, f core.Filter, args *[]any) (string, error) {
	if len(f.Values) == 0 {
		return "", invalid("%s needs a value", f.Key)
	}
	if f.Key == "tagged" {
		if f.Op != core.FilterEq {
			return "", invalid("tagged takes true or false")
		}
		run := "run"
		if alias != "" {
			run = alias + ".run"
		}
		var conds []string
		for _, v := range f.Values {
			switch v {
			case "true":
				conds = append(conds, run+" <> ''")
			case "false":
				conds = append(conds, run+" = ''")
			default:
				return "", invalid("tagged takes true or false")
			}
		}
		if len(conds) == 1 {
			return conds[0], nil
		}
		return "(" + strings.Join(conds, " OR ") + ")", nil
	}
	col, typ, err := filterColumn(alias, f.Key)
	if err != nil {
		return "", err
	}
	switch f.Op {
	case core.FilterGt, core.FilterGte, core.FilterLt, core.FilterLte:
		if typ != "bigint" && typ != "numeric" || len(f.Values) != 1 {
			return "", invalid("%s", callKeys.compareMessage())
		}
	}
	f.Negate = false // WhereSQL negates
	return ColumnFilterSQL(col, typ, f, args)
}

// ColumnFilterSQL writes one parsed filter over one column expression col of type sqlType ("text", "bigint",
// "numeric" or "boolean"): eq is col = ANY($n) with one array parameter of the type; prefix is
// (col LIKE $n ESCAPE '\' OR ...), each value with \, % and _ escaped and % added; gt, gte, lt and lte compare
// with one parameter; Negate wraps NOT (...). Parameters are cast as castOf says, so a numeric goes as text and
// keeps every digit. Its parameters are appended to args, numbered after the ones already there. A value that
// does not convert to the type is an error naming the key.
func ColumnFilterSQL(col, sqlType string, f core.Filter, args *[]any) (string, error) {
	if len(f.Values) == 0 {
		return "", invalid("%s needs a value", f.Key)
	}
	param := func(v any) string {
		*args = append(*args, v)
		return placeholder(len(*args))
	}
	var cond string
	switch f.Op {
	case core.FilterEq:
		v, err := typedValues(f.Key, sqlType, f.Values)
		if err != nil {
			return "", err
		}
		cond = col + " = ANY(" + param(v) + castOf(sqlType, "[]") + ")"
	case core.FilterPrefix:
		if sqlType != "text" {
			return "", invalid("%s takes no prefix", f.Key)
		}
		likes := make([]string, len(f.Values))
		for i, v := range f.Values {
			likes[i] = col + " LIKE " + param(escapeLike(v)+"%") + ` ESCAPE '\'`
		}
		cond = "(" + strings.Join(likes, " OR ") + ")"
	case core.FilterGt, core.FilterGte, core.FilterLt, core.FilterLte:
		if sqlType != "bigint" && sqlType != "numeric" || len(f.Values) != 1 {
			return "", invalid("%s takes no >, >=, < or <=", f.Key)
		}
		v, err := typedValues(f.Key, sqlType, f.Values)
		if err != nil {
			return "", err
		}
		ops := map[string]string{core.FilterGt: ">", core.FilterGte: ">=", core.FilterLt: "<", core.FilterLte: "<="}
		var one any
		switch x := v.(type) {
		case []int64:
			one = x[0]
		case []string:
			one = x[0]
		}
		cond = col + " " + ops[f.Op] + " " + param(one) + castOf(sqlType, "")
	default:
		return "", invalid("unknown filter op %q", f.Op)
	}
	if f.Negate {
		cond = "NOT (" + cond + ")"
	}
	return cond, nil
}

// castOf is the cast a parameter of typ gets, so its type never depends on the column's: numbers are bigint or
// numeric whatever the column's own width. A numeric is sent as text and cast in SQL, so it keeps every digit.
// Text and boolean take the column's type.
func castOf(typ, suffix string) string {
	switch typ {
	case "bigint":
		return "::bigint" + suffix
	case "numeric":
		return "::text" + suffix + "::numeric" + suffix
	}
	return ""
}

// typedValues turns the values of a filter into one Go slice of the column's type. A numeric stays text, as
// written: castOf casts it in SQL.
func typedValues(key, typ string, values []string) (any, error) {
	switch typ {
	case "bigint":
		out := make([]int64, len(values))
		for i, v := range values {
			n, err := strconv.ParseInt(v, 10, 64)
			if err != nil {
				return nil, invalid("%s takes a whole number", key)
			}
			out[i] = n
		}
		return out, nil
	case "numeric":
		for _, v := range values {
			if len(v) > maxNumberLen || !decimalNumber.MatchString(v) {
				return nil, invalid("%s takes a number", key)
			}
		}
		return slices.Clone(values), nil
	case "boolean":
		out := make([]bool, len(values))
		for i, v := range values {
			switch v {
			case "true":
				out[i] = true
			case "false":
			default:
				return nil, invalid("%s takes true or false", key)
			}
		}
		return out, nil
	}
	return slices.Clone(values), nil
}

// escapeLike escapes \, % and _ in v, so LIKE ... ESCAPE '\' matches them as written.
func escapeLike(v string) string {
	return strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(v)
}
