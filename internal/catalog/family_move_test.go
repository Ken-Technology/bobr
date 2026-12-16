// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package catalog

import (
	"bytes"
	"testing"
)

// TestFamilyRevertCommand checks the request family revert makes: no body, or the move the caller means to revert.
func TestFamilyRevertCommand(t *testing.T) {
	for _, c := range []struct {
		v    Values
		body string
	}{
		{Values{"name": "swift", "reason": "r"}, ""},
		{Values{"name": "swift", "expected-move": 4, "reason": "r"}, `{"expected_move":4}`},
	} {
		req, err := mustFind(t, "family", "revert").Prepare(c.v)
		if err != nil {
			t.Fatalf("%v: %v", c.v, err)
		}
		if req.Method != "POST" || req.Path != "/admin/v1/families/swift/revert" || bodyOf(t, req) != c.body {
			t.Errorf("%v: %s %s %s, want POST /admin/v1/families/swift/revert %s", c.v, req.Method, req.Path, bodyOf(t, req), c.body)
		}
	}
}

// TestFamilyMovePrintsWarnings: family move and family revert print a warn: line for each setting the write leaves
// asking for a thinking level the new model lacks, after what they print today.
func TestFamilyMovePrintsWarnings(t *testing.T) {
	const warn = `"warnings":[{"name":"thinking_level","ok":false,"advisory":true,"message":"operation support.reply asks for thinking max, ` +
		`but family swift (now model swift-3) has only low, medium and high: it is sent high"}]`
	const line = "warn: thinking_level: operation support.reply asks for thinking max, but family swift (now model swift-3) has only low, " +
		"medium and high: it is sent high\n"
	move := `"move":{"id":4,"family":"swift","from_model":"swift-2","to_model":"swift-3","to_catalog":"acme/swift-3"},"change":{"id":9}`
	var out bytes.Buffer
	if err := manualPrintMove(&out, []byte(`{`+move+`,"would_hold":[],`+warn+`}`)); err != nil {
		t.Fatal(err)
	}
	if want := "swift moved from swift-2 to swift-3 (acme/swift-3), move 4.\n" + line; out.String() != want {
		t.Errorf("move printed %q, want %q", out.String(), want)
	}
	out.Reset()
	if err := manualPrintRevert(&out, []byte(`{`+move+`,"would_hold":[],`+warn+`}`)); err != nil {
		t.Fatal(err)
	}
	if want := "swift moved back from swift-3 to swift-2 (move 4 reverted).\n" + line; out.String() != want {
		t.Errorf("revert printed %q, want %q", out.String(), want)
	}
}
