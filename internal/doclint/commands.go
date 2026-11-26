// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package doclint

import (
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"strings"
)

// command is one command of `bobr schema`, as the lint checks a command line against it.
type command struct {
	words      []string
	local      bool            // a local command: flags from its usage line, positional words not counted
	positional int             // a catalog command's positional arguments
	flags      map[string]bool // flag name -> it takes a value
}

// commands are the commands of `bobr schema`.
type commands []command

// parseSchema reads the JSON of `bobr schema`.
func parseSchema(schema []byte) (commands, error) {
	var doc struct {
		Commands []struct {
			Words []string `json:"words"`
			Usage string   `json:"usage"`
			Args  []struct {
				Name       string `json:"name"`
				Kind       string `json:"kind"`
				Positional bool   `json:"positional"`
			} `json:"args"`
		} `json:"commands"`
	}
	if err := json.Unmarshal(schema, &doc); err != nil {
		return nil, fmt.Errorf("the schema is not the JSON of bobr schema: %w", err)
	}
	if len(doc.Commands) == 0 {
		return nil, fmt.Errorf("the schema lists no command")
	}
	var out commands
	for _, c := range doc.Commands {
		cmd := command{words: c.Words, flags: map[string]bool{}}
		if c.Usage != "" {
			cmd.local = true
			cmd.flags = usageFlags(c.Usage)
		}
		for _, a := range c.Args {
			if a.Positional {
				cmd.positional++
				continue
			}
			cmd.flags[a.Name] = a.Kind != "bool"
		}
		out = append(out, cmd)
	}
	return out, nil
}

// usageFlags reads the flags of a local command's usage line. A flag takes a value when the next token,
// inside the same [...], is not a flag: "[--dir <path>]", "--project <name>"; "[--force]" takes none.
func usageFlags(usage string) map[string]bool {
	type token struct {
		text  string
		group int
	}
	var toks []token
	group, depth := 0, 0
	for _, t := range strings.Fields(usage) {
		if depth == 0 && strings.HasPrefix(t, "[") {
			group++
		}
		depth += strings.Count(t, "[")
		toks = append(toks, token{strings.Trim(t, "[]"), group})
		depth -= strings.Count(t, "]")
		if depth <= 0 && strings.HasSuffix(t, "]") {
			depth = 0
			group++
		}
	}
	flags := map[string]bool{}
	for i, t := range toks {
		if !strings.HasPrefix(t.text, "--") {
			continue
		}
		name := strings.TrimPrefix(t.text, "--")
		value := i+1 < len(toks) && toks[i+1].group == t.group && toks[i+1].text != "|" &&
			(!strings.HasPrefix(toks[i+1].text, "-") || toks[i+1].text == "-")
		flags[name] = value
	}
	return flags
}

// find returns the command whose words are the longest prefix of bare.
func (cs commands) find(bare []string) (command, bool) {
	var best command
	found := false
	for _, c := range cs {
		if len(c.words) == 0 || len(c.words) > len(bare) || !slices.Equal(c.words, bare[:len(c.words)]) {
			continue
		}
		if !found || len(c.words) > len(best.words) {
			best, found = c, true
		}
	}
	return best, found
}

// placeholder matches a word that stands for a value: <name>, <file|->.
var placeholder = regexp.MustCompile(`^<[A-Za-z0-9][^<>\s]*>`)

// isFlag reports whether a word is a flag: it starts with "-" and is more than "-". "-]" is the value "-"
// (standard input) closing a usage group, as in "[--key -]".
func isFlag(w string) bool { return len(w) > 1 && w[0] == '-' && w != "-]" }

// check checks one command line, the words after "bobr", and returns its problems.
func (cs commands) check(args []string) []string {
	var bare []string
	for _, w := range args {
		if isFlag(w) {
			break
		}
		bare = append(bare, w)
	}
	// "bobr", "bobr --help" and a generic "bobr <command> ..." name no command. Any other flag before the
	// command is not one bobr reads there: "bobr --json op show x" is an unknown command.
	if len(bare) == 0 {
		if len(args) == 0 || slices.Contains([]string{"-h", "-help", "--help"}, args[0]) {
			return nil
		}
		return []string{fmt.Sprintf("unknown command %q", "bobr "+args[0])}
	}
	if placeholder.MatchString(bare[0]) {
		return nil
	}
	cmd, ok := cs.find(bare)
	if !ok {
		if bare[0] == "help" {
			return nil
		}
		return []string{fmt.Sprintf("unknown command %q", "bobr "+strings.Join(bare[:min(2, len(bare))], " "))}
	}
	name := "bobr " + strings.Join(cmd.words, " ")
	var problems []string
	positional := 0
	rest := args[len(cmd.words):]
	for i := 0; i < len(rest); i++ {
		w := rest[i]
		if !isFlag(w) {
			positional++
			continue
		}
		flag, _, hasValue := strings.Cut(w, "=")
		key := strings.TrimLeft(flag, "-")
		if key == "help" || key == "h" {
			continue
		}
		takes, known := cmd.flags[key]
		if !known {
			problems = append(problems, fmt.Sprintf("unknown flag %s for %q", flag, name))
			// Whether it would take a value is unknown: a bare word after it is not counted as positional.
			if !hasValue && i+1 < len(rest) && !isFlag(rest[i+1]) {
				i++
			}
			continue
		}
		if takes && !hasValue {
			i++
		}
	}
	if !cmd.local && positional > cmd.positional {
		problems = append(problems, fmt.Sprintf("too many arguments for %q", name))
	}
	return problems
}

// bobrNames are the first words of a command line that run bobr.
var bobrNames = []string{"bobr", "bin/bobr", "./bin/bobr"}

