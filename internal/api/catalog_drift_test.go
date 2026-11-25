// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api_test

import (
	"context"
	"encoding/json"
	"math"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/fakevendor"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
)

// driftAnswer is the answer of GET /admin/v1/catalog/drift.
type driftAnswer struct {
	Days int `json:"days"`
	Rows []struct {
		Vendor       string  `json:"vendor"`
		Model        string  `json:"model"`
		ModelVersion int64   `json:"model_version"`
		Calls        int64   `json:"calls"`
		ReportedUSD  float64 `json:"reported_usd"`
		ListUSD      float64 `json:"list_usd"`
		Ratio        float64 `json:"ratio"`
		Drifting     bool    `json:"drifting"`
	} `json:"rows"`
	UnpricedCalls int64  `json:"unpriced_calls"`
	Note          string `json:"note"`
}

// driftGet reads the drift route with query, as key ("" for demo's admin key), and decodes a 200 answer.
func driftGet(t *testing.T, srv *servertest.Server, query, key string) (driftAnswer, []byte) {
	t.Helper()
	header := []string{}
	if key != "" {
		header = append(header, "Authorization", "Bearer "+key)
	}
	resp, body := srv.Do(t, "GET", "/admin/v1/catalog/drift"+query, "", header...)
	var out driftAnswer
	if err := json.Unmarshal(body, &out); err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("drift%s: %d %s", query, resp.StatusCode, body)
	}
	return out, body
}

func TestCatalogDriftRoute(t *testing.T) {
	srv := servertest.Start(t)
	srv.RegisterSlice(t, fakevendor.Start(t), nil) // small-1 version 1: input 1 and output 2 USD per million tokens

	for _, days := range []string{"0", "x", "91", "1.5"} {
		resp, body := srv.Do(t, "GET", "/admin/v1/catalog/drift?days="+days, "")
		wantError(t, resp, body, http.StatusBadRequest, "invalid", "days must be a whole number from 1 to 90")
	}

	ans, body := driftGet(t, srv, "", "")
	if ans.Days != 7 || ans.UnpricedCalls != 0 ||
		ans.Note != "no vendor reported a cost in the last 7 days; drift needs a vendor that reports the cost of each call" ||
		!strings.Contains(string(body), `"rows":[]`) {
		t.Fatalf("no rows: %s", body)
	}

	// 10 calls of 12 input and 5 output tokens on fake-a, each reported at twice small-1's 0.000022.
	rows := make([]core.CallRow, 10)
	for i := range rows {
		id := core.NewID()
		cost := 0.000044
		rows[i] = core.CallRow{ID: id, CallID: id, Attempt: 1, Project: "demo", StartedAt: time.Now().UTC().Add(-time.Hour),
			Operation: "support.reply", Group: "support", Variant: "default", Type: core.TypeChat, Model: "small-1",
			ModelVersion: 1, Vendor: "fake-a", VendorModel: "small-1", Status: "ok",
			Usage:      core.Usage{InputTokens: 12, OutputTokens: 5, VendorCostUSD: &cost},
			CostSource: core.CostVendorReported, CostUSD: cost, Trusted: true, Source: core.SourceGateway, Payer: core.PayerOperator}
	}
	if _, err := srv.Store.InsertCalls(context.Background(), rows); err != nil {
		t.Fatal(err)
	}

	ans, body = driftGet(t, srv, "?days=30", "")
	if ans.Days != 30 || len(ans.Rows) != 1 || ans.Note != "" {
		t.Fatalf("drifting rows: %s", body)
	}
	if r := ans.Rows[0]; r.Vendor != "fake-a" || r.Model != "small-1" || r.ModelVersion != 1 || r.Calls != 10 ||
		math.Abs(r.Ratio-2) > 1e-9 || math.Abs(r.ListUSD-0.00022) > 1e-12 || math.Abs(r.ReportedUSD-0.00044) > 1e-12 || !r.Drifting {
		t.Fatalf("row %+v, want small-1 on fake-a at ratio 2 over 10 calls", r)
	}

	// A read key may read it.
	if ans, _ := driftGet(t, srv, "", rolesReadKey(t, srv)); len(ans.Rows) != 1 {
		t.Fatalf("read key: %+v", ans)
	}

	// The CLI prints the table, and --json prints the answer.
	out := srv.MustCLI(t, "catalog", "drift")
	if !strings.Contains(out, "VENDOR") || !strings.Contains(out, "small-1") || !strings.Contains(out, "2.00") ||
		!strings.Contains(out, "yes") {
		t.Fatalf("catalog drift:\n%s", out)
	}
	var cli driftAnswer
	if err := json.Unmarshal([]byte(srv.MustCLI(t, "catalog", "drift", "--days", "30", "--json")), &cli); err != nil ||
		cli.Days != 30 || len(cli.Rows) != 1 || !cli.Rows[0].Drifting {
		t.Fatalf("catalog drift --json: %+v %v", cli, err)
	}
}
