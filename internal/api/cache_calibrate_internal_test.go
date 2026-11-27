// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/iotest"

	"github.com/Ken-Technology/bobr/internal/core"
)

// cacheCalibrateCounter counts its fits and answers none.
type cacheCalibrateCounter struct{ n int }

func (c *cacheCalibrateCounter) List(context.Context, string) ([]core.CacheCalibration, error) {
	return nil, nil
}

func (c *cacheCalibrateCounter) Calibrate(context.Context, core.CacheCalibrateInput) ([]core.CacheCalibration, error) {
	c.n++
	return nil, nil
}

// TestCacheCalibrateBodyErrors checks that only a body over the limit is called larger than it: a body that fails
// to arrive (a client that hung up) is a body that could not be read. Neither reaches the calibrator.
func TestCacheCalibrateBodyErrors(t *testing.T) {
	cal := &cacheCalibrateCounter{}
	a := New(Parts{Log: slog.New(slog.DiscardHandler), Clock: fixedClock{}, CacheCalibrator: cal})
	for _, tc := range []struct {
		name string
		body io.Reader
		want string
	}{
		{"a body over 4096 bytes", strings.NewReader(`{"vendor":"` + strings.Repeat("a", 5000) + `"}`),
			`"message":"the body is larger than 4096 bytes"`},
		{"a read that fails", io.MultiReader(strings.NewReader(`{"ven`), iotest.ErrReader(errors.New("connection reset by peer"))),
			`"message":"the body could not be read"`},
	} {
		r := httptest.NewRequest("POST", "/admin/v1/cache/calibrate", tc.body)
		r.Header.Set(core.HeaderReason, "test")
		rec := httptest.NewRecorder()
		a.cacheCalibrate(rec, r)
		if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), `"code":"invalid"`) ||
			!strings.Contains(rec.Body.String(), tc.want) {
			t.Errorf("%s: %d %s, want 400 invalid with %s", tc.name, rec.Code, rec.Body, tc.want)
		}
	}
	if cal.n != 0 {
		t.Errorf("%d fits, want none: a body that was not read reaches no calibrator", cal.n)
	}
}
