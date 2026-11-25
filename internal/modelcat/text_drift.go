// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package modelcat

import (
	"encoding/json"
	"fmt"

	"github.com/Ken-Technology/bobr/internal/core"
)

func init() {
	addText("price.drift", renderDrift)
}

// renderDrift is the price.drift text, from its data:
//
//	fake-a billed swift-3 at 2.00 times its listed price over 7 days: $0.0018 reported against $0.0009 at bobr's price, over 10 calls.
//	Check fake-a's price page, then swift-3's price: bobr price history swift-3
func renderDrift(n core.Notice) string {
	var d driftData
	if err := json.Unmarshal(n.Data, &d); err != nil || d.Vendor == "" || d.Model == "" {
		return n.Type + ": " + n.Subject
	}
	return fmt.Sprintf("%s billed %s at %.2f times its listed price over %s: %s reported against %s at bobr's price, over %s.\n"+
		"Check %s's price page, then %s's price: bobr price history %s",
		d.Vendor, d.Model, d.Ratio, pluralCount(int64(d.Days), "day"), formatUSD(d.ReportedUSD), formatUSD(d.ListUSD),
		pluralCount(d.Calls, "call"), d.Vendor, d.Model, d.Model)
}
