// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package prompts

import (
	"fmt"
	"slices"
	"strings"

	"github.com/Ken-Technology/bobr/internal/core"
)

// Includes: "{{> name}}", "{{> name@label}}" and "{{> name@vN}}" put another prompt's text in place of the token.
// The snapshot expands them when it is built, so a served template never holds one, and the guard checks them when
// a version is written: the target exists, no cycle, and the limits below.
const (
	maxIncludeDepth  = 5       // levels of nested includes
	maxIncludes      = 50      // includes expanded in one template, every use counted
	maxExpandedBytes = 1 << 20 // bytes of the expanded template
)

// includeRefs returns the prompts spec's template includes (the text, and every message's content), first use
// first, each once.
func includeRefs(spec core.PromptSpec) []core.PromptRef {
	var out []core.PromptRef
	for _, tok := range includeTokens(spec) {
		out = append(out, refOf(tok))
	}
	return out
}

// includeTokens returns the include tokens of spec's template, first use first, the first of equal refs only. A
// set keeps it linear: a template may hold thousands of distinct includes before the limits refuse it.
func includeTokens(spec core.PromptSpec) []core.TemplateToken {
	var out []core.TemplateToken
	seen := map[core.PromptRef]bool{}
	for _, t := range templatesOf(spec) {
		for _, tok := range core.ScanTemplate(t) {
			if ref := refOf(tok); tok.Kind == core.TokenInclude && !seen[ref] {
				seen[ref] = true
				out = append(out, tok)
			}
		}
	}
	return out
}

// templatesOf is spec's text, then every message's content. A placeholder's content is empty.
func templatesOf(spec core.PromptSpec) []string {
	out := []string{spec.Text}
	for _, m := range spec.Messages {
		out = append(out, m.Content)
	}
	return out
}

func refOf(tok core.TemplateToken) core.PromptRef {
	return core.PromptRef{Name: tok.Name, Label: tok.Label, Version: tok.Version}
}

// expand returns spec's template with every include replaced by the included prompt's own expanded text,
// recursively: the text of a text prompt, a copy of the messages of a chat prompt with each content expanded. It
// returns every version that went in, first use first, each once; nil when none did. A target that does not
// exist, a chat prompt as a target, a cycle, nesting deeper than 5, more than 50 includes or more than 1 MiB of
// expanded text is an error wrapping core.ErrInvalid. The walk always ends.
func expand(spec core.PromptSpec, lookup lookupFunc) (text string, messages []core.PromptMessage, includes []core.PromptVersionRef, err error) {
	w := &walker{lookup: lookup}
	text, messages, err = w.walk(spec)
	if err != nil {
		return "", nil, nil, err
	}
	return text, messages, w.includes, nil
}

// walker is one expansion: its limits are for the whole tree.
type walker struct {
	lookup   lookupFunc
	count    int                     // includes expanded so far
	size     int                     // bytes of expanded text so far
	includes []core.PromptVersionRef // every version that went in, in order of first use, each once
	specs    []core.PromptSpec       // the spec of each of includes, in the same order
}

// walk expands spec's text and the content of each of its messages, each from depth 0, sharing the limits.
func (w *walker) walk(spec core.PromptSpec) (string, []core.PromptMessage, error) {
	text, err := w.expandText(spec.Text, 0, nil)
	if err != nil {
		return "", nil, err
	}
	messages := slices.Clone(spec.Messages)
	for i := range messages {
		if messages[i].Content, err = w.expandText(messages[i].Content, 0, nil); err != nil {
			return "", nil, err
		}
	}
	return text, messages, nil
}

