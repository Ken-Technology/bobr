// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"runtime/debug"
	"strings"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
)

type principalKey struct{}

// PrincipalFrom returns the principal the key check put on ctx.
func PrincipalFrom(ctx context.Context) (core.Principal, bool) {
	p, ok := ctx.Value(principalKey{}).(core.Principal)
	return p, ok
}

// principal is PrincipalFrom for a handler behind a key check; it returns the zero Principal when there is none.
func principal(r *http.Request) core.Principal {
	p, _ := PrincipalFrom(r.Context())
	return p
}

// wrap is the per-route chain: recover a panic (500 internal, logged), check the key unless rt.Role is RoleNone,
// then the route's role (checkRole, on the route budgetGrantRoute or promptsGrantRoute lowers for a grant) and a
// bound key's tenant query (boundQuery), call rt.Handler, then log one line.
func (a *API) wrap(rt Route) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		rec := &recorder{ResponseWriter: w}
		var p core.Principal
		defer func() {
			if v := recover(); v != nil {
				if v == http.ErrAbortHandler {
					panic(v)
				}
				// The type and the stack only: the value might hold request text.
				a.p.Log.Error("panic", "route", rt.Pattern, "type", fmt.Sprintf("%T", v), "stack", string(debug.Stack()))
				if rec.status == 0 {
					writeError(rec, rt.Format, http.StatusInternalServerError, "internal", "internal error; the server log has the details")
				}
			}
			if rec.err != nil {
				a.p.Log.Error("answer not written", "route", rt.Pattern, "status", rec.code(), "err", rec.err)
			}
			// Never a query string, a header value or a body.
			a.p.Log.Info("http", "method", r.Method, "route", rt.Pattern, "status", rec.code(),
				"ms", time.Since(start).Milliseconds(), "project", p.Project, "key", p.Name)
		}()
		// Canceled when the handler returns, which is when readCallBody gives a body's share of the budget back.
		ctx, cancel := context.WithCancel(r.Context())
		defer cancel()
		if rt.Role != RoleNone {
			var ok bool
			if p, ok = a.authenticate(rec, r, rt.Format); !ok {
				return
			}
			if !a.checkRole(rec, promptsGrantRoute(r, budgetGrantRoute(r, rt, p), p), p) { // budgets, rate limits, prompts: a grant opens its routes
				return
			}
			if !boundQuery(rec, r, rt, p) { // tenancy: a bound key's tenant query, on the routes that take one
				return
			}
			ctx = context.WithValue(ctx, principalKey{}, p)
		}
		rt.Handler(rec, r.WithContext(ctx))
	})
}

// keyCheckWarnEvery is how often, at most, the key check logs that it served a key from memory.
const keyCheckWarnEvery = time.Minute

