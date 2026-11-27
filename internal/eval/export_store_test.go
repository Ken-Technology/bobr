// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package eval

import (
	"context"

	"github.com/Ken-Technology/bobr/internal/core"
)

// WithStoreForTest answers a copy of s that reads and writes through st, for external tests that wrap the
// server's store to count or fail some of its calls.
func WithStoreForTest(s *Service, st core.Store) *Service {
	c := &Service{store: st, registry: s.registry, ledger: s.ledger, pricer: s.pricer, keys: s.keys, clock: s.clock,
		log: s.log, owner: s.owner, exec: s.exec}
	c.api.Store(s.api.Load())
	return c
}

// SameFamilyForTest answers the calibration's same-family check of a judge over examples whose outputs
// answered the calls callIDs.
func SameFamilyForTest(ctx context.Context, s *Service, project string, spec core.JudgeSpec, callIDs []string) *bool {
	items := make([]calibItem, len(callIDs))
	for i, id := range callIDs {
		items[i] = calibItem{callID: id}
	}
	return sameFamily(ctx, s, project, spec, items)
}

// WriteCalibrationForTest writes cal, a calibration of the one judge of the calibration run, as the
// calibration end hook does: with its judge_status change row against the status the judge has when it
// is written.
func WriteCalibrationForTest(ctx context.Context, s *Service, run *core.EvalRun, cal core.Calibration) error {
	_, rj, _ := calibrationJudge(run)
	return writeCalibration(ctx, s, run.Project, rj, cal)
}
