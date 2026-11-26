// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package catalog

import (
	"encoding/json"
	"strings"
	"testing"
)

// model add --thinking-budgets fills capabilities.thinking_budgets; a pair that is not level=<whole number> is refused.
func TestGeminiThinkingBudgetsFlag(t *testing.T) {
	add := mustFind(t, "model", "add")
	capabilities := func(v Values) string {
		t.Helper()
		req, err := add.Prepare(v)
		if err != nil {
			t.Fatal(err)
		}
		body, _ := json.Marshal(req.Body)
		var out struct {
			Spec struct {
				Capabilities json.RawMessage `json:"capabilities"`
			} `json:"spec"`
		}
		if err := json.Unmarshal(body, &out); err != nil {
			t.Fatal(err)
		}
		return string(out.Spec.Capabilities)
	}

	got := capabilities(Values{"name": "flash-x", "tier": []string{"fake-g=gemini-2.5-flash"},
		"thinking-levels": "low,medium", "thinking-budgets": "low=1024, medium=8192"})
	if want := `{"thinking_levels":["low","medium"],"thinking_budgets":{"low":1024,"medium":8192}}`; got != want {
		t.Errorf("capabilities = %s, want %s", got, want)
	}
	if got := capabilities(Values{"name": "flash-x", "tier": []string{"fake-g"}, "thinking-levels": "low"}); strings.Contains(got, "thinking_budgets") {
		t.Errorf("no --thinking-budgets: capabilities = %s", got)
	}
	if got := capabilities(Values{"name": "flash-x", "tier": []string{"fake-g"}, "thinking-levels": "none,low", "thinking-budgets": "none=0,low=1024,"}); got != `{"thinking_levels":["none","low"],"thinking_budgets":{"low":1024,"none":0}}` {
		t.Errorf("a zero budget and a trailing comma: capabilities = %s", got)
	}

	for _, bad := range []string{"low=x", "low", "=5", "low=-1", "low=+5", "low=1.5", "low=1024,high", "low=99999999999999999999"} {
		_, err := add.Prepare(Values{"name": "flash-x", "tier": []string{"fake-g"}, "thinking-budgets": bad})
		if want := `--thinking-budgets "` + bad + `": want level=tokens[,level=tokens]...`; err == nil || err.Error() != want {
			t.Errorf("--thinking-budgets %s: %v, want %s", bad, err, want)
		}
	}
}