// expandText copies the text and variable tokens of s as written and replaces each include with its target's
// expanded text. depth is how deep s sits; path holds the versions being expanded around s, outermost first.
func (w *walker) expandText(s string, depth int, path []core.PromptVersionRef) (string, error) {
	var b strings.Builder
	for _, tok := range core.ScanTemplate(s) {
		if tok.Kind != core.TokenInclude {
			if w.size += len(tok.Text); w.size > maxExpandedBytes {
				return "", core.Errorf(core.ErrInvalid, "the expanded template is larger than 1 MiB")
			}
			b.WriteString(tok.Text)
			continue
		}
		if depth+1 > maxIncludeDepth {
			return "", core.Errorf(core.ErrInvalid, "includes nest deeper than %d levels: %s", maxIncludeDepth, pathNames(path, tok.Name))
		}
		if w.count+1 > maxIncludes {
			return "", core.Errorf(core.ErrInvalid, "the template has more than %d includes", maxIncludes)
		}
		w.count++
		spec, version, err := w.lookup(refOf(tok))
		if err != nil {
			return "", core.Errorf(core.ErrInvalid, "include %s: %s", tok.Text, err.Error())
		}
		if spec.Type == "chat" {
			return "", core.Errorf(core.ErrInvalid, "include %s: %s is a chat prompt; only a text prompt can be included", tok.Text, tok.Name)
		}
		at := core.PromptVersionRef{Name: tok.Name, Version: version}
		if slices.Contains(path, at) {
			return "", core.Errorf(core.ErrInvalid, "include %s makes a cycle: %s", tok.Text, pathNames(path, tok.Name))
		}
		if !slices.Contains(w.includes, at) {
			w.includes = append(w.includes, at)
			w.specs = append(w.specs, spec)
		}
		inner, err := w.expandText(spec.Text, depth+1, append(slices.Clone(path), at))
		if err != nil {
			return "", err
		}
		b.WriteString(inner)
	}
	return b.String(), nil
}

// pathNames is "a -> b -> c": the names on path, then last.
func pathNames(path []core.PromptVersionRef, last string) string {
	names := make([]string, 0, len(path)+1)
	for _, p := range path {
		names = append(names, p.Name)
	}
	return strings.Join(append(names, last), " -> ")
}

// variablesOf returns the variables of spec's whole expanded template, never nil. Each prompt in the tree (spec,
// then every included version, first use first) contributes its own variables (ownVariables). The first
// contribution of a name is kept, in that order; a declared one replaces a kept one that was inferred. Two declared
// ones whose defaults differ are an error wrapping core.ErrInvalid, as is any error of expand.
func variablesOf(spec core.PromptSpec, lookup lookupFunc) ([]core.PromptVariable, error) {
	return mergedVariables("this prompt", spec, lookup)
}

// mergedVariables is variablesOf, with root naming spec in a refusal.
func mergedVariables(root string, spec core.PromptSpec, lookup lookupFunc) ([]core.PromptVariable, error) {
	_, _, _, vars, err := expandWithVariables(root, spec, lookup)
	return vars, err
}

// expandWithVariables is expand and mergedVariables in one walk: the snapshot resolves each version it holds with
// it, so a version's tree is walked once per reload.
func expandWithVariables(root string, spec core.PromptSpec, lookup lookupFunc) (text string, messages []core.PromptMessage,
	includes []core.PromptVersionRef, vars []core.PromptVariable, err error) {
	w := &walker{lookup: lookup}
	if text, messages, err = w.walk(spec); err != nil {
		return "", nil, nil, nil, err
	}
	if vars, err = w.variables(root, spec); err != nil {
		return "", nil, nil, nil, err
	}
	return text, messages, w.includes, vars, nil
}

// variables merges the variables of the tree w walked from spec, root naming spec in a refusal.
func (w *walker) variables(root string, spec core.PromptSpec) ([]core.PromptVariable, error) {
	type kept struct {
		v        core.PromptVariable
		declared bool
		from     string
	}
	var vars []kept
	at := map[string]int{}
	add := func(from string, s core.PromptSpec) error {
		declared := len(s.Variables) > 0
		for _, v := range ownVariables(s) {
			i, ok := at[v.Name]
			switch {
			case !ok:
				at[v.Name] = len(vars)
				vars = append(vars, kept{v, declared, from})
			case !vars[i].declared && declared:
				vars[i] = kept{v, declared, from}
			case vars[i].declared && declared && vars[i].v.Default != v.Default:
				return core.Errorf(core.ErrInvalid, "variable %s has default %q in %s and %q in %s",
					v.Name, vars[i].v.Default, vars[i].from, v.Default, from)
			}
		}
		return nil
	}
	if err := add(root, spec); err != nil {
		return nil, err
	}
	for i, inc := range w.includes {
		if err := add(versionName(inc.Name, inc.Version), w.specs[i]); err != nil {
			return nil, err
		}
	}
	out := make([]core.PromptVariable, 0, len(vars))
	for _, k := range vars {
		out = append(out, k.v)
	}
	return out, nil
}

