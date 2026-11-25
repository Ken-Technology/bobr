// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package otlp_test

import (
	"encoding/json"
	"maps"
	"math"
	"net/http"
	"os"
	"slices"
	"strings"
	"testing"

	"google.golang.org/protobuf/proto"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/otlp"
)

const fixturesDir = "../../examples/otel/fixtures/"

// rowField is the row's value of an expected.json row key: a string, an int64, a float64 or a *float64.
func rowField(r core.CallRow, key string) (any, bool) {
	u := r.Usage
	switch key {
	case "operation":
		return r.Operation, true
	case "model":
		return r.Model, true
	case "input_tokens":
		return u.InputTokens, true
	case "cache_read_tokens":
		return u.CacheReadTokens, true
	case "cache_write_tokens":
		return u.CacheWriteTokens, true
	case "reasoning_tokens":
		return u.ReasoningTokens, true
	case "output_tokens":
		return u.OutputTokens, true
	case "vendor_cost_usd":
		return u.VendorCostUSD, true
	case "cost_source":
		return string(r.CostSource), true
	case "cost_usd":
		return r.CostUSD, true
	case "finish_reason":
		return r.FinishReason, true
	case "session_id":
		return r.SessionID, true
	case "unit_key":
		return r.UnitKey, true
	case "tenant":
		return r.Tenant, true
	case "prompt_name":
		return r.PromptName, true
	case "prompt_version":
		return r.PromptVersion, true
	}
	return nil, false
}

// sameField reports whether a row value equals an expected.json value: costs to 1e-9, null as unset.
func sameField(got any, want json.RawMessage) bool {
	switch g := got.(type) {
	case string:
		var w string
		return json.Unmarshal(want, &w) == nil && g == w
	case int64:
		var w int64
		return json.Unmarshal(want, &w) == nil && g == w
	case float64:
		var w float64
		return json.Unmarshal(want, &w) == nil && math.Abs(g-w) <= 1e-9
	case *float64:
		if string(want) == "null" {
			return g == nil
		}
		var w float64
		return json.Unmarshal(want, &w) == nil && g != nil && math.Abs(*g-w) <= 1e-9
	}
	return false
}

// withoutNotes drops the keys that start with "_": notes for people.
func withoutNotes[V any](m map[string]V) map[string]V {
	maps.DeleteFunc(m, func(k string, _ V) bool { return strings.HasPrefix(k, "_") })
	return m
}

// Acceptance step 11: each family's fixture, posted to a fresh project, makes exactly the row and the
// counts expected.json gives; the Vercel AI fixture makes the same as protobuf.
func TestFamilyFixtures(t *testing.T) {
	b, err := os.ReadFile(fixturesDir + "expected.json")
	if err != nil {
		t.Fatal(err)
	}
	var expected map[string]json.RawMessage
	if err := json.Unmarshal(b, &expected); err != nil {
		t.Fatal(err)
	}
	withoutNotes(expected)
	files := slices.Sorted(maps.Keys(expected))
	if want := []string{"bobr-sdk.json", "langfuse.json", "openinference.json", "openllmetry-legacy.json", "vercel-ai.json"}; !slices.Equal(files, want) {
		t.Fatalf("expected.json has %v, want %v", files, want)
	}

	for _, file := range files {
		var entry map[string]json.RawMessage
		if err := json.Unmarshal(expected[file], &entry); err != nil {
			t.Fatalf("%s: %v", file, err)
		}
		withoutNotes(entry)
		var spans int
		var outcomes map[string]int64
		var row map[string]json.RawMessage
		if json.Unmarshal(entry["spans"], &spans) != nil || json.Unmarshal(entry["outcomes"], &outcomes) != nil ||
			json.Unmarshal(entry["row"], &row) != nil || len(entry) != 3 {
			t.Fatalf("%s: the entry is not spans, outcomes and row: %v", file, slices.Sorted(maps.Keys(entry)))
		}
		withoutNotes(row)
		body, err := os.ReadFile(fixturesDir + file)
		if err != nil {
			t.Fatal(err)
		}
		req, err := otlp.DecodeJSON(body)
		if err != nil {
			t.Fatalf("%s: %v", file, err)
		}
		n := 0
		for _, rs := range req.GetResourceSpans() {
			for _, ss := range rs.GetScopeSpans() {
				n += len(ss.GetSpans())
			}
		}
		if n != spans {
			t.Fatalf("%s: %d spans, expected.json says %d", file, n, spans)
		}

		type post struct {
			kind string
			body []byte
			json bool
		}
		posts := []post{{"json", body, true}}
		if file == "vercel-ai.json" {
			pb, err := proto.Marshal(req)
			if err != nil {
				t.Fatal(err)
			}
			posts = append(posts, post{"protobuf", pb, false})
		}
		for _, p := range posts {
			t.Run(file+"/"+p.kind, func(t *testing.T) {
				srv := slice(t)
				in, clk := newIngester(srv, srv.Store, otlp.Options{})
				out := ingest(in, srv, p.body, p.json)
				if out.Status != http.StatusOK || out.RejectedSpans != 0 || out.Message != "" {
					t.Fatalf("post: %+v", out)
				}
				rows := otelRows(t, srv)
				if len(rows) != 1 {
					t.Fatalf("%d rows, want 1", len(rows))
				}
				for _, key := range slices.Sorted(maps.Keys(row)) {
					got, ok := rowField(rows[0], key)
					if !ok {
						t.Errorf("expected.json names %q, which is no row field this test knows", key)
						continue
					}
					if !sameField(got, row[key]) {
						if v, isPtr := got.(*float64); isPtr && v != nil {
							got = *v
						}
						t.Errorf("%s: %v, want %s", key, got, row[key])
					}
				}
				wantStats(t, file, stats(t, srv, clk.Now()), outcomes)
			})
		}
	}
}
