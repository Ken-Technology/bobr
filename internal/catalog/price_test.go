// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package catalog

import (
	"bytes"
	"strings"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
)

func TestPriceFormat(t *testing.T) {
	for _, c := range []struct {
		p    core.Price
		want string
	}{
		{core.Price{}, "none"},
		{core.Price{Input: 1, CacheRead: 0.1, Output: 2}, "input 1, cache_read 0.1, output 2"},
		{core.Price{Input: 1, CacheWriteLong: 2, AsOf: "2026-11-01", SourceURL: "https://example.com/p"},
			"input 1, cache_write_long 2; as of 2026-11-01; source https://example.com/p"},
		{core.Price{PerUnit: 0.006, UnitKind: "second"}, "per_unit 0.006 per second"},
		// An included price reads as such, never as the "none" of an unpriced model.
		{core.Price{UnitKind: "vendor_unit"}, "none per vendor_unit"},
		{core.Price{Included: true, UnitKind: "vendor_unit", UnitName: "billable_tokens"}, "included per vendor_unit"},
		{core.Price{Included: true, AsOf: "2026-11-01"}, "included; as of 2026-11-01"},
		{core.Price{Input: 1, CacheRead: 0.1, CacheWrite: 1.25, CacheWriteLong: 2, Reasoning: 3, Output: 4, PerUnit: 0.5},
			"input 1, cache_read 0.1, cache_write 1.25, cache_write_long 2, reasoning 3, output 4, per_unit 0.5"},
	} {
		if got := formatPrice(c.p); got != c.want {
			t.Errorf("formatPrice(%+v) = %q, want %q", c.p, got, c.want)
		}
	}
}

func TestPricePrint(t *testing.T) {
	body := `{"project":"demo","kind":"model","name":"small-1","version":3,"updated_at":"2026-11-01T10:00:00Z","updated_by":"admin",
		"spec":{"types":["chat"],"price":{"input":1,"output":2},"route":[
			{"vendors":[{"vendor":"fake-a","vendor_model":"a","price":{"input":3,"output":4}},{"vendor":"fake-c","vendor_model":"c"}]},
			{"vendors":[{"vendor":"fake-b","vendor_model":"b","price":{"input":0.5}},{"vendor":"fake-a","vendor_model":"a2","price":{"input":9}}]}]}}`
	var out bytes.Buffer
	if err := printPrice(&out, []byte(body)); err != nil {
		t.Fatal(err)
	}
	want := "model small-1, version 3\nprice: input 1, output 2\nfake-a: input 3, output 4\nfake-b: input 0.5\n"
	if out.String() != want {
		t.Fatalf("printPrice:\n%s\nwant:\n%s", out.String(), want)
	}
	if c := mustFind(t, "price", "show"); c.Write {
		t.Fatal("price show is a write")
	}
	req, err := mustFind(t, "price", "show").Prepare(Values{"model": "small-1"})
	if err != nil || req.Method != "GET" || req.Path != "/admin/v1/objects/model/small-1" {
		t.Fatalf("price show request: %+v, %v", req, err)
	}
}

func TestPriceHistoryPrint(t *testing.T) {
	spec := func(price, family string) string {
		return `{"family":"` + family + `","types":["chat"],"price":` + price + `,"route":[{"vendors":[{"vendor":"fake-a","vendor_model":"a"}]}]}`
	}
	body := `{"changes":[
		{"id":43,"kind":"model","name":"small-1","version":3,"before":` + spec(`{"input":1,"cache_read":0.1,"output":2}`, "a") +
		`,"after":` + spec(`{"input":1,"cache_read":0.1,"output":2}`, "b") + `,"reason":"rename the family","actor":"admin","created_at":"2026-11-03T10:00:00Z"},
		{"id":42,"kind":"model","name":"small-1","version":2,"before":` + spec(`{"input":1,"output":2}`, "a") +
		`,"after":` + spec(`{"input":1,"cache_read":0.1,"output":2}`, "a") + `,"reason":"cache price added","actor":"admin","created_at":"2026-11-02T10:00:00Z"},
		{"id":41,"kind":"model","name":"small-1","version":1,"before":null,"after":` + spec(`{"input":1,"output":2}`, "a") +
		`,"reason":"bobr model add small-1","actor":"admin","created_at":"2026-11-01T10:00:00Z"}
	],"next_cursor":"41"}`
	var out bytes.Buffer
	if err := printPriceHistory(&out, []byte(body)); err != nil {
		t.Fatal(err)
	}
	want := "version 2  2026-11-02T10:00:00Z  admin  cache price added\n" +
		"  price: input 1, cache_read 0.1, output 2\n" +
		"version 1  2026-11-01T10:00:00Z  admin  bobr model add small-1\n" +
		"  price: input 1, output 2\n" +
		"next page: --cursor 41\n"
	if out.String() != want {
		t.Fatalf("printPriceHistory:\n%s\nwant:\n%s", out.String(), want)
	}

	// A delete prints "deleted"; a page with no price change says so.
	out.Reset()
	del := `{"changes":[{"id":50,"kind":"model","name":"small-1","version":4,"before":` + spec(`{"input":1}`, "a") +
		`,"after":null,"reason":"gone","actor":"admin","created_at":"2026-11-04T10:00:00Z"}],"next_cursor":""}`
	if err := printPriceHistory(&out, []byte(del)); err != nil || !strings.Contains(out.String(), "version 4  2026-11-04T10:00:00Z  admin  gone\n  deleted\n") {
		t.Fatalf("a delete: %q, %v", out.String(), err)
	}
	out.Reset()
	noNote := strings.Replace(del, `"reason":"gone"`, `"reason":""`, 1)
	if err := printPriceHistory(&out, []byte(noNote)); err != nil || !strings.Contains(out.String(), "version 4  2026-11-04T10:00:00Z  admin\n  deleted\n") {
		t.Fatalf("a change without a note: %q, %v", out.String(), err)
	}
	out.Reset()
	if err := printPriceHistory(&out, []byte(`{"changes":[],"next_cursor":""}`)); err != nil || out.String() != "no price changes on this page\n" {
		t.Fatalf("an empty page: %q, %v", out.String(), err)
	}

	req, err := mustFind(t, "price", "history").Prepare(Values{"model": "small-1", "cursor": "41"})
	if err != nil || req.Path != "/admin/v1/changes" || req.Query.Encode() != "cursor=41&kind=model&limit=50&name=small-1" {
		t.Fatalf("price history request: %+v, %v", req, err)
	}
}
