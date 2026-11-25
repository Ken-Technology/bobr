// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"context"
	"errors"

	"github.com/Ken-Technology/bobr/internal/core"
)

// The catalog's probe: before a family moves to a model, one call through the gateway pipeline, in process.

const (
	probeOperation = "bobr.probe"
	probeText      = "Reply with OK." // fixed: a probe never sends a customer's text
	probeMaxTokens = 16
)

// Probe sends one probe call: the fixed text "Reply with OK." as one user message, operation bobr.probe, run tag
// catalog-probe-<UTC date>, and the run override {"model": model, "vendors": [vendor], "max_tokens": 16} with
// capture off, as a principal named catalog with the change role in the project. The response cache neither
// answers nor keeps it. The run tag registers no operation and keeps the call out of production spend. It
// answers the call's last ledger row and the call's error; the reply is never read, logged or returned.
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
	})
	var row core.CallRow
	if n := len(res.Rows); n > 0 {
		row = res.Rows[n-1]
	} else { // the pipeline records a row on every path; this is only a guard
		row = core.CallRow{ID: res.CallID, CallID: res.CallID, Attempt: 1, Project: project, StartedAt: now,
			Operation: probeOperation, Type: core.TypeChat, Model: model, Vendor: res.Vendor, Run: run, Status: "ok"}
		var ve *core.VendorError
		switch {
		case errors.As(res.Err, &ve):
			row.Status, row.ErrorKind, row.HTTPStatus = "error", ve.Kind, ve.HTTPStatus
		case res.Err != nil:
			row.Status = "error"
		}
	}
	err := res.Err
	if err == nil && res.Vendor == "" {
		err = &core.VendorError{Kind: core.ErrUnavailable, Message: "the probe made no call"}
		row.Status, row.ErrorKind = "error", core.ErrUnavailable
	}
	return row, err
}
