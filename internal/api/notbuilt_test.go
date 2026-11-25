// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"encoding/json"
	"maps"
	"net/http"
	"net/http/httptest"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// notBuilt answers 404 not_found, "<pattern> is not built yet", in the error format of the route whose
// pattern it serves, and in the admin format under a pattern no route has.
func TestNotBuilt(t *testing.T) {
	a, _ := testAPI()
	patterns := map[ErrorFormat]string{}
	for _, rt := range a.Routes() {
		if _, ok := patterns[rt.Format]; !ok {
			patterns[rt.Format] = rt.Pattern
		}
	}
	type testCase struct {
		pattern string
		format  ErrorFormat
	}
	cases := []testCase{{"POST /v1/later/{id}", FormatAdmin}} // a pattern no route has
	for _, f := range slices.Sorted(maps.Keys(patterns)) {
		cases = append(cases, testCase{patterns[f], f})
	}
	for _, tc := range cases {
		t.Run(tc.pattern, func(t *testing.T) {
			mux := http.NewServeMux()
			mux.HandleFunc(tc.pattern, a.notBuilt)
			method, path, _ := strings.Cut(tc.pattern, " ")
			path = regexp.MustCompile(`\{[^}]*\}`).ReplaceAllString(path, "x")
			rec := httptest.NewRecorder()
			mux.ServeHTTP(rec, httptest.NewRequest(method, path, nil))
			if rec.Code != http.StatusNotFound {
				t.Fatalf("status %d, want 404: %s", rec.Code, rec.Body)
			}
			var v map[string]any
			if err := json.Unmarshal(rec.Body.Bytes(), &v); err != nil {
				t.Fatalf("%v: %s", err, rec.Body)
			}
			msg := tc.pattern + " is not built yet"
			e, _ := v["error"].(map[string]any)
			switch tc.format {
			case FormatAdmin:
				if len(v) != 1 || e["code"] != "not_found" || e["message"] != msg {
					t.Fatalf("admin format: %v", v)
				}
			case FormatLangfuse:
				if len(v) != 2 || v["error"] != "LangfuseNotFoundError" || v["message"] != msg {
					t.Fatalf("langfuse format: %v", v)
				}
			case FormatOpenAI:
				if e["code"] != "not_found" || e["type"] != "invalid_request_error" || e["message"] != msg {
					t.Fatalf("openai format: %v", v)
				}
				if p, ok := e["param"]; !ok || p != nil {
					t.Fatalf("openai format has no param null: %v", v)
				}
			case FormatAnthropic:
				if v["type"] != "error" || e["type"] != "not_found_error" || e["message"] != msg {
					t.Fatalf("anthropic format: %v", v)
				}
			default:
				t.Fatalf("a route uses error format %d, which this test has no shape for: add it: %v", tc.format, v)
			}
		})
	}
}
