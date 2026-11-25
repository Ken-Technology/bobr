// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store

import (
	"context"
	"encoding/json"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/Ken-Technology/bobr/internal/core"
)

// Alert states and events: what the alert evaluator (internal/alerts) keeps of each series, and every state change
// with what each channel answered. They are not config: no audit row.

// AlertStates returns the state of each series of an alert, by alert then series; alert "" means every alert.
func (s *PG) AlertStates(ctx context.Context, project, alert string) ([]core.AlertState, error) {
	rows, _ := s.pool.Query(ctx, `SELECT project, alert, series, state, since, value, calls, last_notified_at FROM alert_states
		WHERE project = $1 AND ($2::text = '' OR alert = $2) ORDER BY alert COLLATE "C", series COLLATE "C"`, project, alert)
	states, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (core.AlertState, error) {
		var st core.AlertState
		var notified *time.Time
		if err := row.Scan(&st.Project, &st.Alert, &st.Series, &st.State, &st.Since, &st.Value, &st.Calls, &notified); err != nil {
			return st, err
		}
		st.Since = st.Since.UTC()
		if notified != nil {
			st.LastNotifiedAt = notified.UTC()
		}
		return st, nil
	})
	if err != nil {
		return nil, err
	}
	if states == nil {
		states = []core.AlertState{}
	}
	return states, nil
}

// PutAlertStates writes states and events in one transaction: each state is upserted on (project, alert, series)
// and each event inserted, its id taken from the table.
func (s *PG) PutAlertStates(ctx context.Context, states []core.AlertState, events []core.AlertEvent) error {
	return s.writeTx(ctx, nil, func(tx pgx.Tx) error {
		b := &pgx.Batch{}
		for _, st := range states {
			var notified *time.Time
			if !st.LastNotifiedAt.IsZero() {
				notified = &st.LastNotifiedAt
			}
			b.Queue(`INSERT INTO alert_states (project, alert, series, state, since, value, calls, last_notified_at)
				VALUES ($1, $2, $3, $4, $5, $6, $7, $8)
				ON CONFLICT (project, alert, series) DO UPDATE SET state = EXCLUDED.state, since = EXCLUDED.since,
					value = EXCLUDED.value, calls = EXCLUDED.calls, last_notified_at = EXCLUDED.last_notified_at`,
				st.Project, st.Alert, st.Series, st.State, st.Since, st.Value, st.Calls, notified)
		}
		for _, e := range events {
			channels := e.Channels
			if channels == nil {
				channels = map[string]string{}
			}
			raw, err := json.Marshal(channels)
			if err != nil {
				return err
			}
			b.Queue(`INSERT INTO alert_events (project, alert, series, from_state, to_state, value, threshold, at, channels)
				VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)`,
				e.Project, e.Alert, e.Series, e.From, e.To, e.Value, e.Threshold, e.At, raw)
		}
		if b.Len() == 0 {
			return nil
		}
		return tx.SendBatch(ctx, b).Close()
	})
}

// ListAlertEvents returns an alert's events, newest first: at most limit (50 when it is not above 0), with an id
// below beforeID when it is above 0.
func (s *PG) ListAlertEvents(ctx context.Context, project, alert string, beforeID int64, limit int) ([]core.AlertEvent, error) {
	if limit <= 0 {
		limit = 50
	}
	rows, _ := s.pool.Query(ctx, `SELECT id, project, alert, series, from_state, to_state, value, threshold, at, channels FROM alert_events
		WHERE project = $1 AND alert = $2 AND ($3::bigint <= 0 OR id < $3) ORDER BY id DESC LIMIT $4`, project, alert, beforeID, limit)
	events, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (core.AlertEvent, error) {
		var e core.AlertEvent
		var channels []byte
		if err := row.Scan(&e.ID, &e.Project, &e.Alert, &e.Series, &e.From, &e.To, &e.Value, &e.Threshold, &e.At, &channels); err != nil {
			return e, err
		}
		e.At = e.At.UTC()
		e.Channels = map[string]string{}
		if err := json.Unmarshal(channels, &e.Channels); err != nil {
			return e, err
		}
		return e, nil
	})
	if err != nil {
		return nil, err
	}
	if events == nil {
		events = []core.AlertEvent{}
	}
	return events, nil
}
