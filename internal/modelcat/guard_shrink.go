// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package modelcat

import (
	"fmt"
	"strings"
)

func init() {
	registerGuard(10, "shrink", guardShrink)
}

// shrinkRatio is the share of its last good run's models or offers a batch must keep.
const shrinkRatio = 0.8

// guardShrink trips on an empty batch, and on a batch with fewer than shrinkRatio of the models or the offers of
// the source's last good run.
func guardShrink(in guardInput) []guardProblem {
	if len(in.Batch.Models) == 0 && len(in.Batch.Offers) == 0 {
		return []guardProblem{{Subject: "size", Text: "the batch is empty: it has no models and no offers"}}
	}
	if in.LastOK.ID == 0 {
		return nil
	}
	var parts []string
	for _, c := range []struct {
		key string
		now int
	}{{"models", len(in.Batch.Models)}, {"offers", len(in.Batch.Offers)}} {
		if last := in.LastOK.Counts[c.key]; last > 0 && float64(c.now) < shrinkRatio*float64(last) {
			parts = append(parts, fmt.Sprintf("from %d to %d %s", last, c.now, c.key))
		}
	}
	if len(parts) == 0 {
		return nil
	}
	return []guardProblem{{Subject: "size", Text: fmt.Sprintf("the source shrank %s, below %s%% of its last good run %d",
		strings.Join(parts, " and "), guardNum(shrinkRatio*100), in.LastOK.ID)}}
}
