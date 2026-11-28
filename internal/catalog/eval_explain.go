// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package catalog

import (
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"unicode"

	"github.com/Ken-Technology/bobr/internal/core"
)

// bobr eval explain and bobr eval diff: why a case scored as it did, and each candidate against the
// baseline. A held-out case is explained, and held-out flips are listed, to people and admin keys only.

func init() {
	register(Command{
		Path:    []string{"eval", "explain"},
		Summary: "Explain one case of an eval run: each result's output, score and the reason of every scorer",
		Args: []Arg{
			{Name: "run", Kind: ArgString, Positional: true, Required: true, Help: "the run id, from bobr eval list"},
			{Name: "case", Kind: ArgString, Positional: true, Required: true, Help: "the case id, from bobr eval results or bobr eval diff"},
		},
		Build: func(v Values) (Request, error) {
			return Request{Method: "GET", Path: evalRunsPath(v.String("run"), "results", v.String("case"))}, nil
		},
		Print: printEvalExplain,
	})
	register(Command{
		Path:    []string{"eval", "diff"},
		Summary: "Compare each candidate of an eval run with its baseline: the paired diff, its interval and the cases that flip",
		Args:    []Arg{{Name: "run", Kind: ArgString, Positional: true, Required: true, Help: "the run id, from bobr eval list"}},
		Build: func(v Values) (Request, error) {
			return Request{Method: "GET", Path: evalRunsPath(v.String("run"), "diff")}, nil
		},
		Print: printEvalDiff,
	})
}

// printEvalExplain writes the case, then one block per result: candidate and repeat, status, score and
// decided_by, one line per score, then the output.
func printEvalExplain(w io.Writer, body []byte) error {
	var ex struct {
		Case    core.Case         `json:"case"`
		Results []core.EvalResult `json:"results"`
	}
	if err := json.Unmarshal(body, &ex); err != nil {
		return err
	}
	var b strings.Builder
	fmt.Fprintf(&b, "case %s (%s)\n\n", ex.Case.ID, dash(ex.Case.Split))
	for _, r := range ex.Results {
		status := r.Status
		if r.ErrorKind != "" {
			status += " (" + r.ErrorKind + ")"
		}
		fmt.Fprintf(&b, "%s repeat %d  status %s  score %s  decided_by %s\n", r.Candidate, r.Repeat, status, scoreText(r.Score), dash(r.DecidedBy))
		for _, s := range r.Scores {
			verdict := printable(oneLine(s.Choice))
			if verdict == "" {
				verdict = scoreText(s.Value)
			}
			fmt.Fprintf(&b, "  %s  %s  %s  %s\n", s.Name, s.State, verdict, dash(printable(oneLine(s.Reason))))
		}
		fmt.Fprintf(&b, "  output: %s\n\n", outputText(r.Output))
	}
	if len(ex.Results) > 0 {
		fmt.Fprintf(&b, "next: bobr eval diff %s\n", ex.Results[0].RunID)
	}
	_, err := io.WriteString(w, b.String())
	return err
}

// printEvalDiff writes one block per pair: the diff with its interval, the flips the answer lists, and how
// many held-out flips it hid; then the same on the code score, which the gate reads while a judge is below
// gate, when the suite has a code scorer.
func printEvalDiff(w io.Writer, body []byte) error {
	var ans struct {
		RunID     string            `json:"run_id"`
		Diffs     []core.PairedDiff `json:"diffs"`
		CodeDiffs []core.PairedDiff `json:"code_diffs"`
	}
	if err := json.Unmarshal(body, &ans); err != nil {
		return err
	}
	var b strings.Builder
	if len(ans.Diffs) == 0 {
		b.WriteString("no diff: the run has one candidate or no summary yet\n")
	}
	firstFlip := ""
	for _, d := range ans.Diffs {
		writeDiff(&b, d.Candidate+" vs "+d.Baseline, "  ", d, &firstFlip)
		for _, c := range ans.CodeDiffs {
			if c.Candidate == d.Candidate && c.Baseline == d.Baseline {
				writeDiff(&b, "  code score", "    ", c, &firstFlip)
			}
		}
		b.WriteString("\n")
	}
	if firstFlip != "" {
		fmt.Fprintf(&b, "next: bobr eval explain %s %s\n", ans.RunID, firstFlip)
	} else {
		fmt.Fprintf(&b, "next: bobr eval show %s\n", ans.RunID)
	}
	_, err := io.WriteString(w, b.String())
	return err
}

// writeDiff writes the label and d with its interval, then under it, indented, d's flips and how many held-out
// flips it hid. firstFlip keeps the first flip's case id.
func writeDiff(b *strings.Builder, label, indent string, d core.PairedDiff, firstFlip *string) {
	diff := scoreText(d.Diff)
	if d.Low != nil && d.High != nil {
		diff += fmt.Sprintf(" [%.3f, %.3f]", *d.Low, *d.High)
	}
	fmt.Fprintf(b, "%s: diff %s on %s\n", label, diff, plural(d.N, "case"))
	heldListed := 0
	for _, f := range d.Flips {
		fmt.Fprintf(b, "%s%s (%s): %s passes\n", indent, f.CaseID, f.Split, f.Passes)
		if f.Split == core.SplitHoldout {
			heldListed++
		}
		if *firstFlip == "" {
			*firstFlip = f.CaseID
		}
	}
	if hidden := d.HoldoutFlips - heldListed; hidden > 0 {
		fmt.Fprintf(b, "%s%s not shown\n", indent, plural(hidden, "held-out flip"))
	}
}

// plural writes n and the word, with an s unless n is 1.
func plural(n int, word string) string {
	if n == 1 {
		return "1 " + word
	}
	return fmt.Sprintf("%d %ss", n, word)
}

// outputText is an output's text parts, its later lines indented under the first; "none stored" for an
// output never stored (a sensitive operation) or expired.
func outputText(out *core.Response) string {
	if out == nil {
		return "none stored"
	}
	var parts []string
	for _, p := range out.Content {
		if p.Text != "" {
			parts = append(parts, printable(p.Text))
		}
	}
	if len(parts) == 0 {
		return "no text"
	}
	return strings.ReplaceAll(strings.Join(parts, "\n"), "\n", "\n    ")
}

// printable is model or judge text with its control and format characters (escape codes, carriage returns,
// bidi overrides, line separators) replaced by U+FFFD, so printing it cannot drive the terminal. It keeps \n.
func printable(s string) string {
	return strings.Map(func(r rune) rune {
		if r != '\n' && (unicode.IsControl(r) || unicode.In(r, unicode.Cf, unicode.Zl, unicode.Zp)) {
			return unicode.ReplacementChar
		}
		return r
	}, s)
}
