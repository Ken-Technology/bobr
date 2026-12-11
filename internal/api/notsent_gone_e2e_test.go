// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api_test

import (
	"context"
	"net/http"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/api"
	"github.com/Ken-Technology/bobr/internal/core"
)

// TestNotSentRefusalsMakeNoGoneStreak: an adapter's refusal made before anything was sent (NotSent) writes its
// attempt row with status refused, so a run of them on one vendor model, however long, is never a gone streak.
// The same run of the vendor's own 404 answers still is one.
func TestNotSentRefusalsMakeNoGoneStreak(t *testing.T) {
	for _, c := range []struct {
		name   string
		calls  int
		err    *core.VendorError
		status string
		http   int
		streak bool
	}{
		{"refused before sending", 7, &core.VendorError{Kind: core.ErrUnavailable, NotSent: true,
			Message: "bobr: vendor stub-a takes no voice_settings"}, "refused", 0, false},
		// Five: the fifth counted failure opens the vendor's circuit, so a sixth call would not reach it.
		{"the vendor's 404", 5, &core.VendorError{Kind: core.ErrUnavailable, HTTPStatus: http.StatusNotFound,
			Message: "the model does not exist"}, "error", http.StatusNotFound, true},
	} {
		t.Run(c.name, func(t *testing.T) {
			clock := &abClock{}
			srv, stub := audioSetup(t, func(p *api.Parts) { p.Clock = clock })
			stub.setSpeak(func(context.Context, *core.SpeakRequest) (*core.SpeakResponse, error) { return nil, c.err })
			since := clock.Now().Add(-time.Hour)
			for i := range c.calls {
				if i > 0 {
					clock.advance(3 * time.Minute) // the run spans well over ten minutes
				}
				resp, raw := srv.Do(t, "POST", "/v1/audio/speech", `{"model":"any","input":"Hi","voice":"alloy"}`,
					core.HeaderOperation, "call.tts")
				if resp.StatusCode != http.StatusBadGateway {
					t.Fatalf("call %d: %d %s, want 502", i+1, resp.StatusCode, raw)
				}
				row := audioOneRow(t, srv, resp)
				if row.Status != c.status || row.ErrorKind != core.ErrUnavailable || row.HTTPStatus != c.http ||
					row.Vendor != "stub-a" || row.VendorModel != "tts-1" || !row.Trusted || row.Sent() != (c.status == "error") {
					t.Errorf("call %d: row status %s, kind %s, http %d on %s/%s, sent %v, want status %s, kind unavailable, "+
						"http %d on stub-a/tts-1", i+1, row.Status, row.ErrorKind, row.HTTPStatus, row.Vendor, row.VendorModel,
						row.Sent(), c.status, c.http)
				}
			}
			srv.Settle(t)
			streaks, err := srv.Store.UnavailableStreaks(context.Background(), "demo", since)
			if err != nil {
				t.Fatal(err)
			}
			switch {
			case !c.streak && len(streaks) != 0:
				t.Errorf("streaks %+v, want none: nothing was sent", streaks)
			case c.streak && (len(streaks) != 1 || streaks[0].Vendor != "stub-a" || streaks[0].VendorModel != "tts-1" ||
				streaks[0].Attempts != c.calls || streaks[0].Calls != c.calls):
				t.Errorf("streaks %+v, want one of %d attempts on stub-a/tts-1", streaks, c.calls)
			}
		})
	}
}
