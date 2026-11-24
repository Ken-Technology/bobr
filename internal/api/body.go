// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"os"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
)

const (
	maxCallBody = 32 << 20  // the largest request body a call route reads
	bodyBudget  = 512 << 20 // the default of Parts.BodyBudget (BOBR_BODY_BUDGET)
	bodyStep    = 1 << 20   // a body takes its share of the budget in steps of this many bytes, as they arrive
)

// bodyWait is how long each step of a body waits for room in the budget, and
// bodyTimeout how long a whole body may take to arrive. Variables so a test can shorten them.
var (
	bodyWait    = 5 * time.Second
	bodyTimeout = 60 * time.Second
)

// readCallBody reads the body of a call route whose operation type is typ.
// Every call route reads its body through it and nowhere else. A body is at
// most 32 MiB and must arrive within 60 seconds. The bodies being held by
// every call of the process share one budget (Parts.BodyBudget, 512 MiB by
// default), which counts what has arrived, not what was declared: a body takes
// its share in steps of 1 MiB as it reads them, each step waits up to 5
// seconds for room, and a step that gets none ends the call with 503 limited.
// A body's share is given back when its request ends, or at once when it is
// refused.
//
// When it returns false it has already answered, through refuse, with a row
// of type typ: 413 for a body over the limit, 400 for one that could not be
// read or came too slowly, 503 for no room, 499 for a caller that went away.
func (a *API) readCallBody(w http.ResponseWriter, r *http.Request, f ErrorFormat, typ core.OperationType) ([]byte, bool) {
	var held int64 // the bytes of the budget this body holds
	refuse := func(status int, code, msg string) ([]byte, bool) {
		a.bodies.Release(held)
		in := callInputFrom(r)
		in.Type = typ
		a.refuse(w, f, in, status, code, msg)
		return nil, false
	}
	const tooLarge = "the body is larger than 32 MiB"
	if r.ContentLength > maxCallBody {
		return refuse(http.StatusRequestEntityTooLarge, "invalid", tooLarge)
	}
	// The deadline ends with the read (net/http also clears it when a body
	// ends): left on the connection, it would cancel the call when hit. A
	// refused body keeps it, so the server's own read of what is left of that
	// body cannot hold the connection either.
	rc := http.NewResponseController(w)
	_ = rc.SetReadDeadline(time.Now().Add(bodyTimeout))

	src := http.MaxBytesReader(w, r.Body, maxCallBody)
	var body bytes.Buffer
	for {
		step := int64(bodyStep)
		if r.ContentLength >= 0 {
			// A declared length needs no more than what is left of it, and one byte to see the end.
			step = min(step, r.ContentLength-int64(body.Len())+1)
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
		_, err = io.CopyN(&body, src, step)
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			var mbe *http.MaxBytesError
			switch {
			case errors.As(err, &mbe):
				return refuse(http.StatusRequestEntityTooLarge, "invalid", tooLarge)
			case errors.Is(err, os.ErrDeadlineExceeded): // before the context: a failed read cancels it too
				return refuse(http.StatusBadRequest, "invalid", "the body did not arrive within 60 seconds")
			case r.Context().Err() != nil:
				return refuse(499, "canceled", "the request was canceled")
			}
			return refuse(http.StatusBadRequest, "invalid", "the body could not be read")
		}
	}
	_ = rc.SetReadDeadline(time.Time{})
	size := int64(body.Len())
	a.bodies.Release(held - size)
	// wrap cancels the request's context when the handler returns.
	context.AfterFunc(r.Context(), func() { a.bodies.Release(size) })
	return body.Bytes(), true
}
