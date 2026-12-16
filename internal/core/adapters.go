// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package core

import (
	"errors"
	"fmt"
	"net/url"
	"slices"
	"strings"
	"sync"
)

// AdapterInfo describes one adapter: the types it serves and how its vendors are configured.
type AdapterInfo struct {
	Name string
	// Types are the operation types the adapter serves for every vendor.
	Types []OperationType
	// Served, when set, gives the types one vendor serves, in place of Types (mapped: the keys of its mapping).
	Served func(spec VendorSpec) []OperationType
	// Auth are the auth modes the adapter signs with; "header" is always one of them.
	Auth []string
	// KeyHeader carries the key in header mode when the vendor sets no key_header.
	// "" means Authorization, sent as "Bearer <key>"; another header gets the bare key.
	KeyHeader string
	// Dialects tells whether the adapter reads Target.Dialect.
	Dialects bool
	// FastMode, when set, says why vendor v of the adapter, with dialect d (the vendor's merged with the route
	// entry's), cannot send a route entry's fast mode (RouteVendor.Speed): "" when it can. nil means the adapter
	// never does. The store refuses a fast entry on a vendor that cannot, so no call asks a host for a speed it
	// would not serve.
	FastMode func(v VendorSpec, d Dialect) (whyNot string)
	// BodyFields tells whether the adapter adds Target.ExtraBody to the JSON body it sends, so that a route entry's
	// body (RouteVendor.Body) reaches the vendor. The store refuses an entry's body on a vendor whose adapter does not.
	BodyFields bool
	// Check, when set, runs on a vendor spec of this adapter after the shared checks pass.
	// Its error text is one or more problems, each "field: what is wrong", joined by "; ".
	// DecodeSpec calls it, so it runs on every registry write and on every snapshot load in every process, not
	// only when the vendor is written. Keep it cheap (cache costly work, like compiling expressions and running
	// samples, by a hash of the spec) and never panic: a panic stops the snapshot load, and an error leaves the
	// vendor out of the snapshot.
	Check func(spec VendorSpec) error
}

// The auth modes of VendorSpec.Auth. "" means AuthHeader.
const (
	AuthHeader               = "header"                 // the key in a header: key_header, or the adapter's KeyHeader
	AuthSigV4                = "aws_sigv4"              // AWS Signature Version 4, signed with the key pair in the secret
	AuthGoogleServiceAccount = "google_service_account" // a Google access token minted from the service account JSON in the secret
)

// maxUnwrap is how many Unwrap levels AdapterAs follows.
const maxUnwrap = 8

// authMode is one registered auth mode.
type authMode struct {
	// check reads a secret value for the mode and returns what to store; nil keeps the value as it is.
	check func(spec VendorSpec, value []byte) ([]byte, error)
}

// adapterRegistry holds the adapters and auth modes. Registration happens in init funcs; reads happen at any time.
var adapterRegistry = struct {
	mu       sync.RWMutex
	adapters map[string]AdapterInfo
	auth     map[string]authMode
	// Types and auth modes added for a name before it registers, applied when it does.
	pendingTypes map[string][]OperationType
	pendingAuth  map[string][]string
}{
	adapters:     map[string]AdapterInfo{},
	auth:         map[string]authMode{},
	pendingTypes: map[string][]OperationType{},
	pendingAuth:  map[string][]string{},
}

// RegisterAdapter adds an adapter. It panics on a name ValidName refuses, on a name registered twice, and on a
// type KnownType refuses. Types and auth modes added for the name before it registers are kept and applied.
func RegisterAdapter(info AdapterInfo) {
	if !ValidName(info.Name) {
		panic(fmt.Sprintf("core.RegisterAdapter: invalid adapter name %q", info.Name))
	}
	for _, t := range info.Types {
		if !KnownType(t) {
			panic(fmt.Sprintf("core.RegisterAdapter: adapter %s: unknown type %q", info.Name, t))
		}
	}
	r := &adapterRegistry
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, ok := r.adapters[info.Name]; ok {
		panic(fmt.Sprintf("core.RegisterAdapter: adapter %s is registered twice", info.Name))
	}
	// Each type and auth mode once, in the order first given.
	types := slices.Concat(info.Types, r.pendingTypes[info.Name])
	modes := slices.Concat(info.Auth, []string{AuthHeader}, r.pendingAuth[info.Name])
	info.Types, info.Auth = nil, nil
	for _, t := range types {
		if !slices.Contains(info.Types, t) {
			info.Types = append(info.Types, t)
		}
	}
	for _, mode := range modes {
		if !slices.Contains(info.Auth, mode) {
			info.Auth = append(info.Auth, mode)
		}
	}
	delete(r.pendingTypes, info.Name)
	delete(r.pendingAuth, info.Name)
	r.adapters[info.Name] = info
}

