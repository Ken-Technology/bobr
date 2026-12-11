// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package core

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"
)

// A prompt is two registry objects: a prompt object, whose versions are the prompt's versions, and a
// prompt_labels object of the same name, which says which version each label names.
const (
	KindPrompt       Kind = "prompt"
	KindPromptLabels Kind = "prompt_labels"
)

const (
	DefaultPromptLabel     = "production" // what an empty label means
	LatestLabel            = "latest"     // never stored: the newest version
	MaxPromptNameLen       = 256
	MaxPromptTemplateBytes = 256 << 10 // text, or every message's content together
	MaxPromptMessages      = 100
	MaxPromptVariables     = 64
	MaxPromptExamples      = 20
	MaxPromptConfigBytes   = 16 << 10
)

// PromptSpec is the spec of a prompt object: one version of a template.
type PromptSpec struct {
	Type        string           `json:"type"` // "text" | "chat"
	Text        string           `json:"text,omitempty"`
	Messages    []PromptMessage  `json:"messages,omitempty"`
	Variables   []PromptVariable `json:"variables,omitempty"` // empty: inferred, all required
	Examples    []PromptExample  `json:"examples,omitempty"`
	Description string           `json:"description,omitempty"`
	Tags        []string         `json:"tags,omitempty"`
	Config      json.RawMessage  `json:"config,omitempty"` // opaque, at most 16 KiB
}

// PromptMessage is one message of a chat prompt, or a placeholder for a list of messages the caller sends.
type PromptMessage struct {
	Role        Role   `json:"role,omitempty"` // system | user | assistant
	Content     string `json:"content,omitempty"`
	Placeholder string `json:"placeholder,omitempty"` // instead of Role and Content
}

// PromptVariable declares one variable of a prompt.
type PromptVariable struct {
	Name        string `json:"name"`
	Required    *bool  `json:"required,omitempty"` // nil means true
	Default     string `json:"default,omitempty"`
	Description string `json:"description,omitempty"`
}

// PromptExample is a sample input of a prompt.
type PromptExample struct {
	Name      string            `json:"name"`
	Variables map[string]string `json:"variables"`
}

// PromptLabelsSpec is the spec of a prompt_labels object: the version each label names.
type PromptLabelsSpec struct {
	Labels map[string]int64 `json:"labels"`
}

// PromptSettings is the prompts part of the project settings.
type PromptSettings struct {
	ProtectedLabels []string `json:"protected_labels,omitempty"` // nil means ["production"]
	Locked          []string `json:"locked,omitempty"`           // names, or prefixes ending in "/"
}

// ResolvedPrompt is one prompt version with its includes expanded, as the call path and apps use it.
type ResolvedPrompt struct {
	Name      string             `json:"name"`
	Version   int64              `json:"version"`         // 0 for a draft
	Label     string             `json:"label,omitempty"` // the label asked; "" when pinned
	Type      string             `json:"type"`
	Text      string             `json:"text,omitempty"`     // expanded
	Messages  []PromptMessage    `json:"messages,omitempty"` // expanded
	Variables []PromptVariable   `json:"variables"`          // of the whole expanded template
	Includes  []PromptVersionRef `json:"includes,omitempty"`
	Hash      string             `json:"hash"` // 16 hex of SHA-256 of type, text, messages, variables
}

// PromptVersionRef names one version of a prompt.
type PromptVersionRef struct {
	Name    string `json:"name"`
	Version int64  `json:"version"`
}

// IsRequired reports whether v is required: Required nil or true.
func (v PromptVariable) IsRequired() bool {
	return v.Required == nil || *v.Required
}

// PromptKey is "name@label" or "name@vN"; an empty label with no version reads as production.
func PromptKey(ref PromptRef) string {
	if ref.Version > 0 {
		return ref.Name + "@v" + strconv.FormatInt(ref.Version, 10)
	}
	label := ref.Label
	if label == "" {
		label = DefaultPromptLabel
	}
	return ref.Name + "@" + label
}

