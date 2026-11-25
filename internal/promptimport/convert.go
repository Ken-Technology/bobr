// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Package promptimport imports the prompts of a Langfuse project into bobr: every prompt, every version and
// every label, children first, through bobr's admin API. This file converts names, labels, dependency tags,
// templates and reasons; it does no I/O.
package promptimport

import (
	"bytes"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/langfuse"
)

// maxReason is the most bytes bobr takes in X-Bobr-Reason.
const maxReason = 1000

// tagOpen starts every Langfuse dependency tag, well formed or not.
const tagOpen = "@@@langfusePrompt:"

// Dep is one Langfuse dependency tag: the tag as written, and what langfuse.ParseDependencies read from it.
type Dep struct {
	Tag string
	langfuse.Dependency
}

// bobrForm is the rule for a Langfuse name or label: lowercased, with spaces as -.
func bobrForm(s string) string {
	return strings.ToLower(strings.ReplaceAll(s, " ", "-"))
}

// BobrNames maps every Langfuse name to its bobr name: renames first, then lowercased with spaces as -.
// A name that is still not valid, a rename to an invalid name or of a prompt Langfuse does not have, and two
// Langfuse names that end as one bobr name are errors.
func BobrNames(langfuseNames []string, renames map[string]string) (map[string]string, error) {
	names := slices.Sorted(slices.Values(langfuseNames))
	for _, old := range slices.Sorted(maps.Keys(renames)) {
		if !slices.Contains(names, old) {
			return nil, fmt.Errorf("--rename names %q, which Langfuse does not have", old)
		}
	}
	out := make(map[string]string, len(names))
	from := map[string]string{} // bobr name -> the first Langfuse name that became it
	for _, name := range names {
		bobr, renamed := renames[name]
		switch {
		case renamed && !core.ValidObjectName(core.KindPrompt, bobr):
			return nil, fmt.Errorf("--rename gives %q, which bobr does not accept as a prompt name", bobr)
		case !renamed:
			bobr = bobrForm(name)
			if !core.ValidObjectName(core.KindPrompt, bobr) {
				return nil, fmt.Errorf("Langfuse prompt %q has no bobr name: lowercased with spaces as -, it is still not valid; add --rename %q=<new name>", name, name)
			}
		}
		if first, ok := from[bobr]; ok {
			return nil, fmt.Errorf("Langfuse prompts %q and %q both become %s; add --rename for one of them", first, name, bobr)
		}
		from[bobr] = name
		out[name] = bobr
	}
	return out, nil
}

// templates returns a version's templates: its text, or every message's content. A chat placeholder has none.
func templates(p *langfuse.Prompt) (text string, messages []langfuse.ChatMessage, err error) {
	switch p.Type {
	case "text":
		if err := json.Unmarshal(p.Prompt, &text); err != nil {
			return "", nil, fmt.Errorf("Langfuse prompt %s v%d is a text prompt whose prompt is not a string: %v", p.Name, p.Version, err)
		}
	case "chat":
		if err := json.Unmarshal(p.Prompt, &messages); err != nil {
			return "", nil, fmt.Errorf("Langfuse prompt %s v%d is a chat prompt whose prompt is not a list of messages: %v", p.Name, p.Version, err)
		}
	default:
		return "", nil, fmt.Errorf("Langfuse prompt %s v%d has type %q; bobr takes text and chat", p.Name, p.Version, p.Type)
	}
	return text, messages, nil
}

// tagsIn returns the tags of one template of p, in order. Every "@@@langfusePrompt:" must start a well-formed
// tag: langfuse.ParseDependencies leaves a malformed one as text, which would then reach bobr as text.
func tagsIn(p *langfuse.Prompt, s string) ([]Dep, []langfuse.DependencyMatch, error) {
	matches := langfuse.ParseDependencies(s)
	starts := map[int]bool{}
	var deps []Dep
	for _, m := range matches {
		starts[m.Start] = true
		deps = append(deps, Dep{Tag: s[m.Start:m.End], Dependency: m.Dependency})
	}
	for i := 0; ; {
		at := strings.Index(s[i:], tagOpen)
		if at < 0 {
			break
		}
		start := i + at
		if !starts[start] {
			end := len(s)
			if n := strings.Index(s[start+len(tagOpen):], "@@@"); n >= 0 {
				end = start + len(tagOpen) + n + 3
			}
			return nil, nil, fmt.Errorf("Langfuse prompt %s v%d has a dependency tag that is not well formed: %q; a tag needs name= and one of label= and version=",
				p.Name, p.Version, s[start:end])
		}
		i = start + len(tagOpen)
	}
	return deps, matches, nil
}