// AddAdapterType adds a type the named adapter serves, once: a repeat is a no-op. A file that adds a type to an
// adapter calls it from its own init func. Called before the adapter registers, the type is applied when it does.
// It panics on a type KnownType refuses.
func AddAdapterType(name string, t OperationType) {
	if !KnownType(t) {
		panic(fmt.Sprintf("core.AddAdapterType: adapter %s: unknown type %q", name, t))
	}
	r := &adapterRegistry
	r.mu.Lock()
	defer r.mu.Unlock()
	if info, ok := r.adapters[name]; ok {
		if !slices.Contains(info.Types, t) {
			info.Types = append(slices.Clone(info.Types), t)
			r.adapters[name] = info
		}
		return
	}
	if !slices.Contains(r.pendingTypes[name], t) {
		r.pendingTypes[name] = append(r.pendingTypes[name], t)
	}
}

// AddAdapterAuth adds an auth mode the named adapter signs with, once: a repeat is a no-op. Called before the
// adapter registers, the mode is applied when it does. It panics on an empty mode.
func AddAdapterAuth(name, mode string) {
	if mode == "" {
		panic(fmt.Sprintf("core.AddAdapterAuth: adapter %s: empty auth mode", name))
	}
	r := &adapterRegistry
	r.mu.Lock()
	defer r.mu.Unlock()
	if info, ok := r.adapters[name]; ok {
		if !slices.Contains(info.Auth, mode) {
			info.Auth = append(slices.Clone(info.Auth), mode)
			r.adapters[name] = info
		}
		return
	}
	if !slices.Contains(r.pendingAuth[name], mode) {
		r.pendingAuth[name] = append(r.pendingAuth[name], mode)
	}
}

// KnownAdapter reports whether name is a registered adapter.
func KnownAdapter(name string) bool {
	_, ok := LookupAdapter(name)
	return ok
}

// LookupAdapter returns the named adapter's info. The slices are copies, so a caller cannot change the registry.
func LookupAdapter(name string) (AdapterInfo, bool) {
	r := &adapterRegistry
	r.mu.RLock()
	defer r.mu.RUnlock()
	info, ok := r.adapters[name]
	if !ok {
		return AdapterInfo{}, false
	}
	return cloneAdapterInfo(info), true
}

// ListAdapters returns every registered adapter's info, sorted by name, as copies.
func ListAdapters() []AdapterInfo {
	r := &adapterRegistry
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make([]AdapterInfo, 0, len(r.adapters))
	for _, name := range sortedKeys(r.adapters) {
		out = append(out, cloneAdapterInfo(r.adapters[name]))
	}
	return out
}

// ServedTypes returns the types a vendor serves: its adapter's Served(spec) when set, else its Types. It is nil
// for an unknown adapter.
func ServedTypes(spec VendorSpec) []OperationType {
	info, ok := LookupAdapter(spec.Adapter)
	if !ok {
		return nil
	}
	if info.Served != nil {
		return info.Served(spec)
	}
	return info.Types
}

// AdapterAs finds the optional interface T on an adapter. It asserts T on ad, then on each Unwrap() result in
// turn, at most 8 levels down, so a wrapper that hides optional interfaces (sessionpin.CacheKeys) still lets
// them be found. The outermost match wins. A nil adapter answers false.
func AdapterAs[T any](ad Adapter) (T, bool) {
	for i := 0; ad != nil; i++ {
		if t, ok := ad.(T); ok {
			return t, true
		}
		u, ok := ad.(interface{ Unwrap() Adapter })
		if !ok || i == maxUnwrap {
			break
		}
		ad = u.Unwrap()
	}
	var zero T
	return zero, false
}

// RegisterAuth adds an auth mode. check reads a secret value for the mode and returns what to store (tasks that
// build a mode parse the JSON and return it compact); nil keeps the value as it is. It panics on an empty mode,
// on header, and on a mode registered twice.
func RegisterAuth(mode string, check func(spec VendorSpec, value []byte) ([]byte, error)) {
	if mode == "" || mode == AuthHeader {
		panic(fmt.Sprintf("core.RegisterAuth: cannot register auth mode %q", mode))
	}
	r := &adapterRegistry
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, ok := r.auth[mode]; ok {
		panic(fmt.Sprintf("core.RegisterAuth: auth mode %s is registered twice", mode))
	}
	r.auth[mode] = authMode{check: check}
}

