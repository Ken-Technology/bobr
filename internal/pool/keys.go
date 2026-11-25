// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package pool

import (
	"crypto/sha256"
	"encoding/hex"
	"sync"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/secretbox"
)

// Fingerprint names a vendor credential without holding its key: the first 16 hex characters of
// SHA-256(baseURL + "\n" + key). Two projects on one vendor account get the same one.
func Fingerprint(baseURL, key string) string {
	sum := sha256.Sum256([]byte(baseURL + "\n" + key))
	return hex.EncodeToString(sum[:8])
}

// keyCache keeps the fingerprint of each vendor's operator key, per project, for the snapshot it last
// read. It opens a project's keys once per change of the snapshot, not once per call, and keeps only
// the fingerprints: the plaintext is dropped as soon as it is hashed.
type keyCache struct {
	box core.SecretBox

	mu       sync.Mutex
	projects map[string]projectKeys
}

// projectKeys is one project's fingerprints, by vendor name, as of the change id they were built at.
type projectKeys struct {
	changeID int64
	byVendor map[string]string
}

// credential names the credential an attempt on rv goes out with: a tenant's key id when core.PayerOf
// says a tenant pays, else the vendor's operator key.
func (c *keyCache) credential(snap *core.Snapshot, rv core.RouteVendor) string {
	if payer, keyID := core.PayerOf(rv); payer == core.PayerTenant {
		return Fingerprint(snap.Vendors[rv.Vendor].BaseURL, keyID)
	}
	return c.operator(snap, rv.Vendor)
}

// operator is the fingerprint of vendor's operator key in snap. The project's map is rebuilt when the
// snapshot's LastChangeID differs from the one it was built at.
func (c *keyCache) operator(snap *core.Snapshot, vendor string) string {
	c.mu.Lock()
	defer c.mu.Unlock()
	pk, ok := c.projects[snap.Project]
	if !ok || pk.changeID != snap.LastChangeID {
		pk = projectKeys{changeID: snap.LastChangeID, byVendor: c.build(snap)}
		if c.projects == nil {
			c.projects = map[string]projectKeys{}
		}
		c.projects[snap.Project] = pk
	}
	if fp, ok := pk.byVendor[vendor]; ok {
		return fp
	}
	return Fingerprint(snap.Vendors[vendor].BaseURL, "")
}

// build opens each vendor's key of snap and keeps its fingerprint. A vendor with no key, or one that
// does not open, gets the fingerprint of its base URL and an empty key. c.mu is held.
func (c *keyCache) build(snap *core.Snapshot) map[string]string {
	out := make(map[string]string, len(snap.Vendors))
	for name, v := range snap.Vendors {
		key := ""
		if sealed, ok := snap.Secrets[v.KeyRef]; ok && v.KeyRef != "" && c.box != nil {
			if plain, err := c.box.Open(sealed, secretbox.SecretAAD(snap.Project, v.KeyRef)); err == nil {
				key = string(plain)
			}
		}
		out[name] = Fingerprint(v.BaseURL, key)
	}
	return out
}
