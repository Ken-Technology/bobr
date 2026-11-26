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
	"slices"
	"strings"
	"sync"
)

// opencode runs opencode's run with its JSON events, reading the prompt from standard input, as an agent
// of our own that may use no tool (see opencodeConfig). Its proof is its auth store, read as opencode
// reads it: the JSON in OPENCODE_AUTH_CONTENT when that is set and parses, else auth.json in the data
// folder opencode debug paths names. A provider signed in with OAuth is a subscription; an API key or a
// well-known token is not. Check passes when one provider is signed in with OAuth; each call proves its
// own provider before it starts.
type opencode struct {
	mu     sync.Mutex
	proven map[string]bool // providers proven by an earlier call
}

// opencodeAgent is the agent every call runs as; opencodeConfig defines it.
const opencodeAgent = "bobr-eval"

// opencodeConfig is the config every call gets in OPENCODE_CONFIG_CONTENT. opencode allows every tool by
// default ("*": "allow"), so without it case text could make the model run commands, edit files or fetch
// pages on this machine. opencode reads OPENCODE_CONFIG_CONTENT after its global and project config files,
// checks permission rules last match first, and puts an agent's own rules after the top-level ones: the
// agent's "*": "deny" is the last rule, so it denies every tool (built-in, plugin or MCP) whatever the
// person's config allows, and a tool denied for every pattern is not offered to the model at all. The
// top-level rules deny "*" and each built-in tool by name too, so a run that fell back to the default
// agent would still have none. Its own config variables are stripped from the child (see strip), so the
// config files it reads are the person's global one and this one. Project config is turned off (see
// addEnv): opencode would otherwise load an opencode.json and a .opencode folder, plugins among them, from
// the working folder and every folder above it, and anyone on the machine can write those under the
// temporary folder. A plugin runs as opencode starts, before any permission rule is checked.
const opencodeConfig = `{"permission": {"*": "deny", "bash": "deny", "edit": "deny", "write": "deny", "read": "deny", ` +
	`"glob": "deny", "grep": "deny", "list": "deny", "lsp": "deny", "webfetch": "deny", "websearch": "deny", "task": "deny", ` +
	`"skill": "deny", "todowrite": "deny", "question": "deny", "external_directory": "deny"}, ` +
	`"agent": {"` + opencodeAgent + `": {"mode": "primary", "description": "An eval candidate: answers with text and uses no tool.", ` +
	`"permission": {"*": "deny"}}}}`

func (*opencode) args(p Prompt, _ string) []string {
	return []string{"run", "--model", p.Model, "--agent", opencodeAgent, "--format", "json"}
}

func (*opencode) stdin(p Prompt) string { return textPrompt(p) }

// strip removes every key variable and opencode's own config variables (OPENCODE_CONFIG,
// OPENCODE_CONFIG_DIR, OPENCODE_CONFIG_CONTENT and OPENCODE_PERMISSION): a config named there could
// allow a tool or give a provider an API key. OPENCODE_DISABLE_PROJECT_CONFIG goes too, so the child
// gets only addEnv's.
func (*opencode) strip(name string) bool {
	return strings.HasSuffix(name, "_API_KEY") || strings.HasSuffix(name, "_BASE_URL") ||
		strings.HasPrefix(name, "OPENCODE_CONFIG") || name == "OPENCODE_PERMISSION" || name == "OPENCODE_DISABLE_PROJECT_CONFIG"
}

// addEnv gives the child bobr's config and turns project config off (see opencodeConfig).
func (*opencode) addEnv() []string {
	return []string{"OPENCODE_CONFIG_CONTENT=" + opencodeConfig, "OPENCODE_DISABLE_PROJECT_CONFIG=1"}
}

// authKind says what an auth store entry's type is, as a proof prints it.
func authKind(typ string) string {
	switch typ {
	case "oauth":
		return "an OAuth sign-in"
	case "api":
		return "an API key"
	case "wellknown":
		return "a well-known token"
	}
	return "of type " + `"` + shown(typ) + `"`
}

