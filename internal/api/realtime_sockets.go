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
	stopping bool // CloseRealtime ran: no socket opens from now on
	stops    map[uint64]context.CancelCauseFunc
	open     map[string]int   // by project
	refused  map[string]int64 // by project: the sockets the cap refused
}

func newRealtimeSockets(max int) *realtimeSockets {
	if max <= 0 {
		max = defaultRealtimeMaxSockets
	}
	return &realtimeSockets{max: max, stops: map[uint64]context.CancelCauseFunc{}, open: map[string]int{}, refused: map[string]int64{}}
}

// take holds a slot for a socket of project, with its stop, and returns what frees it. When the socket may not
// open, it returns the refusal's message instead: every slot is taken, or bobr is stopping, when no
// CloseRealtime would come to close it.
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
	}, ""
}

// CloseRealtime closes every open realtime socket with 1001 and the reason "bobr: the server is stopping", and
// refuses every socket after them. Serve calls it when the HTTP server starts to shut down, so each socket's
// handler returns, and writes its row, before the ledger closes.
func (a *API) CloseRealtime() {
	s := a.sockets
	s.mu.Lock()
	defer s.mu.Unlock()
	s.stopping = true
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