// ParseVariables reads a JSON object of variable values by rule 4 of the template language: a string is
// kept as it is, true and false are those words, and a number is written as encoding/json writes a float64
// (as JavaScript's String(n) does), with -0 written 0. An object, an array or null is an error that names
// every such variable. Empty or null gives nil.
func ParseVariables(raw json.RawMessage) (map[string]string, error) {
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 || string(raw) == "null" {
		return nil, nil
	}
	var fields map[string]json.RawMessage
	if raw[0] != '{' || json.Unmarshal(raw, &fields) != nil {
		return nil, Errorf(ErrInvalid, "variables must be a JSON object of names and values")
	}
	out := make(map[string]string, len(fields))
	var bad []string
	for name, v := range fields {
		s, ok := variableValue(bytes.TrimSpace(v))
		if !ok {
			bad = append(bad, name)
			continue
		}
		out[name] = s
	}
	if len(bad) > 0 {
		slices.Sort(bad)
		return nil, Errorf(ErrInvalid, "variables %s must be strings, numbers or booleans", strings.Join(bad, ", "))
	}
	return out, nil
}

// variableValue is one JSON value as a variable's text; false for an object, an array or null.
func variableValue(v json.RawMessage) (string, bool) {
	if len(v) == 0 {
		return "", false
	}
	switch c := v[0]; {
	case c == '"':
		var s string
		return s, json.Unmarshal(v, &s) == nil
	case string(v) == "true", string(v) == "false":
		return string(v), true
	case c == '-' || c >= '0' && c <= '9':
		var f float64
		if json.Unmarshal(v, &f) != nil {
			return "", false
		}
		if f == 0 {
			return "0", true // -0 too
		}
		b, err := json.Marshal(f)
		return string(b), err == nil
	}
	return "", false
}

// ValidPromptName reports whether s is a prompt name: 1 to 256 bytes of segments joined by "/", each a
// valid object name (ValidName), with no "..".
func ValidPromptName(s string) bool {
	if len(s) == 0 || len(s) > MaxPromptNameLen || strings.Contains(s, "..") {
		return false
	}
	for seg := range strings.SplitSeq(s, "/") {
		if !ValidName(seg) {
			return false
		}
	}
	return true
}

// ValidPromptEntry reports whether entry is a prompt name, or a prompt name followed by "/" (a prefix): what an
// entry of the project settings' prompts.locked and the grant prompts:<entry> take.
func ValidPromptEntry(entry string) bool {
	return ValidPromptName(entry) || (strings.HasSuffix(entry, "/") && ValidPromptName(strings.TrimSuffix(entry, "/")))
}

// PromptEntryMatches reports whether entry covers prompt name: entry is name, or a prefix ending in "/" that name
// starts with. prompts.locked and the grant prompts:<entry> both match this way.
func PromptEntryMatches(entry, name string) bool {
	return entry == name || (strings.HasSuffix(entry, "/") && strings.HasPrefix(name, entry))
}

// ValidPromptLabel reports whether s is a label name: 1 to 64 bytes of a-z, 0-9, _ and -, not "latest",
// and not "v" followed only by digits, which reads as a version.
func ValidPromptLabel(s string) bool {
	if len(s) == 0 || len(s) > 64 || s == LatestLabel {
		return false
	}
	for i := 0; i < len(s); i++ {
		if !isLabelByte(s[i]) {
			return false
		}
	}
	if len(s) > 1 && s[0] == 'v' && strings.Trim(s[1:], "0123456789") == "" {
		return false
	}
	return true
}

// ValidVariableName reports whether s is a variable name: 1 to 64 bytes of A-Z, a-z, 0-9 and _.
func ValidVariableName(s string) bool {
	if len(s) == 0 || len(s) > 64 {
		return false
	}
	for i := 0; i < len(s); i++ {
		if !isVariableByte(s[i]) {
			return false
		}
	}
	return true
}

// ValidObjectName applies the prompt name rule to the two prompt kinds and ValidName to every other kind.
func ValidObjectName(kind Kind, name string) bool {
	if kind == KindPrompt || kind == KindPromptLabels {
		return ValidPromptName(name)
	}
	return ValidName(name)
}

