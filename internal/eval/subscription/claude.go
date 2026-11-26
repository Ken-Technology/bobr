// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package subscription

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/Ken-Technology/bobr/internal/core"
)

// claude runs Claude Code in print mode with its stream-json output. --safe-mode and --setting-sources ""
// keep every settings file, hook and plugin out, so none can add a key back; --tools "" gives it no tool.
// Its proof is the stream's init event, whose apiKeySource is "none" on a subscription: Check reads it
// from a short call it stops as soon as the event arrives, and every call proves it again.
type claude struct{}

func (claude) args(p Prompt, systemFile string) []string {
	return []string{"-p", "--safe-mode", "--setting-sources", "", "--model", p.Model, "--output-format", "stream-json",
		"--verbose", "--tools", "", "--system-prompt-file", systemFile, "--no-session-persistence", "--disable-slash-commands"}
}

func (claude) stdin(p Prompt) string { return p.User }

func (claude) systemFromFile() {}

func (claude) strip(name string) bool {
	return strings.HasPrefix(name, "ANTHROPIC_") || strings.HasPrefix(name, "CLAUDE_CODE_USE_")
}

// claudeEvent is the part of a stream-json line this package reads.
type claudeEvent struct {
	Type         string  `json:"type"`
	Subtype      string  `json:"subtype"`
	APIKeySource *string `json:"apiKeySource"` // init
	Model        string  `json:"model"`        // init
	Message      *struct {
		Model string `json:"model"`
	} `json:"message"` // assistant
	IsError bool    `json:"is_error"` // result
	Result  *string `json:"result"`   // result
	Usage   *struct {
		InputTokens              int64 `json:"input_tokens"`
		CacheReadInputTokens     int64 `json:"cache_read_input_tokens"`
		CacheCreationInputTokens int64 `json:"cache_creation_input_tokens"`
		OutputTokens             int64 `json:"output_tokens"`
	} `json:"usage"` // result
}

// claudeLine decodes one line; ok is false for a line that is not a JSON object.
func claudeLine(line []byte) (ev claudeEvent, ok bool) {
	line = bytes.TrimSpace(line)
	if len(line) == 0 || line[0] != '{' {
		return ev, false
	}
	return ev, json.Unmarshal(line, &ev) == nil
}

func (ev claudeEvent) isInit() bool { return ev.Type == "system" && ev.Subtype == "init" }

// keySource proves an init event: apiKeySource must be "none".
func (ev claudeEvent) keySource() (detail string, err error) {
	if ev.APIKeySource == nil {
		return "no apiKeySource", proofFail("claude: the init event has no apiKeySource")
	}
	src := shown(*ev.APIKeySource)
	if src != "none" {
		return `apiKeySource "` + src + `"`, proofFail(`claude: apiKeySource is %q, not "none"`, src)
	}
	return `apiKeySource "none"`, nil
}

// watch stops a call as soon as its init event shows an API key.
func (claude) watch(line []byte) error {
	if ev, ok := claudeLine(line); ok && ev.isInit() {
		_, err := ev.keySource()
		return err
	}
	return nil
}

// proof sends one short prompt and stops the process as soon as the init event is read, before an answer.
// A check its caller cancels before the init event answers the context's error, not a proof failure.
func (c claude) proof(ctx context.Context, r *Runner) (string, error) {
	dir, err := os.MkdirTemp("", "bobr-runner-system-*")
	if err != nil {
		return "", proofFail("claude: cannot write the check's system file: %v", err)
	}
	defer os.RemoveAll(dir)
	systemFile := filepath.Join(dir, "system.txt")
	if err := os.WriteFile(systemFile, []byte("Reply with OK."), 0o600); err != nil {
		return "", proofFail("claude: cannot write the check's system file: %v", err)
	}
	var init *claudeEvent
	watch := func(line []byte) error {
		if ev, ok := claudeLine(line); ok && ev.isInit() {
			init = &ev
			return errStop
		}
		return nil
	}
	_, err = r.exec(ctx, c.args(Prompt{Model: "haiku"}, systemFile), "OK", false, watch)
	if init == nil {
		if err != nil && ctx.Err() != nil {
			return "no init event", fmt.Errorf("claude: %w", ctx.Err())
		}
		if err != nil {
			return "no init event", proofFail("claude: no init event in the stream: %v", err)
		}
		return "no init event", proofFail("claude: no init event in the stream")
	}
	return init.keySource()
}

func (claude) parse(stdout []byte) (Answer, error) {
	var (
		a      Answer
		init   bool
		result *claudeEvent
	)
	for line := range bytes.SplitSeq(stdout, []byte("\n")) {
		ev, ok := claudeLine(line)
		if !ok {
			continue
		}
		switch {
		case ev.isInit():
			if _, err := ev.keySource(); err != nil {
				return Answer{}, err
			}
			init = true
			if a.VendorModel == "" {
				a.VendorModel = ev.Model
			}
		case ev.Type == "assistant" && ev.Message != nil && ev.Message.Model != "":
			a.VendorModel = ev.Message.Model
		case ev.Type == "result":
			result = &ev
		}
	}
	if !init {
		return Answer{}, proofFail("claude: no init event in the stream")
	}
	if result == nil {
		return Answer{}, errors.New("claude: no result in the stream")
	}
	if result.IsError || result.Subtype != "success" || result.Result == nil {
		return Answer{}, fmt.Errorf("claude: the call ended with %q", shown(result.Subtype))
	}
	a.Text = *result.Result
	if u := result.Usage; u != nil {
		a.Usage = core.Usage{InputTokens: u.InputTokens, CacheReadTokens: u.CacheReadInputTokens,
			CacheWriteTokens: u.CacheCreationInputTokens, OutputTokens: u.OutputTokens}
	}
	return a, nil
}
