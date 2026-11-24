// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store

import (
	"context"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
)

// TenantKeyHealth answers what the ledger says about each tenant key: the core.TenantKeyStore method task 08 of
// the tenancy workstream builds. It answers ErrNotBuilt until then.
func (s *PG) TenantKeyHealth(ctx context.Context, project string, ids []string, since time.Time) (map[string]core.KeyHealth, error) {
	return nil, ErrNotBuilt
}