// Dependencies returns the tags of a version's template (text, or every message's content), in order,
// from langfuse.ParseDependencies; Tag is s[Start:End] of each match.
func Dependencies(p *langfuse.Prompt) ([]Dep, error) {
	text, messages, err := templates(p)
	if err != nil {
		return nil, err
	}
	all := []string{text}
	for _, m := range messages {
		all = append(all, m.Content)
	}
	var out []Dep
	for _, s := range all {
		deps, _, err := tagsIn(p, normalize(s))
		if err != nil {
			return nil, err
		}
		out = append(out, deps...)
	}
	return out, nil
}

// Order returns the Langfuse names children first, ties in the order of their bobr names (Kahn's algorithm,
// the ready set kept sorted). A tag naming a prompt Langfuse does not have, and prompts that include each
// other, are errors.
func Order(versions map[string][]*langfuse.Prompt, bobrNames map[string]string) ([]string, error) {
	byBobr := func(a, b string) int { return strings.Compare(bobrNames[a], bobrNames[b]) }
	names := slices.SortedFunc(maps.Keys(versions), byBobr)
	children := map[string][]string{} // prompt -> the prompts it includes, sorted by bobr name
	parents := map[string][]string{}
	for _, name := range names {
		for _, p := range versions[name] {
			deps, err := Dependencies(p)
			if err != nil {
				return nil, err
			}
			for _, d := range deps {
				if _, ok := versions[d.Name]; !ok {
					return nil, fmt.Errorf("Langfuse prompt %s v%d includes %s, which Langfuse does not have", name, p.Version, d.Name)
				}
				if !slices.Contains(children[name], d.Name) {
					children[name] = append(children[name], d.Name)
					parents[d.Name] = append(parents[d.Name], name)
				}
			}
		}
		slices.SortFunc(children[name], byBobr)
	}

	waiting := map[string]int{} // prompt -> its children not yet ordered
	var ready []string
	for _, name := range names {
		if waiting[name] = len(children[name]); waiting[name] == 0 {
			ready = append(ready, name)
		}
	}
	var out []string
	for len(ready) > 0 {
		name := ready[0]
		ready = ready[1:]
		out = append(out, name)
		for _, parent := range parents[name] {
			if waiting[parent]--; waiting[parent] == 0 {
				i, _ := slices.BinarySearchFunc(ready, parent, byBobr)
				ready = slices.Insert(ready, i, parent)
			}
		}
	}
	if len(out) == len(names) {
		return out, nil
	}

	// Every prompt left waits on a child that is left too: follow the first such child until one repeats.
	left := func(n string) bool { return waiting[n] > 0 }
	start := names[slices.IndexFunc(names, left)]
	path, seen := []string{start}, map[string]int{start: 0}
	for {
		last := path[len(path)-1]
		next := children[last][slices.IndexFunc(children[last], left)]
		if i, ok := seen[next]; ok {
			return nil, fmt.Errorf("Langfuse prompts include each other: %s", strings.Join(append(path[i:], next), " -> "))
		}
		seen[next] = len(path)
		path = append(path, next)
	}
}

// normalize stores a template with \n line endings, as bobr does.
func normalize(s string) string { return strings.ReplaceAll(s, "\r\n", "\n") }

