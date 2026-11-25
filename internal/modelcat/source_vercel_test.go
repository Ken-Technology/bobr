// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package modelcat

import (
	"encoding/json"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
)

func TestVercelParse(t *testing.T) {
	b, err := vercelSource{}.Parse(demoFile(t, "vercel-sample.json"))
	if err != nil {
		t.Fatal(err)
	}
	if got, want := gatewayIDs(t, b, "vercel"), []string{"acme/swift-2", "acme/swift-3"}; !slices.Equal(got, want) {
		t.Fatalf("offers %q, want %q", got, want)
	}
	if len(b.Models) != 0 || !b.AttachOnly {
		t.Errorf("%d identities, attach only %v: want none and true", len(b.Models), b.AttachOnly)
	}
	_, skips, err := parseVercel(demoFile(t, "vercel-sample.json"))
	if want := map[string]int{"moving_alias": 1, "invalid": 1, "duplicate": 0}; err != nil || !reflect.DeepEqual(skips, want) {
		t.Errorf("skips %v %v, want %v", skips, err, want)
	}

	for _, c := range []struct{ entry, reason string }{
		{`null`, "invalid"},
		{`[]`, "invalid"},
		{`{"deprecated_at": 1798808400000}`, "invalid"},
		{`{"id": ["acme/x"]}`, "invalid"},
		{`{"id": ""}`, "invalid"},
		{`{"id": "acme/x y"}`, "invalid"},
		{`{"id": "acme/x", "deprecated_at": "soon"}`, "invalid"},
		{`{"id": "acme/x", "deprecated_at": 1798808400000.5}`, "invalid"},
		{`{"id": "acme/x", "deprecated_at": 1.7988084e12}`, "invalid"},
		{`{"id": "acme/x", "deprecated_at": null}`, ""},
		{`{"id": "acme/x", "pricing": []}`, "invalid"},
		{`{"id": "acme/x", "pricing": {"input": 0.000002}}`, "invalid"},
		{`{"id": "acme/x", "pricing": {"input": null, "output": null, "input_cache_read": null}}`, ""},
		{`{"id": "acme/x", "pricing": {"input_tiers": [{"cost": 1}], "regional": {"eu": 2}}}`, ""}, // keys this source does not read
		{`{"id": "acme/x", "released": "not a time", "type": 7, "context_window": "big"}`, ""},
		{`{"id": "~acme/x"}`, "moving_alias"},
		{`{"id": "acme/x-latest"}`, "moving_alias"},
	} {
		if got := gatewayReason(t, parseVercel, c.entry); got != c.reason {
			t.Errorf("%s: skipped as %q, want %q", c.entry, got, c.reason)
		}
	}
	// Two entries with one id: the first wins.
	b, skips, err = parseVercel([]byte(`{"data": [{"id": "acme/x", "deprecated_at": 1798808400000}, {"id": "acme/x"}]}`))
	if err != nil || len(b.Offers) != 1 || b.Offers[0].DeprecatedAt != "2027-01-01" || skips["duplicate"] != 1 {
		t.Errorf("a duplicate id: %+v %v %v", b.Offers, skips, err)
	}
	// object, when present, is "list".
	for _, top := range []string{`{"object": "model", "data": []}`, `{"object": 5, "data": []}`, `{"object": null, "data": []}`} {
		if _, _, err := parseVercel([]byte(top)); err == nil || err.Error() != `vercel: the list's object is not "list"` {
			t.Errorf("%s: %v", top, err)
		}
	}
	if _, _, err := parseVercel([]byte(`{"data": []}`)); err != nil {
		t.Errorf("a list with no object: %v", err)
	}
	// OpenRouter's list may say what it likes in object: only Vercel's has one.
	if _, _, err := parseOpenRouter([]byte(`{"object": 5, "data": []}`)); err != nil {
		t.Errorf("openrouter with an object: %v", err)
	}
}

