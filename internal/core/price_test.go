// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package core

import (
	"strings"
	"testing"
)

// A price says where it was read and on which day; the server checks both on every write.
func TestPriceSourceAndDate(t *testing.T) {
	spec := func(price string) []byte {
		return []byte(`{"types":["chat"],"price":` + price + `,"route":[{"vendors":[{"vendor":"v1","vendor_model":"x"}]}]}`)
	}
	ok := `{"input":1,"output":2,"as_of":"2026-11-01","source_url":"https://example.com/prices"}`
	v, err := DecodeSpec(KindModel, spec(ok))
	if err != nil {
		t.Fatalf("a dated price with a source: %v", err)
	}
	if p := v.(*ModelSpec).Price; p.AsOf != "2026-11-01" || p.SourceURL != "https://example.com/prices" {
		t.Fatalf("price = %+v", p)
	}
	for _, c := range []struct{ price, field string }{
		{`{"input":1,"as_of":"2026-13-01"}`, "price.as_of"},
		{`{"input":1,"as_of":"01/11/2026"}`, "price.as_of"},
		{`{"input":1,"source_url":"ftp://example.com/p"}`, "price.source_url"},
		{`{"input":1,"source_url":"example.com/p"}`, "price.source_url"},
		{`{"input":1,"source_url":"https://user:secret@example.com/p"}`, "price.source_url"},
		{`{"input":1,"source_url":"https://user@example.com/p"}`, "price.source_url"},
		{`{"input":1,"source_url":"https://example.com/` + strings.Repeat("p", 2048) + `"}`, "price.source_url"},
	} {
		if _, err := DecodeSpec(KindModel, spec(c.price)); err == nil || !strings.Contains(err.Error(), c.field) {
			t.Errorf("price %s: error %v, want one naming %s", c.price, err, c.field)
		}
	}
	// A route vendor's price is checked the same way.
	rv := []byte(`{"types":["chat"],"route":[{"vendors":[{"vendor":"v1","vendor_model":"x","price":{"input":1,"as_of":"2026-02-30"}}]}]}`)
	if _, err := DecodeSpec(KindModel, rv); err == nil || !strings.Contains(err.Error(), "route[0].vendors[0].price.as_of") {
		t.Errorf("a route vendor's bad as_of: %v", err)
	}
}
