// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package secretbox

// Key derives a 32-byte key for a purpose from the master key, as New derives its box's key, for a use
// that needs the raw key (an HMAC). A purpose used with Key is never used with New.
func Key(master []byte, purpose string) ([]byte, error) {
	return deriveKey(master, purpose)
}
