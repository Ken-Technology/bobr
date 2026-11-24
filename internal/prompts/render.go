// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package prompts

import (
	"strconv"
	"strings"

	"github.com/Ken-Technology/bobr/internal/core"
)

// The text renderer of the template language. core.ScanTemplate defines the tokens; this file fills them.

// Missing returns the required variables of p that neither vars nor a default fills, in p's variable order.
// A key that holds "" counts as given. A required variable takes no default, so only vars fills one.
func Missing(p *core.ResolvedPrompt, vars map[string]string) []string {
	var out []string
	for _, v := range p.Variables {
		if _, ok := vars[v.Name]; !ok && v.IsRequired() {
			out = append(out, v.Name)
		}
	}
	return out
}

// FillTemplate fills one template of p: each variable token takes vars' value, else its default in p's list,
// else "". Values are inserted as they are and never scanned again.
func FillTemplate(p *core.ResolvedPrompt, s string, vars map[string]string) string {
	var b strings.Builder
	b.Grow(len(s))
	for _, tok := range core.ScanTemplate(s) {
		switch tok.Kind {
		case core.TokenVariable:
			if v, ok := vars[tok.Name]; ok {
				b.WriteString(v)
			} else {
				b.WriteString(defaultOf(p, tok.Name))
			}
		default: // plain text, and an include, which a served template never holds after expand
			b.WriteString(tok.Text)
		}
	}
	return b.String()
}

// defaultOf is the default of p's variable name; "" when p does not declare it or it has none.
func defaultOf(p *core.ResolvedPrompt, name string) string {
	for _, v := range p.Variables {
		if v.Name == name {
			return v.Default
		}
	}
	return ""
}

// missingError is the refusal for missing variables: "<name> v<N> needs variable <a>" or "... needs
// variables <a>, <b>"; a draft (version 0) is "<name> (draft)".
func missingError(p *core.ResolvedPrompt, missing []string) error {
	if len(missing) == 1 {
		return core.Errorf(core.ErrInvalid, "%s needs variable %s", who(p), missing[0])
	}
	return core.Errorf(core.ErrInvalid, "%s needs variables %s", who(p), strings.Join(missing, ", "))
}

// who names a prompt version in a refusal: "support/reply-system v3", or "support/reply-system (draft)".
func who(p *core.ResolvedPrompt) string {
	if p.Version == 0 {
		return p.Name + " (draft)"
	}
	return p.Name + " v" + strconv.FormatInt(p.Version, 10)
}
