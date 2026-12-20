// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
)

// A stream's usage keeps the modality counts the vendor sent, so audio and image input are priced at their own
// rates, as they are on a call that does not stream.
func TestMergeUsageKeepsModalityCounts(t *testing.T) {
	var u core.Usage
	mergeUsage(&u, core.Usage{InputTokens: 40, AudioInputTokens: 4, ImageInputTokens: 6})
	mergeUsage(&u, core.Usage{OutputTokens: 9, AudioOutputTokens: 2, ImageOutputTokens: 3})
	if u.InputTokens != 40 || u.OutputTokens != 9 || u.AudioInputTokens != 4 || u.ImageInputTokens != 6 ||
		u.AudioOutputTokens != 2 || u.ImageOutputTokens != 3 {
		t.Fatalf("merged usage = %+v", u)
	}
}

// A stream's fact speed is the last one a chunk's usage sent: a later standard replaces an earlier fast, and a later
// fast an earlier standard, while the other facts and the counts stay. A money rule.
func TestMergeUsageKeepsTheLastSpeed(t *testing.T) {
	for _, order := range [][2]string{{core.SpeedFast, core.SpeedStandard}, {core.SpeedStandard, core.SpeedFast}} {
		var u core.Usage
		mergeUsage(&u, core.Usage{InputTokens: 12, OutputTokens: 5, Facts: map[string]string{core.FactSpeed: order[0], "size": "s"}})
		mergeUsage(&u, core.Usage{InputTokens: 12, OutputTokens: 5, Facts: map[string]string{core.FactSpeed: order[1]}})
		if u.Facts[core.FactSpeed] != order[1] || u.Facts["size"] != "s" || u.InputTokens != 12 || u.OutputTokens != 5 {
			t.Errorf("%s then %s: merged usage = %+v", order[0], order[1], u)
		}
	}
}
