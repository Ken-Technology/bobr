// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package modelcat

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/store"
)

// Gate 70: before a family moves to a model, one probe call through the gateway pipeline, in process, on the first
// vendor of the new model's route that serves it. A pass counts for 24 hours. Every probe counts toward the limits,
// failed or not: one per vendor and model per UTC day, and 20 per project per UTC day. Three failures in a row
// open a probe review item. The probe's reply is never read here: a failure is its error kind and HTTP status.

const (
	probeOperation = "bobr.probe"
	probeReuse     = 24 * time.Hour // how long a pass counts
	probeDayLimit  = 20             // probes per project per UTC day
	probeItemAfter = 3              // failures in a row that open a probe review item
)

func init() {
	registerGate(70, "probe", probeGate)
}

// probeTag is the run tag of the probes sent on t's UTC day, such as "catalog-probe-2026-11-23".
func probeTag(t time.Time) string { return "catalog-probe-" + t.UTC().Format("2006-01-02") }

// probeGate probes the model gate 60 built or reused for m, unless the project turned the probe off, the run is
// dry, or a pass from the last 24 hours on the same vendor answers it. Anything that keeps the probe from passing
// now is later: the move waits for the next run, with no notice.
func probeGate(ctx context.Context, s *Service, p *famPlan, m core.CatalogModel) verdict {
	if on := p.Snap.Settings.Catalog.Probe; on != nil && !*on {
		return passVerdict
	}
	if p.DryRun {
		return passVerdict
	}
	model, id, now := p.To, m.ID, s.clock.Now()
	later := func(reason string) verdict { return verdict{Kind: "later", Reason: reason} }
	failed := func(err error) verdict {
		s.log.Warn("family probe: the store failed", "project", p.Project, "family", p.Name, "model", model, "err", err)
		return later(err.Error())
	}
	vendor := probeVendor(p.ToSpec, p.Served)
	if vendor == "" {
		return later(fmt.Sprintf("no vendor in %s's route serves %s", model, id))
	}

	rows, _, err := s.store.ListCalls(ctx, p.Project, core.CallFilter{Operation: probeOperation, Model: model, Vendor: vendor, Limit: 30})
	if err != nil {
		return failed(err)
	}
	past := probeCalls(rows)
	if len(past) > 0 {
		last := past[0]
		if last.passed() && now.Sub(last.started()) < probeReuse {
			return passVerdict
		}
		if last.rows[0].Run == probeTag(now) {
			return later(fmt.Sprintf("the probe on %s failed today (%s); the next probe is tomorrow (UTC)", vendor, probeKind(last.rows[0], nil)))
		}
	}
	sent, err := s.probesToday(ctx, p.Project, now)
	if err != nil {
		return failed(err)
	}
	if sent >= probeDayLimit {
		return later(fmt.Sprintf("this project's %d probes for today are used; the next probe is tomorrow (UTC)", probeDayLimit))
	}
	if p.Opts.Prober == nil {
		return later("no prober in this run")
	}

	row, err := p.Opts.Prober.Probe(ctx, p.Project, model, vendor)
	if err == nil && row.Status == "ok" {
		return passVerdict
	}
	desc := probeKind(row, err)
	if status := probeHTTPStatus(row, err); status != 0 {
		desc += ", HTTP " + strconv.Itoa(status)
	}
	// The failures in a row: this one, then the earlier probes up to the first that passed. The ledger may not
	// hold this probe's rows yet, so they are left out of the earlier ones.
	inRow := 1
	for _, c := range past {
		if c.rows[0].CallID == row.CallID && row.CallID != "" {
			continue
		}
		if c.passed() {
			break
		}
		inRow++
	}
	if inRow >= probeItemAfter {
		count := "three"
		if inRow > probeItemAfter {
			count = strconv.Itoa(inRow)
		}
		details := map[string]string{"family": p.Name, "model": model, "identity": id, "vendor": vendor,
			"reason": fmt.Sprintf("%s probes in a row failed on %s: %s", count, vendor, desc)}
		raw, _ := json.Marshal(details) // a map of strings always marshals
		_, _, err := s.store.AddReview(ctx, core.ReviewItem{Project: p.Project, Kind: "probe", Subject: "family:" + p.Name + ":" + id,
			Details: raw, OpenedAt: now})
		switch {
		case errors.Is(err, store.ErrNotBuilt):
			s.log.Debug("probe review item not opened: not built yet", "project", p.Project, "family", p.Name, "err", err)
		case err != nil:
			return failed(err)
		}
	}
	return later(fmt.Sprintf("the probe on %s failed (%s); the move waits for the next probe", vendor, desc))
}

// probeVendor is the first vendor of spec's live route, in tier order and then entry order, that serves the
// identity: one of served. "" when none does.
func probeVendor(spec core.ModelSpec, served []core.VendorSince) string {
	for _, tier := range spec.Route {
		for _, rv := range tier.Vendors {
			if rv.LaneOf() != core.LaneSync {
				continue // a probe is a live call: Settings.Vendors picks only from the sync route
			}
			for _, v := range served {
				if v.Vendor == rv.Vendor {
					return rv.Vendor
				}
			}
		}
	}
	return ""
}

// probeCall is one probe the ledger holds: its attempts, newest first.
type probeCall struct{ rows []core.CallRow }

// probeCalls groups ledger rows, newest first, by call, in the order the calls come.
func probeCalls(rows []core.CallRow) []probeCall {
	var out []probeCall
	at := map[string]int{}
	for _, r := range rows {
		i, ok := at[r.CallID]
		if !ok {
			i = len(out)
			at[r.CallID] = i
			out = append(out, probeCall{})
		}
		out[i].rows = append(out[i].rows, r)
	}
	return out
}

// passed reports whether any attempt of the probe answered.
func (c probeCall) passed() bool {
	for _, r := range c.rows {
		if r.Status == "ok" {
			return true
		}
	}
	return false
}

// started is when the probe's first attempt started.
func (c probeCall) started() time.Time { return c.rows[len(c.rows)-1].StartedAt }

// probesToday counts the project's probes on now's UTC day, every model and vendor, failed or not.
func (s *Service) probesToday(ctx context.Context, project string, now time.Time) (int, error) {
	seen := map[string]bool{}
	f := core.CallFilter{Operation: probeOperation, Run: probeTag(now), Limit: 100}
	for {
		rows, next, err := s.store.ListCalls(ctx, project, f)
		if err != nil {
			return 0, err
		}
		for _, r := range rows {
			seen[r.CallID] = true
		}
		if next == "" || len(seen) >= probeDayLimit {
			return len(seen), nil
		}
		f.Cursor = next
	}
}

// probeKind is a failed probe's error kind: the row's, else the vendor error's, else the row's status.
func probeKind(row core.CallRow, err error) string {
	if row.ErrorKind != "" {
		return string(row.ErrorKind)
	}
	if ve := (*core.VendorError)(nil); errors.As(err, &ve) && ve.Kind != "" {
		return string(ve.Kind)
	}
	if row.Status != "" && row.Status != "ok" {
		return row.Status
	}
	return "error"
}

// probeHTTPStatus is a failed probe's HTTP status: the row's, else the vendor error's; 0 when it has none.
func probeHTTPStatus(row core.CallRow, err error) int {
	if row.HTTPStatus != 0 {
		return row.HTTPStatus
	}
	if ve := (*core.VendorError)(nil); errors.As(err, &ve) {
		return ve.HTTPStatus
	}
	return 0
}