func (s *PromptSpec) validate(p *problems) {
	// Templates are stored with \n line endings, so normalize before every other check.
	s.Text = strings.ReplaceAll(s.Text, "\r\n", "\n")
	for i := range s.Messages {
		s.Messages[i].Content = strings.ReplaceAll(s.Messages[i].Content, "\r\n", "\n")
	}

	switch s.Type {
	case "text":
		if s.Text == "" {
			p.add("text", "is required for a text prompt")
		}
		if len(s.Messages) > 0 {
			p.add("messages", "only a chat prompt has messages")
		}
	case "chat":
		if s.Text != "" {
			p.add("text", "a chat prompt has messages, not text")
		}
		if len(s.Messages) == 0 || len(s.Messages) > MaxPromptMessages {
			p.add("messages", "must hold 1 to %d messages", MaxPromptMessages)
		}
		placeholders := map[string]bool{}
		for i, m := range s.Messages {
			field := fmt.Sprintf("messages[%d]", i)
			if m.Placeholder != "" {
				switch {
				case m.Role != "" || m.Content != "":
					p.add(field, "a placeholder has no role or content")
				case !ValidVariableName(m.Placeholder):
					p.add(field+".placeholder", "%q is not a variable name: 1-64 characters of A-Z, a-z, 0-9 and _", m.Placeholder)
				case placeholders[m.Placeholder]:
					p.add(field+".placeholder", "%s appears twice", m.Placeholder)
				}
				placeholders[m.Placeholder] = true
				continue
			}
			switch m.Role {
			case RoleSystem, RoleUser, RoleAssistant:
			default:
				p.add(field+".role", "must be system, user or assistant")
			}
		}
	default:
		p.add("type", "must be text or chat")
	}

	size := len(s.Text)
	for _, m := range s.Messages {
		size += len(m.Content)
	}
	if size > MaxPromptTemplateBytes {
		p.add("template", "is %d bytes, more than %d", size, MaxPromptTemplateBytes)
	}

	if len(s.Variables) > MaxPromptVariables {
		p.add("variables", "holds %d variables, more than %d", len(s.Variables), MaxPromptVariables)
	}
	declared := map[string]bool{}
	for i, v := range s.Variables {
		field := fmt.Sprintf("variables[%d]", i)
		switch {
		case !ValidVariableName(v.Name):
			p.add(field+".name", "%q is not a variable name: 1-64 characters of A-Z, a-z, 0-9 and _", v.Name)
		case declared[v.Name]:
			p.add(field+".name", "%s appears twice", v.Name)
		}
		declared[v.Name] = true
		if v.IsRequired() && v.Default != "" {
			p.add(field+".default", "a required variable takes no default; set required to false")
		}
		if v.Required != nil && *v.Required {
			s.Variables[i].Required = nil // true means what absent means, so both store the same JSON
		}
	}
	if len(s.Variables) > 0 {
		var missing []string
		for _, name := range s.UsedVariables() {
			if !declared[name] {
				missing = append(missing, name)
			}
		}
		if len(missing) > 0 {
			p.add("variables", "the template uses %s, which variables does not declare", strings.Join(missing, ", "))
		}
	}

	if len(s.Examples) > MaxPromptExamples {
		p.add("examples", "holds %d examples, more than %d", len(s.Examples), MaxPromptExamples)
	}
	examples := map[string]bool{}
	for i, e := range s.Examples {
		field := fmt.Sprintf("examples[%d]", i)
		switch {
		case e.Name == "":
			p.add(field+".name", "is required")
		case examples[e.Name]:
			p.add(field+".name", "%s appears twice", e.Name)
		}
		examples[e.Name] = true
		for _, name := range sortedKeys(e.Variables) {
			if !ValidVariableName(name) {
				p.add(field+".variables", "%q is not a variable name: 1-64 characters of A-Z, a-z, 0-9 and _", name)
			}
		}
	}

	if string(bytes.TrimSpace(s.Config)) == "null" {
		s.Config = nil
	}
	if len(s.Config) > MaxPromptConfigBytes {
		p.add("config", "is %d bytes, more than %d", len(s.Config), MaxPromptConfigBytes)
	}
}