// shellKeywords may come before a command in a segment: "if bobr status; then", "do bobr op show $op".
var shellKeywords = []string{"if", "then", "else", "elif", "do", "while", "until", "!", "time", "exec", "{"}

// assignment matches a NAME=value word before a command.
var assignment = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*=`)

// bobrLines returns the words after "bobr" of every bobr command in one shell line, those inside
// $(...) included, and the delimiter of a heredoc the line opens ("" for none).
func bobrLines(line string) (out [][]string, heredoc string) {
	segs, subs, heredoc := splitShell(line)
	for _, seg := range segs {
		for len(seg) > 0 && (assignment.MatchString(seg[0]) || slices.Contains(shellKeywords, seg[0])) {
			seg = seg[1:]
		}
		if len(seg) > 0 && slices.Contains(bobrNames, seg[0]) {
			out = append(out, seg[1:])
		}
	}
	for _, s := range subs {
		inner, _ := bobrLines(s)
		out = append(out, inner...)
	}
	return out, heredoc
}

// splitShell splits one shell line into segments of words, cut at |, ||, &&, ;, & and parentheses.
// Words lose their quotes and backslashes; $(...) and `...` stay inside their word, and their insides
// are returned in subs. A redirection and its target are dropped; heredoc is the delimiter of a <<.
// A # at the start of a word ends the line.
func splitShell(s string) (segs [][]string, subs []string, heredoc string) {
	var seg []string
	var cur strings.Builder
	inWord, skipNext, nextIsHeredoc := false, false, false
	endWord := func() {
		if !inWord {
			return
		}
		w := cur.String()
		cur.Reset()
		inWord = false
		switch {
		case nextIsHeredoc:
			heredoc, nextIsHeredoc, skipNext = w, false, false
		case skipNext:
			skipNext = false
		default:
			seg = append(seg, w)
		}
	}
	endSeg := func() {
		endWord()
		if len(seg) > 0 {
			segs = append(segs, seg)
		}
		seg = nil
	}
	for i := 0; i < len(s); {
		c := s[i]
		switch {
		case c == ' ' || c == '\t' || c == '\r' || c == '\n':
			endWord()
			i++
		case c == '#' && !inWord:
			i = len(s)
		case c == '\'':
			inWord = true
			j := strings.IndexByte(s[i+1:], '\'')
			if j < 0 {
				cur.WriteString(s[i+1:])
				i = len(s)
				break
			}
			cur.WriteString(s[i+1 : i+1+j])
			i += j + 2
		case c == '"':
			inWord = true
			i++
			for i < len(s) && s[i] != '"' {
				switch {
				case s[i] == '\\' && i+1 < len(s) && strings.IndexByte("$`\"\\", s[i+1]) >= 0:
					cur.WriteByte(s[i+1])
					i += 2
				case s[i] == '$' && i+1 < len(s) && s[i+1] == '(':
					end := closeParen(s, i+2)
					cur.WriteString(s[i:min(end+1, len(s))])
					subs = append(subs, s[i+2:end])
					i = end + 1
				default:
					cur.WriteByte(s[i])
					i++
				}
			}
			i++
		case c == '\\':
			inWord = true
			if i+1 < len(s) {
				cur.WriteByte(s[i+1])
			}
			i += 2
		case c == '$' && i+1 < len(s) && s[i+1] == '(':
			inWord = true
			end := closeParen(s, i+2)
			cur.WriteString(s[i:min(end+1, len(s))])
			subs = append(subs, s[i+2:end])
			i = end + 1
		case c == '`':
			inWord = true
			j := strings.IndexByte(s[i+1:], '`')
			if j < 0 {
				cur.WriteString(s[i:])
				i = len(s)
				break
			}
			cur.WriteString(s[i : i+j+2])
			subs = append(subs, s[i+1:i+1+j])
			i += j + 2
		case c == '<' && placeholder.MatchString(s[i:]):
			inWord = true
			m := placeholder.FindString(s[i:])
			cur.WriteString(m)
			i += len(m)
		case c == '<' || c == '>' || c == '&' && i+1 < len(s) && s[i+1] == '>':
			if inWord && strings.Trim(cur.String(), "0123456789") == "" {
				cur.Reset() // a file descriptor: 2>&1
				inWord = false
			}
			endWord()
			j := i
			for j < len(s) && strings.IndexByte("<>&|-", s[j]) >= 0 {
				j++
			}
			op := s[i:j]
			i = j
			switch {
			case strings.HasSuffix(op, "&") || op == ">&-" || op == "<&-":
				for i < len(s) && (s[i] >= '0' && s[i] <= '9' || s[i] == '-') {
					i++
				}
				if i == j {
					skipNext = true
				}
			case strings.HasPrefix(op, "<<") && !strings.HasPrefix(op, "<<<"):
				nextIsHeredoc = true
			default:
				skipNext = true
			}
		case c == '|' || c == '&' || c == ';' || c == '(' || c == ')':
			endSeg()
			i++
		default:
			inWord = true
			cur.WriteByte(c)
			i++
		}
	}
	endSeg()
	return segs, subs, heredoc
}

// closeParen returns the index of the ) that closes a ( whose inside starts at i, or len(s) when none does.
func closeParen(s string, i int) int {
	depth := 1
	for i < len(s) {
		switch s[i] {
		case '\'':
			if j := strings.IndexByte(s[i+1:], '\''); j >= 0 {
				i += j + 1
			}
		case '"':
			for i++; i < len(s) && s[i] != '"'; i++ {
				if s[i] == '\\' {
					i++
				}
			}
		case '(':
			depth++
		case ')':
			depth--
			if depth == 0 {
				return i
			}
		}
		i++
	}
	return len(s)
}
