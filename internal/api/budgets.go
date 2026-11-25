// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"cmp"
	"errors"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/store"
)

// Budget reads: every budget's state, and one budget with a page of its buckets, its forecast, its bounds and
// its untrusted spend.

// listBudgets is GET /admin/v1/budgets: every budget of the key's project, by name, in its current window,
// without its buckets.
func (a *API) listBudgets(w http.ResponseWriter, r *http.Request) {
	list, err := a.p.Store.ListBudgets(r.Context(), principal(r).Project, a.p.Clock.Now())
	if err != nil {
		a.writeStoreError(w, FormatAdmin, err)
		return
	}
	if list == nil {
		list = []core.BudgetStatus{}
	}
	writeJSON(w, http.StatusOK, struct {
		Budgets []core.BudgetStatus `json:"budgets"`
	}{list})
}

// maxBucketParam is the most bytes the bucket query parameter takes (api/openapi.yaml).
const maxBucketParam = 1024

// validBucketParam reports whether v can name a bucket: dimension=value pairs joined by ",", each dimension one
// of core.BudgetDims and each value one core.ValidBucketValue accepts.
func validBucketParam(v string) bool {
	if len(v) > maxBucketParam {
		return false
	}
	for _, part := range strings.Split(v, ",") {
		dim, value, ok := strings.Cut(part, "=")
		if !ok || !slices.Contains(core.BudgetDims, core.BudgetDim(dim)) || !core.ValidBucketValue(value) {
			return false
		}
	}
	return true
}

// getBudget is GET /admin/v1/budgets/{name}: one budget with one page of its buckets. With bucket, the top-level
// numbers and the buckets are that one bucket's. The forecast, the bounds (hard budgets only) and the untrusted
// spend come from their own store methods; each is left out while its method answers store.ErrNotBuilt.
func (a *API) getBudget(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	name := r.PathValue("name")
	bad := func(msg string) { writeError(w, FormatAdmin, http.StatusBadRequest, "invalid", msg) }
	if msg := textFilters(q, "cursor"); msg != "" {
		bad(msg)
		return
	}
	bucket := q.Get("bucket")
	if bucket != "" && !validBucketParam(bucket) {
		bad("bucket must name one bucket as dimension=value pairs joined by commas, such as tenant=t1")
		return
	}
	limit := 0
	if v := q.Get("limit"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 || n > 1000 {
			bad("limit must be a whole number from 1 to 1000")
			return
		}
		limit = n
	}
	ctx, project, now := r.Context(), principal(r).Project, a.p.Clock.Now()

	// 1. The summary: the list's row, so the list and the budget read one state rule.
	list, err := a.p.Store.ListBudgets(ctx, project, now)
	if err != nil {
		a.writeStoreError(w, FormatAdmin, err)
		return
	}
	i := slices.IndexFunc(list, func(s core.BudgetStatus) bool { return s.Name == name })
	if i < 0 {
		writeError(w, FormatAdmin, http.StatusNotFound, "not_found", "budget "+name+" does not exist")
		return
	}
	st := list[i]

	// 2. The page of buckets; with bucket, the top-level numbers are that bucket's.
	st.Buckets, st.NextCursor, err = a.p.Store.BudgetBuckets(ctx, core.BudgetBucketFilter{Project: project, Budget: name,
		Bucket: bucket, Cursor: q.Get("cursor"), Limit: limit, Now: now})
	if err != nil {
		a.writeStoreError(w, FormatAdmin, err)
		return
	}
	if bucket != "" && len(st.Buckets) == 1 {
		b := st.Buckets[0]
		st.Spent, st.Limit, st.Used = b.Spent, b.Limit, b.Used
		if st.State != core.BudgetLevelCounting {
			st.State = b.State
		}
	}

	// 3. The forecast: each bucket of the page its own, and at the top the bucket asked for, else the one that
	// runs out first.
	forecasts, err := a.p.Store.BudgetForecast(ctx, project, map[string]core.BudgetSpec{name: st.Spec}, now)
	switch {
	case errors.Is(err, store.ErrNotBuilt):
	case err != nil:
		a.writeStoreError(w, FormatAdmin, err)
		return
	default:
		byBucket := make(map[string]core.BudgetForecast, len(forecasts[name]))
		for _, f := range forecasts[name] {
			byBucket[f.Bucket] = f
		}
		for i := range st.Buckets {
			if f, ok := byBucket[st.Buckets[i].Bucket]; ok {
				st.Buckets[i].Forecast = &f
			}
		}
		st.Forecast = topForecast(forecasts[name], bucket)
	}

	// 4. The bounds, of a hard budget only.
	if st.Spec.Hard {
		bounds, err := a.p.Store.BudgetBounds(ctx, project, name, st.Spec, now)
		switch {
		case errors.Is(err, store.ErrNotBuilt):
		case err != nil:
			a.writeStoreError(w, FormatAdmin, err)
			return
		default:
			st.Bounds = &bounds
		}
	}

	// 5. What rows apps posted spent in the budget's scope and window; they never count.
	untrusted, err := a.p.Store.UntrustedSpend(ctx, project, st.Spec, now)
	switch {
	case errors.Is(err, store.ErrNotBuilt):
	case err != nil:
		a.writeStoreError(w, FormatAdmin, err)
		return
	default:
		st.UntrustedSpent = &untrusted
	}
	writeJSON(w, http.StatusOK, st)
}

// topForecast is the forecast getBudget answers at the top: the bucket's when bucket is set, else the bucket
// closest to running out: the earliest run-out time first, then a bucket that does not run out at its rate,
// with the least remaining, then by bucket name. It is nil when there is none.
func topForecast(forecasts []core.BudgetForecast, bucket string) *core.BudgetForecast {
	if bucket != "" {
		for _, f := range forecasts {
			if f.Bucket == bucket {
				return &f
			}
		}
		return nil
	}
	if len(forecasts) == 0 {
		return nil
	}
	f := slices.MinFunc(forecasts, func(a, b core.BudgetForecast) int {
		switch {
		case a.RunsOutAt != nil && b.RunsOutAt == nil:
			return -1
		case a.RunsOutAt == nil && b.RunsOutAt != nil:
			return 1
		case a.RunsOutAt != nil:
			if c := a.RunsOutAt.Compare(*b.RunsOutAt); c != 0 {
				return c
			}
		}
		return cmp.Or(cmp.Compare(a.Remaining, b.Remaining), strings.Compare(a.Bucket, b.Bucket))
	})
	return &f
}