func (s *PromptLabelsSpec) validate(p *problems) {
	for _, label := range sortedKeys(s.Labels) {
		if !ValidPromptLabel(label) {
			p.add("labels", "%q is not a label name: 1-64 characters of a-z, 0-9, _ and -, not latest and not v and digits", label)
		}
		if s.Labels[label] < 1 {
			p.add("labels."+label, "must be a version, 1 or more")
		}
	}
}

// validate checks the prompts part of the project settings. An empty block is dropped, so none is stored.
func (s *PromptSettings) validate(p *problems) {
	for _, label := range s.ProtectedLabels {
		if !ValidPromptLabel(label) {
			p.add("prompts.protected_labels", "%q is not a label name", label)
		}
	}
	for _, entry := range s.Locked {
		if !ValidPromptEntry(entry) {
			p.add("prompts.locked", "%q is not a prompt name or a prefix ending in /", entry)
		}
	}
}

// validatePromptRef checks a prompt binding of a settings block, each field under field+".prompt". A missing
// name is checked where the settings are.
func validatePromptRef(p *problems, field string, ref *PromptRef) {
	if ref.Name != "" && !ValidPromptName(ref.Name) {
		p.add(field+".prompt.name", "%q is not a prompt name", ref.Name)
	}
	if ref.Label != "" && !ValidPromptLabel(ref.Label) && ref.Label != LatestLabel {
		p.add(field+".prompt.label", "%q is not a label name", ref.Label)
	}
	if ref.Version < 0 {
		p.add(field+".prompt.version", "must be 1 or more")
	}
	if ref.Label != "" && ref.Version != 0 {
		p.add(field+".prompt", "set label or version, not both")
	}
}

// PromptStore is the prompts workstream's part of core.Store.
type PromptStore interface {
	// GetObjectVersions returns the change rows that wrote the given versions of objects of one kind,
	// sorted by name and version. A version that was a delete, or was never written, is left out.
	GetObjectVersions(ctx context.Context, project string, kind Kind, refs []ObjectVersionRef) ([]Change, error)
	// PromptStats returns one row per prompt version that calls used since since, newest version first.
	PromptStats(ctx context.Context, project, name string, since time.Time) ([]PromptVersionStats, error)
	// ImportPromptArchive appends lines to the project's prompt archive as by: each new line is version max+1 of its
	// (tenant, name) in order, and a stored or repeated external_id is skipped. 1,000 lines per transaction, each
	// under the project's archive lock; with dryRun every chunk runs in one transaction that rolls back.
	ImportPromptArchive(ctx context.Context, project, by string, lines []ArchivedPrompt, dryRun bool) (PromptArchiveResult, error)
	// ListPromptArchive answers up to f.Limit archived prompts matching f after f.After, by tenant and then name in
	// byte order.
	ListPromptArchive(ctx context.Context, project string, f PromptArchiveFilter) ([]ArchivedPromptSummary, error)
	// CountPromptArchive answers how many archived prompts and tenants f matches; f.After and f.Limit do not count.
	CountPromptArchive(ctx context.Context, project string, f PromptArchiveFilter) (PromptArchiveCount, error)
	// ListArchivedPromptVersions answers up to limit versions of (tenant, name) above after, oldest first, holding at
	// most maxStored bytes of spec and meta as stored and always the first, and whether it stopped at maxStored with
	// more versions left.
	ListArchivedPromptVersions(ctx context.Context, project, tenant, name string, after int64, limit, maxStored int) ([]ArchivedPromptVersion, bool, error)
}

// ObjectVersionRef names one version of one object of a kind GetObjectVersions reads.
type ObjectVersionRef struct {
	Name    string
	Version int64
}

// PromptVersionStats is what the calls of one prompt version did.
type PromptVersionStats struct {
	Version          int64   `json:"version"`
	Calls            int64   `json:"calls"`
	Refused          int64   `json:"refused"`
	Errors           int64   `json:"errors"`
	CostUSD          float64 `json:"cost_usd"`
	P50MS            int64   `json:"p50_ms"`
	P95MS            int64   `json:"p95_ms"`
	MeanInputTokens  float64 `json:"mean_input_tokens"`
	MeanOutputTokens float64 `json:"mean_output_tokens"`
}
