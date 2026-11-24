// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package tenancy

import (
	"context"

	"github.com/Ken-Technology/bobr/internal/core"
)

// Unverified is the core.KeyVerifier that never asks the vendor: every key is "unverified". Task 08 of the
// tenancy workstream adds HTTPVerifier beside it.
type Unverified struct{}

var _ core.KeyVerifier = Unverified{}

// Verify answers "unverified".
func (Unverified) Verify(ctx context.Context, vendor core.VendorSpec, key string) (string, error) {
	return "unverified", nil
}
