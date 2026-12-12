// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"context"
	"errors"
	"sync"

	"github.com/Ken-Technology/bobr/internal/core"
)

// defaultRealtimeMaxSockets is Parts.RealtimeMaxSockets when it is 0: BOBR_REALTIME_MAX_SOCKETS's default.
const defaultRealtimeMaxSockets = 256

// errStopping is the cause a socket is closed with when bobr stops: its close reason.
var errStopping = errors.New("bobr: the server is stopping")

// realtimeSockets holds the open sockets of the process: the cap, each socket's stop, and the counts /metrics
// reads.
type realtimeSockets struct {
	mu       sync.Mutex
	max      int
	next     uint64
	stopping bool          // DrainRealtime ran: no socket opens from now on
	drained  chan struct{} // closed once bobr is stopping and no socket is open
	stops    map[uint64]context.CancelCauseFunc
	open     map[string]int   // by project
	refused  map[string]int64 // by project: the sockets the cap refused
}

func newRealtimeSockets(max int) *realtimeSockets {
	if max <= 0 {
		max = defaultRealtimeMaxSockets
	}
	return &realtimeSockets{max: max, drained: make(chan struct{}), stops: map[uint64]context.CancelCauseFunc{},
		open: map[string]int{}, refused: map[string]int64{}}
}

// take holds a slot for a socket of project, with its stop, and returns what frees it. When the socket may not
// open, it returns the refusal's message instead: every slot is taken, or bobr is stopping, when the drain would
// neither wait for it nor close it.
func (s *realtimeSockets) take(project string, stop context.CancelCauseFunc) (release func(), refusal string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	switch {
	case s.stopping:
		return nil, "bobr is stopping; try again"
	case len(s.stops) >= s.max:
		s.refused[project]++
		return nil, "bobr holds its most realtime sockets (BOBR_REALTIME_MAX_SOCKETS); try again"
	}
	s.next++
	id := s.next
	s.stops[id] = stop
	s.open[project]++
	return func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		delete(s.stops, id)
		s.open[project]--
		s.closeDrained()
	}, ""
}

// closeDrained closes drained once bobr is stopping and no socket is open. The caller holds s.mu.
func (s *realtimeSockets) closeDrained() {
	if !s.stopping || len(s.stops) > 0 {
		return
	}
	select {
	case <-s.drained:
	default:
		close(s.drained)
	}
}

// DrainRealtime stops taking realtime sockets and waits for the open ones to end on their own, until ctx ends.
// Then it closes the ones left with 1001 and the reason "bobr: the server is stopping", and returns. A socket asked
// for once the drain has begun is refused with 503 limited. Serve runs it as the HTTP server shuts down, with
// BOBR_SHUTDOWN_TIMEOUT's window as ctx, so a socket that ends inside the window ends as it would have, and every
// socket's handler returns, and writes its row, before the ledger closes.
func (a *API) DrainRealtime(ctx context.Context) {
	s := a.sockets
	s.mu.Lock()
	s.stopping = true
	s.closeDrained()
	n := len(s.stops)
	s.mu.Unlock()
	if n > 0 {
		a.p.Log.Info("waiting for the open realtime sockets to end", "sockets", n)
	}
	select {
	case <-s.drained:
		return
	case <-ctx.Done():
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.stops) > 0 {
		a.p.Log.Warn("realtime sockets still open after BOBR_SHUTDOWN_TIMEOUT were closed", "sockets", len(s.stops))
	}
	for _, stop := range s.stops {
		stop(errStopping)
	}
}

// Metrics is the sockets' samples for GET /metrics, one of each per project.
func (s *realtimeSockets) Metrics() []core.Metric {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []core.Metric
	for p, n := range s.open {
		out = append(out, core.Metric{Name: "bobr_realtime_sockets", Help: "Realtime sockets open in this process",
			Type: "gauge", Labels: map[string]string{"project": p}, Value: float64(n)})
	}
	for p, n := range s.refused {
		out = append(out, core.Metric{Name: "bobr_realtime_refused_total", Help: "Realtime sockets refused because the process held BOBR_REALTIME_MAX_SOCKETS",
			Type: "counter", Labels: map[string]string{"project": p}, Value: float64(n)})
	}
	return out
}
