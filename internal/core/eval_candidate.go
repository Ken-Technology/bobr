// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package core

import (
	"strconv"
	"strings"
	"unicode"
)

// ParseCandidate reads a candidate string: variant:<name>, stable, model:<model> with optional
// ,thinking=<level>, ,max_tokens=<n> and ,temperature=<t>, settings:<json or file>,
// file:<file>#<operation>, runner:<claude|codex|opencode>/<model>, recorded or
// recorded:<run id>/<candidate>. Any other string is an error wrapping ErrInvalid.
func ParseCandidate(s string) (Candidate, error) {
	raw := strings.TrimSpace(s)
	c := Candidate{Raw: raw}
	bad := func(what string) (Candidate, error) {
		return Candidate{}, Errorf(ErrInvalid, "candidate %q: %s; write variant:<name>, stable, "+
			"model:<model>[,thinking=<level>][,max_tokens=<n>][,temperature=<t>], settings:<json or file>, file:<file>#<operation>, "+
			"runner:<claude|codex|opencode>/<model>, recorded or recorded:<run id>/<candidate>", raw, what)
	}
	form, rest, _ := strings.Cut(raw, ":")
	switch {
	case raw == "":
		return bad("empty")
	case raw == CandidateStable:
		c.Kind = CandidateStable
	case raw == CandidateRecorded:
		c.Kind = CandidateRecorded
	case form == "variant":
		if !ValidName(rest) {
			return bad("bad variant name")
		}
		c.Kind, c.Variant = CandidateVariant, rest
	case form == "model":
		set, what := parseModelCandidate(rest)
		if what != "" {
			return bad(what)
		}
		c.Kind, c.Override = CandidateSettings, set
	case form == "settings":
		rest = strings.TrimSpace(rest)
		switch {
		case rest == "":
			return bad("no settings")
		case strings.HasPrefix(rest, "{"):
			var set Settings
			if err := decodeStrict([]byte(rest), &set); err != nil {
				return bad("settings JSON: " + err.Error())
			}
			if err := ValidateSettings(set); err != nil {
				return bad(err.Error())
			}
			c.Override = &set
		default:
			c.File = rest
		}
		c.Kind = CandidateSettings
	case form == "file":
		i := strings.LastIndexByte(rest, '#')
		if i < 0 {
			return bad("no #<operation>")
		}
		if rest[:i] == "" {
			return bad("no file")
		}
		if !ValidName(rest[i+1:]) {
			return bad("bad operation name")
		}
		c.Kind, c.File, c.Operation = CandidateFile, rest[:i], rest[i+1:]
	case form == "runner":
		name, model, _ := strings.Cut(rest, "/")
		switch {
		case name != "claude" && name != "codex" && name != "opencode":
			return bad("the runner must be claude, codex or opencode")
		case model == "":
			return bad("no runner model")
		case strings.HasPrefix(model, "-") || strings.IndexFunc(model, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) }) >= 0:
			// The model goes on a local CLI's command line: it must not read as a flag or split in two.
			return bad("a runner model must not start with - or hold a space or control character")
		case name == "opencode":
			if p, m, ok := strings.Cut(model, "/"); !ok || p == "" || m == "" {
				return bad("an opencode model is provider/model")
			}
		}
		c.Kind, c.Runner, c.Model = CandidateRunner, name, model
	case form == CandidateRecorded:
		run, cand, _ := strings.Cut(rest, "/")
		if !ValidID(run) {
			return bad("the run id is not a UUID")
		}
		if cand == "" {
			return bad("no recorded candidate")
		}
		c.Kind, c.RecordedRun, c.RecordedCandidate = CandidateRecordedRun, run, cand
	default:
		return bad("unknown form")
	}
	return c, nil
}

// parseModelCandidate reads <model>[,thinking=<level>][,max_tokens=<n>][,temperature=<t>]. It answers
// what is wrong, or "".
func parseModelCandidate(s string) (*Settings, string) {
	parts := strings.Split(s, ",")
	set := &Settings{Model: parts[0]}
	if !ValidName(set.Model) {
		return nil, "bad model name"
	}
	seen := map[string]bool{}
	for _, p := range parts[1:] {
		key, val, _ := strings.Cut(p, "=")
		if seen[key] {
			return nil, key + " is set twice"
		}
		seen[key] = true
		switch key {
		case "thinking":
			if !onLadder(ThinkingLevel(val)) {
				return nil, "thinking must be none, minimal, low, medium, high or max"
			}
			set.Thinking = ThinkingLevel(val)
		case "max_tokens":
			n, err := strconv.Atoi(val)
			if err != nil || n < 1 {
				return nil, "max_tokens must be a whole number of at least 1"
			}
			set.MaxTokens = n
		case "temperature":
			t, err := strconv.ParseFloat(val, 64)
			if err != nil || !(t >= 0 && t <= 2) {
				return nil, "temperature must be a number from 0 to 2"
			}
			set.Temperature = &t
		default:
			return nil, "unknown setting " + strconv.Quote(key) + ", want thinking, max_tokens or temperature"
		}
	}
	if err := ValidateSettings(*set); err != nil {
		return nil, err.Error()
	}
	return set, ""
}
