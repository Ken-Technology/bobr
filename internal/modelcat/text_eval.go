// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package modelcat

import (
	"cmp"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/Ken-Technology/bobr/internal/core"
)

func init() {
	addText("family.eval_reported", evalRenderReported)
}

// evalRenderReported is the text of a family.eval_reported notice, from its data, an evalReport: names, numbers and
// the run id, never a case's text. Data that does not decode to a report on an operation of a family is
// "family.eval_reported: <subject>".
//
//	swift eval on support.reply ended: swift-2 against swift-3 (run 41).
//	swift-2: score 0.82 (0.71 to 0.90), $0.0012 per call, p50 840 ms.
//	swift-3: score 0.86 (0.76 to 0.93), $0.0018 per call, p50 910 ms.
//	Spend: $0.0123. Gate: pass.
//	This report does not move or revert swift. Undo the move: bobr family revert swift --reason "<why>"
func evalRenderReported(n core.Notice) string {
	var d evalReport
	if err := json.Unmarshal(n.Data, &d); err != nil || d.Family == "" || d.Operation == "" {
		return n.Type + ": " + n.Subject
	}
	r := d.Result
	from, to := cmp.Or(d.FromModel, r.From.Model), cmp.Or(d.ToModel, r.To.Model)
	lines := []string{
		fmt.Sprintf("%s eval on %s ended: %s against %s (run %s).", d.Family, d.Operation, from, to, cmp.Or(d.Run, r.ID)),
		evalSideLine(from, r.From),
		evalSideLine(to, r.To),
	}
	if r.Error != "" {
		lines = append(lines, "The run did not finish: "+strings.TrimSuffix(evalStopText(r.Error), ".")+".")
	}
	spend := "Spend: " + formatUSD(r.SpendUSD) + "."
	if r.Gate != "" {
		spend += " Gate: " + r.Gate + "."
	}
	lines = append(lines, spend, fmt.Sprintf(`This report does not move or revert %s. Undo the move: bobr family revert %s --reason "<why>"`,
		d.Family, d.Family))
	return strings.Join(lines, "\n")
}

// evalStops are the words for the stop reasons of an eval run; any other reason is shown as it is.
var evalStops = map[string]string{
	core.StopBudget:     "it reached its spend cap",
	core.StopDailyCap:   "the project reached its daily eval spend cap",
	core.StopPrecision:  "the scores were precise enough to stop early",
	core.StopRequested:  "a person stopped it",
	core.StopClientGone: "the client that ran it went away",
}

// evalStopText is a run's stop reason in words.
func evalStopText(reason string) string {
	return cmp.Or(evalStops[reason], reason)
}

// evalSideLine is one model's line of a report. A side whose score and interval are all 0 has no score: the
// evaluator leaves a side the run did not score at 0.
func evalSideLine(model string, side core.CompareSide) string {
	score := "score unknown"
	if side.Score != 0 || side.ScoreLow != 0 || side.ScoreHigh != 0 {
		score = fmt.Sprintf("score %.2f (%.2f to %.2f)", side.Score, side.ScoreLow, side.ScoreHigh)
	}
	return fmt.Sprintf("%s: %s, %s per call, p50 %d ms.", model, score, formatUSD(side.CostPerCallUSD), side.P50LatencyMS)
}
