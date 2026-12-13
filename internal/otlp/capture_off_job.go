// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package otlp

import (
	"context"
	"errors"
	"maps"
	"slices"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
)

// The job observability.capture_off. The span write that turns a trace capture off cleans what the trace stored before
// it in small transactions while its request lasts (core.TraceStore.PutSpans); a big trace can need more time than
// that, so its record stays pending and this job finishes it. Every later write of the trace's text already finds the
// trace capture off meanwhile. The job also reads the spans stored before the record of capture-off traces existed
// into it, once, a batch at a time.

var (
	// captureOffBudget bounds one round of the job; a pending trace it does not finish goes on in the next round. A
	// test shortens it.
	captureOffBudget = 20 * time.Second
	// captureOffScanBudget bounds the part of a round that reads the spans stored before the record existed.
	captureOffScanBudget = 5 * time.Second
)

const (
	captureOffScanBatch = 5000 // spans one ScanCaptureOff call reads
	captureOffPending   = 100  // pending traces one round reads
)

// CaptureOffRound is one round of the job observability.capture_off. First it reads the next spans stored before the
// record of capture-off traces existed (core.TraceStore.ScanCaptureOff) until none is left or captureOffScanBudget has
// passed. Then it finishes the cleanup of up to 100 pending traces (core.TraceStore.ApplyCaptureOff), each with the
// filter of its project's keep_attributes, as PutSpans would, until captureOffBudget has passed since the round
// began. A project is its own failure boundary: its error is logged and the next project goes on.
func (in *Ingester) CaptureOffRound(ctx context.Context) error {
	start := time.Now()
	for time.Since(start) < captureOffScanBudget {
		done, err := in.st.ScanCaptureOff(ctx, captureOffScanBatch)
		if err != nil {
			return err
		}
		if done {
			break
		}
	}
	pending, err := in.st.PendingCaptureOff(ctx, captureOffPending)
	if err != nil {
		return err
	}
	roundCtx, cancel := context.WithDeadline(ctx, start.Add(captureOffBudget))
	defer cancel()
	for _, project := range slices.Sorted(maps.Keys(pending)) {
		if roundCtx.Err() != nil {
			return nil
		}
		snap, err := in.reg.Snapshot(project)
		if err != nil || snap == nil {
			snap = &core.Snapshot{} // as Ingest does: the defaults keep the fewest attributes
		}
		keep := newKeepSet(core.EffectiveTraces(snap.Settings.Observability).KeepAttributes)
		spans, captures, err := in.st.ApplyCaptureOff(roundCtx, project, pending[project], captureOffStored(keep))
		if spans > 0 || captures > 0 {
			in.log.Debug("capture off: cleaned stored spans of pending traces", "project", project, "spans", spans, "captures", captures)
		}
		if err != nil && !errors.Is(err, context.DeadlineExceeded) {
			in.log.Warn("capture off: cleaning a pending trace failed", "project", project, "error", err)
		}
	}
	return nil
}
