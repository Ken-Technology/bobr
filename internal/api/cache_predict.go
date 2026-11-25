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

// cachePredictBodyLimit is the largest body POST /admin/v1/cache/predict reads: up to 10,000 requests.
const cachePredictBodyLimit = 64 << 20

// cachePredict serves POST /admin/v1/cache/predict: one run's vendor prompt-cache share per lane. It answers
// a.notBuilt while a.p.CachePredictor is nil. The requests are handed to the predictor, which fingerprints
// and drops them: they are never stored or logged.
func (a *API) cachePredict(w http.ResponseWriter, r *http.Request) {
	if a.p.CachePredictor == nil {
		a.notBuilt(w, r)
		return
	}
	var body struct {
		Operation string          `json:"operation"`
		Variant   string          `json:"variant"`
		Requests  []*core.Request `json:"requests"`
		Lanes     []string        `json:"lanes"`
	}
	if err := readJSON(w, r, cachePredictBodyLimit, &body); err != nil {
		writeError(w, FormatAdmin, http.StatusBadRequest, "invalid", err.Error())
		return
	}
	project := principal(r).Project
	release, retry, msg := cachePredictAdmit(a, project)
	if release == nil {
		w.Header().Set("Retry-After", strconv.Itoa(retry))
		writeError(w, FormatAdmin, http.StatusTooManyRequests, "limited", msg)
		return
	}
	rows, err := func() ([]core.LanePrediction, error) {
		defer release() // even when the predictor panics, so the project is not left running
		return a.p.CachePredictor.Predict(r.Context(), core.CachePredictInput{Project: project, Operation: body.Operation,
			Variant: body.Variant, Requests: body.Requests, Lanes: body.Lanes})
	}()
	if err != nil {
		a.writeStoreError(w, FormatAdmin, err)
		return
	}
	if rows == nil {
		rows = []core.LanePrediction{}
	}
	writeJSON(w, http.StatusOK, struct {
		Lanes []core.LanePrediction `json:"lanes"`
	}{rows})
}

// cachePredictKey is one project of one API: two servers in one test process do not share their limits.
type cachePredictKey struct {
	a       *API
	project string
}

// cachePredictState is what a project has running and the start times of its predictions in the last minute.
type cachePredictState struct {
	running bool
	starts  []time.Time
}

var (
	cachePredictMu     sync.Mutex
	cachePredictStates = map[cachePredictKey]*cachePredictState{}
)

// cachePredictAdmit admits one prediction of project: one at a time, 10 a minute. It returns the func to call
// when the prediction ends, or nil with the seconds to wait and the message of a 429.
func cachePredictAdmit(a *API, project string) (release func(), retryAfter int, message string) {
	now := a.p.Clock.Now()
	key := cachePredictKey{a, project}
	cachePredictMu.Lock()
	defer cachePredictMu.Unlock()
	st := cachePredictStates[key]
	if st == nil {
		st = &cachePredictState{}
		cachePredictStates[key] = st
	}
	n := 0
	for n < len(st.starts) && !now.Before(st.starts[n].Add(time.Minute)) {
		n++
	}
	st.starts = st.starts[n:]
	switch {
	case st.running:
		return nil, 1, "one prediction at a time per project: try again in a second"
	case len(st.starts) >= 10:
		wait := st.starts[0].Add(time.Minute).Sub(now)
		return nil, max(1, int(math.Ceil(wait.Seconds()))), "10 predictions a minute per project: try again later"
	}
	st.running = true
	st.starts = append(st.starts, now)
	return func() {
		cachePredictMu.Lock()
		defer cachePredictMu.Unlock()
		st.running = false
	}, 0, ""
}
