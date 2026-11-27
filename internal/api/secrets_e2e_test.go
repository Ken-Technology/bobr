// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api_test

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/cli"
	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/secretbox"
)

// Secrets can be set, listed (names only) and deleted, and a secret that a vendor or the settings name is kept.
func TestSecretsSetListDelete(t *testing.T) {
	ctx := context.Background()
	srv := refsSlice(t) // vendor fake-a's key is secret fake-a

	var out, errOut bytes.Buffer
	code := cli.Main(ctx, cli.Env{Args: []string{"secret", "set", "hook-secret", "--value", "-"}, Getenv: func(k string) string { return srv.Env[k] },
		Stdin: strings.NewReader("whsec-from-stdin\n"), Stdout: &out, Stderr: &errOut, Version: "test"})
	if code != 0 || out.String() != "secret stored\n" {
		t.Fatalf("secret set: exit %d, stdout %q, stderr %q", code, out.String(), errOut.String())
	}
	sealed, err := srv.Store.GetSecret(ctx, "demo", "hook-secret")
	if err != nil {
		t.Fatal(err)
	}
	if plain, err := srv.Parts.Box.Open(sealed, secretbox.SecretAAD("demo", "hook-secret")); err != nil || string(plain) != "whsec-from-stdin" {
		t.Fatalf("stored secret: %q %v", plain, err)
	}
	if _, stderr, code := srv.CLI(t, "secret", "set", "x", "--value", "-", "--curl"); code != cli.ExitUsage || !strings.Contains(stderr, "--curl") {
		t.Fatalf("secret set --curl: exit %d, %q", code, stderr)
	}

	listed := srv.MustCLI(t, "secret", "list", "--json")
	var list struct {
		Secrets []core.SecretInfo `json:"secrets"`
	}
	if err := json.Unmarshal([]byte(listed), &list); err != nil {
		t.Fatalf("secret list --json: %v: %s", err, listed)
	}
	if len(list.Secrets) != 2 || list.Secrets[0].Name != "fake-a" || list.Secrets[1].Name != "hook-secret" ||
		time.Since(list.Secrets[1].UpdatedAt) > time.Hour || list.Secrets[1].UpdatedAt.IsZero() {
		t.Fatalf("secret list --json: %s", listed)
	}
	table := srv.MustCLI(t, "secret", "list")
	for _, v := range []string{listed, table} {
		if strings.Contains(v, "whsec-from-stdin") || strings.Contains(v, "sk-fake-a") || strings.Contains(v, "ciphertext") {
			t.Fatalf("secret list shows a value: %s", v)
		}
	}
	if !strings.HasPrefix(table, "NAME") || !strings.Contains(table, "hook-secret") {
		t.Fatalf("secret list: %q", table)
	}

	// A dry run deletes nothing; then the delete writes a change of kind secret.
	if out := srv.MustCLI(t, "secret", "delete", "hook-secret", "--dry-run"); out != "dry run: secret hook-secret would be deleted; nothing was written\n" {
		t.Fatalf("secret delete --dry-run: %q", out)
	}
	if _, err := srv.Store.GetSecret(ctx, "demo", "hook-secret"); err != nil {
		t.Fatalf("a dry run deleted the secret: %v", err)
	}
	if out := srv.MustCLI(t, "secret", "delete", "hook-secret", "--reason", "old"); !strings.HasPrefix(out, "secret hook-secret deleted (change ") {
		t.Fatalf("secret delete: %q", out)
	}
	if _, err := srv.Store.GetSecret(ctx, "demo", "hook-secret"); err == nil {
		t.Fatal("the secret is still stored after its delete")
	}
	changes, err := srv.Store.ListChanges(ctx, "demo", core.KindSecret, "hook-secret", 0, 1)
	if err != nil || len(changes) != 1 {
		t.Fatalf("the delete's change: %+v %v", changes, err)
	}
	var before any
	if c := changes[0]; json.Unmarshal(c.Before, &before) != nil || !sameJSON(t, before, `{"name":"hook-secret"}`) ||
		c.After != nil || c.Reason != "old" || c.Version != 2 {
		t.Fatalf("the delete's change: %+v", c)
	}
	_, stderr, code := srv.CLI(t, "secret", "delete", "hook-secret")
	if code != 5 || !strings.HasPrefix(stderr, "error: not_found: ") {
		t.Fatalf("delete of a missing secret: exit %d, %q", code, stderr)
	}

	// A secret in use is kept: a vendor's key_ref, and the settings' webhook_secret_ref.
	for _, dry := range []string{"", "--dry-run"} {
		args := []string{"secret", "delete", "fake-a"}
		if dry != "" {
			args = append(args, dry)
		}
		_, stderr, code = srv.CLI(t, args...)
		if code != 5 || !strings.Contains(stderr, "error: conflict: secret fake-a is still used by vendor fake-a (key_ref)") {
			t.Fatalf("secret delete fake-a %s: exit %d, %q", dry, code, stderr)
		}
	}
	srv.MustCLI(t, "secret", "set", "hook-2", "--value", "whsec-2")
	if resp, body := srv.Do(t, "PUT", "/admin/v1/objects/settings/project", `{"spec":{"webhook_secret_ref":"hook-2"}}`, core.HeaderReason, "test"); resp.StatusCode != http.StatusOK {
		t.Fatalf("settings: %d %s", resp.StatusCode, body)
	}
	for _, q := range []string{"", "?dry_run=true"} {
		resp, body := srv.Do(t, "DELETE", "/admin/v1/secrets/hook-2"+q, "", core.HeaderReason, "test")
		wantError(t, resp, body, http.StatusConflict, "conflict", "secret hook-2 is still used by settings project (webhook_secret_ref)")
	}
	if _, err := srv.Store.GetSecret(ctx, "demo", "fake-a"); err != nil {
		t.Fatalf("secret fake-a after the refused deletes: %v", err)
	}
	// A vendor this binary cannot decode still counts, on a dry run as on the delete.
	refsCorrupt(t, srv, core.KindVendor, "fake-a")
	for _, q := range []string{"", "?dry_run=true"} {
		resp, body := srv.Do(t, "DELETE", "/admin/v1/secrets/fake-a"+q, "", core.HeaderReason, "test")
		wantError(t, resp, body, http.StatusConflict, "conflict", "secret fake-a is still used by vendor fake-a (key_ref)")
	}

	// Listing and deleting secrets needs the admin role.
	read, _ := rolesNewKey(t, srv, "reader", core.RoleRead)
	resp, body := srv.Do(t, "GET", "/admin/v1/secrets", "", rolesAs(read)...)
	wantError(t, resp, body, http.StatusForbidden, "forbidden", "")
	resp, body = srv.Do(t, "DELETE", "/admin/v1/secrets/hook-2", "", rolesAs(read, core.HeaderReason, "test")...)
	wantError(t, resp, body, http.StatusForbidden, "forbidden", "")
}