// store answers each provider in opencode's auth store with its entry's type. It never keeps a key. A
// read its caller cancels answers the context's error, not a proof failure.
func (o *opencode) store(ctx context.Context, r *Runner) (map[string]string, error) {
	var raw []byte
	for _, kv := range r.env("") { // what the child would see
		if v, ok := strings.CutPrefix(kv, "OPENCODE_AUTH_CONTENT="); ok && v != "" && json.Valid([]byte(v)) {
			raw = []byte(v)
		}
	}
	if raw == nil {
		out, err := r.exec(ctx, []string{"debug", "paths"}, "", false, nil)
		if err != nil && ctx.Err() != nil {
			return nil, fmt.Errorf("opencode: %w", ctx.Err())
		}
		if err != nil {
			return nil, proofFail("opencode: cannot read its data folder: %v", err)
		}
		data := ""
		for line := range strings.SplitSeq(string(out), "\n") {
			if rest, ok := strings.CutPrefix(strings.TrimSpace(line), "data "); ok {
				data = strings.TrimSpace(rest)
			}
		}
		if data == "" {
			return nil, proofFail("opencode: debug paths names no data folder")
		}
		raw, err = os.ReadFile(filepath.Join(data, "auth.json"))
		if errors.Is(err, os.ErrNotExist) {
			return map[string]string{}, nil
		}
		if err != nil {
			return nil, proofFail("opencode: cannot read its auth store: %v", err)
		}
	}
	var entries map[string]struct {
		Type string `json:"type"`
	}
	if err := json.Unmarshal(raw, &entries); err != nil {
		return nil, proofFail("opencode: its auth store is not a JSON object")
	}
	types := make(map[string]string, len(entries))
	for provider, e := range entries {
		types[strings.TrimRight(provider, "/")] = e.Type
	}
	return types, nil
}

func (o *opencode) proof(ctx context.Context, r *Runner) (string, error) {
	types, err := o.store(ctx, r)
	if err != nil {
		return "auth store not read", err
	}
	if len(types) == 0 {
		return "no sign-in in its auth store", proofFail("opencode: no sign-in in its auth store")
	}
	providers := make([]string, 0, len(types))
	for p := range types {
		providers = append(providers, p)
	}
	slices.Sort(providers)
	var oauth []string
	for _, p := range providers {
		if types[p] == "oauth" {
			oauth = append(oauth, shown(p))
		}
	}
	switch len(oauth) {
	case 0:
		p := shown(providers[0])
		detail := "auth for " + p + " is " + authKind(types[providers[0]])
		return detail, proofFail("opencode: %s", detail)
	case 1:
		return "auth for " + oauth[0] + " is an OAuth sign-in", nil
	}
	return "auth for " + strings.Join(oauth, ", ") + " are OAuth sign-ins", nil
}

// proveCall proves the sign-in of the prompt's provider, once per Runner. The lock is held for the whole
// proof, so concurrent first calls read the store once between them, not once each.
func (o *opencode) proveCall(ctx context.Context, r *Runner, p Prompt) error {
	provider, _, ok := strings.Cut(p.Model, "/")
	if !ok || provider == "" {
		return errors.New("opencode: the model must be written provider/model")
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.proven[provider] {
		return nil
	}
	types, err := o.store(ctx, r)
	if err != nil {
		return err
	}
	switch typ, found := types[provider]; {
	case !found:
		return proofFail("opencode: no sign-in for %s in its auth store", shown(provider))
	case typ != "oauth":
		return proofFail("opencode: auth for %s is %s", shown(provider), authKind(typ))
	}
	o.proven[provider] = true
	return nil
}

// opencodeEvent is the part of a run --format json line this package reads.
type opencodeEvent struct {
	Type string `json:"type"`
	Part *struct {
		Text   string `json:"text"`
		Tokens *struct {
			Input     int64 `json:"input"`
			Output    int64 `json:"output"`
			Reasoning int64 `json:"reasoning"`
			Cache     struct {
				Read  int64 `json:"read"`
				Write int64 `json:"write"`
			} `json:"cache"`
		} `json:"tokens"`
	} `json:"part"`
}

// parse reads the text of the last step that has text, and the tokens of every step. opencode's events
// carry no model id.
func (*opencode) parse(stdout []byte) (Answer, error) {
	var (
		a     Answer
		steps [][]string
	)
	for line := range bytes.SplitSeq(stdout, []byte("\n")) {
		line = bytes.TrimSpace(line)
		if len(line) == 0 || line[0] != '{' {
			continue
		}
		var ev opencodeEvent
		if json.Unmarshal(line, &ev) != nil {
			continue
		}
		switch ev.Type {
		case "step_start":
			steps = append(steps, nil)
		case "text":
			if ev.Part == nil {
				continue
			}
			if len(steps) == 0 {
				steps = append(steps, nil)
			}
			steps[len(steps)-1] = append(steps[len(steps)-1], ev.Part.Text)
		case "step_finish":
			if ev.Part != nil && ev.Part.Tokens != nil {
				t := ev.Part.Tokens
				a.Usage.InputTokens += t.Input
				a.Usage.OutputTokens += t.Output
				a.Usage.ReasoningTokens += t.Reasoning
				a.Usage.CacheReadTokens += t.Cache.Read
				a.Usage.CacheWriteTokens += t.Cache.Write
			}
		case "error":
			return Answer{}, errors.New("opencode: the call failed (error event)")
		}
	}
	for i := len(steps) - 1; i >= 0; i-- {
		if len(steps[i]) > 0 {
			a.Text = strings.Join(steps[i], "\n")
			return a, nil
		}
	}
	return Answer{}, errors.New("opencode: no text in the output")
}
