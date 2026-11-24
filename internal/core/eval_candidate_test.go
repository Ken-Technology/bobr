// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package core

import (
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"
)

func TestParseCandidate(t *testing.T) {
	run := NewID()
	for _, c := range []struct {
		in   string
		want Candidate
	}{
		{"variant:concise", Candidate{Kind: CandidateVariant, Raw: "variant:concise", Variant: "concise"}},
		{"stable", Candidate{Kind: CandidateStable, Raw: "stable"}},
		{"  stable\n", Candidate{Kind: CandidateStable, Raw: "stable"}},
		{"model:small-2", Candidate{Kind: CandidateSettings, Raw: "model:small-2", Override: &Settings{Model: "small-2"}}},
		{"model:small-2,thinking=high,max_tokens=200,temperature=0.2", Candidate{Kind: CandidateSettings,
			Raw:      "model:small-2,thinking=high,max_tokens=200,temperature=0.2",
			Override: &Settings{Model: "small-2", Thinking: ThinkingHigh, MaxTokens: 200, Temperature: f(0.2)}}},
		{"model:small-2,temperature=0,thinking=none", Candidate{Kind: CandidateSettings, Raw: "model:small-2,temperature=0,thinking=none",
			Override: &Settings{Model: "small-2", Thinking: ThinkingNone, Temperature: f(0)}}},
		{`settings:{"model": "small-2", "thinking": "low"}`, Candidate{Kind: CandidateSettings, Raw: `settings:{"model": "small-2", "thinking": "low"}`,
			Override: &Settings{Model: "small-2", Thinking: ThinkingLow}}},
		{"settings:cand.json", Candidate{Kind: CandidateSettings, Raw: "settings:cand.json", File: "cand.json"}},
		{"file:registry.yaml#support.reply", Candidate{Kind: CandidateFile, Raw: "file:registry.yaml#support.reply", File: "registry.yaml",
			Operation: "support.reply"}},
		{"file:dir#1/registry.yaml#support.reply", Candidate{Kind: CandidateFile, Raw: "file:dir#1/registry.yaml#support.reply",
			File: "dir#1/registry.yaml", Operation: "support.reply"}},
		{"runner:claude/haiku", Candidate{Kind: CandidateRunner, Raw: "runner:claude/haiku", Runner: "claude", Model: "haiku"}},
		{"runner:codex/gpt-5", Candidate{Kind: CandidateRunner, Raw: "runner:codex/gpt-5", Runner: "codex", Model: "gpt-5"}},
		{"runner:opencode/acme/model-1", Candidate{Kind: CandidateRunner, Raw: "runner:opencode/acme/model-1", Runner: "opencode",
			Model: "acme/model-1"}},
		{"recorded", Candidate{Kind: CandidateRecorded, Raw: "recorded"}},
		{"recorded:" + run + "/variant:default", Candidate{Kind: CandidateRecordedRun, Raw: "recorded:" + run + "/variant:default",
			RecordedRun: run, RecordedCandidate: "variant:default"}},
	} {
		got, err := ParseCandidate(c.in)
		if err != nil {
			t.Errorf("ParseCandidate(%q): %v", c.in, err)
			continue
		}
		if !reflect.DeepEqual(got, c.want) {
			t.Errorf("ParseCandidate(%q):\n got  %#v\n want %#v", c.in, got, c.want)
		}
	}

	for _, in := range []string{
		"", "   ", "banana", "Stable", "variant:", "variant:Bad Name",
		"model:", "model:Small", "model:small-2,", "model:small-2,thinking=hot", "model:small-2,thinking=", "model:small-2,max_tokens=0",
		"model:small-2,max_tokens=1.5", "model:small-2,temperature=3", "model:small-2,temperature=-0.1", "model:small-2,temperature=nan",
		"model:small-2,thinking=low,thinking=high", "model:small-2,top_p=1", "model:small-2,thinking",
		"settings:", `settings:{"colour": 1}`, `settings:{"model": "small-2"`, `settings:{"max_tokens": -1}`, `settings:{"model": "x"} {}`,
		"file:registry.yaml", "file:#support.reply", "file:registry.yaml#", "file:registry.yaml#Bad Op",
		"runner:gemini/x", "runner:claude", "runner:claude/", "runner:opencode/model-1", "runner:opencode//model-1", "runner:opencode/acme/",
		"runner:claude/--some-flag", "runner:claude/son net", "runner:codex/gpt-5\x00x", "runner:codex/gpt\t5", "runner:opencode/-acme/model-1",
		"recorded:not-a-uuid/x", "recorded:" + run + "/", "recorded:" + run, "recorded:",
	} {
		_, err := ParseCandidate(in)
		if err == nil {
			t.Errorf("ParseCandidate(%q): no error", in)
			continue
		}
		if !errors.Is(err, ErrInvalid) || !strings.Contains(err.Error(), fmt.Sprintf("candidate %q: ", strings.TrimSpace(in))) {
			t.Errorf("ParseCandidate(%q): %v; want ErrInvalid naming the candidate", in, err)
		}
		if !strings.Contains(err.Error(), "write variant:<name>, stable, model:<model>") {
			t.Errorf("ParseCandidate(%q): %v; want the forms listed", in, err)
		}
	}
}
