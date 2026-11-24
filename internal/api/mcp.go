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
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, mcpMaxBody))
	if err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			writeError(w, FormatAdmin, http.StatusBadRequest, "invalid", "the body is larger than 16 MiB")
			return
		}
		writeError(w, FormatAdmin, http.StatusBadRequest, "invalid", "cannot read the body: "+err.Error())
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
