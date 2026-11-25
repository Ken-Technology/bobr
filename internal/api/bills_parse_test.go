// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"reflect"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
)

func TestParseBills(t *testing.T) {
	got, err := parseBills("\ufeff VENDOR , Day,Amount_USD\n\nfake-a, 2026-11-01 , 12.5\n   \nfake-c,2026-11-01,0\r\n\"fake-a\",2026-11-02,3e-1\n")
	if err != nil {
		t.Fatal(err)
	}
	want := []core.VendorBill{
		{Vendor: "fake-a", Day: "2026-11-01", AmountUSD: 12.5},
		{Vendor: "fake-c", Day: "2026-11-01", AmountUSD: 0},
		{Vendor: "fake-a", Day: "2026-11-02", AmountUSD: 0.3},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("parseBills = %+v, want %+v", got, want)
	}

	for _, c := range []struct{ name, content, msg string }{
		{"empty", "", "the first line must be vendor,day,amount_usd"},
		{"no header", "fake-a,2026-11-01,1\n", "the first line must be vendor,day,amount_usd"},
		{"header with more fields", "vendor,day,amount_usd,source\nfake-a,2026-11-01,1,x\n", "the first line must be vendor,day,amount_usd"},
		{"two fields", "vendor,day,amount_usd\nfake-a,2026-11-01,1\n\nfake-a,2026-11-02\n", "line 4: a row has 3 fields, vendor,day,amount_usd, not 2"},
		{"four fields", "vendor,day,amount_usd\nfake-a,2026-11-01,1,2\n", "line 2: a row has 3 fields, vendor,day,amount_usd, not 4"},
		{"dollar sign", "vendor,day,amount_usd\nfake-a,2026-11-01,$1\n", `line 2: amount_usd "$1" is not a number`},
		{"not a number", "vendor,day,amount_usd\nfake-a,2026-11-01,\nfake-a,2026-11-02,1\n", `line 2: amount_usd "" is not a number`},
		{"bad quote", "vendor,day,amount_usd\nfake-a,2026-11-01,1\nfake-\"a,2026-11-02,1\n", "line 3: "},
		{"no rows", "vendor,day,amount_usd\n\n", "the file has no bills"},
	} {
		_, err := parseBills(c.content)
		if err == nil || len(err.Error()) < len(c.msg) || err.Error()[:len(c.msg)] != c.msg {
			t.Errorf("%s: %v, want %q", c.name, err, c.msg)
		}
	}
}