func TestVercelDates(t *testing.T) {
	b, err := vercelSource{}.Parse(demoFile(t, "vercel-sample.json"))
	if err != nil {
		t.Fatal(err)
	}
	// 1798808400000 is 2027-01-01 13:00 UTC in milliseconds; read as seconds it would be about the year 58970.
	if o := llOffer(t, b, "vercel", "acme/swift-2"); o.DeprecatedAt != "2027-01-01" || o.RetiresAt != "" {
		t.Errorf("acme/swift-2 deprecated %q, retires %q: want 2027-01-01 and none", o.DeprecatedAt, o.RetiresAt)
	}
	if o := llOffer(t, b, "vercel", "acme/swift-3"); o.DeprecatedAt != "" {
		t.Errorf("acme/swift-3 deprecated %q, want none", o.DeprecatedAt)
	}
	// released (2026-06-01 on acme/swift-2) is an identity's date: no field of the batch holds it.
	all, err := json.Marshal(b)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(all), "2026-06-01") || strings.Contains(string(all), "1780272000") {
		t.Errorf("the batch holds the release date: %s", all)
	}

	for _, c := range []struct{ ms, want string }{
		{"1798761600000", "2027-01-01"},   // midnight UTC
		{"1798847999999", "2027-01-01"},   // the last millisecond of that UTC day
		{"1798848000000", "2027-01-02"},   // the next day
		{"0", "1970-01-01"},               // the epoch
		{"-1", "1969-12-31"},              // before it
		{"253402300799999", "9999-12-31"}, // the last day of year 9999
		{"253402300800000", ""},           // year 10000
		{"-62135596800001", ""},           // before year 1
		{"9223372036854775807", ""},
	} {
		b, _, err := parseVercel([]byte(`{"data": [{"id": "acme/x", "deprecated_at": ` + c.ms + `}]}`))
		if err != nil || len(b.Offers) != 1 || b.Offers[0].DeprecatedAt != c.want {
			t.Errorf("deprecated_at %s: %+v %v, want the entry kept with deprecated %q", c.ms, b.Offers, err, c.want)
		}
	}
}

func TestVercelCrossPrices(t *testing.T) {
	b, err := vercelSource{}.Parse(demoFile(t, "vercel-sample.json"))
	if err != nil {
		t.Fatal(err)
	}
	if p := llOffer(t, b, "vercel", "acme/swift-2").Price; !reflect.DeepEqual(p, core.Price{Input: 2, Output: 8}) {
		t.Errorf("acme/swift-2 price %+v, want exactly input 2 and output 8", p)
	}
	if p := llOffer(t, b, "vercel", "acme/swift-3").Price; !p.IsZero() {
		t.Errorf("acme/swift-3 price %+v, want none", p)
	}
	for _, c := range []struct {
		pricing string
		want    core.Price
	}{
		{`{"input": "0.0000011", "output": "0.0000044", "input_cache_read": "0.000000125", "input_cache_write": "0.00000375",
			"internal_reasoning": "0.00001"}`, core.Price{Input: 1.1, Output: 4.4, CacheRead: 0.125, CacheWrite: 3.75}},
		{`{"input": "0", "output": "0"}`, core.Price{}},
		{`{"input": null, "output": "0.000002", "input_cache_read": "-1"}`, core.Price{Output: 2}},
		{`{"input": "x", "output": null, "input_cache_write": "0.000001"}`, core.Price{}},
	} {
		b, err := vercelSource{}.Parse([]byte(`{"data": [{"id": "acme/x", "pricing": ` + c.pricing + `}]}`))
		if err != nil || len(b.Offers) != 1 {
			t.Fatalf("pricing %s: %+v %v", c.pricing, b.Offers, err)
		}
		if p := b.Offers[0].Price; !reflect.DeepEqual(p, c.want) {
			t.Errorf("pricing %s: %+v, want %+v", c.pricing, p, c.want)
		}
	}
}
