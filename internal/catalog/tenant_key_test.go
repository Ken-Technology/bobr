// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package catalog

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
)

// TestTenantKeyCommands: set is CLI-only and builds its PUT from the flags given; mode is a tool and builds its PATCH;
// list picks the tenant's route or the project's; revoke builds the DELETE.
func TestTenantKeyCommands(t *testing.T) {
	set := mustFind(t, "tenant-key", "set")
	if !set.CLIOnly || !set.Write {
		t.Fatalf("tenant-key set: CLIOnly %v, Write %v; want both", set.CLIOnly, set.Write)
	}
	for _, c := range []struct {
		v    Values
		want string
	}{
		{Values{"tenant": "acme corp/eu", "vendor": "fake-a", "value": "acme-1"}, `{"key":"acme-1","verify":true}`},
		{Values{"tenant": "acme corp/eu", "vendor": "fake-a", "value": "acme-1", "no-verify": true}, `{"key":"acme-1","verify":false}`},
		{Values{"tenant": "acme corp/eu", "vendor": "fake-a", "value": "acme-1", "mode": "exclusive"},
			`{"key":"acme-1","mode":"exclusive","verify":true}`},
		{Values{"tenant": "acme corp/eu", "vendor": "fake-a", "value": "acme-1", "zdr": "account", "evidence": "a DPA",
			"region": []string{"eu-west-1", "eu-central-1"}},
			`{"key":"acme-1","privacy":{"evidence":"a DPA","regions":["eu-west-1","eu-central-1"],"zdr":"account"},"verify":true}`},
		{Values{"tenant": "acme corp/eu", "vendor": "fake-a", "value": "acme-1", "no-training": "account"},
			`{"key":"acme-1","privacy":{"no_training":"account"},"verify":true}`},
	} {
		req, err := set.Prepare(c.v)
		if err != nil {
			t.Fatal(err)
		}
		if req.Method != "PUT" || req.Path != "/admin/v1/tenants/acme%20corp%2Feu/keys/fake-a" {
			t.Errorf("set request: %s %s", req.Method, req.Path)
		}
		if body, _ := json.Marshal(req.Body); string(body) != c.want {
			t.Errorf("set %v body:\n got %s\nwant %s", c.v, body, c.want)
		}
	}

	mode := mustFind(t, "tenant-key", "mode")
	if mode.CLIOnly || !mode.Write || ToolName(mode) != "tenant_key_mode" {
		t.Fatalf("tenant-key mode: CLIOnly %v, Write %v, tool %s", mode.CLIOnly, mode.Write, ToolName(mode))
	}
	req, err := mode.Prepare(Values{"tenant": "acme", "vendor": "fake-a", "mode": "fallback"})
	if err != nil {
		t.Fatal(err)
	}
	body, _ := json.Marshal(req.Body)
	if req.Method != "PATCH" || req.Path != "/admin/v1/tenants/acme/keys/fake-a" || string(body) != `{"mode":"fallback"}` ||
		req.Header[core.HeaderReason] != "bobr tenant-key mode acme fake-a fallback" {
		t.Errorf("mode request: %s %s %s %v", req.Method, req.Path, body, req.Header)
	}

	list := mustFind(t, "tenant-key", "list")
	if list.CLIOnly || list.Write {
		t.Errorf("tenant-key list: CLIOnly %v, Write %v", list.CLIOnly, list.Write)
	}
	req, err = list.Prepare(Values{"tenant": "acme corp/eu", "vendor": "fake-a", "limit": 2, "cursor": "abc"})
	if err != nil {
		t.Fatal(err)
	}
	if req.Method != "GET" || req.Path != "/admin/v1/tenants/acme%20corp%2Feu/keys" || req.Query.Encode() != "cursor=abc&limit=2&vendor=fake-a" {
		t.Errorf("list with a tenant: %s %s?%s", req.Method, req.Path, req.Query.Encode())
	}
	if req, err = list.Prepare(Values{}); err != nil || req.Path != "/admin/v1/tenant-keys" || len(req.Query) != 0 {
		t.Errorf("list without a tenant: %s?%s, %v", req.Path, req.Query.Encode(), err)
	}

	revoke := mustFind(t, "tenant-key", "revoke")
	if revoke.CLIOnly || !revoke.Write {
		t.Errorf("tenant-key revoke: CLIOnly %v, Write %v", revoke.CLIOnly, revoke.Write)
	}
	if req, err = revoke.Prepare(Values{"tenant": "acme", "vendor": "fake-a"}); err != nil || req.Method != "DELETE" ||
		req.Path != "/admin/v1/tenants/acme/keys/fake-a" || req.Body != nil {
		t.Errorf("revoke request: %+v, %v", req, err)
	}
}

