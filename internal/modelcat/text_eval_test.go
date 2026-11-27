// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package modelcat

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
)

// evalReportedNotice is a family.eval_reported notice with the data given.
func evalReportedNotice(t *testing.T, d evalReport) core.Notice {
	t.Helper()
	raw, err := json.Marshal(d)
	if err != nil {
		t.Fatal(err)
	}
	return core.Notice{Project: "demo", Type: "family.eval_reported", Subject: "family:swift", Data: raw}
}

func TestEvalReportedText(t *testing.T) {
	d := evalReport{MoveID: 7, Family: "swift", Operation: "support.reply", FromModel: "swift-2", ToModel: "swift-3", Run: "41",
		Result: evalDoneResult()}
	want := strings.Join([]string{
		"swift eval on support.reply ended: swift-2 against swift-3 (run 41).",
		"swift-2: score 0.82 (0.71 to 0.90), $0.0012 per call, p50 840 ms.",
		"swift-3: score 0.86 (0.76 to 0.93), $0.0018 per call, p50 910 ms.",
		"Spend: $0.0123. Gate: pass.",
		`This report does not move or revert swift. Undo the move: bobr family revert swift --reason "<why>"`,
	}, "\n")
	if got := texts["family.eval_reported"](evalReportedNotice(t, d)); got != want {
		t.Errorf("text:\n%s\nwant:\n%s", got, want)
	}

	// No gate answer, a candidate with no score, amounts of $1 and more, and a run that stopped.
	d.Result.Gate = ""
	d.Result.To.Score, d.Result.To.ScoreLow, d.Result.To.ScoreHigh = 0, 0, 0
	d.Result.From.CostPerCallUSD, d.Result.SpendUSD = 1.5, 12.5
	d.Result.Error = "the run reached its cap"
	want = strings.Join([]string{
		"swift eval on support.reply ended: swift-2 against swift-3 (run 41).",
		"swift-2: score 0.82 (0.71 to 0.90), $1.50 per call, p50 840 ms.",
		"swift-3: score unknown, $0.0018 per call, p50 910 ms.",
		"The run did not finish: the run reached its cap.",
		"Spend: $12.50.",
		`This report does not move or revert swift. Undo the move: bobr family revert swift --reason "<why>"`,
	}, "\n")
	if got := texts["family.eval_reported"](evalReportedNotice(t, d)); got != want {
		t.Errorf("text:\n%s\nwant:\n%s", got, want)
	}

	// A stop reason the evals workstream names by code is said in words; any other as it is.
	for reason, want := range map[string]string{
		core.StopDailyCap:  "The run did not finish: the project reached its daily eval spend cap.",
		core.StopBudget:    "The run did not finish: it reached its spend cap.",
		core.StopRequested: "The run did not finish: a person stopped it.",
		"the run failed":   "The run did not finish: the run failed.",
	} {
		d.Result.Error = reason
		if got := texts["family.eval_reported"](evalReportedNotice(t, d)); !strings.Contains(got, "\n"+want+"\n") {
			t.Errorf("stop reason %q: text\n%s\nwant a line %q", reason, got, want)
		}
	}

	// Data that is not a report.
	n := core.Notice{Type: "family.eval_reported", Subject: "family:swift", Data: json.RawMessage(`{}`)}
	if got := texts["family.eval_reported"](n); got != "family.eval_reported: family:swift" {
		t.Errorf("empty data: %q", got)
	}
}
