// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package fakevendor

import (
	"flag"
	"fmt"
	"net/http"
	"slices"
	"strings"
)

// The keys a vendor-path request may carry: Vendor.Key and Vendor.Keys, until PUT /_fake/keys replaces them
// and POST /_fake/reset brings them back. Each format checks a key its own way (format.carries).

func init() {
	addControl("keys", only("PUT", controlKeys))
	addFlags(func(fs *flag.FlagSet) func(v *Vendor) error {
		keys := fs.String("keys", "", "more keys, comma-separated, that a vendor-path request may carry instead of -key")
		return func(v *Vendor) error {
			for k := range strings.SplitSeq(*keys, ",") {
				if k = strings.TrimSpace(k); k != "" {
					v.Keys = append(v.Keys, k)
				}
			}
			return nil
		}
	})
}

// keyState is the set PUT /_fake/keys put in place of Key and Keys.
type keyState struct {
	put  bool // false: Key and Keys are the set
	list []string
}

// accepted is the set of keys v accepts; empty means any request is accepted. The caller holds mu.
func (v *Vendor) accepted() []string {
	if v.keys != nil && v.keys.put {
		return v.keys.list
	}
	var keys []string
	for _, k := range append([]string{v.Key}, v.Keys...) {
		if k != "" {
			keys = append(keys, k)
		}
	}
	return keys
}

// keyOK reports whether r carries a key v accepts, checked with carries; nil means carriesKey. The caller
// holds mu.
func (v *Vendor) keyOK(r *http.Request, carries func(r *http.Request, key string) bool) bool {
	keys := v.accepted()
	if len(keys) == 0 {
		return true
	}
	if carries == nil {
		carries = func(r *http.Request, key string) bool { return carriesKey(r.Header, key) }
	}
	return slices.ContainsFunc(keys, func(key string) bool { return carries(r, key) })
}

// tokenAuth is a format's key check for a vendor that sends "Authorization: <scheme> <key>", such as Token.
// The scheme is matched in any case, as HTTP auth schemes are.
func tokenAuth(scheme string) func(r *http.Request, key string) bool {
	return func(r *http.Request, key string) bool {
		for _, value := range r.Header.Values("Authorization") {
			s, k, ok := strings.Cut(value, " ")
			if ok && strings.EqualFold(s, scheme) && k == key {
				return true
			}
		}
		return false
	}
}

// queryKey is a format's key check for a vendor that sends the key in the query parameter name, or bare in a
// header such as x-goog-api-key.
func queryKey(name string) func(r *http.Request, key string) bool {
	return func(r *http.Request, key string) bool {
		if slices.Contains(r.URL.Query()[name], key) {
			return true
		}
		for _, values := range r.Header {
			if slices.Contains(values, key) {
				return true
			}
		}
		return false
	}
}

// controlKeys is PUT /_fake/keys: a JSON array of keys replaces the accepted set, Key and Keys together; []
// turns the key check off until POST /_fake/reset.
func controlKeys(v *Vendor, w http.ResponseWriter, r *http.Request) {
	var keys []string
	if !decode(w, r, &keys) {
		return
	}
	if i := slices.Index(keys, ""); i >= 0 {
		badRequest(w, fmt.Sprintf("key %d is empty", i))
		return
	}
	if keys == nil {
		badRequest(w, "the body is null, not an array of keys")
		return
	}
	v.mu.Lock()
	if v.keys == nil {
		v.keys = &keyState{}
		v.OnReset = append(v.OnReset, func() {
			v.mu.Lock()
			defer v.mu.Unlock()
			v.keys.put, v.keys.list = false, nil
		})
	}
	v.keys.put, v.keys.list = true, slices.Clone(keys)
	v.mu.Unlock()
	writeJSON(w, http.StatusOK, map[string]int{"keys": len(keys)})
}
