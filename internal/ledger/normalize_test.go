// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package ledger_test

import (
	"math"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/ledger"
)

// An untrusted otel row is bobr's: not trusted, source otel, the posting caller, priced from its usage by the
// price table, and the reported cost kept in usage only.
func TestNormalizeOTelRow(t *testing.T) {
	now := time.Date(2026, 1, 1, 0, 10, 0, 0, time.UTC)
	reported := 9.99
	row := core.CallRow{
		StartedAt: now.Add(-time.Minute), Operation: "shop-api.chat", Model: "small-1", Vendor: "openai",
		VendorModel: "small-1", Status: "ok", Trusted: true, Caller: "someone-else", Source: "gateway",
		CostUSD: 5, CostSource: core.CostVendorReported, HasCapture: true,
		Usage: core.Usage{InputTokens: 1000, OutputTokens: 500, VendorCostUSD: &reported},
	}
	models := map[string]core.ModelSpec{"small-1": {Price: core.Price{Input: 1, Output: 2}}}
	if err := ledger.Normalize(&row, nil, models, "demo", "app-1", false, core.SourceOTel, now); err != nil {
		t.Fatal(err)
	}
	if row.Trusted || row.Source != core.SourceOTel || row.Caller != "app-1" || row.Project != "demo" || row.HasCapture {
		t.Errorf("owned fields: trusted %v source %q caller %q project %q capture %v",
			row.Trusted, row.Source, row.Caller, row.Project, row.HasCapture)
	}
	if want := (1000*1 + 500*2) / 1e6; row.CostSource != core.CostPriceTable || math.Abs(row.CostUSD-want) > 1e-12 {
		t.Errorf("cost %v %s, want %v price_table", row.CostUSD, row.CostSource, want)
	}
	if row.Usage.VendorCostUSD == nil || *row.Usage.VendorCostUSD != 9.99 {
		t.Errorf("vendor cost %v, want 9.99 kept", row.Usage.VendorCostUSD)
	}
	if row.Group != core.UnsortedGroup || row.Type != core.TypeExternal || !core.ValidID(row.ID) || row.ID != row.CallID {
		t.Errorf("defaults: group %q type %q id %q call %q", row.Group, row.Type, row.ID, row.CallID)
	}
}

// An app's row carries the vendor's own finish reason: it is mapped to the ledger's, or "" for one bobr does
// not know, and the row is kept. An import, a bobr export, still has to name one of the ledger's.
func TestNormalizeFinishReason(t *testing.T) {
	now := time.Date(2026, 1, 1, 0, 10, 0, 0, time.UTC)
	row := func(finish string) core.CallRow {
		return core.CallRow{StartedAt: now.Add(-time.Minute), Operation: "shop-api.chat", Status: "ok", FinishReason: finish}
	}
	for in, want := range map[string]string{
		"eos": "stop", "end_turn": "stop", "function_call": "tool_calls", "max_tokens": "length", "recitation": "",
		"stop": "stop", "": "",
	} {
		r := row(in)
		if err := ledger.Normalize(&r, nil, nil, "demo", "app-1", false, core.SourceIngest, now); err != nil || r.FinishReason != want {
			t.Errorf("ingest %q: finish_reason %q, error %v; want %q, no error", in, r.FinishReason, err, want)
		}
	}
	r := row("eos")
	if err := ledger.Normalize(&r, nil, nil, "demo", "admin", true, core.SourceImport, now); err == nil {
		t.Error("import with finish_reason eos: no error; want finish_reason refused")
	}
}

func TestFinishReason(t *testing.T) {
	for in, want := range map[string]string{
		"stop": "stop", "end_turn": "stop", "STOP": "stop", "stop_sequence": "stop", "eos": "stop", "eos_token": "stop",
		"length": "length", "max_tokens": "length", "MAX_TOKENS": "length", "tool_calls": "tool_calls",
		"tool_use": "tool_calls", "function_call": "tool_calls", "content_filter": "content_filter",
		"SAFETY": "content_filter", " stop ": "stop", "recitation": "", "": "",
	} {
		if got := ledger.FinishReason(in); got != want {
			t.Errorf("FinishReason(%q) = %q, want %q", in, got, want)
		}
	}
}
