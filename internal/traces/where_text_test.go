// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package traces_test

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"reflect"
	"strings"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/traces"
)

// TestWhereTextVectors: every vector of testdata/where_text.json parses with the list's keys to its text terms,
// or fails with its error; with search off, a text key answers SearchOff (acceptance steps 28 and 29).
func TestWhereTextVectors(t *testing.T) {
	data, err := os.ReadFile("testdata/where_text.json")
	if err != nil {
		t.Fatal(err)
	}
	var vectors []struct {
		In         string            `json:"in"`
		Terms      [][]core.TextTerm `json:"terms"`
		Error      string            `json:"error"`
		SearchText *bool             `json:"search_text"`
	}
	if err := json.Unmarshal(data, &vectors); err != nil {
		t.Fatal(err)
	}
	if len(vectors) < 13 {
		t.Fatalf("%d vectors, want the whole file", len(vectors))
	}
	for _, v := range vectors {
		filters, err := traces.ParseListWhere(v.In)
		var terms [][]core.TextTerm
		if err == nil && v.SearchText != nil && !*v.SearchText && traces.HasText(filters) {
			err = traces.SearchOff("demo")
		} else if err == nil {
			_, terms, err = traces.TextTerms(filters)
		}
		if v.Error != "" {
			if !errors.Is(err, core.ErrInvalid) || err.Error() != v.Error {
				t.Errorf("%q: %v, want the ErrInvalid %q", v.In, err, v.Error)
			}
			continue
		}
		if err != nil || !reflect.DeepEqual(terms, v.Terms) {
			t.Errorf("%q: %+v %v, want %+v", v.In, terms, err, v.Terms)
		}
	}

	// The other filters stay as they were; a value of exactly 200 characters and 5 terms in all pass.
	rest, terms, err := traces.TextTerms(must(traces.ParseListWhere("status:error input:quokka")))
	if err != nil || len(rest) != 1 || rest[0].Key != "status" || len(terms) != 1 {
		t.Errorf("status:error input:quokka: %+v %+v %v", rest, terms, err)
	}
	if _, _, err := traces.TextTerms(must(traces.ParseListWhere("text:" + strings.Repeat("a", 200)))); err != nil {
		t.Errorf("200 characters: %v", err)
	}
	if _, _, err := traces.TextTerms(must(traces.ParseListWhere("text:a,b input:c output:d text:e"))); err != nil {
		t.Errorf("5 terms: %v", err)
	}
	if _, _, err := traces.TextTerms(must(traces.ParseListWhere("text:shi*"))); err != nil {
		t.Errorf("a prefix of 3: %v", err)
	}
}

func must(f []core.Filter, err error) []core.Filter {
	if err != nil {
		panic(err)
	}
	return f
}

// TextWhereSQL binds every word; a negated group is NOT EXISTS; groups are ANDed. The trace filter outside the
// list does not know the text keys.
func TestTextWhereSQL(t *testing.T) {
	value := `qx'zz & a:* b!`
	_, terms, err := traces.TextTerms(must(traces.ParseListWhere(fmt.Sprintf("text:%q -output:refund input:ship*", value))))
	if err != nil {
		t.Fatal(err)
	}
	args := []any{"demo"}
	sql := traces.TextWhereSQL("t", terms, &args)
	for _, bad := range []string{"qx", "zz", "&", "a:*", "b!", "refund", "ship"} {
		if strings.Contains(sql, bad) {
			t.Errorf("the SQL holds %q: %s", bad, sql)
		}
	}
	if !reflect.DeepEqual(args, []any{"demo", "qx zz a b", "refund", "ship"}) {
		t.Errorf("args %v", args)
	}
	if strings.Count(sql, "NOT EXISTS") != 1 || strings.Count(sql, "EXISTS") != 3 || strings.Count(sql, ")) AND ") != 2 ||
		!strings.Contains(sql, "i.output @@ phraseto_tsquery('simple', $3::text)") ||
		!strings.Contains(sql, "i.input @@ (phraseto_tsquery('simple', $4::text)::text || ':*')::tsquery") ||
		!strings.Contains(sql, "i.expires_at > now() AND c.expires_at > now()") {
		t.Errorf("sql: %s", sql)
	}
	if got := traces.TextWhereSQL("t", nil, &args); got != "TRUE" {
		t.Errorf("no terms: %s", got)
	}

	if _, err := traces.ParseWhere("text:x"); err == nil || !strings.Contains(err.Error(), "unknown key text") {
		t.Errorf("ParseWhere(text:x): %v, want an unknown key", err)
	}
	if !traces.HasText(must(traces.ParseListWhere("tool:refund output:x"))) || traces.HasText(must(traces.ParseListWhere("tool:refund"))) {
		t.Error("HasText")
	}
}
