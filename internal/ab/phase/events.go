// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package phase

import (
	"context"

	"github.com/Ken-Technology/bobr/internal/core"
)

// Events lists what happened during an experiment that the report shows on its timeline (spec
// section 5): model, family and label changes, drains, stops, and "not in force". Task 11 replaces
// the body; keep the exported signature.
func Events(ctx context.Context, st core.Store, project, experiment string, spec core.ExperimentSpec, phases []core.Phase) ([]core.PhaseEvent, error) {
	return nil, nil
}
