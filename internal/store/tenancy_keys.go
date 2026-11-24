// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store

import (
	"context"

	"github.com/Ken-Technology/bobr/internal/core"
)

// Tenant keys: the core.TenantKeyStore write and list methods task 07 of the tenancy workstream builds. Each
// answers ErrNotBuilt until then.

func (s *PG) PutTenantKey(ctx context.Context, k core.TenantKey, a core.Audit) (*core.TenantKey, *core.Change, error) {
	return nil, nil, ErrNotBuilt
}

func (s *PG) SetTenantKeyMode(ctx context.Context, project, tenant, vendor string, mode core.TenantKeyMode, a core.Audit) (*core.TenantKey, *core.Change, error) {
	return nil, nil, ErrNotBuilt
}

func (s *PG) RevokeTenantKey(ctx context.Context, project, tenant, vendor string, a core.Audit) (*core.TenantKey, *core.Change, error) {
	return nil, nil, ErrNotBuilt
}

func (s *PG) ListTenantKeys(ctx context.Context, project, tenant, vendor string, limit int, cursor string) ([]core.TenantKey, string, error) {
	return nil, "", ErrNotBuilt
}
