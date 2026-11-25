// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package modelcat

import (
	"context"
	"errors"
	"strconv"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
)

// RunDetail is one run and the field-level changes it made.
type RunDetail struct {
	Run  core.CatalogRun  `json:"run"`
	Diff core.CatalogDiff `json:"diff"`
}

// diffRunLimit is the most changes a run's detail shows: its last ones.
const diffRunLimit = 5000

// Diff answers every catalog change since since, newest first: since is a run id (the changes of the runs after
// it) or an RFC 3339 time (the changes of the runs started at or after it). limit 0 means 50, at most 500.
// History keeps changes only, so Missing and Conflicts stay empty.
func (s *Service) Diff(ctx context.Context, since string, limit int) (core.CatalogDiff, error) {
	var q core.HistoryQuery
	switch {
	case since == "":
		return core.CatalogDiff{}, core.Errorf(core.ErrInvalid, "since is required: a run id or an RFC 3339 time")
	case diffDigits(since):
		run, err := strconv.ParseInt(since, 10, 64)
		if err != nil {
			return core.CatalogDiff{}, core.Errorf(core.ErrInvalid, "since must be a run id or an RFC 3339 time")
		}
		q.AfterRun = run
	default:
		at, err := time.Parse(time.RFC3339, since)
		if err != nil {
			return core.CatalogDiff{}, core.Errorf(core.ErrInvalid, "since must be a run id or an RFC 3339 time")
		}
		q.Since = at
	}
	switch {
	case limit == 0:
		q.Limit = 50
	case limit < 1 || limit > 500:
		return core.CatalogDiff{}, core.Errorf(core.ErrInvalid, "limit must be a whole number from 1 to 500")
	default:
		q.Limit = limit
	}
	changes, err := s.store.History(ctx, q)
	if err != nil {
		return core.CatalogDiff{}, err
	}
	return core.CatalogDiff{Changes: diffChanges(changes)}, nil
}

// GetRunDetail answers one run and its changes, for project: a run of another project does not exist for it.
// A run with more than 5,000 changes shows its last 5,000.
func (s *Service) GetRunDetail(ctx context.Context, project string, id int64) (RunDetail, error) {
	run, err := s.store.GetRun(ctx, id)
	if err != nil && !errors.Is(err, core.ErrNotFound) {
		return RunDetail{}, err
	}
	if err != nil || (run.Project != "" && run.Project != project) {
		return RunDetail{}, core.Errorf(core.ErrNotFound, "catalog run %d does not exist", id)
	}
	changes, err := s.store.History(ctx, core.HistoryQuery{RunID: id, Limit: diffRunLimit})
	if err != nil {
		return RunDetail{}, err
	}
	return RunDetail{Run: run, Diff: core.CatalogDiff{Changes: diffChanges(changes)}}, nil
}

// diffDigits reports whether s is all ASCII digits.
func diffDigits(s string) bool {
	for _, r := range s {
		if r < '0' || r > '9' {
			return false
		}
	}
	return s != ""
}

// diffChanges is changes, never nil, so the answer's changes is [] and not null.
func diffChanges(changes []core.CatalogChange) []core.CatalogChange {
	if changes == nil {
		return []core.CatalogChange{}
	}
	return changes
}
