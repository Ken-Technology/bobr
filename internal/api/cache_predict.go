// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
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
// a.notBuilt while a.p.CachePredictor is nil. The project's slot is taken before the body is read, so a
// refused request never reads it, and the body is read through the shared body budget. The requests are
// handed to the predictor, which fingerprints and drops them: they are never stored or logged.
func (a *API) cachePredict(w http.ResponseWriter, r *http.Request) {
	if a.p.CachePredictor == nil {
		a.notBuilt(w, r)
		return
	}
	project := principal(r).Project
	release, retry, msg := cachePredictAdmit(a, project)
	if release == nil {
		w.Header().Set("Retry-After", strconv.Itoa(retry))
		writeError(w, FormatAdmin, http.StatusTooManyRequests, "limited", msg)
		return
	}
	ran := false
	defer func() { release(ran) }() // even when the predictor panics, so the project is not left running
	raw, ok := a.cachePredictReadBody(w, r)
	if !ok {
		return
	}
	var body struct {
		Operation string          `json:"operation"`
		Variant   string          `json:"variant"`
		Requests  []*core.Request `json:"requests"`
		Lanes     []string        `json:"lanes"`
	}
	if err := cachePredictDecode(raw, &body); err != nil {
		writeError(w, FormatAdmin, http.StatusBadRequest, "invalid", err.Error())
		return
	}
	ran = true
	rows, err := a.p.CachePredictor.Predict(r.Context(), core.CachePredictInput{Project: project, Operation: body.Operation,
		Variant: body.Variant, Requests: body.Requests, Lanes: body.Lanes})
	switch {
	case errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
		writeError(w, FormatAdmin, 499, "canceled", "the request was canceled") // the caller went away: not a server error
		return
	case err != nil:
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

// cachePredictReadBody reads the body, at most cachePredictBodyLimit bytes, through the budget the call routes'
// bodies share (Parts.BodyBudget, see readCallBody), as mcpReadBody does: it takes its share in steps as the
// bytes arrive, each step waiting up to bodyWait for room, the whole body must arrive within bodyTimeout, and
// its share is given back when the request ends. When it returns false it has answered: 503 limited for no
// room, 400 invalid for a body too large or not read, 499 canceled for a caller that went away.
func (a *API) cachePredictReadBody(w http.ResponseWriter, r *http.Request) ([]byte, bool) {
	var held int64 // the bytes of the budget this body holds
	refuse := func(status int, code, msg string) ([]byte, bool) {
		a.bodies.Release(held)
		writeError(w, FormatAdmin, status, code, msg)
		return nil, false
	}
	const tooLarge = "the body is larger than 64 MiB"
	if r.ContentLength > cachePredictBodyLimit {
		return refuse(http.StatusBadRequest, "invalid", tooLarge)
	}
	rc := http.NewResponseController(w)
	_ = rc.SetReadDeadline(time.Now().Add(bodyTimeout))
	src := http.MaxBytesReader(w, r.Body, cachePredictBodyLimit)
	var body bytes.Buffer
	for {
		step := int64(bodyStep)
		if r.ContentLength >= 0 {
			step = min(step, r.ContentLength-int64(body.Len())+1) // what is left, and one byte to see the end
		}
		ctx, cancel := context.WithTimeout(r.Context(), bodyWait)
		err := a.bodies.Acquire(ctx, step)
		cancel()
		if err != nil {
			if r.Context().Err() != nil {
				return refuse(499, "canceled", "the request was canceled")
			}
			return refuse(http.StatusServiceUnavailable, "limited", "the server is holding too many request bodies; try again")
		}
		held += step
		if _, err = io.CopyN(&body, src, step); errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			var mbe *http.MaxBytesError
			if errors.As(err, &mbe) {
				return refuse(http.StatusBadRequest, "invalid", tooLarge)
			}
			return refuse(http.StatusBadRequest, "invalid", "cannot read the body: "+err.Error())
		}
	}
	_ = rc.SetReadDeadline(time.Time{})
	size := int64(body.Len())
	a.bodies.Release(held - size)
	context.AfterFunc(r.Context(), func() { a.bodies.Release(size) }) // wrap cancels it when the handler returns
	return body.Bytes(), true
}

// cachePredictDecode decodes one JSON object from raw into v, unknown fields refused, as readJSON does. Its
// error text is safe to return as a 400 invalid message.
func cachePredictDecode(raw []byte, v any) error {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		if errors.Is(err, io.EOF) {
			return errors.New("the body is empty; send a JSON object")
		}
		return fmt.Errorf("the body is not the JSON this route takes: %v", err)
	}
	if _, err := dec.Token(); err != io.EOF {
		return errors.New("the body has data after the JSON object")
	}
	return nil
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

// cachePredictAdmit takes project's one prediction at a time before its body is read, and refuses it when 10
// predictions started in the last minute. It returns the func to call when the request ends, with ran true when
// the prediction ran (the body decoded and Predict was called), which counts it toward the 10 a minute at the
// time it was admitted; or nil with the seconds to wait and the message of a 429.
func cachePredictAdmit(a *API, project string) (release func(ran bool), retryAfter int, message string) {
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
	return func(ran bool) {
		cachePredictMu.Lock()
		defer cachePredictMu.Unlock()
		st.running = false
		if ran {
			st.starts = append(st.starts, now)
		}
	}, 0, ""
}
