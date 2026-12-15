// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package catalog

import (
	"bytes"
	"testing"
)

// vendor key rotate posts the key to the vendor's key route, checked unless --no-check, and prints the secret's
// version, whether the vendor took the key and the other vendors that send it.
func TestVendorKeyRotate(t *testing.T) {
	c := mustFind(t, "vendor", "key", "rotate")
	if !c.CLIOnly || !c.Write {
		t.Fatalf("vendor key rotate: CLIOnly %v, Write %v", c.CLIOnly, c.Write)
	}
	req, err := c.Prepare(Values{"vendor": "fake-a", "value": "sk-new-1"})
	if err != nil {
		t.Fatal(err)
	}
	body, _ := req.Body.(map[string]any)
	if req.Method != "POST" || req.Path != "/admin/v1/vendors/fake-a/key" || body["value"] != "sk-new-1" || body["check"] != true {
		t.Fatalf("request %+v", req)
	}
	req, err = c.Prepare(Values{"vendor": "fake-a", "value": "sk-new-1", "no-check": true})
	if body, _ := req.Body.(map[string]any); err != nil || body["check"] != false {
		t.Fatalf("--no-check: %+v %v", req.Body, err)
	}

	for _, tc := range []struct{ answer, want string }{
		{`{"change":{"id":7,"name":"fake-a","version":3},"checked":true,"also_used_by":[]}`,
			"key stored in secret fake-a, version 3 (the vendor took it)\n"},
		{`{"change":{"id":8,"name":"fake-a","version":4},"checked":false,"also_used_by":["fake-d"]}`,
			"key stored in secret fake-a, version 4 (not checked with the vendor)\nalso used by: fake-d\n"},
		{`{"change":{"id":0,"name":"fake-a","version":5},"checked":true,"also_used_by":[]}`,
			"dry run: secret fake-a would be version 5 (the vendor took it); nothing was written\n"},
	} {
		var out bytes.Buffer
		if err := printVendorKey(&out, []byte(tc.answer)); err != nil || out.String() != tc.want {
			t.Errorf("print %s: %q %v, want %q", tc.answer, out.String(), err, tc.want)
		}
	}
}
