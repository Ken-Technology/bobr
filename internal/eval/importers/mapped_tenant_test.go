// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package importers_test

import (
	"strings"
	"testing"
)

func TestMappedRunTenant(t *testing.T) {
	file := `{"meta":{"tenant":"acme","n":7},"items":[{"id":"c1","out":"yes"}]}`
	b, err := readMapped(t, file, "items: items\ncase_id: id\noutput: out\nrun_tenant: meta.tenant\n")
	if err != nil || len(b.Runs) != 1 || b.Runs[0].Tenant != "acme" {
		t.Fatalf("run tenant: %+v %v", b, err)
	}
	if b, err = readMapped(t, file, "items: items\ncase_id: id\noutput: out\n"); err != nil || b.Runs[0].Tenant != "" {
		t.Fatalf("no run_tenant: %+v %v", b, err)
	}
	for _, c := range []struct{ mapping, want string }{
		{"items: items\ncase_id: id\noutput: out\nrun_tenant: meta.nope\n", "run_tenant path meta.nope is missing"},
		{"items: items\ncase_id: id\noutput: out\nrun_tenant: meta.n\n", "run_tenant path meta.n is not a string"},
	} {
		if _, err := readMapped(t, file, c.mapping); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%q: %v, want %q", c.mapping, err, c.want)
		}
	}
}
