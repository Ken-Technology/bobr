// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package prompts

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/Ken-Technology/bobr/internal/core"
)

// The built-in promotion checks. The guard runs them on a protected-label move by a caller below admin that is not
// a revert, and CheckMove runs them for the label and check routes. Each reads versions through MoveInput.Read,
// makes no model call, and gives a result that counts (Advisory false).

// DefaultChecks are the checks on a protected-label move, in the order they run and are listed.
func DefaultChecks() []Check { return []Check{renderCheck, variablesCheck, includesCheck} }

// renderCheck (render) renders every example of the new version, in order, as a call fills it: Missing, then
// FillTemplate. The first example with a missing variable or an empty result fails the check.
func renderCheck(ctx context.Context, in MoveInput) core.CheckResult {
	const name = "render"
	spec, rp, err := readFor(ctx, in, in.To)
	if err != nil {
		return failed(name, "cannot read v%d: %s", in.To, err.Error())
	}
	for _, ex := range spec.Examples {
		if missing := Missing(rp, ex.Variables); len(missing) > 0 {
			return failed(name, "example %s: v%d needs variable %s", ex.Name, in.To, strings.Join(missing, ", "))
		}
		if strings.TrimSpace(renderText(rp, ex.Variables)) == "" {
			return failed(name, "example %s renders empty", ex.Name)
		}
	}
	switch n := len(spec.Examples); n {
	case 0:
		return passed(name, "no examples")
	case 1:
		return passed(name, "1 example renders")
	default:
		return passed(name, "%d examples render", n)
	}
}

// renderText is p filled with vars: the text of a text prompt; of a chat prompt, the content of each message that
// is not a placeholder, joined with "\n".
func renderText(p *core.ResolvedPrompt, vars map[string]string) string {
	if p.Type != "chat" {
		return FillTemplate(p, p.Text, vars)
	}
	var parts []string
	for _, m := range p.Messages {
		if m.Placeholder == "" {
			parts = append(parts, FillTemplate(p, m.Content, vars))
		}
	}
	return strings.Join(parts, "\n")
}

// variablesCheck (variables) fails when the new version requires a variable the version behind the label does not
// declare: a caller that does not send it yet would be refused. A version declares every variable of its expanded
// template, and requires each that is required (Missing asks a caller for it whatever its default). A new label
// passes.
func variablesCheck(ctx context.Context, in MoveInput) core.CheckResult {
	const name = "variables"
	if in.From == 0 {
		return passed(name, "new label")
	}
	_, to, err := readFor(ctx, in, in.To)
	if err != nil {
		return failed(name, "cannot read v%d: %s", in.To, err.Error())
	}
	_, from, err := readFor(ctx, in, in.From)
	if err != nil {
		return failed(name, "cannot read v%d: %s", in.From, err.Error())
	}
	declared := map[string]bool{}
	for _, v := range from.Variables {
		declared[v.Name] = true
	}
	var missing []string
	for _, v := range to.Variables {
		if v.IsRequired() && !declared[v.Name] && !slices.Contains(missing, v.Name) {
			missing = append(missing, v.Name)
		}
	}
	if len(missing) == 0 {
		return passed(name, "v%d needs no variable v%d does not declare", in.To, in.From)
	}
	slices.Sort(missing)
	msgs := make([]string, len(missing))
	for i, v := range missing {
		msgs[i] = fmt.Sprintf("v%d needs variable %s, which v%d does not declare", in.To, v, in.From)
	}
	return failed(name, "%s", strings.Join(msgs, "; "))
}

// includesCheck (includes) fails when the new version does not expand: an include that breaks the include rules.
func includesCheck(ctx context.Context, in MoveInput) core.CheckResult {
	const name = "includes"
	_, rp, err := readFor(ctx, in, in.To)
	switch {
	case err != nil:
		return failed(name, "%s", err.Error())
	case len(rp.Includes) == 0:
		return passed(name, "no includes")
	}
	return passed(name, "includes resolve")
}

// readFor reads version of the moved prompt through in.Read. No reader, or a reader that answers no prompt, is an
// error, so a check never dereferences nil.
func readFor(ctx context.Context, in MoveInput, version int64) (core.PromptSpec, *core.ResolvedPrompt, error) {
	if in.Read == nil {
		return core.PromptSpec{}, nil, core.Errorf(core.ErrNotFound, "prompt %s has no reader", in.Name)
	}
	spec, rp, err := in.Read(ctx, in.Name, version)
	if err == nil && rp == nil {
		err = core.Errorf(core.ErrNotFound, "prompt %s has no version %d", in.Name, version)
	}
	return spec, rp, err
}

func passed(name, format string, args ...any) core.CheckResult {
	return core.CheckResult{Name: name, OK: true, Message: fmt.Sprintf(format, args...)}
}

func failed(name, format string, args ...any) core.CheckResult {
	return core.CheckResult{Name: name, OK: false, Message: fmt.Sprintf(format, args...)}
}