// TestTenantKeyDotSegments: a tenant or vendor that is empty, "." or ".." is refused before a request is built. Go's
// server cleans a dot segment out of the path and redirects there, so ".." would reach another route
// (/admin/v1/tenants/../keys is /admin/v1/keys, the API keys). A dot inside a name is no dot segment.
func TestTenantKeyDotSegments(t *testing.T) {
	for _, name := range []string{"", ".", ".."} {
		for _, c := range []struct {
			words []string
			v     Values
			what  string
		}{
			{[]string{"set"}, Values{"tenant": name, "vendor": "fake-a", "value": "acme-1"}, "tenant"},
			{[]string{"set"}, Values{"tenant": "acme", "vendor": name, "value": "acme-1"}, "vendor"},
			{[]string{"mode"}, Values{"tenant": name, "vendor": "fake-a", "mode": "fallback"}, "tenant"},
			{[]string{"mode"}, Values{"tenant": "acme", "vendor": name, "mode": "fallback"}, "vendor"},
			{[]string{"revoke"}, Values{"tenant": name, "vendor": "fake-a"}, "tenant"},
			{[]string{"revoke"}, Values{"tenant": "acme", "vendor": name}, "vendor"},
		} {
			_, err := mustFind(t, append([]string{"tenant-key"}, c.words...)...).Prepare(c.v)
			if want := c.what + " must not be empty, . or .."; err == nil || err.Error() != want {
				t.Errorf("tenant-key %s %v: %v, want %q", c.words[0], c.v, err, want)
			}
		}
	}
	list := mustFind(t, "tenant-key", "list")
	for _, name := range []string{".", ".."} {
		if _, err := list.Prepare(Values{"tenant": name}); err == nil || err.Error() != "tenant must not be empty, . or .." {
			t.Errorf("tenant-key list %q: %v", name, err)
		}
	}
	if req, err := list.Prepare(Values{"tenant": "a/.."}); err != nil || req.Path != "/admin/v1/tenants/a%2F../keys" {
		t.Errorf("tenant-key list a/..: %s, %v", req.Path, err)
	}
	if req, err := mustFind(t, "tenant-key", "revoke").Prepare(Values{"tenant": "...", "vendor": "fake.a"}); err != nil ||
		req.Path != "/admin/v1/tenants/.../keys/fake.a" {
		t.Errorf("tenant-key revoke ... fake.a: %s, %v", req.Path, err)
	}
}

// TestTenantKeyPrinters: the lines each answer prints.
func TestTenantKeyPrinters(t *testing.T) {
	const key = `{"id":"tk_abc","project":"demo","tenant":"acme","vendor":"fake-a","hint":"me-1","verified":"ok","mode":"fallback",` +
		`"created_at":"2026-11-24T10:00:00Z","created_by":"admin"`
	const revoked = `,"revoked_at":"2026-11-24T11:00:00Z"`
	for _, c := range []struct {
		name  string
		print func([]byte) (string, error)
		body  string
		want  string
	}{
		{"set", writePrint, `{"tenant_key":` + key + `},"change":{"id":7,"after":{"id":"tk_abc"}}}`,
			"Set tenant key tk_abc for acme on fake-a: hint me-1, verified ok, mode fallback.\n"},
		{"set dry run", writePrint, `{"tenant_key":` + key + `},"change":{"id":0,"after":{"id":"tk_abc"}}}`,
			"dry run: the key for acme on fake-a would be set (hint me-1, verified ok); nothing was written\n"},
		{"revoke", writePrint, `{"tenant_key":` + key + revoked + `},"change":{"id":8,"before":{"id":"tk_abc"}}}`,
			"Revoked tenant key tk_abc for acme on fake-a.\n"},
		{"revoke dry run", writePrint, `{"tenant_key":` + key + `},"change":{"id":0,"before":{"id":"tk_abc"}}}`,
			"dry run: tenant key tk_abc for acme on fake-a would be revoked; nothing was written\n"},
		{"mode changed", modePrint, `{"tenant_key":` + key + `},"change":{"id":9}}`,
			"Tenant key tk_abc for acme on fake-a is now in mode fallback.\n"},
		{"mode unchanged", modePrint, `{"tenant_key":` + key + `},"change":null}`,
			"Tenant key tk_abc for acme on fake-a is already in mode fallback.\n"},
		{"mode dry run", modePrint, `{"tenant_key":` + strings.Replace(key, "fallback", "exclusive", 1) + `},"change":{"id":0}}`,
			"dry run: the key for acme on fake-a would move to mode exclusive; nothing was written\n"},
	} {
		got, err := c.print([]byte(c.body))
		if err != nil || got != c.want {
			t.Errorf("%s: %q, %v\nwant %q", c.name, got, err, c.want)
		}
	}
}

