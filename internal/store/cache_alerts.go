// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store

// Cache task 22 replaces these stubs.

import (
	"context"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
)

// ClaimCacheAlert is a stub: it answers ErrNotBuilt until cache task 22 merges.
func (s *PG) ClaimCacheAlert(ctx context.Context, ev core.CacheAlert) (id int64, claimed bool, err error) {
	return 0, false, ErrNotBuilt
}

// SetCacheAlertDelivered is a stub: it answers ErrNotBuilt until cache task 22 merges.
func (s *PG) SetCacheAlertDelivered(ctx context.Context, id int64, delivered map[string]core.CacheAlertDelivery) error {
	return ErrNotBuilt
}

// ListCacheAlerts is a stub: it answers ErrNotBuilt until cache task 22 merges.
func (s *PG) ListCacheAlerts(ctx context.Context, project, operation string, since time.Time, limit int) ([]core.CacheAlert, error) {
	return nil, ErrNotBuilt
}
