// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package evaltest

import (
	"encoding/json"
	"fmt"
	"net/http"
	"testing"

	"github.com/Ken-Technology/bobr/internal/core"
)

// Call makes one native call on operation op asking text (POST /v1/calls with the admin key; header is
// name, value pairs, as servertest's Do takes them) and answers its call id.
func (e *Env) Call(t testing.TB, op, text string, header ...string) string {
	t.Helper()
	body, err := json.Marshal(map[string]any{"operation": op, "request": map[string]any{
		"messages": []map[string]any{{"role": "user", "content": []map[string]string{{"type": "text", "text": text}}}},
	}})
	if err != nil {
		t.Fatalf("evaltest: call %s: %v", op, err)
	}
	resp, out := e.Srv.Do(t, "POST", "/v1/calls", string(body), header...)
	id := resp.Header.Get(core.HeaderCallID)
	if resp.StatusCode != http.StatusOK || id == "" {
		t.Fatalf("evaltest: call %s: %d %s, call id %q", op, resp.StatusCode, out, id)
	}
	return id
}

// Calls makes n native calls on operation op, each asking its own question, and answers their call ids.
func (e *Env) Calls(t testing.TB, n int, op string, header ...string) []string {
	t.Helper()
	ids := make([]string, n)
	for i := range ids {
		ids[i] = e.Call(t, op, fmt.Sprintf("Where is my order? [live-%d-%s]", i+1, core.NewID()), header...)
	}
	return ids
}
