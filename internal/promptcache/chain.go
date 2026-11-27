// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Package promptcache plans and records the vendor prompt cache for each chat call (cache spec 4).
package promptcache

import (
	"context"

	"github.com/Ken-Technology/bobr/internal/core"
)

// Fingerprinter computes a chat request's fingerprint before any plan is applied (cache task 07).
// It may return nil; every step accepts a nil fingerprint.
type Fingerprinter interface {
	Fingerprint(ctx context.Context, in core.PlanInput, req *core.Request) *core.Fingerprint
}

// PlanSource gives the plan in force for an operation variant, from memory (cache task 12).
type PlanSource interface {
	Plan(project, operation, variant string) (core.CachePlanRecord, bool)
}

// Applier applies a plan to the request and hints, copying every slice it changes, and returns
// the plan id it applied, 0 when it applied none (cache task 12).
type Applier interface {
	Apply(ctx context.Context, in core.PlanInput, plan *core.CachePlanRecord, fp *core.Fingerprint, req *core.Request, h *core.RouteHints) (planID int64)
}

// Holder holds a call until the first call of its key has warmed the vendor's cache, never past
// ctx's deadline, and returns the func to call when the call ends; nil when it held nothing (cache task 13).
type Holder interface {
	Hold(ctx context.Context, in core.PlanInput, fp *core.Fingerprint, req *core.Request) (release func())
}

// Recorder records a call's fingerprint when it ends, off the call path: it never blocks (cache task 07).
type Recorder interface {
	Record(in core.PlanInput, fp *core.Fingerprint, req *core.Request, planID int64, last core.Attempt)
}

// Chain is the cache planner: five steps, each built on its own line of wire.go's cache block.
type Chain struct {
	Fingerprint Fingerprinter
	Source      PlanSource
	Apply       Applier
	Hold        Holder
	Record      Recorder
}

var _ core.CachePlanner = Chain{}

// Plan runs the steps in order: fingerprint, plan source, apply (only when the source has a plan),
// hold. Its done releases the hold, then records. A call that is not a chat (req nil) or has no
// resolved config runs no step and gets plan 0 and no done.
func (c Chain) Plan(ctx context.Context, in core.PlanInput, req *core.Request, h *core.RouteHints) (int64, func(core.Attempt)) {
	if req == nil || in.Resolved == nil {
		return 0, nil
	}
	fp := c.Fingerprint.Fingerprint(ctx, in, req)
	var planID int64
	if rec, ok := c.Source.Plan(in.Project, in.Resolved.Operation, in.Resolved.Variant); ok {
		planID = c.Apply.Apply(ctx, in, &rec, fp, req, h)
	}
	release := c.Hold.Hold(ctx, in, fp, req)
	return planID, func(last core.Attempt) {
		if release != nil {
			release()
		}
		c.Record.Record(in, fp, req, planID, last)
	}
}

// The no-op steps.

// NoFingerprint computes no fingerprint.
type NoFingerprint struct{}

// Fingerprint returns nil.
func (NoFingerprint) Fingerprint(context.Context, core.PlanInput, *core.Request) *core.Fingerprint {
	return nil
}

// NoSource has no plan.
type NoSource struct{}

// Plan has no plan for any variant.
func (NoSource) Plan(string, string, string) (core.CachePlanRecord, bool) {
	return core.CachePlanRecord{}, false
}

// NoApply applies nothing.
type NoApply struct{}

// Apply changes nothing and returns 0.
func (NoApply) Apply(context.Context, core.PlanInput, *core.CachePlanRecord, *core.Fingerprint, *core.Request, *core.RouteHints) int64 {
	return 0
}

// NoHold holds nothing.
type NoHold struct{}

// Hold returns at once, with nil.
func (NoHold) Hold(context.Context, core.PlanInput, *core.Fingerprint, *core.Request) func() {
	return nil
}

// NoRecord records nothing.
type NoRecord struct{}

// Record does nothing.
func (NoRecord) Record(core.PlanInput, *core.Fingerprint, *core.Request, int64, core.Attempt) {}

var (
	_ Fingerprinter = NoFingerprint{}
	_ PlanSource    = NoSource{}
	_ Applier       = NoApply{}
	_ Holder        = NoHold{}
	_ Recorder      = NoRecord{}
)

// Alerter claims and sends cache alerts (cache task 22). The job round that raises an event passes
// the notifier it read as a.Parts().Notifier. A delivery failure is kept on the event, not returned.
// claimed is false when the event was kept before, by this process or another, so it was not sent again.
type Alerter interface {
	Raise(ctx context.Context, n core.Notifier, ev core.CacheAlert) (claimed bool, err error)
}

// NoAlerter raises nothing.
type NoAlerter struct{}

var _ Alerter = NoAlerter{}

// Raise does nothing: it claims nothing and returns nil.
func (NoAlerter) Raise(context.Context, core.Notifier, core.CacheAlert) (bool, error) {
	return false, nil
}
