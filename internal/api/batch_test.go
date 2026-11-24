// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
)

// writeBatchError maps each error a batch part answers to its status and code, in the admin and the OpenAI
// format, with err.Error() as the message, except a cost-cap refusal, which answers its own message with no
// "vendor error" prefix.
func TestWriteBatchError(t *testing.T) {
	a, _ := testAPI()
	for _, tc := range []struct {
		err     error
		status  int
		code    string
		message string // "" means err.Error()
	}{
		{core.Errorf(core.ErrBatchRefused, "operation x refuses batch jobs (no_batch)"), http.StatusBadRequest, "batch_refused", ""},
		{&core.VendorError{Kind: core.ErrBudget, Message: "cap"}, http.StatusConflict, "budget_exceeded", "cap"},
		{fmt.Errorf("job j1: %w", &core.VendorError{Kind: core.ErrBudget, Message: "cap"}), http.StatusConflict, "budget_exceeded", "cap"},
		{core.Errorf(core.ErrTooLarge, "the body is larger than 33554432 bytes"), http.StatusRequestEntityTooLarge, "invalid", ""},
		{core.Errorf(core.ErrNotCreator, "job j1 was created by another key; cancelling it needs the change role"), http.StatusForbidden, "forbidden", ""},
		{core.Errorf(core.ErrNotFound, "job j1 not found"), http.StatusNotFound, "not_found", ""},
		{core.Errorf(core.ErrConflict, "job j1 is not a draft"), http.StatusConflict, "conflict", ""},
		{core.Errorf(core.ErrInvalid, "rows: at most 10000"), http.StatusBadRequest, "invalid", ""},
		{&core.VendorError{Kind: core.ErrServer, Message: "x"}, http.StatusInternalServerError, "internal", ""},
	} {
		for _, f := range []ErrorFormat{FormatAdmin, FormatOpenAI} {
			rec := httptest.NewRecorder()
			a.writeBatchError(rec, f, tc.err)
			var body struct {
				Error struct {
					Code    string `json:"code"`
					Message string `json:"message"`
					Type    string `json:"type"`
				} `json:"error"`
			}
			if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
				t.Fatalf("%v: %v: %s", tc.err, err, rec.Body)
			}
			want := tc.err.Error()
			if tc.message != "" {
				want = tc.message
			}
			if tc.status == http.StatusInternalServerError {
				want = "internal error; the server log has the details"
			}
			if rec.Code != tc.status || body.Error.Code != tc.code || body.Error.Message != want {
				t.Errorf("format %d, %v: %d %s %q, want %d %s %q", f, tc.err, rec.Code, body.Error.Code, body.Error.Message, tc.status, tc.code, want)
			}
			if f == FormatOpenAI && body.Error.Type == "" {
				t.Errorf("%v: the OpenAI error has no type: %s", tc.err, rec.Body)
			}
		}
	}
	if !errors.Is(core.Errorf(core.ErrBatchRefused, "x"), core.ErrBatchRefused) {
		t.Fatal("Errorf does not wrap ErrBatchRefused")
	}
}
