// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package traces

import (
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/Ken-Technology/bobr/internal/analytics"
	"github.com/Ken-Technology/bobr/internal/core"
)

// The trace list's text keys (observability task 73): text, input and output search the full-text index of a
// project with observability.traces.search_text on. internal/traces/testdata/where_text.json holds the vectors.

// ListKeys are the trace list's keys: Keys plus text, input and output. Only the list uses them.
var ListKeys = func() analytics.Keys {
	k := Keys
	k.Names = slices.Concat(Keys.Names, core.TraceTextKeys)
	return k
}()

// ParseListWhere parses the trace list's q.
func ParseListWhere(q string) ([]core.Filter, error) { return analytics.ParseWhereWith(q, ListKeys) }

// HasText answers whether a filter uses a text key.
func HasText(filters []core.Filter) bool {
	return slices.ContainsFunc(filters, func(f core.Filter) bool { return slices.Contains(core.TraceTextKeys, f.Key) })
}

// SearchOff is the error for a text key while the project's search is off (core.ErrInvalid).
func SearchOff(project string) error {
	return core.Errorf(core.ErrInvalid, "full-text search is off for project %s: turn on observability.traces.search_text", project)
}

// TextTerms takes the text filters out of filters. terms holds one group per text filter, in order, each the
// filter's values as alternatives. Errors wrap core.ErrInvalid.
func TextTerms(filters []core.Filter) (rest []core.Filter, terms [][]core.TextTerm, err error) {
	n := 0
	for _, f := range filters {
		if slices.Contains(core.TraceTextKeys, f.Key) {
			n += len(f.Values)
		}
	}
	if n > core.TextMaxTerms {
		return nil, nil, core.Errorf(core.ErrInvalid, "at most %d text terms in one filter", core.TextMaxTerms)
	}
	for _, f := range filters {
		if !slices.Contains(core.TraceTextKeys, f.Key) {
			rest = append(rest, f)
			continue
		}
		group := make([]core.TextTerm, 0, len(f.Values))
		for _, v := range f.Values {
			if l := utf8.RuneCountInString(v); l < 1 || l > core.TextMaxValue {
				return nil, nil, core.Errorf(core.ErrInvalid, "%s: a value is 1 to %d characters", f.Key, core.TextMaxValue)
			}
			words := TextWords(v)
			if len(words) == 0 {
				return nil, nil, core.Errorf(core.ErrInvalid, "%s: the value has no word to search for", f.Key)
			}
			prefix := f.Op == core.FilterPrefix
			if prefix && utf8.RuneCountInString(words[len(words)-1]) < core.TextMinPrefix {
				return nil, nil, core.Errorf(core.ErrInvalid, "%s: a prefix needs at least %d characters before the *", f.Key, core.TextMinPrefix)
			}
			group = append(group, core.TextTerm{Side: f.Key, Words: words, Phrase: len(words) > 1, Prefix: prefix, Negate: f.Negate})
		}
		terms = append(terms, group)
	}
	return rest, terms, nil
}

// TextQuery answers the tsquery of one term, its words bound as one parameter appended to args:
// phraseto_tsquery('simple', $n), with the last word a prefix (:*) when the term is one.
func TextQuery(t core.TextTerm, args *[]any) string {
	*args = append(*args, strings.Join(t.Words, " "))
	q := "phraseto_tsquery('simple', $" + strconv.Itoa(len(*args)) + "::text)"
	if t.Prefix {
		q = "(" + q + "::text || ':*')::tsquery"
	}
	return q
}

// TextMatchSQL is the condition that index row i (aliased i) matches term t on its side.
func TextMatchSQL(t core.TextTerm, args *[]any) string {
	q := TextQuery(t, args)
	switch t.Side {
	case core.TextKeyInput:
		return "i.input @@ " + q
	case core.TextKeyOutput:
		return "i.output @@ " + q
	}
	return "(i.input @@ " + q + " OR i.output @@ " + q + ")"
}

// TextWhereSQL answers one SQL condition per group, joined with AND: EXISTS (or NOT EXISTS for a negated group)
// over the trace's live index rows. alias names the traces table (not i or c, which the subquery uses). Words
// are bound as arguments; no value is ever pasted into the SQL.
func TextWhereSQL(alias string, terms [][]core.TextTerm, args *[]any) string {
	conds := make([]string, 0, len(terms))
	for _, g := range terms {
		if len(g) == 0 {
			continue
		}
		alts := make([]string, len(g))
		for i, t := range g {
			alts[i] = TextMatchSQL(t, args)
		}
		c := "EXISTS (SELECT 1 FROM trace_text_index i JOIN captures c ON c.call_id = i.capture_id WHERE i.project = " +
			alias + ".project AND i.trace_id = " + alias + ".trace_id AND i.expires_at > now() AND c.expires_at > now() AND (" +
			strings.Join(alts, " OR ") + "))"
		if g[0].Negate {
			c = "NOT " + c
		}
		conds = append(conds, c)
	}
	if len(conds) == 0 {
		return "TRUE"
	}
	return strings.Join(conds, " AND ")
}
