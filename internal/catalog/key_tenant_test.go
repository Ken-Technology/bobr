// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package catalog

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
)

// key create sends tenant and grants only when they are given.
func TestKeyCreateTenantBody(t *testing.T) {
	create := mustFind(t, "key", "create")
	for _, c := range []struct {
		v    Values
		want string
	}{
		{Values{"name": "ci", "role": "call"}, `{"name":"ci","role":"call"}`},
		{Values{"name": "acme-app", "role": "call", "tenant": "acme", "grant": []string{"tenant_keys"}},
			`{"grants":["tenant_keys"],"name":"acme-app","role":"call","tenant":"acme"}`},
		{Values{"name": "acme-agent", "role": "change", "tenant": "acme"}, `{"name":"acme-agent","role":"change","tenant":"acme"}`},
		{Values{"name": "agent", "role": "change", "grant": []any{"tenant_keys"}}, `{"grants":["tenant_keys"],"name":"agent","role":"change"}`},
	} {
		req, err := create.Build(c.v)
		if err != nil {
			t.Fatal(err)
		}
		if body, _ := json.Marshal(req.Body); string(body) != c.want {
			t.Errorf("key create %v:\n got %s\nwant %s", c.v, body, c.want)
		}
	}
}

// key list prints TENANT and GRANTS, "-" when a key has none, then LAST USED, "-" when the key has no last use.
func TestPrintKeysTenantColumns(t *testing.T) {
	var out bytes.Buffer
	err := printKeys(&out, []byte(`[{"id":"k1","project":"demo","name":"ci","role":"call","prefix":"bobr_ci","created_at":"2026-01-02T03:04:05Z"},`+
		`{"id":"k2","project":"demo","name":"acme-app","role":"call","prefix":"bobr_acme","created_at":"2026-01-02T03:04:05Z",`+
		`"tenant":"acme","grants":["tenant_keys"],"last_used_at":"2026-12-01T12:30:00+02:00"}]`))
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSuffix(out.String(), "\n"), "\n")
	want := []string{
		"ID NAME ROLE PREFIX CREATED REVOKED TENANT GRANTS LAST USED",
		"k1 ci call bobr_ci 2026-01-02T03:04:05Z - - - -",
		"k2 acme-app call bobr_acme 2026-01-02T03:04:05Z - acme tenant_keys 2026-12-01T10:30:00Z",
	}
	if len(lines) != len(want) {
		t.Fatalf("key list:\n%s", out.String())
	}
	for i, l := range lines {
		if got := strings.Join(strings.Fields(l), " "); got != want[i] {
			t.Errorf("line %d: %q, want %q", i, got, want[i])
		}
	}
}

// key create names a bound key's tenant and grants on its first line; a plain key's line is as before.
func TestPrintKeyWriteBound(t *testing.T) {
	for _, c := range []struct{ body, first string }{
		{`{"key":"bobr_x","api_key":{"name":"acme-app","role":"call","tenant":"acme","grants":["tenant_keys"]}}`,
			"Created key acme-app with role call, bound to tenant acme, grants tenant_keys."},
		{`{"key":"bobr_x","api_key":{"name":"acme-agent","role":"change","tenant":"acme"}}`,
			"Created key acme-agent with role change, bound to tenant acme."},
		{`{"key":"bobr_x","api_key":{"name":"agent","role":"change","grants":["tenant_keys"]}}`,
			"Created key agent with role change, grants tenant_keys."},
		{`{"key":"bobr_x","api_key":{"name":"ci","role":"call"}}`, "Created key ci with role call."},
	} {
		var out bytes.Buffer
		if err := printKeyWrite(&out, []byte(c.body)); err != nil {
			t.Fatal(err)
		}
		if want := c.first + "\nKey (shown once):\nbobr_x\n"; out.String() != want {
			t.Errorf("got %q, want %q", out.String(), want)
		}
	}
}
