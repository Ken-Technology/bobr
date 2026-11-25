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
		Path:    []string{"prompt", "render"},
		Summary: "Render a prompt version or label with variables, without a model call",
		Args: []Arg{
			{Name: "name", Kind: ArgString, Positional: true, Required: true, Help: "prompt name"},
			{Name: "version", Kind: ArgInt, Help: "a version; default the production label"},
			{Name: "label", Kind: ArgString, Help: "a label, or latest; default production"},
			{Name: "var", Kind: ArgList, Help: "a variable, name=value; repeat for more"},
			{Name: "vars-file", Kind: ArgString, File: true, Help: "a JSON object of variables; --var wins over it"},
		},
		Build: buildPromptRender,
		Print: printPromptRender,
	})
}

// buildPromptRender is POST /admin/v1/prompts/render. The variables are the --vars-file object, then each --var in
// order, a later one winning. A file's numbers and booleans go as they are, for the route to write as text.
func buildPromptRender(v Values) (Request, error) {
	if v.Has("version") && v.Has("label") {
		return Request{}, errors.New("set --version or --label, not both")
	}
	vars := map[string]any{}
	if v.Has("vars-file") {
		var file map[string]json.RawMessage
		if err := json.Unmarshal([]byte(v.String("vars-file")), &file); err != nil || file == nil {
			return Request{}, errors.New("--vars-file must hold a JSON object of variables")
		}
		for name, value := range file {
			vars[name] = value
		}
	}
	for _, kv := range v.List("var") {
		name, value, ok := strings.Cut(kv, "=")
		if !ok || name == "" {
			return Request{}, fmt.Errorf("--var must be name=value, not %q", kv)
		}
		vars[name] = value
	}
	body := map[string]any{"name": v.String("name")}
	if v.Has("version") {
		body["version"] = v.Int("version")
	}
	if s := v.String("label"); s != "" {
		body["label"] = s
	}
	if len(vars) > 0 {
		body["variables"] = vars
	}
	return Request{Method: "POST", Path: "/admin/v1/prompts/render", Body: body}, nil
}

// renderResult is the part of RenderPromptResult the plain output shows.
type renderResult struct {
	Type     string             `json:"type"`
	Text     string             `json:"text"`
	System   []core.ContentPart `json:"system"`
	Messages []core.Message     `json:"messages"`
	Missing  []string           `json:"missing"`
}

// printPromptRender writes a text prompt's render exactly as it is, so a script can compare it with a file, and a
// chat prompt's as sections the way a prompt file writes them: "## system", then "## <role>" for each message,
// a blank line between. Then, only when a variable is missing, "missing variables: a, b" after a newline. A body
// that is neither writes nothing.
func printPromptRender(w io.Writer, body []byte) error {
	var a renderResult
	if err := json.Unmarshal(body, &a); err != nil {
		return err
	}
	var out string
	switch a.Type {
	case "text":
		out = a.Text
	case "chat":
		var sections []string
		if len(a.System) > 0 {
			sections = append(sections, "## system\n"+partsText(a.System))
		}
		for _, m := range a.Messages {
			sections = append(sections, "## "+string(m.Role)+"\n"+partsText(m.Content))
		}
		if len(sections) > 0 {
			out = strings.Join(sections, "\n\n") + "\n"
		}
	default:
		return nil
	}
	if len(a.Missing) > 0 {
		out += "\nmissing variables: " + strings.Join(a.Missing, ", ") + "\n"
	}
	_, err := io.WriteString(w, out)
	return err
}

// partsText is the text of every text part of parts, joined with "\n".
func partsText(parts []core.ContentPart) string {
	var texts []string
	for _, p := range parts {
		if p.Type == core.PartText {
			texts = append(texts, p.Text)
		}
	}
	return strings.Join(texts, "\n")
}
