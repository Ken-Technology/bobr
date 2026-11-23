// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"context"
	"errors"
	"io"
	"net/http"
	"time"
)

const (
	maxCallBody = 32 << 20  // the largest request body a call route reads
	bodyBudget  = 512 << 20 // the most bytes of call bodies the process holds at once
)

// bodyWait is how long a body waits for room in the budget. A variable so a test can shorten it.
var bodyWait = 5 * time.Second

// readCallBody reads the body of a call route. Every call route reads its body
// through it and nowhere else. A body is at most 32 MiB, and the bodies being
// held by every call of the process share one budget of 512 MiB: a body that
// does not fit waits up to 5 seconds for room, then the call is answered 503
// limited. A body's share is given back when its request ends.
//
// When it returns false it has already answered, through refuse: 413 for a body
// over the limit, 400 for one that could not be read, 503 for no room, 499 for
// a caller that went away.
func (a *API) readCallBody(w http.ResponseWriter, r *http.Request, f ErrorFormat) ([]byte, bool) {
	refuse := func(status int, code, msg string) ([]byte, bool) {
		a.refuse(w, f, callInputFrom(r), status, code, msg)
		return nil, false
	}
	const tooLarge = "the body is larger than 32 MiB"
	if r.ContentLength > maxCallBody {
		return refuse(http.StatusRequestEntityTooLarge, "invalid", tooLarge)
	}
	// A body of unknown length reserves the whole limit until it is read.
	reserve := int64(maxCallBody)
	if r.ContentLength >= 0 {
		reserve = r.ContentLength
	}
	ctx, cancel := context.WithTimeout(r.Context(), bodyWait)
	err := a.bodies.Acquire(ctx, reserve)
	cancel()
	if err != nil {
		if r.Context().Err() != nil {
			return refuse(499, "canceled", "the request was canceled")
		}
		return refuse(http.StatusServiceUnavailable, "limited", "the server is holding too many request bodies; try again")
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxCallBody))
	if err != nil {
		a.bodies.Release(reserve)
		var mbe *http.MaxBytesError
		switch {
		case errors.As(err, &mbe):
			return refuse(http.StatusRequestEntityTooLarge, "invalid", tooLarge)
		case r.Context().Err() != nil:
			return refuse(499, "canceled", "the request was canceled")
		}
		return refuse(http.StatusBadRequest, "invalid", "the body could not be read")
	}
	held := int64(len(body))
	a.bodies.Release(reserve - held)
	// wrap cancels the request's context when the handler returns.
	context.AfterFunc(r.Context(), func() { a.bodies.Release(held) })
	return body, true
}
