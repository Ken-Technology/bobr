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
