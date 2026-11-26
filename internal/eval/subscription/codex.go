// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package subscription

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
)

// codex runs the Codex CLI's exec with its JSON events, reading the prompt from standard input, in a
// read-only sandbox. --ignore-user-config keeps config.toml out, so no model provider with a key of its
// own can come back; --ephemeral keeps the prompt out of its session files. Its proof is codex login
// status reporting a ChatGPT sign-in.
type codex struct{}

func (codex) args(p Prompt, _ string) []string {
	return []string{"exec", "--json", "--skip-git-repo-check", "--sandbox", "read-only", "--ignore-user-config",
		"--ephemeral", "--model", p.Model, "-"}
}

func (codex) stdin(p Prompt) string { return textPrompt(p) }

func (codex) strip(name string) bool {
	return name == "OPENAI_API_KEY" || name == "OPENAI_BASE_URL" || strings.HasPrefix(name, "CODEX_")
}

// The line codex login status prints on a ChatGPT sign-in.
const codexChatGPT = "Logged in using ChatGPT"

// proof runs codex login status, which prints on standard error. It never repeats the status line,
// which for an API key holds part of the key.
func (codex) proof(ctx context.Context, r *Runner) (string, error) {
	out, err := r.exec(ctx, []string{"login", "status"}, "", true, nil)
	var chatGPT, apiKey, none, other bool
	for line := range strings.SplitSeq(string(out), "\n") {
		line = strings.TrimSpace(line)
		switch {
		case line == codexChatGPT:
			chatGPT = true
		case strings.Contains(line, "API key"):
			apiKey = true
		case strings.HasPrefix(line, "Not logged in"):
			none = true
		case strings.HasPrefix(line, "Logged in using"):
			other = true
		}
	}
	switch {
	case apiKey:
		return "login status reports an API key", proofFail("codex: login status reports an API key, not a ChatGPT sign-in")
	case none:
		return "login status reports no sign-in", proofFail("codex: login status reports no sign-in")
	case other:
		return "login status reports another sign-in", proofFail("codex: login status reports a sign-in other than ChatGPT")
	case chatGPT && err == nil:
		return `login status "` + codexChatGPT + `"`, nil
	case err != nil:
		return "login status failed", proofFail("codex: login status failed: %v", err)
	}
	return "login status reports no ChatGPT sign-in", proofFail("codex: login status does not report a ChatGPT sign-in")
}

// codexEvent is the part of an exec --json line this package reads.
type codexEvent struct {
	Type  string `json:"type"`
	Model string `json:"model"`
	Item  *struct {
		Type     string `json:"type"`
		ItemType string `json:"item_type"` // older versions
		Text     string `json:"text"`
	} `json:"item"`
	Usage *struct {
		InputTokens           int64 `json:"input_tokens"`
		CachedInputTokens     int64 `json:"cached_input_tokens"`
		OutputTokens          int64 `json:"output_tokens"`
		ReasoningOutputTokens int64 `json:"reasoning_output_tokens"`
	} `json:"usage"`
}

// parse reads the last agent message and the turn's usage. Codex counts cached tokens inside input and
// reasoning inside output, as OpenAI does; the Usage holds them apart, as bobr's OpenAI adapter does.
func (codex) parse(stdout []byte) (Answer, error) {
	var (
		a     Answer
		found bool
	)
	for line := range bytes.SplitSeq(stdout, []byte("\n")) {
		line = bytes.TrimSpace(line)
		if len(line) == 0 || line[0] != '{' {
			continue
		}
		var ev codexEvent
		if json.Unmarshal(line, &ev) != nil {
			continue
		}
		if ev.Model != "" {
			a.VendorModel = ev.Model
		}
		switch ev.Type {
		case "item.completed":
			if ev.Item != nil && (ev.Item.Type == "agent_message" || ev.Item.ItemType == "assistant_message") {
				a.Text, found = ev.Item.Text, true
			}
		case "turn.completed":
			if u := ev.Usage; u != nil {
				a.Usage.InputTokens += max(0, u.InputTokens-u.CachedInputTokens)
				a.Usage.CacheReadTokens += u.CachedInputTokens
				a.Usage.OutputTokens += max(0, u.OutputTokens-u.ReasoningOutputTokens)
				a.Usage.ReasoningTokens += u.ReasoningOutputTokens
			}
		case "turn.failed", "error":
			return Answer{}, fmt.Errorf("codex: the call failed (%s event)", ev.Type)
		}
	}
	if !found {
		return Answer{}, errors.New("codex: no agent message in the output")
	}
	return a, nil
}
