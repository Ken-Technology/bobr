// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package catalog

import (
	"bytes"
	"testing"
)

// A tenant delete that found rows of the tenant left at its end says what is left and how to finish, and to wait for
// its batch jobs to end when batch rows are left; a complete one and a dry run print only the counts. One that keeps
// usage says so, and counts the usage rows it kept, also when it had nothing else to delete.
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
		{"batch rows left", `{"tenant":"acme","dry_run":false,"change_id":54,"counts":{"calls":3,"batch_rows":4},"complete":false,
			"remaining":{"calls":0,"spans":0,"eval_runs":0,"tenant_keys":0,"picks":0,"cache_entries":0,"batch_rows":2}}`,
			"Deleted the data of tenant acme (change 54):\n  calls            3\n  batch_rows       4\nNot complete: tenant acme still has\n" +
				"  batch_rows       2\n" +
				"Stop its traffic and revoke the keys bound to it, wait until its batch jobs and their vendor batches end " +
				"and a minute more so queued captures and span exports land, then run the delete again.\n"},
		{"dry run", `{"tenant":"acme","dry_run":true,"counts":{"calls":3}}`, "Would delete the data of tenant acme:\n  calls            3\n"},
		{"nothing", `{"tenant":"acme","dry_run":true,"counts":{}}`, "Tenant acme holds no data to delete.\n"},
		{"keep usage, dry run", `{"tenant":"acme","keep":"usage","dry_run":true,"counts":{"kept_calls":3,"captures":2}}`,
			"Would delete the data of tenant acme, keeping its usage rows:\n  kept_calls       3\n  captures         2\n"},
		{"keep usage", `{"tenant":"acme","keep":"usage","dry_run":false,"change_id":52,"counts":{"kept_calls":3,"scores":1},"complete":true}`,
			"Deleted the data of tenant acme, keeping its usage rows (change 52):\n  kept_calls       3\n  scores           1\n"},
		{"keep usage, only usage left", `{"tenant":"acme","keep":"usage","dry_run":false,"change_id":53,"counts":{"kept_calls":3},
			"complete":true}`, "Tenant acme held no data to delete, keeping its usage rows (change 53):\n  kept_calls       3\n"},
		{"keep usage, empty", `{"tenant":"acme","keep":"usage","dry_run":true,"counts":{}}`,
			"Tenant acme holds no data to delete, keeping its usage rows.\n"},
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