func writePrint(body []byte) (string, error) {
	var b bytes.Buffer
	err := printTenantKeyWrite(&b, body)
	return b.String(), err
}

func modePrint(body []byte) (string, error) {
	var b bytes.Buffer
	err := printTenantKeyMode(&b, body)
	return b.String(), err
}

// TestTenantKeyListPrinter: the table, "-" for missing health, the last error as kind and time, the cursor, and the
// line for an empty page.
func TestTenantKeyListPrinter(t *testing.T) {
	var b bytes.Buffer
	body := `{"keys":[` +
		`{"id":"tk_a","tenant":"acme","vendor":"fake-a","hint":"me-1","verified":"ok","mode":"fallback","created_at":"2026-11-24T10:00:00Z",` +
		`"health":{"last_ok_at":"2026-11-24T10:05:00Z","last_error_at":"2026-11-24T10:00:00Z","last_error_kind":"auth","calls_30d":12}},` +
		`{"id":"tk_b","tenant":"beta","vendor":"fake-b","hint":"","verified":"unverified","mode":"exclusive","created_at":"2026-11-24T10:00:00Z"}` +
		`],"next_cursor":"YWJj"}`
	if err := printTenantKeys(&b, []byte(body)); err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSuffix(b.String(), "\n"), "\n")
	if len(lines) != 4 {
		t.Fatalf("printed:\n%s", b.String())
	}
	for i, want := range [][]string{
		{"TENANT", "VENDOR", "ID", "HINT", "VERIFIED", "MODE", "CREATED", "LAST_OK", "LAST_ERROR", "CALLS_30D"},
		{"acme", "fake-a", "tk_a", "me-1", "ok", "fallback", "2026-11-24T10:00:00Z", "2026-11-24T10:05:00Z", "auth", "2026-11-24T10:00:00Z", "12"},
		{"beta", "fake-b", "tk_b", "-", "unverified", "exclusive", "2026-11-24T10:00:00Z", "-", "-", "-"},
		{"next", "cursor:", "YWJj"},
	} {
		if got := strings.Fields(lines[i]); strings.Join(got, " ") != strings.Join(want, " ") {
			t.Errorf("line %d: %q, want %q", i, got, want)
		}
	}
	b.Reset()
	if err := printTenantKeys(&b, []byte(`{"keys":[],"next_cursor":""}`)); err != nil || b.String() != "no tenant keys\n" {
		t.Errorf("an empty page: %q, %v", b.String(), err)
	}
}

// TestTenantKeyCommandsAreCLIOnlyWhereTheyCarryAKey: only set carries a key.
func TestTenantKeyCommandsAreCLIOnlyWhereTheyCarryAKey(t *testing.T) {
	for words, cliOnly := range map[string]bool{"set": true, "mode": false, "list": false, "revoke": false} {
		if got := mustFind(t, "tenant-key", words).CLIOnly; got != cliOnly {
			t.Errorf("bobr tenant-key %s: CLIOnly %v, want %v", words, got, cliOnly)
		}
	}
}
