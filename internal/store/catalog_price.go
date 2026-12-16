// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store

import (
	"context"
	"encoding/json"
	"errors"
	"maps"

	"github.com/jackc/pgx/v5"

	"github.com/Ken-Technology/bobr/internal/core"
)

// SetOfferPrice writes price to one offer, an accepted held price, and answers the changes it made, recorded under
// run runID (the run that held it; the caller stores them with AddHistory). It holds the catalog's write lock, as a
// run's write does. When the offer's price is no longer stored, field for field with the day it was read (as_of)
// aside, it writes nothing: ErrConflict. A missing offer is ErrNotFound.
func (s *PG) SetOfferPrice(ctx context.Context, runID int64, provider, providerModel string, stored, price core.Price) ([]core.CatalogChange, error) {
	key := provider + "/" + providerModel
	var changes []core.CatalogChange
	err := pgx.BeginTxFunc(ctx, s.pool, pgx.TxOptions{IsoLevel: pgx.ReadCommitted}, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext('bobr.lock'), hashtext('catalog.write'))`); err != nil {
			return err
		}
		var raw []byte
		err := tx.QueryRow(ctx, `SELECT price FROM catalog_offers WHERE provider = $1 AND provider_model = $2 FOR UPDATE`,
			provider, providerModel).Scan(&raw)
		if errors.Is(err, pgx.ErrNoRows) {
			return core.Errorf(core.ErrNotFound, "offer %s does not exist", key)
		}
		if err != nil {
			return err
		}
		var now core.Price
		if err := json.Unmarshal(raw, &now); err != nil {
			return err
		}
		before, err := jsonFields(now)
		if err != nil {
			return err
		}
		want, err := jsonFields(stored)
		if err != nil {
			return err
		}
		// A source that reads the same price each day moves its as_of alone: that is no change.
		is, was := maps.Clone(before), maps.Clone(want)
		delete(is, "as_of")
		delete(was, "as_of")
		if len(diffFields(nil, runID, "", "", unionKeys(is, was), is, was)) > 0 {
			return core.Errorf(core.ErrConflict, "the price of offer %s changed since run %d held it; reject this item", key, runID)
		}
		after, err := jsonFields(price)
		if err != nil {
			return err
		}
		changes = diffFields(nil, runID, "offer:"+key, "price.", unionKeys(before, after), before, after)
		if len(changes) == 0 {
			return nil
		}
		body, err := json.Marshal(price)
		if err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `UPDATE catalog_offers SET price = $3 WHERE provider = $1 AND provider_model = $2`, provider, providerModel, body)
		return err
	})
	if err != nil {
		return nil, err
	}
	return changes, nil
}
