// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package core

import (
	"fmt"
	"maps"
	"slices"
	"strings"
)

// budgets: renames. The ledger keeps the name each row was written with, and rows are never rewritten, so a
// budget carries the renames it counts across: each row's (and each call's) vendor, model, group, operation and
// caller are mapped to their current names before match, exclude, exempt and bucket read them. The store's SQL
// selects the same rows (Preimage) and buckets them under the same names, so the counter and the ledger agree.

// BudgetFormerNames is a budget's own record of renames: scope field -> former name -> current name. Ledger rows
// written before a rename hold the former name; the budget counts them as the current one.
type BudgetFormerNames map[string]map[string]string

// BudgetRenameFields are the scope fields whose values can be renamed. A caller is renamed with its key.
var BudgetRenameFields = []string{"vendor", "model", "group", "operation", "caller"}

// budgetFieldKind is the registry kind of each renamable field's values, for the name rule. A caller has none: its
// names follow the bucket value rule, as match.caller does.
var budgetFieldKind = map[string]Kind{"vendor": KindVendor, "model": KindModel, "group": KindGroup, "operation": KindOperation}

// validFormerName reports whether x may be a name of field in former_names.
func validFormerName(field, x string) bool {
	if field == "caller" {
		return x != "" && ValidBucketValue(x)
	}
	return ValidObjectName(budgetFieldKind[field], x)
}

// formerNameNoun is what an invalid name of field is not: "a model name", "a valid caller name".
func formerNameNoun(field string) string {
	if field == "caller" {
		return "a valid caller name"
	}
	return "a " + field + " name"
}

// budgetFieldDim is the split_by dimension of each field.
var budgetFieldDim = map[string]BudgetDim{"vendor": BudgetDimVendor, "model": BudgetDimModel, "group": BudgetDimGroup, "operation": BudgetDimOperation}

// MaxBudgetFormerNames caps the entries of one budget's former_names, over every field.
const MaxBudgetFormerNames = 1000

// validate adds the former_names problems. A name is either former or current within a field, never both, as
// AddFormerName keeps it: then one lookup gives the current name, and a rename back leaves no loop.
func (f BudgetFormerNames) validate(p *problems) {
	n := 0
	for _, field := range slices.Sorted(maps.Keys(f)) {
		if !slices.Contains(BudgetRenameFields, field) {
			last := len(BudgetRenameFields) - 1
			*p = append(*p, fmt.Sprintf("former_names may only hold %s and %s, not %q",
				strings.Join(BudgetRenameFields[:last], ", "), BudgetRenameFields[last], field))
			continue
		}
		m := f[field]
		n += len(m)
		for _, former := range slices.Sorted(maps.Keys(m)) {
			cur := m[former]
			next, chained := m[cur]
			name := "former_names." + field
			switch {
			case former == cur:
				p.add(name, "%s cannot be its own former name", former)
			case !validFormerName(field, former):
				p.add(name, "%q is not %s", former, formerNameNoun(field))
			case !validFormerName(field, cur):
				p.add(name, "%q is not %s", cur, formerNameNoun(field))
			case chained:
				p.add(name, "%s is a current name, so it cannot be a former name too: %s leads to %s, and %s to %s",
					cur, former, cur, cur, next)
			}
		}
	}
	if n > MaxBudgetFormerNames {
		*p = append(*p, fmt.Sprintf("former_names holds at most %d names, got %d", MaxBudgetFormerNames, n))
	}
}

// apply maps each value a renamed object held to its current name.
func (f BudgetFormerNames) apply(v budgetValues) budgetValues {
	if len(f) == 0 {
		return v
	}
	cur := func(field, x string) string {
		if c, ok := f[field][x]; ok {
			return c
		}
		return x
	}
	return budgetValues{
		vendor: cur("vendor", v.vendor), model: cur("model", v.model), group: cur("group", v.group),
		operation: cur("operation", v.operation), tenant: v.tenant, caller: cur("caller", v.caller),
	}
}

// Preimage is every name of field whose rows count as one of values, sorted: each value that is no former name,
// and each former name that leads to a value. A row whose field is in it maps to a value; no other row does. The
// store's SQL matches a ledger column against it, so it selects exactly the rows MatchesRow does.
func (f BudgetFormerNames) Preimage(field string, values []string) []string {
	m := f[field]
	if len(m) == 0 {
		return slices.Sorted(slices.Values(values))
	}
	out := make([]string, 0, len(values))
	for _, v := range values {
		if _, former := m[v]; !former {
			out = append(out, v)
		}
	}
	for former, cur := range m {
		if slices.Contains(values, cur) {
			out = append(out, former)
		}
	}
	slices.Sort(out)
	return slices.Compact(out)
}

// Pairs lists field's entries as two slices in the same order, sorted by former name: the store passes them to
// its SQL as the mapping of a bucket column.
func (f BudgetFormerNames) Pairs(field string) (formers, currents []string) {
	m := f[field]
	formers = slices.Sorted(maps.Keys(m))
	currents = make([]string, len(formers))
	for i, former := range formers {
		currents[i] = m[former]
	}
	return formers, currents
}

// hashPairs is every entry as "field NUL former NUL current", sorted: what CountHash adds for former_names.
func (f BudgetFormerNames) hashPairs() []string {
	var out []string
	for field, m := range f {
		for former, cur := range m {
			out = append(out, field+"\x00"+former+"\x00"+cur)
		}
	}
	slices.Sort(out)
	return out
}

// FieldOf is the scope field of a split_by dimension: "" for tenant, which no rename changes.
func (d BudgetDim) FieldOf() string {
	for field, dim := range budgetFieldDim {
		if dim == d {
			return field
		}
	}
	return ""
}

// Counts reports whether the budget counts field's values by name: match, exclude or an exempt entry names name in
// that field, or split_by holds the field's dimension (none splits by caller). A rename adds a former name to such
// a budget only. A field out of BudgetRenameFields is never counted by name.
func (s BudgetSpec) Counts(field, name string) bool {
	if !slices.Contains(BudgetRenameFields, field) {
		return false
	}
	if dim, ok := budgetFieldDim[field]; ok && slices.Contains(s.SplitBy, dim) {
		return true
	}
	if slices.Contains(s.Match.field(field), name) || slices.Contains(s.Exclude.field(field), name) {
		return true
	}
	return field == "model" && slices.ContainsFunc(s.Exempt, func(e BudgetExemption) bool { return slices.Contains(e.Models, name) })
}

// AddFormerName records that field's value from is now to: names that led to from lead to to, to is no former name
// any more, and from leads to to. The same rule as the project's former names.
func (s *BudgetSpec) AddFormerName(field, from, to string) {
	if from == to {
		return
	}
	if s.FormerNames == nil {
		s.FormerNames = BudgetFormerNames{}
	}
	m := s.FormerNames[field]
	if m == nil {
		m = map[string]string{}
		s.FormerNames[field] = m
	}
	delete(m, to)
	for former, cur := range m {
		if cur == from {
			m[former] = to
		}
	}
	m[from] = to
}

// ExpandFormerNames is name followed by its former names of kind, sorted: what a filter on name matches in the ledger.
func ExpandFormerNames(f FormerNames, kind Kind, name string) []string {
	return append([]string{name}, f.Of(kind, name)...)
}
