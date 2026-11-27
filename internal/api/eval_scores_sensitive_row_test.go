// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api_test

import (
	"net/http"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
)

// TestPostScoresSensitiveRowDropsComment: a call made while its operation was sensitive keeps no comment on a
// score after the operation stops being sensitive: its row says sensitive although the live snapshot does not.
func TestPostScoresSensitiveRowDropsComment(t *testing.T) {
	srv, _ := nativeStart(t)
	mark := func(sensitive string) {
		t.Helper()
		resp, body := srv.Do(t, "PATCH", "/admin/v1/objects/operation/support.reply", `{"patch":{"sensitive":`+sensitive+`}}`,
			core.HeaderReason, "test")
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("mark sensitive %s: %d %s", sensitive, resp.StatusCode, body)
		}
	}
	mark("true")
	call := scoreCall(t, srv)
	mark("false")
	got := postScoresOK(t, srv, srv.AdminKey, `{"scores":[{"call_id":"`+call+`","name":"user_rating","value":1,"comment":"private words"}]}`)
	if len(got) != 1 || got[0].Comment != "" {
		t.Fatalf("a score on a call made while sensitive: %+v, want one with no comment", got)
	}
	// A call made after the operation stopped being sensitive keeps its comment.
	plain := scoreCall(t, srv)
	got = postScoresOK(t, srv, srv.AdminKey, `{"scores":[{"call_id":"`+plain+`","name":"user_rating","value":1,"comment":"private words"}]}`)
	if len(got) != 1 || got[0].Comment != "private words" {
		t.Fatalf("a score on a plain call: %+v, want the comment kept", got)
	}
}
