// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package modelcat

import (
	"encoding/json"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
)

func TestDriftText(t *testing.T) {
	render := func(d driftData) string {
		t.Helper()
		data, err := json.Marshal(d)
		if err != nil {
			t.Fatal(err)
		}
		return texts["price.drift"](core.Notice{Type: "price.drift", Subject: "model:" + d.Model, Data: data})
	}
	d := driftData{Vendor: "fake-a", Model: "swift-3", ModelVersion: 2, Days: 7, Calls: 10, ReportedUSD: 0.001776,
		ListUSD: 0.000888, Ratio: 2}
	want := "fake-a billed swift-3 at 2.00 times its listed price over 7 days: $0.0018 reported against $0.0009 at bobr's price, over 10 calls.\n" +
		"Check fake-a's price page, then swift-3's price: bobr price history swift-3"
	if got := render(d); got != want {
		t.Errorf("text:\n got %q\nwant %q", got, want)
	}

	d.Calls, d.ReportedUSD, d.ListUSD, d.Ratio = 1, 0.00007548, 0.0000888, 0.85
	want = "fake-a billed swift-3 at 0.85 times its listed price over 7 days: $0.0001 reported against $0.0001 at bobr's price, over 1 call.\n" +
		"Check fake-a's price page, then swift-3's price: bobr price history swift-3"
	if got := render(d); got != want {
		t.Errorf("one call:\n got %q\nwant %q", got, want)
	}

	if got := texts["price.drift"](core.Notice{Type: "price.drift", Subject: "model:swift-3", Data: json.RawMessage(`[]`)}); got != "price.drift: model:swift-3" {
		t.Errorf("data that does not decode: %q", got)
	}
}