// authenticate finds the request's key. It writes the 401 itself and returns false when there is no valid key.
//
// The registry's memory holds every live key once its first load is done, and a key it does not hold then is
// refused without a query. A key it holds is checked against the database on each request, because memory learns
// of a revoke on another process only at its next poll: so a revoke answered by any process stops the key on every
// process at once. The lookups run in batches (keyLookups): one query on the unique index of api_keys.sha256 looks
// up every key the waiting requests send, one query at a time, on the store's own key connections, so a busy pool
// does not delay it. A request only takes the answer of a batch that started after it arrived, so the guarantee
// holds under any load. A key the database says is not live is dropped from memory for good
// (registry.Memory.Forget), so the process keeps refusing it even if the database stops answering before its next
// poll. A request whose client goes away while it waits is refused (499), never served from memory.
//
// When a batch fails or takes longer than keyCheckTimeout, its requests are served from memory, so a database
// outage does not take the API down, and a warning is logged at most once every keyCheckWarnEvery. The key check
// then skips the lookup of every key memory holds for keyCheckPause and serves them from memory, so a database that
// hangs does not add the timeout to every request: a key revoked on another process and not read here since keeps
// working on this process until the pause ends and a lookup answers. Until the first load is done, a key memory
// does not hold goes to the database too, pause or not; a database that cannot answer then is 503 unavailable with
// Retry-After: 1, which a client treats as the gateway being down, never as a bad key.
func (a *API) authenticate(w http.ResponseWriter, r *http.Request, f ErrorFormat) (core.Principal, bool) {
	key := bearer(r)
	if key == "" && f == FormatAnthropic {
		key = strings.TrimSpace(r.Header.Get("x-api-key"))
	}
	if key == "" && f == FormatLangfuse {
		// Langfuse SDKs send the key as the Basic auth password; the user name is their public key.
		if _, password, ok := r.BasicAuth(); ok {
			key = strings.TrimSpace(password)
		}
	}
	if key == "" {
		msg := "missing API key"
		// The web app's session, on admin routes only, and never for a request that sent Authorization, even empty.
		if len(r.Header.Values("Authorization")) == 0 && strings.HasPrefix(r.URL.Path, "/admin/") {
			p, ok, err := a.fromSession(r)
			if err != nil {
				writeError(w, f, http.StatusForbidden, "forbidden", err.Error())
				return core.Principal{}, false
			}
			if ok {
				return p, true
			}
			if a.p.OIDC != nil {
				msg = "sign in or send an API key"
			}
		}
		writeError(w, f, http.StatusUnauthorized, "unauthorized", msg)
		return core.Principal{}, false
	}
	hash := hashKey(key)
	k, found, known := a.p.Registry.Key(hash)
	switch {
	case found && a.lookups.paused():
		// A batch failed less than keyCheckPause ago: serve the key from memory, with no lookup.
	case found || !known:
		held := found
		fromStore, err := a.lookups.get(r.Context(), hash)
		switch {
		case err == nil:
			k, found = *fromStore, fromStore.RevokedAt == nil
		case errors.Is(err, core.ErrNotFound):
			found = false
		case r.Context().Err() != nil:
			// The client went away before the lookup answered: no answer from memory, which may be stale.
			writeError(w, f, 499, "canceled", "the request was canceled")
			return core.Principal{}, false
		case held:
			if a.lookups.warn() {
				a.p.Log.Warn("key check: the database did not answer; serving the key this process holds, which may have been revoked on another process",
					"err", err)
			}
		default:
			a.p.Log.Warn("key check: the database did not answer", "err", err)
			w.Header().Set("Retry-After", "1")
			writeError(w, f, http.StatusServiceUnavailable, "unavailable", "bobr cannot check keys right now; try again")
			return core.Principal{}, false
		}
		if held && !found {
			a.p.Registry.Forget(hash) // fail closed: memory never serves it again, not even while the database is down
		}
	}
	if !found {
		writeError(w, f, http.StatusUnauthorized, "unauthorized", "invalid API key")
		return core.Principal{}, false
	}
	// In memory: KeyUseJob writes it, and the first use this process sees of a key is written now, off the request.
	if a.keyUse.accept(k.ID, a.p.Clock.Now()) {
		go a.writeFirstKeyUse()
	}
	return core.Principal{Project: k.Project, Name: k.Name, Kind: "key", Role: k.Role, Tenant: k.Tenant, Grants: k.Grants}, true
}

// bearer returns the token of "Authorization: Bearer <token>", or "".
func bearer(r *http.Request) string {
	scheme, token, ok := strings.Cut(r.Header.Get("Authorization"), " ")
	if !ok || !strings.EqualFold(scheme, "Bearer") {
		return ""
	}
	return strings.TrimSpace(token)
}

const base62 = "0123456789ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz"

// newKey makes a key: plaintext "bobr_" + 40 base62 chars from crypto/rand (rejection sampling, no modulo bias),
// prefix = plaintext[:12], sha256Hex = lowercase hex SHA-256 of the plaintext.
func newKey() (plaintext, prefix, sha256Hex string, err error) {
	out := make([]byte, 0, 40)
	buf := make([]byte, 64)
	for len(out) < 40 {
		if _, err := rand.Read(buf); err != nil {
			return "", "", "", err
		}
		for _, b := range buf {
			// 248 is the largest multiple of 62 that fits in a byte: drop
			// bytes at or above it so every character is equally likely.
			if b >= 248 || len(out) == 40 {
				continue
			}
			out = append(out, base62[b%62])
		}
	}
	plaintext = core.KeyPrefix + string(out)
	return plaintext, plaintext[:12], hashKey(plaintext), nil
}

func hashKey(plaintext string) string {
	sum := sha256.Sum256([]byte(plaintext))
	return hex.EncodeToString(sum[:])
}

// recorder remembers the status a handler wrote, and an answer writeJSON could not write, for the log line.
type recorder struct {
	http.ResponseWriter
	status int
	err    error
}

func (r *recorder) WriteHeader(code int) {
	if r.status == 0 {
		r.status = code
	}
	r.ResponseWriter.WriteHeader(code)
}

func (r *recorder) Write(b []byte) (int, error) {
	if r.status == 0 {
		r.status = http.StatusOK
	}
	return r.ResponseWriter.Write(b)
}

func (r *recorder) code() int {
	if r.status == 0 {
		return http.StatusOK
	}
	return r.status
}

// Unwrap lets http.ResponseController reach the connection, for streamed answers.
func (r *recorder) Unwrap() http.ResponseWriter { return r.ResponseWriter }

// Flush sends buffered data now.
func (r *recorder) Flush() {
	if f, ok := r.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}
