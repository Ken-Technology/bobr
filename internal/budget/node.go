// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package budget

import (
	"crypto/rand"
	"encoding/hex"
)

// NewNodeID returns a new id for this process: 16 random hex characters from crypto/rand.
func NewNodeID() string {
	b := make([]byte, 8)
	_, _ = rand.Read(b) // crypto/rand.Read never fails
	return hex.EncodeToString(b)
}
