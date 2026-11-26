// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"math"
	"net/http"
	"strconv"
	"sync"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
)

// The limits of POST /admin/v1/cache/simulate, per project: one at a time, and this many started a minute.
const cacheSimulatePerMinute = 10

// cacheSimulateMu guards cacheSimulateRuns.
var cacheSimulateMu sync.Mutex

// cacheSimulateRuns is each project's simulations, by server and project, so two servers in one test
// process do not share them.
var cacheSimulateRuns = map[cacheSimulateKey]*cacheSimulateState{}

type cacheSimulateKey struct {
	api     *API
	project string
}

// cacheSimulateState is whether one simulation runs, and the start times of the last minute.
type cacheSimulateState struct {
	running bool
	starts  []time.Time
}

// cacheSimulate serves POST /admin/v1/cache/simulate: the window of an operation variant's recorded calls
// replayed as recorded and once per plan. It calls no vendor and writes nothing. Not built while
// CacheSimulator is nil.
func (a *API) cacheSimulate(w http.ResponseWriter, r *http.Request) {
	if a.p.CacheSimulator == nil {
		a.notBuilt(w, r)
		return
	}
	var body struct {
		Operation string           `json:"operation"`
		Variant   string           `json:"variant"`
		Since     string           `json:"since"`
		Until     string           `json:"until"`
		Plans     []core.CachePlan `json:"plans"`
	}
	if err := readJSON(w, r, 64<<10, &body); err != nil {
		writeError(w, FormatAdmin, http.StatusBadRequest, "invalid", err.Error())
		return
	}
	if body.Operation == "" {
		writeError(w, FormatAdmin, http.StatusBadRequest, "invalid", "operation is required")
		return
	}
	if len(body.Plans) < 1 || len(body.Plans) > 24 {
		writeError(w, FormatAdmin, http.StatusBadRequest, "invalid", "plans must hold 1 to 24 plans")
		return
	}
	p := principal(r)
	in := core.CacheSimulateInput{Project: p.Project, Operation: body.Operation, Variant: body.Variant, Plans: body.Plans}
	for _, f := range []struct {
		name, value string
		dst         *time.Time
	}{{"since", body.Since, &in.Since}, {"until", body.Until, &in.Until}} {
		if f.value == "" {
			continue
		}
		t, err := time.Parse(time.RFC3339, f.value)
		if err != nil {
			writeError(w, FormatAdmin, http.StatusBadRequest, "invalid", f.name+" must be an RFC 3339 time, like 2026-01-02T15:04:05Z")
			return
		}
		*f.dst = t
	}
	release, ok := cacheSimulateAdmit(w, a, p.Project)
	if !ok {
		return
	}
	defer release()
	res, err := a.p.CacheSimulator.Simulate(r.Context(), in)
	if err != nil {
		a.writeStoreError(w, FormatAdmin, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

// cacheSimulateAdmit admits one simulation of project, or writes the 429 and reports false: one runs
// already, or ten started in the last minute by a.p.Clock. release ends the one admitted.
func cacheSimulateAdmit(w http.ResponseWriter, a *API, project string) (release func(), ok bool) {
	now := a.p.Clock.Now()
	key := cacheSimulateKey{api: a, project: project}
	cacheSimulateMu.Lock()
	defer cacheSimulateMu.Unlock()
	st := cacheSimulateRuns[key]
	if st == nil {
		st = &cacheSimulateState{}
		cacheSimulateRuns[key] = st
	}
	n := 0
	for n < len(st.starts) && !st.starts[n].After(now.Add(-time.Minute)) {
		n++
	}
	st.starts = st.starts[n:]
	switch {
	case st.running:
		w.Header().Set("Retry-After", "1")
		writeError(w, FormatAdmin, http.StatusTooManyRequests, "limited", "one simulation at a time per project: try again in a second")
		return nil, false
	case len(st.starts) >= cacheSimulatePerMinute:
		wait := int64(math.Ceil(st.starts[0].Add(time.Minute).Sub(now).Seconds()))
		w.Header().Set("Retry-After", strconv.FormatInt(min(max(wait, 1), 60), 10))
		writeError(w, FormatAdmin, http.StatusTooManyRequests, "limited", "10 simulations a minute per project: try again later")
		return nil, false
	}
	st.running = true
	st.starts = append(st.starts, now)
	return func() {
		cacheSimulateMu.Lock()
		defer cacheSimulateMu.Unlock()
		st.running = false
	}, true
}
