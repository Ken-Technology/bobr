// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package catalog

import (
	"bytes"
	"testing"
)

// A tenant delete that found rows of the tenant left at its end says what is left and how to finish; a complete one
// and a dry run print only the counts.
func TestPrintTenantDeleteRemaining(t *testing.T) {
	for _, c := range []struct{ name, body, want string }{
		{"complete", `{"tenant":"acme","dry_run":false,"change_id":52,"counts":{"calls":3},"complete":true,
			"remaining":{"calls":0,"spans":0,"eval_runs":0,"tenant_keys":0,"picks":0,"cache_entries":0}}`,
			"Deleted the data of tenant acme (change 52):\n  calls            3\n"},
		{"not complete", `{"tenant":"acme","dry_run":false,"change_id":52,"counts":{"calls":3},"complete":false,
			"remaining":{"calls":2,"spans":1,"eval_runs":0,"tenant_keys":1,"picks":0,"cache_entries":0}}`,
			"Deleted the data of tenant acme (change 52):\n  calls            3\nNot complete: tenant acme still has\n" +
				"  calls            2\n  spans            1\n  tenant_keys      1\n" +
				"Stop its traffic and revoke the keys bound to it, wait a minute so queued captures and span exports land, " +
				"then run the delete again.\n"},
		{"dry run", `{"tenant":"acme","dry_run":true,"counts":{"calls":3}}`, "Would delete the data of tenant acme:\n  calls            3\n"},
	} {
		var b bytes.Buffer
		if err := printTenantDelete(&b, []byte(c.body)); err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		if b.String() != c.want {
			t.Errorf("%s: printed\n%s\nwant\n%s", c.name, b.String(), c.want)
		}
	}
}
