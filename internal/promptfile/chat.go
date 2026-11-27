// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package promptfile

import (
	"errors"
	"fmt"
	"strings"

	"github.com/Ken-Technology/bobr/internal/core"
)

// The body of a chat prompt file is sections. Each opens with a section line: a line that is exactly
// "## system", "## user" or "## assistant", or "## placeholder: <name>". Any other line is content.
// One blank line between sections is a separator, not content, so a file reads back as the prompt it
// was written from.

const placeholderLine = "## placeholder: "

var errTextFirst = errors.New("a chat prompt file starts with a section line: ## system, ## user, ## assistant or ## placeholder: <name>")

var sectionRoles = map[string]core.Role{
	"## system": core.RoleSystem, "## user": core.RoleUser, "## assistant": core.RoleAssistant,
}

// sectionLine reads one line: whether it is a section line, and its role or placeholder name. A line that
// starts "## placeholder: " is always one; its name may still be bad.
func sectionLine(line string) (role core.Role, placeholder string, ok bool) {
	if r, ok := sectionRoles[line]; ok {
		return r, "", true
	}
	if name, ok := strings.CutPrefix(line, placeholderLine); ok {
		return "", name, true
	}
	return "", "", false
}

func badPlaceholder(name string) string {
	return name + " is not a placeholder name: letters, digits and _"
}

// section is one section line (a role, or else a placeholder name) and where its raw text starts and ends in
// the body.
type section struct {
	role        core.Role
	placeholder string
	start, end  int
}

// parseChat reads the body of a chat prompt file into messages. \r\n line ends read as \n. first is the file's
// line number of the body's first line, so an error names the line of the file.
func parseChat(body string, first int) ([]core.PromptMessage, error) {
	body = strings.ReplaceAll(body, "\r\n", "\n")
	var sections []section
	for pos, n := 0, first; pos < len(body); n++ {
		line, next := body[pos:], len(body)
		if i := strings.IndexByte(line, '\n'); i >= 0 {
			line, next = line[:i], pos+i+1
		}
		if role, name, ok := sectionLine(line); ok {
			if role == "" && !core.ValidVariableName(name) {
				return nil, fmt.Errorf("line %d: %s", n, badPlaceholder(name))
			}
			if len(sections) == 0 && strings.Trim(body[:pos], " \t\n") != "" {
				return nil, errTextFirst
			}
			if len(sections) > 0 {
				sections[len(sections)-1].end = pos
			}
			sections = append(sections, section{role: role, placeholder: name, start: next})
		}
		pos = next
	}
	if len(sections) == 0 {
		if strings.Trim(body, " \t\n") != "" {
			return nil, errTextFirst
		}
		return nil, errors.New("a chat prompt file needs at least one section")
	}
	sections[len(sections)-1].end = len(body)

	msgs := make([]core.PromptMessage, 0, len(sections))
	for i, s := range sections {
		content := body[s.start:s.end]
		if i < len(sections)-1 && strings.HasSuffix(content, "\n\n") {
			content = content[:len(content)-2]
		} else {
			content = strings.TrimSuffix(content, "\n")
		}
		if s.role == "" {
			if content != "" {
				return nil, fmt.Errorf("placeholder %s holds text; a placeholder section is empty", s.placeholder)
			}
			msgs = append(msgs, core.PromptMessage{Placeholder: s.placeholder})
			continue
		}
		msgs = append(msgs, core.PromptMessage{Role: s.role, Content: content})
	}
	return msgs, nil
}

// writeChat writes messages as the body of a chat prompt file, so that parseChat gives them back. Each
// section is its section line, then its content; one blank line separates sections, and the body ends
// with a line end unless its last section is empty. It refuses a message it cannot write that way: a role
// other than system, user or assistant, content holding a line that reads as a section line, or content
// holding a carriage return. It also refuses what the server never stores: no messages, a bad placeholder
// name, and a placeholder with a role or content. Errors name the message by its position from 1.
func writeChat(messages []core.PromptMessage) (string, error) {
	if len(messages) == 0 {
		return "", errors.New("a chat prompt needs at least one message")
	}
	var b strings.Builder
	for i, m := range messages {
		n := i + 1
		switch {
		case m.Placeholder != "":
			if m.Role != "" || m.Content != "" {
				return "", fmt.Errorf("message %d: a placeholder has no role or content", n)
			}
			if !core.ValidVariableName(m.Placeholder) {
				return "", fmt.Errorf("message %d: %s", n, badPlaceholder(m.Placeholder))
			}
			b.WriteString(placeholderLine + m.Placeholder + "\n")
		case m.Role == core.RoleSystem || m.Role == core.RoleUser || m.Role == core.RoleAssistant:
			if strings.Contains(m.Content, "\r") {
				return "", fmt.Errorf("message %d holds a carriage return, which a prompt file does not keep", n)
			}
			for line := range strings.SplitSeq(m.Content, "\n") {
				if _, _, ok := sectionLine(line); ok {
					return "", fmt.Errorf("message %d holds the line %q, which a prompt file reads as a section line", n, line)
				}
			}
			b.WriteString("## " + string(m.Role) + "\n" + m.Content)
		default:
			return "", fmt.Errorf("message %d: role %s cannot be written as a section", n, m.Role)
		}
		last := i == len(messages)-1
		switch {
		case m.Content != "" && !last:
			b.WriteString("\n\n")
		case m.Content != "" || !last:
			b.WriteString("\n")
		}
	}
	return b.String(), nil
}