// A secret write answers the vendors whose key_ref names the secret. When none does but a vendor has the secret's
// name, its key_ref is empty or names another secret, so it never sends the value: the answer warns, on a dry run
// too, and the CLI prints the warning.
func TestSecretPutNamesItsVendors(t *testing.T) {
	srv := refsSlice(t) // vendor fake-a's key is secret fake-a
	var spec map[string]any
	if err := json.Unmarshal([]byte(mappedJudgeX(t, "https://api.judge-x.example", false)), &spec); err != nil {
		t.Fatal(err)
	}
	delete(spec, "key_ref")
	noRef, _ := json.Marshal(spec)
	put(t, srv, "vendor", "v", string(noRef))
	spec["key_ref"] = "other"
	otherRef, _ := json.Marshal(spec)
	put(t, srv, "vendor", "w", string(otherRef))

	answer := func(path string) (vendors []string, warning string, dryRun bool) {
		t.Helper()
		resp, body := srv.Do(t, "PUT", path, `{"value":"k-1"}`, core.HeaderReason, "test")
		var ans struct {
			Change  *core.Change `json:"change"`
			Vendors []string     `json:"vendors"`
			Warning *string      `json:"warning"`
		}
		if resp.StatusCode != http.StatusOK || json.Unmarshal(body, &ans) != nil || ans.Vendors == nil {
			t.Fatalf("PUT %s: %d %s", path, resp.StatusCode, body)
		}
		if ans.Warning != nil {
			warning = *ans.Warning
			if warning == "" {
				t.Fatalf("PUT %s: an empty warning: %s", path, body)
			}
		}
		return ans.Vendors, warning, ans.Change != nil
	}
	const noKeyRef = "vendor v has no key_ref, so it sends no key: set its key_ref to v to send this secret"
	for _, c := range []struct {
		path, warning string
		vendors       []string
		dryRun        bool
	}{
		{"/admin/v1/secrets/fake-a", "", []string{"fake-a"}, false},
		{"/admin/v1/secrets/hook-secret", "", []string{}, false},
		{"/admin/v1/secrets/v", noKeyRef, []string{}, false},
		{"/admin/v1/secrets/v?dry_run=true", noKeyRef, []string{}, true},
		{"/admin/v1/secrets/w", "vendor w sends secret other as its key, not w: set its key_ref to w to send this secret", []string{}, false},
	} {
		vendors, warning, dryRun := answer(c.path)
		if !slices.Equal(vendors, c.vendors) || warning != c.warning || dryRun != c.dryRun {
			t.Errorf("PUT %s: vendors %q, warning %q, dry run %v; want %q, %q, %v", c.path, vendors, warning, dryRun, c.vendors, c.warning, c.dryRun)
		}
	}
	if out := srv.MustCLI(t, "vendor", "key", "set", "v", "--value", "k-2"); out != "key stored\nwarn: "+noKeyRef+"\n" {
		t.Errorf("vendor key set v: %q", out)
	}
	if out := srv.MustCLI(t, "secret", "set", "v", "--value", "k-3", "--dry-run"); out != "dry run: secret v would be version 3; nothing was written\nwarn: "+noKeyRef+"\n" {
		t.Errorf("secret set v --dry-run: %q", out)
	}
	if out := srv.MustCLI(t, "vendor", "key", "set", "fake-a", "--value", "sk-fake-a"); out != "key stored\n" {
		t.Errorf("vendor key set fake-a: %q", out)
	}
}
