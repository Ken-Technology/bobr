// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package modelcat

import (
	"context"
	"fmt"

	"github.com/Ken-Technology/bobr/internal/core"
)

// Gate 40: the planner never moves a family by itself to an identity it moved to before, so a family that was
// moved back stays back. A person may still move it there: a manual move only reports this gate's reason.

func init() {
	registerGate(40, "skip", skipGate)
}

// skipGate skips a member when any move of the family, of any status, went to its identity.
func skipGate(_ context.Context, _ *Service, p *famPlan, m core.CatalogModel) verdict {
	for _, mv := range p.Moves {
		if mv.ToCatalog == m.ID {
			return verdict{Kind: "skip", Reason: fmt.Sprintf("%s moved to %s before", p.Name, m.ID)}
		}
	}
	return passVerdict
}
