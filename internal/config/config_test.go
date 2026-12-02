// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package config

import (
	"bytes"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

// key32 is the base64 of 32 bytes of 0x01.
const key32 = "AQEBAQEBAQEBAQEBAQEBAQEBAQEBAQEBAQEBAQEBAQE="

func env(m map[string]string) func(string) string {
	return func(k string) string { return m[k] }
}

func TestLoadEmptyNamesEveryMissingVariable(t *testing.T) {
	_, err := Load(env(nil))
	if err == nil {
		t.Fatal("Load with an empty environment succeeded")
	}
	for _, name := range []string{"BOBR_DATABASE_URL", "BOBR_MASTER_KEY"} {
		if !strings.Contains(err.Error(), name) {
			t.Errorf("error %q does not name %s", err, name)
		}
	}
}

func TestLoadDefaults(t *testing.T) {
	c, err := Load(env(map[string]string{
		"BOBR_DATABASE_URL": "postgres://u:p@localhost:5432/bobr",
		"BOBR_MASTER_KEY":   key32,
	}))
	if err != nil {
		t.Fatal(err)
	}
	if c.Listen != ":8080" || c.LogLevel != "info" {
		t.Errorf("defaults: Listen=%q LogLevel=%q", c.Listen, c.LogLevel)
	}
	if !bytes.Equal(c.MasterKey, bytes.Repeat([]byte{1}, 32)) {
		t.Errorf("MasterKey = %x", c.MasterKey)
	}
	if c.BootstrapToken != "" || c.PublicURL != "" {
		t.Errorf("optional values set: %+v", c)
	}
	suffix := string(filepath.Separator) + filepath.Join("bobr", "ledger-8080.ndjson")
	if !strings.HasSuffix(c.LedgerSpill, suffix) || !filepath.IsAbs(c.LedgerSpill) {
		t.Errorf("LedgerSpill = %q, want <user cache folder>/bobr/ledger-8080.ndjson", c.LedgerSpill)
	}
}

func TestLoadAll(t *testing.T) {
	c, err := Load(env(map[string]string{
		"BOBR_DATABASE_URL":         "postgres://u:p@db:5432/bobr",
		"BOBR_LISTEN":               "127.0.0.1:9090",
		"BOBR_MASTER_KEY":           key32,
		"BOBR_BOOTSTRAP_TOKEN":      "boot",
		"BOBR_LOG_LEVEL":            "debug",
		"BOBR_PUBLIC_URL":           "https://bobr.example.com",
		"BOBR_OIDC_ISSUER":          "https://id.example.com",
		"BOBR_OIDC_CLIENT_ID":       "client",
		"BOBR_OIDC_CLIENT_SECRET":   "secret",
		"BOBR_OIDC_ALLOWED_DOMAINS": " Example.com, ,example.org ",
		"BOBR_SHUTDOWN_TIMEOUT":     "300s",
		"BOBR_STREAM_IDLE_TIMEOUT":  "2m",
		"BOBR_OUTBOUND_PRIVATE":     "deny",
		"BOBR_BODY_BUDGET":          "2GiB",
		"BOBR_LEDGER_SPILL":         "/var/lib/bobr/ledger.ndjson",
	}))
	if err != nil {
		t.Fatal(err)
	}
	want := Config{
		ShutdownTimeout:   5 * time.Minute,
		StreamIdleTimeout: 2 * time.Minute,
		OutboundPrivate:   "deny",
		BodyBudget:        2 << 30,
		LedgerSpill:       "/var/lib/bobr/ledger.ndjson",
		DatabaseURL:       "postgres://u:p@db:5432/bobr",
		Listen:            "127.0.0.1:9090",
		MasterKey:         bytes.Repeat([]byte{1}, 32),
		BootstrapToken:    "boot",
		LogLevel:          "debug",
		PublicURL:         "https://bobr.example.com",
		OIDCIssuer:        "https://id.example.com",
		OIDCClientID:      "client",
		OIDCClientSecret:  "secret",
		AllowedDomains:    []string{"example.com", "example.org"},
		KeyCheckConns:     2,

		// batch: the defaults.
		BatchTick:    10 * time.Second,
		BatchWorkers: 32,

		// adapters: the media defaults.
		MediaMaxBytes:  100 << 20,
		SpeechMaxBytes: 25 << 20,
	}
	if !reflect.DeepEqual(c, want) {
		t.Errorf("got %+v, want %+v", c, want)
	}
}

// The two settings of stopping and of outbound calls have defaults, and a value that is not one is named.
func TestLoadShutdownAndOutbound(t *testing.T) {
	base := map[string]string{"BOBR_DATABASE_URL": "postgres://localhost/bobr", "BOBR_MASTER_KEY": key32}
	c, err := Load(env(base))
	if err != nil || c.ShutdownTimeout != 120*time.Second || c.OutboundPrivate != "allow" {
		t.Fatalf("defaults: %+v %v", c, err)
	}
	for name, bad := range map[string]string{"BOBR_SHUTDOWN_TIMEOUT": "120", "BOBR_OUTBOUND_PRIVATE": "no"} {
		m := map[string]string{name: bad}
		for k, v := range base {
			m[k] = v
		}
		if _, err := Load(env(m)); err == nil || !strings.Contains(err.Error(), name) {
			t.Errorf("%s=%s: error %v", name, bad, err)
		}
	}
	if _, err := Load(env(map[string]string{"BOBR_DATABASE_URL": "x", "BOBR_MASTER_KEY": key32, "BOBR_SHUTDOWN_TIMEOUT": "0s"})); err == nil {
		t.Error("a shutdown timeout of 0 was accepted")
	}
}

// The stream idle timeout is a duration above 0, 60 seconds by default, and a value that is not one is named.
func TestLoadStreamIdleTimeout(t *testing.T) {
	load := func(v string) (Config, error) {
		m := map[string]string{"BOBR_DATABASE_URL": "x", "BOBR_MASTER_KEY": key32}
		if v != "" {
			m["BOBR_STREAM_IDLE_TIMEOUT"] = v
		}
		return Load(env(m))
	}
	if c, err := load(""); err != nil || c.StreamIdleTimeout != 60*time.Second {
		t.Fatalf("default: %v %v", c.StreamIdleTimeout, err)
	}
	if c, err := load("90s"); err != nil || c.StreamIdleTimeout != 90*time.Second {
		t.Fatalf("90s: %v %v", c.StreamIdleTimeout, err)
	}
	for _, bad := range []string{"60", "0s", "-1s", "soon"} {
		if _, err := load(bad); err == nil || !strings.Contains(err.Error(), "BOBR_STREAM_IDLE_TIMEOUT must be a duration above 0, like 60s or 2m") {
			t.Errorf("%q: error %v", bad, err)
		}
	}
}

// The body budget is bytes, MiB or GiB, 512 MiB by default and never below 32 MiB.
func TestLoadBodyBudget(t *testing.T) {
	load := func(v string) (Config, error) {
		return Load(env(map[string]string{"BOBR_DATABASE_URL": "x", "BOBR_MASTER_KEY": key32, "BOBR_BODY_BUDGET": v}))
	}
	for v, want := range map[string]int64{"": 512 << 20, "512MiB": 512 << 20, "1GiB": 1 << 30, "33554432": 32 << 20, " 64MiB ": 64 << 20} {
		if c, err := load(v); err != nil || c.BodyBudget != want {
			t.Errorf("%q: %d %v, want %d", v, c.BodyBudget, err, want)
		}
	}
	for _, v := range []string{"16MiB", "33554431", "512mb", "1.5GiB", "-1GiB", "MiB", "9999999999999GiB"} {
		if _, err := load(v); err == nil || !strings.Contains(err.Error(), "BOBR_BODY_BUDGET") {
			t.Errorf("%q: error %v", v, err)
		}
	}
}

func TestLoadMalformed(t *testing.T) {
	_, err := Load(env(map[string]string{
		"BOBR_DATABASE_URL": "postgres://localhost/bobr",
		"BOBR_MASTER_KEY":   "c2hvcnQ=", // base64 of "short"
		"BOBR_LOG_LEVEL":    "loud",
		"BOBR_PUBLIC_URL":   "bobr.example.com",
	}))
	if err == nil {
		t.Fatal("Load succeeded")
	}
	for _, name := range []string{"BOBR_MASTER_KEY", "BOBR_LOG_LEVEL", "BOBR_PUBLIC_URL"} {
		if !strings.Contains(err.Error(), name) {
			t.Errorf("error %q does not name %s", err, name)
		}
	}
	if strings.Contains(err.Error(), "BOBR_DATABASE_URL") {
		t.Errorf("error %q names BOBR_DATABASE_URL, which is set", err)
	}
}

func TestLoadMasterKeyNotBase64(t *testing.T) {
	_, err := Load(env(map[string]string{
		"BOBR_DATABASE_URL": "postgres://localhost/bobr",
		"BOBR_MASTER_KEY":   "not base64!",
	}))
	if err == nil || !strings.Contains(err.Error(), "BOBR_MASTER_KEY") {
		t.Fatalf("error %v should name BOBR_MASTER_KEY", err)
	}
}

func TestLoadOIDC(t *testing.T) {
	tests := []struct {
		name    string
		env     map[string]string
		wantErr string // "" means valid
	}{
		{"all empty", nil, ""},
		{"issuer, client id and public url", map[string]string{"BOBR_OIDC_ISSUER": "https://id.example.com", "BOBR_OIDC_CLIENT_ID": "c", "BOBR_PUBLIC_URL": "https://bobr.example.com"}, ""},
		{"public url without issuer", map[string]string{"BOBR_PUBLIC_URL": "https://bobr.example.com"}, ""},
		{"issuer without client id", map[string]string{"BOBR_OIDC_ISSUER": "https://id.example.com", "BOBR_PUBLIC_URL": "https://bobr.example.com"}, "BOBR_OIDC_CLIENT_ID is required"},
		{"issuer without public url", map[string]string{"BOBR_OIDC_ISSUER": "https://id.example.com", "BOBR_OIDC_CLIENT_ID": "c"}, "BOBR_PUBLIC_URL is required when BOBR_OIDC_ISSUER is set"},
		{"issuer not a URL", map[string]string{"BOBR_OIDC_ISSUER": "id.example.com", "BOBR_OIDC_CLIENT_ID": "c"}, "BOBR_OIDC_ISSUER must be"},
		{"client id without issuer", map[string]string{"BOBR_OIDC_CLIENT_ID": "c"}, "BOBR_OIDC_ISSUER is required"},
		{"secret without issuer", map[string]string{"BOBR_OIDC_CLIENT_SECRET": "s"}, "BOBR_OIDC_ISSUER is required"},
		{"domains without issuer", map[string]string{"BOBR_OIDC_ALLOWED_DOMAINS": "example.com"}, "BOBR_OIDC_ISSUER is required"},
		{"bad domain", map[string]string{"BOBR_OIDC_ISSUER": "https://id.example.com", "BOBR_OIDC_CLIENT_ID": "c", "BOBR_OIDC_ALLOWED_DOMAINS": "@example.com"}, "BOBR_OIDC_ALLOWED_DOMAINS"},
		{"single-label domain", map[string]string{"BOBR_OIDC_ISSUER": "https://id.example.com", "BOBR_OIDC_CLIENT_ID": "c", "BOBR_OIDC_ALLOWED_DOMAINS": "localhost"}, "BOBR_OIDC_ALLOWED_DOMAINS"},
		// The sign-in cookies are Secure and scoped to /auth/: a path in the URL or plain http on a host
		// a browser does not treat as secure would end every sign-in in ?error=unauthorized.
		{"public url with a path", oidcWith("https://host/bobr/"), publicURLSignIn},
		{"public url on plain http", oidcWith("http://10.0.0.5:8080"), publicURLSignIn},
		{"public url on plain http to a name", oidcWith("http://bobr.example.com"), publicURLSignIn},
		{"public url with a path, no slash", oidcWith("https://host/bobr"), publicURLSignIn},
		// The redirect URI is the URL + "/auth/callback": https://host/?a=b/auth/callback is no callback.
		{"public url with a query", oidcWith("https://host/?a=b"), publicURLSignIn},
		{"public url with a query, no slash", oidcWith("https://host?a=b"), publicURLSignIn},
		{"public url with an empty query", oidcWith("https://host/?"), publicURLSignIn},
		{"public url with a fragment", oidcWith("https://host/#app"), publicURLSignIn},
		{"public url with an empty fragment", oidcWith("https://host/#"), publicURLSignIn},
		{"public url on localhost with a query", oidcWith("http://localhost:8080/?a=b"), publicURLSignIn},
		{"public url https", oidcWith("https://host"), ""},
		{"public url https with a slash", oidcWith("https://host/"), ""},
		{"public url http on localhost", oidcWith("http://localhost:8080"), ""},
		{"public url http on 127.0.0.1", oidcWith("http://127.0.0.1:8080"), ""},
		{"public url http on [::1]", oidcWith("http://[::1]:8080"), ""},
		{"public url with a path, sign-in off", map[string]string{"BOBR_PUBLIC_URL": "http://10.0.0.5:8080/bobr/"}, ""},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			m := map[string]string{"BOBR_DATABASE_URL": "postgres://localhost/bobr", "BOBR_MASTER_KEY": key32}
			for k, v := range tc.env {
				m[k] = v
			}
			_, err := Load(env(m))
			if tc.wantErr == "" {
				if err != nil {
					t.Fatalf("Load: %v", err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("error %v should contain %q", err, tc.wantErr)
			}
		})
	}
}

const publicURLSignIn = "BOBR_PUBLIC_URL must be an https URL with no path (http only on localhost) when sign-in is on: the sign-in cookies need it"

// oidcWith is a sign-in config with publicURL as BOBR_PUBLIC_URL.
func oidcWith(publicURL string) map[string]string {
	return map[string]string{"BOBR_OIDC_ISSUER": "https://id.example.com", "BOBR_OIDC_CLIENT_ID": "c", "BOBR_PUBLIC_URL": publicURL}
}

// The default spill file is in the user's cache folder, not in the temp folder every user on the host can
// write to; the temp folder is only the fallback for a user with no cache folder.
func TestLoadLedgerSpill(t *testing.T) {
	load := func(listen string) (Config, error) {
		return Load(env(map[string]string{"BOBR_DATABASE_URL": "x", "BOBR_MASTER_KEY": key32, "BOBR_LISTEN": listen}))
	}
	tmp, cache := t.TempDir(), t.TempDir()
	t.Setenv("TMPDIR", tmp)
	t.Setenv("XDG_CACHE_HOME", cache)
	dir, err := os.UserCacheDir()
	if err != nil {
		t.Fatal(err)
	}
	c, err := load("127.0.0.1:9191")
	if want := filepath.Join(dir, "bobr", "ledger-9191.ndjson"); err != nil || c.LedgerSpill != want {
		t.Fatalf("LedgerSpill = %q, %v; want %q", c.LedgerSpill, err, want)
	}
	if strings.HasPrefix(c.LedgerSpill, tmp) {
		t.Fatalf("LedgerSpill %q is in the temp folder", c.LedgerSpill)
	}

	// Port 0 is a new port each start: no file to share, each process spills to a folder of its own.
	if c, err := load("127.0.0.1:0"); err != nil || c.LedgerSpill != "" {
		t.Fatalf("with port 0: LedgerSpill = %q, %v; want \"\"", c.LedgerSpill, err)
	}
	if _, err := load("8080"); err == nil || !strings.Contains(err.Error(), "BOBR_LISTEN") {
		t.Fatalf("Load with BOBR_LISTEN=8080 = %v, want an error naming BOBR_LISTEN", err)
	}

	t.Setenv("XDG_CACHE_HOME", "")
	t.Setenv("HOME", "")
	t.Setenv("LocalAppData", "")
	if _, err := os.UserCacheDir(); err == nil {
		t.Skip("this system has a cache folder without HOME")
	}
	if c, err := load(":8080"); err != nil || c.LedgerSpill != filepath.Join(os.TempDir(), "bobr", "ledger-8080.ndjson") {
		t.Fatalf("with no cache folder: LedgerSpill = %q, %v; want it in the temp folder", c.LedgerSpill, err)
	}
}

func TestLoadCatalog(t *testing.T) {
	base := func(extra map[string]string) map[string]string {
		m := map[string]string{"BOBR_DATABASE_URL": "postgres://u:p@db:5432/bobr", "BOBR_MASTER_KEY": key32}
		for k, v := range extra {
			m[k] = v
		}
		return m
	}
	c, err := Load(env(base(nil)))
	if err != nil {
		t.Fatal(err)
	}
	if c.CatalogDir != "" || c.CatalogAdminProject != "" || c.CatalogOffline {
		t.Errorf("unset: CatalogDir=%q CatalogAdminProject=%q CatalogOffline=%v", c.CatalogDir, c.CatalogAdminProject, c.CatalogOffline)
	}

	c, err = Load(env(base(map[string]string{
		"BOBR_CATALOG_DIR":           "/var/lib/bobr/catalog",
		"BOBR_CATALOG_ADMIN_PROJECT": "demo",
		"BOBR_CATALOG_OFFLINE":       "true",
	})))
	if err != nil {
		t.Fatal(err)
	}
	if c.CatalogDir != "/var/lib/bobr/catalog" || c.CatalogAdminProject != "demo" || !c.CatalogOffline {
		t.Errorf("set: CatalogDir=%q CatalogAdminProject=%q CatalogOffline=%v", c.CatalogDir, c.CatalogAdminProject, c.CatalogOffline)
	}

	for name, c := range map[string]struct{ value, want string }{
		"BOBR_CATALOG_DIR":           {"catalog", "BOBR_CATALOG_DIR must be an absolute path"},
		"BOBR_CATALOG_ADMIN_PROJECT": {"Demo", "BOBR_CATALOG_ADMIN_PROJECT must be a project name: lowercase letters and digits, then also . _ -, at most 128 bytes"},
		"BOBR_CATALOG_OFFLINE":       {"yes", "BOBR_CATALOG_OFFLINE must be true or false"},
	} {
		if _, err := Load(env(base(map[string]string{name: c.value}))); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s=%s: error %v, want it to say %q", name, c.value, err, c.want)
		}
	}
}