// KnownAuth reports whether mode is "", header or a registered auth mode.
func KnownAuth(mode string) bool {
	if mode == "" || mode == AuthHeader {
		return true
	}
	r := &adapterRegistry
	r.mu.RLock()
	defer r.mu.RUnlock()
	_, ok := r.auth[mode]
	return ok
}

// CheckSecret checks a vendor's secret value for the vendor's auth mode and returns what to store. Header mode
// returns value unchanged. A mode that is not registered is an error wrapping ErrInvalid, "auth mode <mode> is
// not built".
func CheckSecret(spec VendorSpec, value []byte) ([]byte, error) {
	if spec.Auth == "" || spec.Auth == AuthHeader {
		return value, nil
	}
	r := &adapterRegistry
	r.mu.RLock()
	mode, ok := r.auth[spec.Auth]
	r.mu.RUnlock()
	if !ok {
		return nil, Errorf(ErrInvalid, "auth mode %s is not built", spec.Auth)
	}
	if mode.check == nil {
		return value, nil
	}
	return mode.check(spec, value)
}

func cloneAdapterInfo(info AdapterInfo) AdapterInfo {
	info.Types = slices.Clone(info.Types)
	info.Auth = slices.Clone(info.Auth)
	return info
}

// checkProblems is the error an AdapterInfo.Check returns: the problems joined by "; ", or nil for none.
func checkProblems(p problems) error {
	if len(p) == 0 {
		return nil
	}
	return errors.New(strings.Join(p, "; "))
}

// anthropicAPIURL is the base URL of Anthropic's own API.
const anthropicAPIURL = "https://api.anthropic.com"

// AnthropicAPI reports whether base, a vendor's base URL, is Anthropic's own API: https on api.anthropic.com, at
// its default port, with any path.
func AnthropicAPI(base string) bool {
	u, err := url.Parse(base)
	return err == nil && u.Scheme == "https" && strings.EqualFold(u.Hostname(), "api.anthropic.com") && (u.Port() == "" || u.Port() == "443")
}

// Core registers the two adapters of the foundation, so core's own checks and tests know them. Other adapters
// register from their own packages.
func init() {
	RegisterAdapter(AdapterInfo{
		Name:       "openai",
		Types:      []OperationType{TypeChat, TypeEmbedding, TypeRerank},
		Dialects:   true,
		BodyFields: true,
		// OpenAI has no fast mode; a host that has one says how it takes it in its dialect.
		FastMode: func(_ VendorSpec, d Dialect) string {
			if d.Speed == DialectProviderOptions {
				return ""
			}
			return "a host that has a fast mode says how it takes it in its dialect's speed"
		},
		Check: func(spec VendorSpec) error {
			var p problems
			for _, f := range []struct{ name, value string }{
				{"platform", spec.Platform}, {"region", spec.Region}, {"service", spec.Service}, {"project", spec.Project},
			} {
				if f.value != "" {
					p.add(f.name, "the openai adapter takes no %s", f.name)
				}
			}
			return checkProblems(p)
		},
	})
	RegisterAdapter(AdapterInfo{
		Name:       "anthropic",
		Types:      []OperationType{TypeChat},
		KeyHeader:  "x-api-key",
		BodyFields: true,
		// The Messages API's top-level speed, on Anthropic's own API only. Vertex has no fast mode, and another host
		// that speaks the Messages API, such as an AI-SDK gateway's, takes fast mode in another form or not at all:
		// it would answer at the standard speed.
		FastMode: func(v VendorSpec, _ Dialect) string {
			switch {
			case v.Platform != "":
				return "platform " + v.Platform + " has no fast mode"
			case !AnthropicAPI(v.BaseURL):
				return "only Anthropic's own API, " + anthropicAPIURL + ", takes its speed"
			}
			return ""
		},
		Check: func(spec VendorSpec) error {
			var p problems
			if spec.Service != "" {
				p.add("service", "the anthropic adapter takes no service")
			}
			if spec.Platform == "ai_studio" {
				p.add("platform", "the anthropic adapter takes no platform ai_studio; Claude on Google runs on vertex")
			}
			return checkProblems(p)
		},
	})
}
