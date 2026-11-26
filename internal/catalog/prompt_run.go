// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package catalog

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/Ken-Technology/bobr/internal/core"
)

func init() {
	register(Command{
		Path:    []string{"prompt", "run"},
		Summary: "Run a prompt version or label through the gateway once, as test spend",
		Args: []Arg{
			{Name: "name", Kind: ArgString, Positional: true, Required: true, Help: "prompt name"},
			{Name: "version", Kind: ArgInt, Help: "a version; default the production label"},
			{Name: "label", Kind: ArgString, Help: "a label, or latest; default production"},
			{Name: "op", Kind: ArgString, Help: "the operation to run it as; without it, --model is needed"},
			{Name: "var", Kind: ArgList, Help: "a variable, name=value; repeat for more"},
			{Name: "message", Kind: ArgString, Help: "a user message to send after the prompt"},
			{Name: "model", Kind: ArgString, Help: "the model, instead of the operation's"},
			{Name: "thinking", Kind: ArgString, Help: "the thinking level, instead of the operation's"},
		},
		// A run is real calls: it writes ledger rows and spends money, though it is not a registry write.
		Mutates: true,
		Build:   buildPromptRun,
		Print:   printPromptRun,
		Exit:    exitPromptRun,
	})
}

// buildPromptRun is POST /admin/v1/playground/runs with one column: the prompt by version, by label or by name
// alone (production), as the operation and model given, with each --var in order, a later one winning.
func buildPromptRun(v Values) (Request, error) {
	switch {
	case v.Has("version") && v.Has("label"):
		return Request{}, errors.New("set --version or --label, not both")
	case v.Has("version") && v.Int("version") < 1:
		return Request{}, errors.New("--version must be 1 or more")
	case v.String("op") == "" && v.String("model") == "":
		return Request{}, errors.New("set --op, --model or both")
	}
	vars := map[string]string{}
	for _, kv := range v.List("var") {
		name, value, ok := strings.Cut(kv, "=")
		if !ok || name == "" {
			return Request{}, fmt.Errorf("--var must be name=value, not %q", kv)
		}
		vars[name] = value
	}
	prompt := map[string]any{"name": v.String("name")}
	if v.Has("version") {
		prompt["version"] = v.Int("version")
	} else if label := v.String("label"); label != "" {
		prompt["label"] = label
	}
	column := map[string]any{"prompt": prompt}
	for arg, field := range map[string]string{"op": "operation", "model": "model", "thinking": "thinking"} {
		if s := v.String(arg); s != "" {
			column[field] = s
		}
	}
	body := map[string]any{"columns": []any{column}}
	if len(vars) > 0 {
		body["variables"] = vars
	}
	if msg := v.String("message"); msg != "" {
		body["messages"] = []core.Message{{Role: core.RoleUser, Content: []core.ContentPart{{Type: core.PartText, Text: msg}}}}
	}
	return Request{Method: "POST", Path: "/admin/v1/playground/runs", Body: body}, nil
}

// runAnswer is the part of PlaygroundRunResult the plain output and the exit code read.
type runAnswer struct {
	Columns []struct {
		CallID   string         `json:"call_id"`
		Model    string         `json:"model"`
		Vendor   string         `json:"vendor"`
		Response *core.Response `json:"response"`
		Usage    *core.Usage    `json:"usage"`
		CostUSD  float64        `json:"cost_usd"`
		Latency  int64          `json:"latency_ms"`
		Error    *struct {
			Status  int    `json:"status"`
			Code    string `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	} `json:"columns"`
}

// printPromptRun writes the first column: on success the answer's text, then
// "<model> via <vendor>: <input> in, <output> out tokens, $<cost>, <latency> ms, call <call id>"; on an error
// "error: <code>: <message>". A body with no columns writes nothing.
func printPromptRun(w io.Writer, body []byte) error {
	var a runAnswer
	if err := json.Unmarshal(body, &a); err != nil {
		return err
	}
	if len(a.Columns) == 0 {
		return nil
	}
	c := a.Columns[0]
	if c.Error != nil {
		_, err := fmt.Fprintf(w, "error: %s: %s\n", c.Error.Code, c.Error.Message)
		return err
	}
	var text string
	if c.Response != nil {
		text = partsText(c.Response.Content)
	}
	if !strings.HasSuffix(text, "\n") {
		text += "\n"
	}
	var usage core.Usage
	if c.Usage != nil {
		usage = *c.Usage
	}
	_, err := fmt.Fprintf(w, "%s%s via %s: %d in, %d out tokens, $%.6f, %d ms, call %s\n",
		text, c.Model, c.Vendor, usage.InputTokens, usage.OutputTokens, c.CostUSD, c.Latency, c.CallID)
	return err
}

// exitPromptRun is the exit code of the first column: 0 when it answered (or there is none), 6 when its error
// is a 429 (a test spend cap) or a 5xx, 5 for any other error. The numbers are cli.ExitAPIRetry and cli.ExitAPI,
// which catalog cannot import: the codes the CLI gives the same errors as answers.
func exitPromptRun(body []byte) int {
	var a runAnswer
	if json.Unmarshal(body, &a) != nil || len(a.Columns) == 0 || a.Columns[0].Error == nil {
		return 0
	}
	if s := a.Columns[0].Error.Status; s == 429 || s >= 500 {
		return 6 // cli.ExitAPIRetry
	}
	return 5 // cli.ExitAPI
}
