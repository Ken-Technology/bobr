// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package modelcat

import (
	"context"
	"fmt"

	"github.com/Ken-Technology/bobr/internal/core"
)

// The basic selection gates: a release that is ga, newer than the current one, and served by a route vendor.

func init() {
	registerGate(10, "status", gateStatus)
	registerGate(20, "newer", gateNewer)
	registerGate(30, "served", gateServed)
}

// gateStatus: a preview, deprecated or retired member never moves an operation.
func gateStatus(_ context.Context, _ *Service, _ *famPlan, m core.CatalogModel) verdict {
	if m.Status != "ga" {
		return verdict{Kind: "skip", Reason: fmt.Sprintf("%s is %s, not ga", m.ID, m.Status)}
	}
	return passVerdict
}

// gateNewer: only a member released after the current one passes; one released the same day is a tie.
func gateNewer(_ context.Context, _ *Service, p *famPlan, m core.CatalogModel) verdict {
	a := p.Anchor
	switch {
	case m.ID == a.ID:
		return verdict{Kind: "skip", Reason: fmt.Sprintf("%s is the current model's identity", m.ID)}
	case m.ReleaseDate == "":
		return verdict{Kind: "skip", Reason: fmt.Sprintf("%s has no release date", m.ID)}
	case m.ReleaseDate < a.ReleaseDate:
		return verdict{Kind: "skip", Reason: fmt.Sprintf("%s was released before %s (%s)", m.ID, p.From, a.ID)}
	case m.ReleaseDate == a.ReleaseDate:
		return verdict{Kind: "tie", Reason: fmt.Sprintf("%s has the same release date as %s (%s), %s", m.ID, p.From, a.ID, a.ReleaseDate)}
	}
	return passVerdict
}

// gateServed: at least one vendor of the current model's route lists the member now. On a pass it sets the
// plan's Served and NotYet.
func gateServed(_ context.Context, _ *Service, p *famPlan, m core.CatalogModel) verdict {
	by, notYet := served(p, m.ID)
	if len(by) == 0 {
		return verdict{Kind: "wait", Reason: fmt.Sprintf("no vendor in %s's route serves it", p.From)}
	}
	p.Served, p.NotYet = by, notYet
	return passVerdict
}
