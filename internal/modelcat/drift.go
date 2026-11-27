// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package modelcat

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/pricing"
)

// Price drift: the cost vendors report for production calls against the cost of the same tokens at the price
// of the model version each call ran on. It reads token sums and costs only, never call text, makes no call and
// never writes a price.

func init() {
	registerPass(50, "drift", driftPass)
}

const (
	driftDays     = 7   // the window the pass reads, and how long one notice per vendor and model holds
	driftMinCalls = 10  // the fewest calls a row drifts on
	driftLow      = 0.9 // a ratio below this drifts
	driftHigh     = 1.1 // a ratio above this drifts
)

// DriftReport is the drift of one project over its last Days days.
type DriftReport struct {
	Days          int        `json:"days"`
	Rows          []DriftRow `json:"rows"`
	UnpricedCalls int64      `json:"unpriced_calls"` // calls whose model version has no price bobr can find; in no row
	Note          string     `json:"note,omitempty"` // set when there are no rows
}

// DriftRow is one vendor, model and model version, over the calls bobr could price.
type DriftRow struct {
	Vendor       string  `json:"vendor"`
	Model        string  `json:"model"`
	ModelVersion int64   `json:"model_version"`
	Calls        int64   `json:"calls"`
	ReportedUSD  float64 `json:"reported_usd"`
	ListUSD      float64 `json:"list_usd"`
	Ratio        float64 `json:"ratio"`    // reported_usd / list_usd
	Drifting     bool    `json:"drifting"` // outside 0.9 to 1.1 over at least 10 calls
}

// driftKey is one version of one model.
type driftKey struct {
	model   string
	version int64
}

// Drift compares, per vendor, model and model version, the cost vendors reported for the project's production
// calls of the last days days with the cost of the same tokens at that model version's price. Days is 1 to 90.
func (s *Service) Drift(ctx context.Context, project string, days int) (DriftReport, error) {
	if days < 1 || days > 90 {
		return DriftReport{}, core.Errorf(core.ErrInvalid, "days must be a whole number from 1 to 90, not %d", days)
	}
	sums, err := s.store.DriftSums(ctx, project, s.clock.Now().Add(-time.Duration(days)*24*time.Hour))
	if err != nil {
		return DriftReport{}, err
	}
	specs, err := s.driftModelAt(ctx, project, sums)
	if err != nil {
		return DriftReport{}, err
	}
	out := DriftReport{Days: days, Rows: []DriftRow{}}
	for _, sum := range sums {
		spec, ok := specs[driftKey{sum.Model, sum.ModelVersion}]
		rv := driftRouteVendor(spec, sum.Vendor)
		// Cost is linear in each class, so the summed usage priced once is the sum of the calls' list costs.
		list, source := pricing.Pricer{}.Cost(spec, rv, core.Usage{InputTokens: sum.InputTokens,
			CacheReadTokens: sum.CacheReadTokens, CacheWriteTokens: sum.CacheWriteTokens,
			CacheWriteLongTokens: sum.CacheWriteLongTokens, ReasoningTokens: sum.ReasoningTokens,
			OutputTokens: sum.OutputTokens, Units: sum.Units})
		if !ok || source == core.CostNone || list <= 0 {
			out.UnpricedCalls += sum.Calls
			continue
		}
		ratio := round9(sum.VendorCostUSD / list)
		out.Rows = append(out.Rows, DriftRow{Vendor: sum.Vendor, Model: sum.Model, ModelVersion: sum.ModelVersion,
			Calls: sum.Calls, ReportedUSD: round9(sum.VendorCostUSD), ListUSD: round9(list), Ratio: ratio,
			Drifting: sum.Calls >= driftMinCalls && (ratio < driftLow || ratio > driftHigh)})
	}
	slices.SortFunc(out.Rows, func(a, b DriftRow) int {
		return cmp.Or(strings.Compare(a.Vendor, b.Vendor), strings.Compare(a.Model, b.Model), cmp.Compare(a.ModelVersion, b.ModelVersion))
	})
	switch {
	case len(out.Rows) > 0:
	case out.UnpricedCalls > 0:
		out.Note = fmt.Sprintf("the calls with a reported cost in the last %d days ran on model versions with no price bobr can find", days)
	default:
		out.Note = fmt.Sprintf("no vendor reported a cost in the last %d days; drift needs a vendor that reports the cost of each call", days)
	}
	return out, nil
}

