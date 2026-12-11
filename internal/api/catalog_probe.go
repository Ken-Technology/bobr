// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"context"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
)

// The catalog's probe: before a family moves to a model, one call through the gateway pipeline, in process.

const (
	probeOperation = "bobr.probe"
	probeText      = "Reply with OK." // fixed: a probe never sends a customer's text
	probeMaxTokens = 16
	probeFlushWait = 2 * time.Second // the longest Probe waits for the ledger to write its row
	// probeDeadline bounds the probe call. A caller that hangs up first (the CLI gives up on a sync after a minute)
	// cancels it, and the gate does not count a canceled probe as a failure.
	probeDeadline = 30 * time.Second
)

// Probe sends one probe call: the fixed text "Reply with OK." as one user message, operation bobr.probe, run tag
// catalog-probe-<UTC date>, and the run override {"model": model, "vendors": [vendor], "max_tokens": 16} with
// capture off and a 30 second deadline, as a principal named catalog with the change role in the project. The
// response cache neither answers nor keeps it, and no rate limit counts or holds it. The run tag registers no
// operation and keeps the call out of production spend. It answers the call's last ledger row and the call's
// error; the reply is never read, logged or returned.
func (a *API) Probe(ctx context.Context, project, model, vendor string) (core.CallRow, error) {
	now := a.p.Clock.Now().UTC()
	run := "catalog-probe-" + now.Format("2006-01-02")
	noCapture := false
	res := a.Call(ctx, CallInput{
		Principal: core.Principal{Project: project, Name: "catalog", Kind: "key", Role: core.RoleChange},
		Operation: probeOperation,
		Type:      core.TypeChat,
		Request: &core.Request{Messages: []core.Message{{Role: core.RoleUser,
			Content: []core.ContentPart{{Type: core.PartText, Text: probeText}}}}, MaxTokens: probeMaxTokens},
		Run:          run,
		Override:     &core.Settings{Model: model, Vendors: []string{vendor}, MaxTokens: probeMaxTokens, Capture: &noCapture},
		CacheControl: core.CacheControl{NoCache: true, NoStore: true},
		DeadlineMS:   probeDeadline.Milliseconds(),
		uncounted:    true, // not a customer call: no customer's rate limit counts or refuses it
	})
	var row core.CallRow // the last attempt's row: Call records one on every path
	if n := len(res.Rows); n > 0 {
		row = res.Rows[n-1]
	}
	// The ledger writes a row up to 200 ms after the call. Wait for it, best effort, so the next family of the
	// same run finds this probe: it reuses a pass, and a failure keeps the vendor and model to one probe a day.
	if f, ok := a.p.Ledger.(interface{ Flush(context.Context) error }); ok {
		fctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), probeFlushWait)
		_ = f.Flush(fctx)
		cancel()
	}
	err := res.Err
	if err == nil && res.Vendor == "" {
		err = &core.VendorError{Kind: core.ErrUnavailable, Message: "the probe made no call"}
		row.Status, row.ErrorKind = "error", core.ErrUnavailable
	}
	return row, err
}
