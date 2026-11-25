// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package modelcat

import (
	"context"
	"errors"
	"slices"

	"github.com/Ken-Technology/bobr/internal/core"
)

// Where a family stands, and its moves. Both only read.

// FamilyStatus answers where a family stands: the newer member it waits on and why, the newest member a route
// vendor serves, and the identities it moved to before. It walks the members as the planner does with the
// selection gates only: it writes nothing and runs no gate from 60. A family the project does not have is
// ErrNotFound.
func (s *Service) FamilyStatus(ctx context.Context, project, name string) (core.FamilyStatus, error) {
	p, err := s.loadPlan(ctx, project, name, RunOptions{})
	if err != nil && !errors.Is(err, errNoAnchor) {
		return core.FamilyStatus{}, err
	}
	st := core.FamilyStatus{Name: name, CatalogFamily: p.Family.CatalogFamily, Follow: p.Family.Follow, Current: p.Family.Current,
		Skipped: []string{}}
	if st.Follow == "" {
		st.Follow = "off"
	}
	for _, mv := range p.Moves {
		if mv.ToCatalog != "" && mv.ToCatalog != p.FromSpec.Catalog && !slices.Contains(st.Skipped, mv.ToCatalog) {
			st.Skipped = append(st.Skipped, mv.ToCatalog)
		}
	}
	slices.Sort(st.Skipped)
	if err != nil {
		return st, nil // no anchor: nothing to compare the members with
	}
	for i := len(p.Members) - 1; i >= 0; i-- {
		m := p.Members[i]
		if m.ID == p.Anchor.ID {
			continue
		}
		if m.ReleaseDate != "" && m.ReleaseDate < p.Anchor.ReleaseDate {
			break
		}
		v := s.selectMember(ctx, p, m)
		if v.Kind == "pass" {
			break
		}
		if (v.Kind == "wait" || v.Kind == "hold") && st.Waiting == nil {
			st.Waiting = &core.FamilyWait{Model: m.ID, Reason: v.Reason}
		}
	}
	for i := len(p.Members) - 1; i >= 0; i-- {
		if by, _ := served(p, p.Members[i].ID); len(by) > 0 {
			st.NewestServed = p.Members[i].ID
			break
		}
	}
	return st, nil
}

// FamilyMoves answers the family's moves, newest first.
func (s *Service) FamilyMoves(ctx context.Context, project, name string) ([]core.Move, error) {
	return s.store.ListMoves(ctx, project, name)
}