// versionName names one version of a prompt in a message: "name vN", or name alone for version 0 (a draft).
func versionName(name string, version int64) string {
	if version == 0 {
		return name
	}
	return fmt.Sprintf("%s v%d", name, version)
}

// checkIncludes decides whether spec, written as a version of prompt name, may be stored against st, the state
// after the batch: every include names a prompt, label or version st holds; no include closes a cycle in the graph
// of prompt names, whose edges come from every version st holds of each prompt and from spec for name; and spec
// expands within the limits with variables that merge. A refusal wraps core.ErrInvalid.
//
// The cycle check goes by names, not versions, because a label can move later: a version that makes no loop today
// would make one after a move, and a move is checked far less than a write.
func checkIncludes(st *state, name string, spec core.PromptSpec) error {
	tokens := includeTokens(spec)
	switch {
	case len(tokens) == 0:
		return nil
	case len(tokens) > maxIncludes: // before any lookup: each distinct include is at least one expanded
		return core.Errorf(core.ErrInvalid, "the template has more than %d includes", maxIncludes)
	}
	for _, tok := range tokens {
		if _, _, err := st.lookup(refOf(tok)); err != nil {
			return core.Errorf(core.ErrInvalid, "include %s: %s", tok.Text, err.Error())
		}
	}

	edges := nameEdges(st)
	for _, r := range includeRefs(spec) {
		if !slices.Contains(edges[name], r.Name) {
			edges[name] = append(edges[name], r.Name)
		}
	}
	for _, tok := range tokens {
		if path := namePath(edges, tok.Name, name, map[string]bool{}); path != nil {
			return core.Errorf(core.ErrInvalid, "include %s makes a cycle: %s", tok.Text, strings.Join(append([]string{name}, path...), " -> "))
		}
	}

	_, err := mergedVariables(name, spec, st.lookup) // expands spec too
	return err
}

// nameEdges is the graph of prompt names: an edge from each prompt st holds to each prompt that a version st holds
// of it includes, in order of first use.
func nameEdges(st *state) map[string][]string {
	edges := map[string][]string{}
	for _, name := range sortedKeys(st.prompts) {
		p := st.prompts[name]
		for _, v := range sortedKeys(p.specs) {
			for _, r := range includeRefs(p.specs[v]) {
				if !slices.Contains(edges[name], r.Name) {
					edges[name] = append(edges[name], r.Name)
				}
			}
		}
	}
	return edges
}

// checkIncluders decides whether a batch that writes or relabels the prompts in changed leaves every version that
// st, the state after the batch, holds of them and of the prompts that include them able to expand: a new version,
// a moved label or a version a label newly names changes what an include of that prompt expands to, and
// checkIncludes sees only the version written. Each held version of a prompt in changed, and each held version
// whose includes reach one by name, is resolved as the snapshot resolves it; the first that fails is refused,
// wrapping core.ErrInvalid.
func checkIncluders(st *state, changed []string) error {
	edges := nameEdges(st)
	into := map[string][]string{} // the edges reversed
	for _, from := range sortedKeys(edges) {
		for _, to := range edges[from] {
			into[to] = append(into[to], from)
		}
	}
	reach := map[string]bool{} // the names with a path to one in changed, those included
	queue := slices.Clone(changed)
	for len(queue) > 0 {
		n := queue[0]
		queue = queue[1:]
		if reach[n] {
			continue
		}
		reach[n] = true
		queue = append(queue, into[n]...)
	}
	for _, name := range sortedKeys(st.prompts) {
		p := st.prompts[name]
		for _, v := range sortedKeys(p.specs) {
			spec := p.specs[v]
			if !slices.Contains(changed, name) && !slices.ContainsFunc(includeRefs(spec), func(r core.PromptRef) bool { return reach[r.Name] }) {
				continue
			}
			if _, err := st.resolve(name, v, spec); err != nil {
				return core.Errorf(core.ErrInvalid, "prompt %s would no longer expand: %s", versionName(name, v), err.Error())
			}
		}
	}
	return nil
}

// namePath returns a path of names from from to to along edges, both ends included; nil when there is none.
func namePath(edges map[string][]string, from, to string, seen map[string]bool) []string {
	if from == to {
		return []string{to}
	}
	if seen[from] {
		return nil
	}
	seen[from] = true
	for _, next := range edges[from] {
		if rest := namePath(edges, next, to, seen); rest != nil {
			return append([]string{from}, rest...)
		}
	}
	return nil
}