// driftRouteVendor is the route entry that prices vendor's sync calls of spec: its first entry for vendor on the
// sync lane, else its first entry for vendor, else none (the model's own price).
func driftRouteVendor(spec core.ModelSpec, vendor string) core.RouteVendor {
	first, found := core.RouteVendor{Vendor: vendor}, false
	for _, tier := range spec.Route {
		for _, rv := range tier.Vendors {
			switch {
			case rv.Vendor != vendor:
			case rv.LaneOf() == core.LaneSync:
				return rv
			case !found:
				first, found = rv, true
			}
		}
	}
	return first
}

// driftModelAt answers the spec of each model version the sums ran on: the snapshot's model when it is at that
// version, else the version's change row. A version it cannot find (0, never written, or a delete) or decode (a
// row an older bobr wrote) is left out, and its calls count as unpriced.
func (s *Service) driftModelAt(ctx context.Context, project string, sums []core.UsageSum) (map[driftKey]core.ModelSpec, error) {
	snap, err := s.registry.Snapshot(project)
	if err != nil {
		return nil, err
	}
	specs := map[driftKey]core.ModelSpec{}
	var refs []core.ObjectVersionRef
	for _, sum := range sums {
		k := driftKey{sum.Model, sum.ModelVersion}
		switch {
		case k.version <= 0:
		case snap.ModelVersion[k.model] == k.version:
			specs[k] = snap.Models[k.model]
		default:
			refs = append(refs, core.ObjectVersionRef{Name: k.model, Version: k.version})
		}
	}
	if len(refs) == 0 {
		return specs, nil
	}
	changes, err := s.store.GetObjectVersions(ctx, project, core.KindModel, refs)
	if err != nil {
		return nil, err
	}
	for _, c := range changes {
		var spec core.ModelSpec
		if err := json.Unmarshal(c.After, &spec); err != nil {
			s.log.Debug("price drift: a model version does not decode; its calls are unpriced", "project", project,
				"model", c.Name, "version", c.Version, "err", err)
			continue
		}
		specs[driftKey{c.Name, c.Version}] = spec
	}
	return specs, nil
}

// driftData is the data of a price.drift notice.
type driftData struct {
	Vendor       string  `json:"vendor"`
	Model        string  `json:"model"`
	ModelVersion int64   `json:"model_version"`
	Days         int     `json:"days"`
	Calls        int64   `json:"calls"`
	ReportedUSD  float64 `json:"reported_usd"`
	ListUSD      float64 `json:"list_usd"`
	Ratio        float64 `json:"ratio"`
}

// driftPass sends price.drift for each vendor and model that drifts over the last 7 days, unless the project has
// a price.drift notice for that vendor and model made in the last 7 days. When two versions of one model drift on
// one vendor, the notice is about the newest.
func driftPass(ctx context.Context, s *Service, project string, rr *RunResult, _ RunOptions) error {
	rep, err := s.Drift(ctx, project, driftDays)
	if err != nil {
		return err
	}
	if !slices.ContainsFunc(rep.Rows, func(r DriftRow) bool { return r.Drifting }) {
		return nil
	}
	sent := map[[2]string]bool{}
	q := core.NoticeQuery{Project: project, Type: "price.drift", Since: s.clock.Now().Add(-driftDays * 24 * time.Hour), Limit: 500}
	for {
		page, err := s.store.ListNotices(ctx, q)
		if err != nil {
			return err
		}
		for _, n := range page {
			var d driftData
			if json.Unmarshal(n.Data, &d) == nil {
				sent[[2]string{d.Vendor, d.Model}] = true
			}
		}
		if len(page) < q.Limit {
			break
		}
		q.BeforeID = page[len(page)-1].ID
	}
	for i := len(rep.Rows) - 1; i >= 0; i-- { // newest version first within a vendor and model
		r := rep.Rows[i]
		key := [2]string{r.Vendor, r.Model}
		if !r.Drifting || sent[key] {
			continue
		}
		sent[key] = true
		data, err := json.Marshal(driftData{Vendor: r.Vendor, Model: r.Model, ModelVersion: r.ModelVersion, Days: driftDays,
			Calls: r.Calls, ReportedUSD: r.ReportedUSD, ListUSD: r.ListUSD, Ratio: r.Ratio})
		if err != nil {
			return err
		}
		s.notify(ctx, rr, core.Notice{Project: project, Type: "price.drift", Subject: "model:" + r.Model, Data: data})
	}
	return nil
}
