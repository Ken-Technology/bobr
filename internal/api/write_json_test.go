// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"bytes"
	"log/slog"
	"math"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// An answer JSON cannot encode is logged with its route, never dropped without a word.
func TestWriteJSONLogsEncodeErrors(t *testing.T) {
	var log bytes.Buffer
	a := New(Parts{Log: slog.New(slog.NewJSONHandler(&log, nil)), Clock: fixedClock{}, Ledger: &rows{}})
	h := a.wrap(Route{Pattern: "GET /x", Role: RoleNone, Format: FormatAdmin, Handler: func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, map[string]float64{"evidence": math.Inf(1)})
	}})
	h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest("GET", "/x", nil))
	if s := log.String(); !strings.Contains(s, `"msg":"answer not written"`) || !strings.Contains(s, `"route":"GET /x"`) ||
		!strings.Contains(s, "unsupported value") {
		t.Errorf("log = %s, want the encode error with its route", s)
	}
}
