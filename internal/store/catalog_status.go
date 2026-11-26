// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store

import "context"

// Catalog status: the catalog store method task 13 of the catalog workstream builds.

// CatalogCounts counts the shared catalog's identities and offers.
func (s *PG) CatalogCounts(ctx context.Context) (models, offers int64, err error) {
	err = s.pool.QueryRow(ctx, `SELECT (SELECT count(*) FROM catalog_models), (SELECT count(*) FROM catalog_offers)`).Scan(&models, &offers)
	if err != nil {
		return 0, 0, err
	}
	return models, offers, nil
}
