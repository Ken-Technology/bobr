// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/iotest"

	"github.com/Ken-Technology/bobr/internal/core"
)

// An accept or a reject says its body is too large only when it is: any other read error says so as it is.
func TestReviewActionBodyErrors(t *testing.T) {
	for _, c := range []struct {
		name string
		body func() *http.Request
		want string
	}{
		{"over 4 KB", func() *http.Request {
			return httptest.NewRequest("POST", "/admin/v1/catalog/review/1/reject", strings.NewReader(strings.Repeat("x", 4<<10+1)))
		}, "the body is larger than 4096 bytes"},
		{"read fails", func() *http.Request {
			return httptest.NewRequest("POST", "/admin/v1/catalog/review/1/reject", iotest.ErrReader(errors.New("connection reset")))
		}, "the body could not be read: connection reset"},
	} {
		r := c.body()
		r.SetPathValue("id", "1")
		r.Header.Set(core.HeaderReason, "r")
		w := httptest.NewRecorder()
		if _, _, ok := (&API{}).reviewAction(w, r); ok {
			t.Fatalf("%s: the body was read", c.name)
		}
		var got struct {
			Error struct{ Code, Message string } `json:"error"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil || w.Code != http.StatusBadRequest || got.Error.Code != "invalid" ||
			got.Error.Message != c.want {
			t.Errorf("%s: %d %s, want 400 invalid %q", c.name, w.Code, w.Body.Bytes(), c.want)
		}
	}
}