// ToSpec converts one version. include writes the bobr include for a tag.
func ToSpec(p *langfuse.Prompt, include func(Dep) (string, error)) (core.PromptSpec, error) {
	text, messages, err := templates(p)
	if err != nil {
		return core.PromptSpec{}, err
	}
	replace := func(s string) (string, error) {
		s = normalize(s)
		deps, matches, err := tagsIn(p, s)
		if err != nil {
			return "", err
		}
		var b strings.Builder
		last := 0
		for i, m := range matches {
			repl, err := include(deps[i])
			if err != nil {
				return "", err
			}
			b.WriteString(s[last:m.Start])
			b.WriteString(repl)
			last = m.End
		}
		b.WriteString(s[last:])
		return b.String(), nil
	}

	spec := core.PromptSpec{Type: p.Type}
	if len(p.Tags) > 0 {
		spec.Tags = slices.Clone(p.Tags)
	}
	var cfg bytes.Buffer
	if raw := bytes.TrimSpace(p.Config); len(raw) > 0 {
		if err := json.Compact(&cfg, raw); err != nil {
			return core.PromptSpec{}, fmt.Errorf("Langfuse prompt %s v%d has a config that is not JSON: %v", p.Name, p.Version, err)
		}
	}
	if c := cfg.String(); c != "" && c != "null" && c != "{}" {
		spec.Config = json.RawMessage(c)
	}

	if p.Type == "text" {
		spec.Text, err = replace(text)
		return spec, err
	}
	for _, m := range messages {
		if m.Type == "placeholder" {
			spec.Messages = append(spec.Messages, core.PromptMessage{Placeholder: m.Name})
			continue
		}
		switch core.Role(m.Role) {
		case core.RoleSystem, core.RoleUser, core.RoleAssistant:
		default:
			return core.PromptSpec{}, fmt.Errorf("Langfuse prompt %s v%d has a message with role %q; bobr takes system, user and assistant", p.Name, p.Version, m.Role)
		}
		content, err := replace(m.Content)
		if err != nil {
			return core.PromptSpec{}, err
		}
		spec.Messages = append(spec.Messages, core.PromptMessage{Role: core.Role(m.Role), Content: content})
	}
	return spec, nil
}

// bobrLabel converts one Langfuse label as a bobr label: lowercased with spaces as -. ok is false when bobr
// does not accept the result; latest converts to latest, with ok false, since bobr never stores it.
func bobrLabel(label string) (string, bool) {
	l := bobrForm(label)
	return l, core.ValidPromptLabel(l)
}

// Labels returns a version's labels as bobr labels, and a warning for each one skipped. latest is skipped
// with no warning: in bobr it always names the newest version.
func Labels(p *langfuse.Prompt) (labels []string, warnings []string) {
	for _, label := range p.Labels {
		l, ok := bobrLabel(label)
		switch {
		case l == core.LatestLabel:
		case !ok:
			warnings = append(warnings, fmt.Sprintf("label %q of %s v%d skipped: bobr does not accept it as a label", label, p.Name, p.Version))
		case !slices.Contains(labels, l):
			labels = append(labels, l)
		}
	}
	return labels, warnings
}

// includeLabel converts the label of a tag of p as Labels converts one; latest stays latest.
func includeLabel(p *langfuse.Prompt, d Dep) (string, error) {
	l, ok := bobrLabel(d.Label)
	if !ok && l != core.LatestLabel {
		return "", fmt.Errorf("Langfuse prompt %s v%d includes %s with label %q, which bobr does not accept", p.Name, p.Version, d.Name, d.Label)
	}
	return l, nil
}

// Marker is "langfuse import <name> v<N>": how a version's reason starts, so a rerun finds it.
func Marker(langfuseName string, version int64) string {
	return clean("langfuse import " + langfuseName + " v" + strconv.FormatInt(version, 10))
}

// Reason builds a version's reason: the marker, then ": " and the commit message, then " (" reason ")".
// Control characters become spaces, and the whole is cut to 1000 bytes without splitting a character.
func Reason(langfuseName string, version int64, commit *string, reason string) string {
	s := Marker(langfuseName, version)
	if commit != nil && strings.TrimSpace(*commit) != "" {
		s += ": " + strings.TrimSpace(*commit)
	}
	return withReason(s, reason)
}

// withReason adds " (" reason ")" to s when reason is not empty, then cleans and cuts it.
func withReason(s, reason string) string {
	if reason = strings.TrimSpace(reason); reason != "" {
		s += " (" + reason + ")"
	}
	s = clean(s)
	if len(s) <= maxReason {
		return s
	}
	cut := maxReason
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut]
}

// clean makes s valid UTF-8 and turns each control character (below U+0020, and U+007F) into a space.
func clean(s string) string {
	return strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f {
			return ' '
		}
		return r
	}, strings.ToValidUTF8(s, "�"))
}
