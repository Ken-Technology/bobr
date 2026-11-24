// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"time"

	"github.com/Ken-Technology/bobr/internal/catalog"
	"github.com/Ken-Technology/bobr/internal/mcp"
)

// mcpMaxBody is the largest MCP message POST /mcp reads: 16 MiB.
const mcpMaxBody = 16 << 20

// mcpPost serves POST /mcp: one MCP JSON-RPC message per request, answered as JSON. A tool call runs its
// admin request in-process through a.Handler() with this request's key, so each route's own checks and
// audit row are exactly those of the same CLI command.
func (a *API) mcpPost(w http.ResponseWriter, r *http.Request) {
	if !mcpOriginOK(r) {
		writeError(w, FormatAdmin, http.StatusForbidden, "forbidden", "origin "+r.Header.Get("Origin")+" is not allowed")
		return
	}
	body, ok := a.mcpReadBody(w, r)
	if !ok {
		return
	}
	reply := mcp.New(catalog.All(), a.p.Version).Handle(r.Context(), a.mcpInProcess(r), body, r.Header)
	if reply.Body == nil {
		w.WriteHeader(reply.Status)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(reply.Status)
	_, _ = w.Write(reply.Body)
}

// mcpReadBody reads one MCP message of at most 16 MiB through the budget the call routes' bodies share
// (Parts.BodyBudget, see readCallBody), so MCP messages cannot hold memory the budget does not count: it
// takes its share in steps as the bytes arrive, each step waiting up to bodyWait for room, the whole body
// must arrive within bodyTimeout, and its share is given back when the request ends. When it returns false
// it has answered: 503 limited for no room, 400 invalid for a body too large or not read.
func (a *API) mcpReadBody(w http.ResponseWriter, r *http.Request) ([]byte, bool) {
	var held int64 // the bytes of the budget this body holds
	refuse := func(status int, code, msg string) ([]byte, bool) {
		a.bodies.Release(held)
		writeError(w, FormatAdmin, status, code, msg)
		return nil, false
	}
	const tooLarge = "the body is larger than 16 MiB"
	if r.ContentLength > mcpMaxBody {
		return refuse(http.StatusBadRequest, "invalid", tooLarge)
	}
	rc := http.NewResponseController(w)
	_ = rc.SetReadDeadline(time.Now().Add(bodyTimeout))
	src := http.MaxBytesReader(w, r.Body, mcpMaxBody)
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

// mcpNotAllowed answers every other method on /mcp with 405 and Allow: POST. Clients of the 2025 revisions
// open a stream with GET and end a session with DELETE; this revision has neither, and bobr keeps no session.
func (a *API) mcpNotAllowed(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Allow", http.MethodPost)
	writeError(w, FormatAdmin, http.StatusMethodNotAllowed, "invalid", "/mcp takes POST only: one MCP message per request")
}

// mcpOriginOK reports whether r may be served: no Origin header, or one whose host is r.Host. This is the
// Streamable HTTP transport's guard against DNS rebinding; a coding agent sends no Origin.
func mcpOriginOK(r *http.Request) bool {
	origin := r.Header.Get("Origin")
	if origin == "" {
		return true
	}
	u, err := url.Parse(origin)
	return err == nil && u.Host != "" && strings.EqualFold(u.Host, r.Host)
}

// mcpInProcess returns the Doer the tool calls of r run through. Each call is a new request served by
// a.Handler() with r's Authorization, Host and RemoteAddr, so it passes the route's own key check, role check
// and audit, as the same CLI command would. Its context is cancelled with the tool call's but carries none of
// its values, so the inner route reads the key itself and no principal of the outer request leaks in.
func (a *API) mcpInProcess(r *http.Request) mcp.Doer {
	return mcp.DoerFunc(func(ctx context.Context, req catalog.Request) (int, []byte, error) {
		var body io.Reader
		if req.Body != nil {
			b, err := json.Marshal(req.Body)
			if err != nil {
				return 0, nil, err
			}
			body = bytes.NewReader(b)
		}
		target := req.Path
		if len(req.Query) > 0 {
			target += "?" + req.Query.Encode()
		}
		inner, cancel := context.WithCancel(context.Background())
		defer cancel()
		stop := context.AfterFunc(ctx, cancel)
		defer stop()
		hr, err := http.NewRequestWithContext(inner, req.Method, target, body)
		if err != nil {
			return 0, nil, err
		}
		hr.Host, hr.RemoteAddr = r.Host, r.RemoteAddr
		if auth := r.Header.Get("Authorization"); auth != "" {
			hr.Header.Set("Authorization", auth)
		}
		if req.Body != nil {
			hr.Header.Set("Content-Type", "application/json")
		}
		for k, v := range req.Header {
			hr.Header.Set(k, v)
		}
		rec := httptest.NewRecorder()
		a.Handler().ServeHTTP(rec, hr)
		return rec.Code, rec.Body.Bytes(), nil
	})
}
