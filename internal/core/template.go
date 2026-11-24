// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package core

import "strconv"

// The template language of prompts. ScanTemplate is its one definition in Go: the renderer, includes, the checks
// and every SDK follow it, and sdk/testcases/prompts/render.json pins it.
//
//   - "{{ name }}" is a variable: one or more of A-Z, a-z, 0-9 and _, with optional spaces (U+0020 only) inside
//     the braces.
//   - "{{> prompt/name}}", "{{> prompt/name@label}}" and "{{> prompt/name@v3}}" include another prompt.
//   - Anything else, an unclosed "{{" included, is plain text. There is no logic and no escape syntax.

// TokenKind is the kind of one template token.
type TokenKind int

const (
	TokenText TokenKind = iota
	TokenVariable
	TokenInclude
)

// TemplateToken is one piece of a scanned template.
type TemplateToken struct {
	Kind    TokenKind
	Text    string // the token as written: "{{ name }}", "{{> support/tone@v2}}", or plain text
	Name    string // a variable's name, or the included prompt's name
	Label   string // an include's label after "@"; "" when none
	Version int64  // an include's version after "@v"; 0 when none
}

// ScanTemplate scans s once, left to right, into text, variable and include tokens. Joining every
// token's Text gives s back. Consecutive plain text is one token.
func ScanTemplate(s string) []TemplateToken {
	var out []TemplateToken
	text := 0 // where the pending plain text starts
	for i := 0; i < len(s); {
		if s[i] != '{' || i+1 >= len(s) || s[i+1] != '{' {
			i++
			continue
		}
		tok, end, ok := scanVariable(s, i)
		if !ok {
			tok, end, ok = scanInclude(s, i)
		}
		if !ok {
			i++ // this "{" is plain text
			continue
		}
		if text < i {
			out = append(out, TemplateToken{Kind: TokenText, Text: s[text:i]})
		}
		tok.Text = s[i:end]
		out = append(out, tok)
		i, text = end, end
	}
	if text < len(s) {
		out = append(out, TemplateToken{Kind: TokenText, Text: s[text:]})
	}
	return out
}

// scanVariable reads "{{", spaces, a name, spaces and "}}" at s[i:]. end is the index after "}}".
func scanVariable(s string, i int) (tok TemplateToken, end int, ok bool) {
	j := skipSpaces(s, i+2)
	start := j
	for j < len(s) && isVariableByte(s[j]) {
		j++
	}
	if j == start {
		return tok, 0, false
	}
	name := s[start:j]
	j = skipSpaces(s, j)
	if !hasClose(s, j) {
		return tok, 0, false
	}
	return TemplateToken{Kind: TokenVariable, Name: name}, j + 2, true
}

// scanInclude reads "{{", spaces, ">", spaces, a reference, spaces and "}}" at s[i:]. The reference is a prompt
// name, then optionally "@" and a label or "v" and a version.
func scanInclude(s string, i int) (tok TemplateToken, end int, ok bool) {
	j := skipSpaces(s, i+2)
	if j >= len(s) || s[j] != '>' {
		return tok, 0, false
	}
	j = skipSpaces(s, j+1)
	start := j
	for j < len(s) && isPromptNameByte(s[j]) {
		j++
	}
	tok = TemplateToken{Kind: TokenInclude, Name: s[start:j]}
	if !ValidPromptName(tok.Name) {
		return tok, 0, false
	}
	if j < len(s) && s[j] == '@' {
		j++
		start = j
		for j < len(s) && isLabelByte(s[j]) {
			j++
		}
		after := s[start:j]
		if v, isVersion := parseVersion(after); isVersion {
			tok.Version = v
		} else if ValidPromptLabel(after) || after == LatestLabel {
			tok.Label = after
		} else {
			return tok, 0, false
		}
	}
	j = skipSpaces(s, j)
	if !hasClose(s, j) {
		return tok, 0, false
	}
	return tok, j + 2, true
}

// parseVersion reads "v" and a whole number of 1 or more with no leading zero.
func parseVersion(s string) (int64, bool) {
	if len(s) < 2 || s[0] != 'v' || s[1] == '0' {
		return 0, false
	}
	for i := 1; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return 0, false
		}
	}
	v, err := strconv.ParseInt(s[1:], 10, 64)
	return v, err == nil && v >= 1
}

func skipSpaces(s string, j int) int {
	for j < len(s) && s[j] == ' ' {
		j++
	}
	return j
}

func hasClose(s string, j int) bool {
	return j+1 < len(s) && s[j] == '}' && s[j+1] == '}'
}

func isVariableByte(c byte) bool {
	return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '_'
}

func isPromptNameByte(c byte) bool {
	return c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '.' || c == '_' || c == '/' || c == '-'
}

func isLabelByte(c byte) bool {
	return c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '_' || c == '-'
}

// UsedVariables returns the names of the variables the template uses (the text of a text prompt, the
// content of every message of a chat prompt), in order of first use, each once.
func (s *PromptSpec) UsedVariables() []string {
	var names []string
	seen := map[string]bool{}
	add := func(template string) {
		for _, tok := range ScanTemplate(template) {
			if tok.Kind == TokenVariable && !seen[tok.Name] {
				seen[tok.Name] = true
				names = append(names, tok.Name)
			}
		}
	}
	add(s.Text)
	for _, m := range s.Messages {
		add(m.Content)
	}
	return names
}
