// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package eval

import (
	"context"
	"fmt"
	"regexp"
	"strings"

	"github.com/Ken-Technology/bobr/internal/core"
)

// The regex scorer: 1 when the output's text matches the suite entry's pattern, else 0.

func init() {
	RegisterScorer(core.ScorerRegex, func(x *Exec, spec core.ScorerSpec) (Scorer, error) {
		re, err := regexp.Compile(spec.Pattern)
		if err != nil {
			return nil, fmt.Errorf("scorer %s: the pattern does not compile: %v", spec.Name, err)
		}
		return regexScorer{spec: spec, re: re}, nil
	})
}

type regexScorer struct {
	spec core.ScorerSpec
	re   *regexp.Regexp
}

func (s regexScorer) Score(_ context.Context, _ *Exec, _ *Item, out *core.Response) (Scored, error) {
	value, reason := 0.0, "no match"
	if s.re.MatchString(outputText(out)) {
		value, reason = 1, "matches"
	}
	v := value
	return Scored{State: core.StateScored, Value: value, Scores: []core.Score{{
		Name: s.spec.Name, Source: core.ScoreSourceCode, State: core.StateScored, Value: &v, Reason: reason,
	}}}, nil
}

// outputText is the text a code scorer reads: the output's text parts joined with no separator, or,
// when there are none and the output has tool calls, the first tool call's Arguments. nil answers "".
func outputText(out *core.Response) string {
	if out == nil {
		return ""
	}
	var b strings.Builder
	texts := 0
	for _, p := range out.Content {
		if p.Type == core.PartText {
			b.WriteString(p.Text)
			texts++
		}
	}
	if texts == 0 && len(out.ToolCalls) > 0 {
		return string(out.ToolCalls[0].Arguments)
	}
	return b.String()
}
