// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store

import (
	"context"
	"testing"
)

func TestCatalogCounts(t *testing.T) {
	st := catalogTestStore(t)
	ctx := context.Background()
	if models, offers, err := st.CatalogCounts(ctx); err != nil || models != 0 || offers != 0 {
		t.Fatalf("an empty catalog: %d models, %d offers, %v; want 0 and 0", models, offers, err)
	}
	// demoBatch is the demo catalog file testdata/catalog/demo-v1.yaml as the file source translates it.
	apply(t, st, "demo", demoBatch())
	if models, offers, err := st.CatalogCounts(ctx); err != nil || models != 2 || offers != 4 {
		t.Fatalf("after the demo catalog: %d models, %d offers, %v; want 2 and 4", models, offers, err)
	}
}
