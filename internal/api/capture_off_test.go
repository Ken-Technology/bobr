// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api_test

import (
	"net/http"
	"strings"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/fakevendor"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
)

// TestCaptureOffDropsVendorErrorText: a vendor's error text may quote the prompt, so with capture off the row
// keeps the error kind and the HTTP status but no message. bobr's own errors keep their text.
func TestCaptureOffDropsVendorErrorText(t *testing.T) {
	srv := servertest.Start(t)
	fakeA := fakevendor.Start(t)
	srv.RegisterSlice(t, fakeA, nil)
	quoting := fakevendor.Reply{Status: http.StatusBadRequest,
		Body: `{"error":{"message":"Invalid content near 'secret prompt words'","type":"invalid_request_error","code":null}}`}
	// fakeARow makes one call and returns the row of its attempt at fake-a.
	fakeARow := func() core.CallRow {
		t.Helper()
		resp, body := srv.Do(t, "POST", "/v1/chat/completions",
			`{"model":"small-1","messages":[{"role":"user","content":"secret prompt words"}]}`, core.HeaderOperation, "support.reply")
		if resp.StatusCode == http.StatusOK {
			t.Fatalf("call answered 200: %s", body)
		}
		for _, row := range anthAttempts(t, srv, resp.Header.Get(core.HeaderCallID)) {
			if row.Vendor == "fake-a" {
				return row
			}
		}
		t.Fatal("no row for fake-a")
		return core.CallRow{}
	}

	// Capture on, the default: the vendor's text is kept.
	fakeA.Script(quoting)
	if row := fakeARow(); row.ErrorKind != core.ErrBadRequest || row.HTTPStatus != http.StatusBadRequest ||
		!strings.Contains(row.ErrorMessage, "secret prompt words") {
		t.Fatalf("capture on: %+v", row)
	}

	resp, body := srv.Do(t, "PATCH", "/admin/v1/objects/operation/support.reply", `{"patch":{"settings":{"capture":false}}}`,
		core.HeaderReason, "capture off test")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("capture off: %d %s", resp.StatusCode, body)
	}

	// Capture off: the kind and the status, no text.
	fakeA.Script(quoting)
	if row := fakeARow(); row.Status != "error" || row.ErrorKind != core.ErrBadRequest || row.HTTPStatus != http.StatusBadRequest ||
		row.ErrorMessage != "" {
		t.Fatalf("capture off: %+v", row)
	}

	// Capture off and fake-a gone: a network error is bobr's own text, with no HTTP status, and is kept.
	fakeA.Close()
	if row := fakeARow(); row.HTTPStatus != 0 || row.ErrorMessage == "" {
		t.Fatalf("network error: %+v", row)
	}
}
