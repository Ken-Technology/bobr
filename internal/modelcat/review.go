// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package modelcat

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
)

// The review queue: reading, accepting and rejecting items, and the review.opened notice.

// ErrForbidden marks a review action the caller's role or project does not allow. The API answers it 403. It is
// core.ErrForbidden, so a path that answers through the store's error mapping gives 403 too.
var ErrForbidden = core.ErrForbidden

// ReviewAction is one accept or reject, as the API read it.
type ReviewAction struct {
	Project    string        // the caller's project
	Role       core.Role4Key // the caller's role there
	ID         int64
	Identity   string // accept of an unmatched item only
	Actor      string
	ActorKind  string
	Reason     string
	OnBehalfOf string
	DryRun     bool
	Prober     core.Prober
}

// Item reads one item the project can see, or an error wrapping core.ErrNotFound.
func (s *Service) Item(ctx context.Context, project string, id int64) (core.ReviewItem, error) {
	items, err := s.store.ListReview(ctx, core.ReviewQuery{Project: project, ID: id, Status: "all"})
	if err != nil {
		return core.ReviewItem{}, err
	}
	if len(items) == 0 {
		return core.ReviewItem{}, core.Errorf(core.ErrNotFound, "review item %d does not exist", id)
	}
	return items[0], nil
}

// CheckScope answers an error wrapping ErrForbidden when item is server-wide and act's caller is not admin
// in the catalog admin project. verb is "accepting", "rejecting" or "reopening".
func (s *Service) CheckScope(ctx context.Context, act ReviewAction, item core.ReviewItem, verb string) error {
	if item.Project != "" {
		return nil
	}
	admin, err := s.AdminProject(ctx)
	if err != nil {
		return err
	}
	if act.Project == admin && act.Role == core.RoleAdmin {
		return nil
	}
	article := "a"
	if item.Kind == "unmatched" {
		article = "an"
	}
	return core.Errorf(ErrForbidden, "%s %s %s needs the admin role in project %s", verb, article, item.Kind, admin)
}

// Resolve closes item with status "accepted" or "rejected", or reopens a rejected unmatched item with "open";
// a dry run returns the item as it would be and writes nothing.
func (s *Service) Resolve(ctx context.Context, act ReviewAction, item core.ReviewItem, status string) (core.ReviewItem, error) {
	at := s.clock.Now()
	if !act.DryRun {
		return s.store.ResolveReview(ctx, item.Project, item.ID, status, act.Actor, act.Reason, at)
	}
	item.Status, item.ResolvedAt, item.ResolvedBy, item.Reason = status, at, act.Actor, act.Reason
	if status == "open" {
		item.ResolvedAt, item.ResolvedBy, item.Reason = time.Time{}, "", ""
	}
	return item, nil
}

// guardSource is the source a guard item names.
func guardSource(item core.ReviewItem) string {
	var d struct {
		Source string `json:"source"`
	}
	_ = json.Unmarshal(item.Details, &d)
	return d.Source
}

// AcceptGuard runs the guard's source again with its guards skipped, then accepts every open guard item of that source.
// The run settles the source's held prices first, while it still holds the source (settleHeld): each is accepted once
// its offer has that price, or closed by catalog with the reason when it can no longer be written. A held price's own
// item (scope price) runs nothing: it writes that price (acceptHeldPrice), and the run it answers is the zero run.
func (s *Service) AcceptGuard(ctx context.Context, act ReviewAction, item core.ReviewItem) (core.CatalogRun, core.ReviewItem, error) {
	if heldScope(item) {
		it, err := s.acceptHeldPrice(ctx, act, item)
		return core.CatalogRun{}, it, err
	}
	source := guardSource(item)
	if source == "" {
		return core.CatalogRun{}, core.ReviewItem{}, core.Errorf(core.ErrConflict, "review item %d names no source; reject it instead", item.ID)
	}
	opts := RunOptions{DryRun: act.DryRun, SkipGuards: true, Prober: act.Prober}
	if !act.DryRun {
		opts.settle = func(ctx context.Context, rr *RunResult, batch core.SourceBatch) error {
			return s.settleHeld(ctx, act, item, rr.Run, batch)
		}
	}
	rr, err := s.Run(ctx, source, item.Project, opts)
	if errors.Is(err, ErrRunning) {
		return core.CatalogRun{}, core.ReviewItem{}, core.Errorf(core.ErrConflict, "source %s is running; try again when its run ends", source)
	}
	if err != nil {
		return core.CatalogRun{}, core.ReviewItem{}, err
	}
	run := rr.Run
	// The run is written: what it accepts is written too, even when the caller has gone.
	ctx = context.WithoutCancel(ctx)
	if run.Status != "ok" && run.Status != "not_modified" && run.Status != "dry_run" {
		return run, core.ReviewItem{}, core.Errorf(core.ErrConflict, "run %d of source %s ended %s: %s; the item stays open",
			run.ID, source, run.Status, run.Error)
	}
	// A dry run resolves nothing: Resolve writes nothing on one.
	open, err := s.store.ListReview(ctx, core.ReviewQuery{Project: item.Project, Status: "open", Kind: "guard", All: true})
	if err != nil {
		return run, core.ReviewItem{}, err
	}
	for _, other := range open {
		// The run settled the held prices (settleHeld); a dry run settles none and writes nothing.
		if other.ID == item.ID || other.Project != item.Project || guardSource(other) != source || heldScope(other) {
			continue
		}
		if _, err := s.Resolve(ctx, act, other, "accepted"); err != nil && !errors.Is(err, core.ErrConflict) {
			return run, core.ReviewItem{}, err
		}
	}
	item, err = s.Resolve(ctx, act, item, "accepted")
	return run, item, err
}

func init() {
	// After the planner (10), so the count holds what it opened in the same run.
	registerAfterRun(90, "review.opened", reviewOpened)
}

// reviewOpened sends one review.opened notice to a project for a run that opened review items there: a vendors
// run's items are its project's. The runner calls it once per project, so a server run sends one to each project
// whose items it opened (the planner opens hold, tie and probe items in every project), and the catalog admin
// project's notice counts the server's items too. It never fails the run: a notice that cannot be stored is logged.
func reviewOpened(ctx context.Context, s *Service, project string, rr *RunResult, _ RunOptions) error {
	scopes := []string{project}
	if rr.Run.Project == "" {
		admin, err := s.AdminProject(ctx)
		switch {
		case err != nil:
			s.log.Warn("review.opened notice without the server's items: no catalog admin project", "run", rr.Run.ID, "err", err)
		case project == admin:
			scopes = append(scopes, "")
		}
	}
	kinds, err := s.store.CountOpenReview(ctx, scopes, rr.Run.StartedAt, s.clock.Now())
	if err != nil {
		s.log.Warn("review.opened notice not sent: review items not counted", "run", rr.Run.ID, "project", project, "err", err)
		return nil
	}
	opened := 0
	for _, n := range kinds {
		opened += n
	}
	if opened == 0 {
		return nil
	}
	data, _ := json.Marshal(map[string]any{"run_id": rr.Run.ID, "source": rr.Run.Source, "opened": opened, "kinds": kinds})
	s.notify(ctx, rr, core.Notice{Project: project, Type: "review.opened", Subject: fmt.Sprintf("run:%d", rr.Run.ID), Data: data})
	return nil
}