// The batch scheduler's tick and workers have defaults and limits, and a value outside them is named.
func TestLoadBatch(t *testing.T) {
	load := func(extra map[string]string) (Config, error) {
		m := map[string]string{"BOBR_DATABASE_URL": "postgres://u:p@db:5432/bobr", "BOBR_MASTER_KEY": key32}
		for k, v := range extra {
			m[k] = v
		}
		return Load(env(m))
	}
	c, err := load(nil)
	if err != nil || c.BatchTick != 10*time.Second || c.BatchWorkers != 32 {
		t.Fatalf("defaults: BatchTick=%v BatchWorkers=%d (%v), want 10s and 32", c.BatchTick, c.BatchWorkers, err)
	}
	c, err = load(map[string]string{"BOBR_BATCH_TICK": "2s", "BOBR_BATCH_WORKERS": "4"})
	if err != nil || c.BatchTick != 2*time.Second || c.BatchWorkers != 4 {
		t.Fatalf("set: BatchTick=%v BatchWorkers=%d (%v), want 2s and 4", c.BatchTick, c.BatchWorkers, err)
	}
	const tick, workers = "BOBR_BATCH_TICK must be a duration of at least 1s, like 10s", "BOBR_BATCH_WORKERS must be a whole number of at least 1"
	for _, tc := range []struct{ name, value, want string }{
		{"BOBR_BATCH_TICK", "500ms", tick},
		{"BOBR_BATCH_TICK", "abc", tick},
		{"BOBR_BATCH_TICK", "-5s", tick},
		{"BOBR_BATCH_WORKERS", "0", workers},
		{"BOBR_BATCH_WORKERS", "x", workers},
		{"BOBR_BATCH_WORKERS", "-1", workers},
	} {
		if _, err := load(map[string]string{tc.name: tc.value}); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s=%s: error %v, want it to say %q", tc.name, tc.value, err, tc.want)
		}
	}
}

// The key check's connections default to 2, and a value that is not a whole number from 1 to 100 is named.
func TestLoadKeyCheckConns(t *testing.T) {
	load := func(v string) (Config, error) {
		m := map[string]string{"BOBR_DATABASE_URL": "postgres://u:p@db:5432/bobr", "BOBR_MASTER_KEY": key32}
		if v != "" {
			m["BOBR_KEY_CHECK_CONNS"] = v
		}
		return Load(env(m))
	}
	for v, want := range map[string]int{"": 2, "1": 1, "8": 8, "100": 100} {
		if c, err := load(v); err != nil || c.KeyCheckConns != want {
			t.Errorf("BOBR_KEY_CHECK_CONNS=%q: %d (%v), want %d", v, c.KeyCheckConns, err, want)
		}
	}
	const msg = "BOBR_KEY_CHECK_CONNS must be a whole number from 1 to 100"
	for _, v := range []string{"0", "-1", "101", "x", "2.5"} {
		if _, err := load(v); err == nil || !strings.Contains(err.Error(), msg) {
			t.Errorf("BOBR_KEY_CHECK_CONNS=%s: error %v, want it to say %q", v, err, msg)
		}
	}
}
