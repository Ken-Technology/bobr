// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Package config reads the server config from the environment.
package config

import (
	"encoding/base64"
	"errors"
	"math"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// Config is the server config. Load trims spaces around every value.
type Config struct {
	DatabaseURL    string // BOBR_DATABASE_URL, required by `bobr serve`
	Listen         string // BOBR_LISTEN, default ":8080"
	MasterKey      []byte // BOBR_MASTER_KEY, base64 of 32 bytes; required by `bobr serve`
	BootstrapToken string // BOBR_BOOTSTRAP_TOKEN, optional
	LogLevel       string // BOBR_LOG_LEVEL, default "info"; one of debug, info, warn, error
	// BOBR_PUBLIC_URL, used for sign-in redirects; an http or https URL. Required when BOBR_OIDC_ISSUER is set,
	// and then an https URL with no path, or http on localhost (see signInURL).
	PublicURL string
	// BOBR_SHUTDOWN_TIMEOUT, a Go duration such as "120s" or "5m", default 120s: how long a stopping
	// `bobr serve` waits for the calls in flight before it cuts them off.
	ShutdownTimeout time.Duration
	// BOBR_STREAM_IDLE_TIMEOUT, a Go duration such as "60s" or "2m", default 60s: the longest a streamed
	// answer may go without a chunk from its vendor before the attempt ends with timeout.
	StreamIdleTimeout time.Duration
	// BOBR_OUTBOUND_PRIVATE, "allow" (the default) or "deny": whether vendor and webhook URLs may reach
	// loopback and private addresses. Link-local and cloud metadata addresses are refused either way.
	OutboundPrivate string
	// BOBR_BODY_BUDGET, bytes with an optional MiB or GiB suffix ("512MiB", "2GiB"), default 512 MiB,
	// at least 32 MiB: the most bytes of call request bodies the process holds at once.
	BodyBudget int64
	// BOBR_LEDGER_SPILL, default <user cache folder>/bobr/ledger-<port of BOBR_LISTEN>.ndjson: the file for call
	// rows the database cannot take yet. They are written to the database later, also by the next process on
	// this file. With port 0 the default is "": each process spills to a temporary folder of its own.
	LedgerSpill string
	// BOBR_KEY_CHECK_CONNS, a whole number from 1 to 100, default 2: the most connections each process holds for
	// the key check, beside its pool. Requests with the same key share one lookup; lookups of different keys
	// each take one of these connections for about a round trip.
	KeyCheckConns int

	// OpenID Connect sign-in for the web app, all optional. With no issuer,
	// sign-in is off. Setting the client id, the client secret or the domains
	// without an issuer is an error, and so is an issuer without a client id
	// or without BOBR_PUBLIC_URL.
	OIDCIssuer       string   // BOBR_OIDC_ISSUER, an http or https URL
	OIDCClientID     string   // BOBR_OIDC_CLIENT_ID
	OIDCClientSecret string   // BOBR_OIDC_CLIENT_SECRET
	AllowedDomains   []string // BOBR_OIDC_ALLOWED_DOMAINS, comma-separated, lowercased; email domains that may sign in, empty means any

	// BOBR_CATALOG_DIR: the folder file catalog sources read; "" means no file source can run.
	CatalogDir string
	// BOBR_CATALOG_ADMIN_PROJECT: the project whose catalog_source objects set the shared
	// sources; "" means the oldest project.
	CatalogAdminProject string
	// BOBR_CATALOG_OFFLINE: true fetches no public catalog; the embedded seed still loads.
	CatalogOffline bool

	// BOBR_BATCH_TICK, a Go duration, default 10s, at least 1s: how often the batch scheduler runs a round.
	BatchTick time.Duration
	// BOBR_BATCH_WORKERS, a whole number, default 32, at least 1: sync and flex batch rows one process runs at once.
	BatchWorkers int

	// adapters:

	// BOBR_MEDIA_MAX_BYTES, a size like "100MiB", default 100 MiB or BOBR_BODY_BUDGET when that is smaller,
	// at least 1 MiB and at most BOBR_BODY_BUDGET: the largest body a media route reads.
	MediaMaxBytes int64
	// BOBR_SPEECH_MAX_BYTES, a size like "25MiB", default 25 MiB, from 1 MiB to 1 GiB: the largest speech answer bobr buffers.
	SpeechMaxBytes int64
	// BOBR_MEDIA_FETCH, "on" (the default) or "off": whether bobr fetches a media URL for a vendor that needs the bytes.
	MediaFetchOff bool
}

// The defaults of the batch variables. A Config built by hand, as tests do, leaves both 0: wire.go reads 0 as
// these.
const (
	DefaultBatchTick    = 10 * time.Second
	DefaultBatchWorkers = 32
)

// DefaultKeyCheckConns is BOBR_KEY_CHECK_CONNS when it is unset. A Config built by hand leaves KeyCheckConns 0,
// which the store reads as the same default (store.DefaultKeyConns).
const DefaultKeyCheckConns = 2

// Load reads the environment. It returns an error that names every missing or malformed variable at once.
func Load(getenv func(string) string) (Config, error) {
	var problems []string
	get := func(name string) string { return strings.TrimSpace(getenv(name)) }

	c := Config{
		DatabaseURL:      get("BOBR_DATABASE_URL"),
		Listen:           get("BOBR_LISTEN"),
		BootstrapToken:   get("BOBR_BOOTSTRAP_TOKEN"),
		LogLevel:         get("BOBR_LOG_LEVEL"),
		PublicURL:        get("BOBR_PUBLIC_URL"),
		LedgerSpill:      get("BOBR_LEDGER_SPILL"),
		OIDCIssuer:       get("BOBR_OIDC_ISSUER"),
		OIDCClientID:     get("BOBR_OIDC_CLIENT_ID"),
		OIDCClientSecret: get("BOBR_OIDC_CLIENT_SECRET"),
	}

	if c.DatabaseURL == "" {
		problems = append(problems, "BOBR_DATABASE_URL is required")
	}

	switch key := get("BOBR_MASTER_KEY"); {
	case key == "":
		problems = append(problems, "BOBR_MASTER_KEY is required")
	default:
		b, err := base64.StdEncoding.DecodeString(key)
		if err != nil || len(b) != 32 {
			problems = append(problems, "BOBR_MASTER_KEY must be the base64 of 32 bytes (try: openssl rand -base64 32)")
		}
		c.MasterKey = b
	}

	if c.Listen == "" {
		c.Listen = ":8080"
	}
	if _, port, err := net.SplitHostPort(c.Listen); err != nil {
		problems = append(problems, "BOBR_LISTEN must be a host and port, like :8080 or 127.0.0.1:8080")
	} else if c.LedgerSpill == "" && port != "0" {
		c.LedgerSpill = ledgerSpill(port)
	}

	c.KeyCheckConns = DefaultKeyCheckConns
	if v := get("BOBR_KEY_CHECK_CONNS"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 || n > 100 {
			problems = append(problems, "BOBR_KEY_CHECK_CONNS must be a whole number from 1 to 100")
		}
		c.KeyCheckConns = n
	}

	switch c.LogLevel {
	case "":
		c.LogLevel = "info"
	case "debug", "info", "warn", "error":
	default:
		problems = append(problems, "BOBR_LOG_LEVEL must be one of debug, info, warn, error")
	}

	c.ShutdownTimeout = 120 * time.Second
	if v := get("BOBR_SHUTDOWN_TIMEOUT"); v != "" {
		d, err := time.ParseDuration(v)
		if err != nil || d <= 0 {
			problems = append(problems, "BOBR_SHUTDOWN_TIMEOUT must be a duration above 0, like 120s or 5m")
		}
		c.ShutdownTimeout = d
	}

	c.StreamIdleTimeout = 60 * time.Second
	if v := get("BOBR_STREAM_IDLE_TIMEOUT"); v != "" {
		d, err := time.ParseDuration(v)
		if err != nil || d <= 0 {
			problems = append(problems, "BOBR_STREAM_IDLE_TIMEOUT must be a duration above 0, like 60s or 2m")
		}
		c.StreamIdleTimeout = d
	}

	switch c.OutboundPrivate = get("BOBR_OUTBOUND_PRIVATE"); c.OutboundPrivate {
	case "":
		c.OutboundPrivate = "allow"
	case "allow", "deny":
	default:
		problems = append(problems, "BOBR_OUTBOUND_PRIVATE must be allow or deny")
	}

	c.BodyBudget = 512 << 20
	if v := get("BOBR_BODY_BUDGET"); v != "" {
		var ok bool
		if c.BodyBudget, ok = size(v); !ok || c.BodyBudget < 32<<20 {
			problems = append(problems, "BOBR_BODY_BUDGET must be a size of at least 32MiB, in bytes or with a MiB or GiB suffix, like 512MiB")
		}
	}

	// adapters: the media limits and the media fetch.
	c.MediaMaxBytes = min(100<<20, c.BodyBudget)
	if v := get("BOBR_MEDIA_MAX_BYTES"); v != "" {
		var ok bool
		if c.MediaMaxBytes, ok = size(v); !ok || c.MediaMaxBytes < 1<<20 || c.MediaMaxBytes > c.BodyBudget {
			problems = append(problems, "BOBR_MEDIA_MAX_BYTES must be a size of at least 1MiB and at most BOBR_BODY_BUDGET, in bytes or with a MiB or GiB suffix, like 100MiB")
		}
	}
	c.SpeechMaxBytes = 25 << 20
	if v := get("BOBR_SPEECH_MAX_BYTES"); v != "" {
		var ok bool
		if c.SpeechMaxBytes, ok = size(v); !ok || c.SpeechMaxBytes < 1<<20 || c.SpeechMaxBytes > 1<<30 {
			problems = append(problems, "BOBR_SPEECH_MAX_BYTES must be a size from 1MiB to 1GiB, in bytes or with a MiB or GiB suffix, like 25MiB")
		}
	}
	switch get("BOBR_MEDIA_FETCH") {
	case "", "on":
	case "off":
		c.MediaFetchOff = true
	default:
		problems = append(problems, "BOBR_MEDIA_FETCH must be on or off")
	}

	if c.PublicURL != "" && !httpURL(c.PublicURL) {
		problems = append(problems, "BOBR_PUBLIC_URL must be an http or https URL")
	}

	for _, d := range strings.Split(get("BOBR_OIDC_ALLOWED_DOMAINS"), ",") {
		d = strings.ToLower(strings.TrimSpace(d))
		if d == "" {
			continue
		}
		if !domain(d) {
			problems = append(problems, "BOBR_OIDC_ALLOWED_DOMAINS must be comma-separated domains like example.com")
			break
		}
		c.AllowedDomains = append(c.AllowedDomains, d)
	}

	switch {
	case c.OIDCIssuer != "":
		if !httpURL(c.OIDCIssuer) {
			problems = append(problems, "BOBR_OIDC_ISSUER must be an http or https URL")
		}
		if c.OIDCClientID == "" {
			problems = append(problems, "BOBR_OIDC_CLIENT_ID is required when BOBR_OIDC_ISSUER is set")
		}
		switch {
		case c.PublicURL == "":
			problems = append(problems, "BOBR_PUBLIC_URL is required when BOBR_OIDC_ISSUER is set")
		case httpURL(c.PublicURL) && !signInURL(c.PublicURL):
			problems = append(problems, "BOBR_PUBLIC_URL must be an https URL with no path (http only on localhost) when sign-in is on: the sign-in cookies need it")
		}
	case c.OIDCClientID != "" || c.OIDCClientSecret != "" || len(c.AllowedDomains) > 0:
		problems = append(problems, "BOBR_OIDC_ISSUER is required when BOBR_OIDC_CLIENT_ID, BOBR_OIDC_CLIENT_SECRET or BOBR_OIDC_ALLOWED_DOMAINS is set")
	}

	// The model catalog.
	c.CatalogDir = get("BOBR_CATALOG_DIR")
	if c.CatalogDir != "" && !filepath.IsAbs(c.CatalogDir) {
		problems = append(problems, "BOBR_CATALOG_DIR must be an absolute path")
	}
	c.CatalogAdminProject = get("BOBR_CATALOG_ADMIN_PROJECT")
	if c.CatalogAdminProject != "" && !projectName(c.CatalogAdminProject) {
		problems = append(problems, "BOBR_CATALOG_ADMIN_PROJECT must be a project name: lowercase letters and digits, then also . _ -, at most 128 bytes")
	}
	if v := get("BOBR_CATALOG_OFFLINE"); v != "" {
		b, err := strconv.ParseBool(v)
		if err != nil {
			problems = append(problems, "BOBR_CATALOG_OFFLINE must be true or false")
		}
		c.CatalogOffline = b
	}

	// The batch scheduler.
	c.BatchTick = DefaultBatchTick
	if v := get("BOBR_BATCH_TICK"); v != "" {
		d, err := time.ParseDuration(v)
		if err != nil || d < time.Second {
			problems = append(problems, "BOBR_BATCH_TICK must be a duration of at least 1s, like 10s")
		}
		c.BatchTick = d
	}
	c.BatchWorkers = DefaultBatchWorkers
	if v := get("BOBR_BATCH_WORKERS"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 {
			problems = append(problems, "BOBR_BATCH_WORKERS must be a whole number of at least 1")
		}
		c.BatchWorkers = n
	}

	if len(problems) > 0 {
		return Config{}, errors.New("config: " + strings.Join(problems, "; "))
	}
	return c, nil
}

// ledgerSpill is the default spill file: <user cache folder>/bobr/ledger-<port>.ndjson. That folder is this
// user's, so no other user on the host can put rows in it for the next start to write, and it survives a
// reboot where the temp folder may not. The temp folder is the fallback for a user with no cache folder.
func ledgerSpill(port string) string {
	dir, err := os.UserCacheDir()
	if err != nil {
		dir = os.TempDir()
	}
	return filepath.Join(dir, "bobr", "ledger-"+port+".ndjson")
}

// size reads a byte count: digits, then optionally MiB or GiB.
func size(s string) (int64, bool) {
	unit := int64(1)
	for suffix, u := range map[string]int64{"MiB": 1 << 20, "GiB": 1 << 30} {
		if num, ok := strings.CutSuffix(s, suffix); ok {
			s, unit = num, u
		}
	}
	n, err := strconv.ParseInt(s, 10, 64)
	if err != nil || n < 0 || n > math.MaxInt64/unit {
		return 0, false
	}
	return n * unit, true
}

func httpURL(s string) bool {
	u, err := url.Parse(s)
	return err == nil && (u.Scheme == "http" || u.Scheme == "https") && u.Host != ""
}

// signInURL reports whether the sign-in cookies work under the public URL s. They are Secure, which a
// browser drops on plain http except to localhost, and scoped to the path /auth/, which a callback
// under another path (/bobr/auth/callback) does not match. A query or fragment, even an empty one, would end
// up in front of /auth/callback in the redirect URI.
func signInURL(s string) bool {
	u, err := url.Parse(s)
	if err != nil || (u.Path != "" && u.Path != "/") || strings.ContainsAny(s, "?#") {
		return false
	}
	switch strings.ToLower(u.Hostname()) {
	case "localhost", "127.0.0.1", "::1":
		return true
	}
	return u.Scheme == "https"
}

// domain reports whether s is a lowercase domain name with at least two labels.
func domain(s string) bool {
	labels := strings.Split(s, ".")
	if len(s) > 253 || len(labels) < 2 {
		return false
	}
	for _, l := range labels {
		if l == "" || len(l) > 63 || l[0] == '-' || l[len(l)-1] == '-' {
			return false
		}
		for i := 0; i < len(l); i++ {
			if c := l[i]; !(c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '-') {
				return false
			}
		}
	}
	return true
}

// projectName reports whether s is a project name: 1 to 128 bytes of lowercase letters and digits, then also
// ".", "_" and "-". It is the rule of core.ValidName, written here because config does not import core.
func projectName(s string) bool {
	if len(s) == 0 || len(s) > 128 {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c >= 'a' && c <= 'z', c >= '0' && c <= '9':
		case i > 0 && (c == '.' || c == '_' || c == '-'):
		default:
			return false
		}
	}
	return true
}
