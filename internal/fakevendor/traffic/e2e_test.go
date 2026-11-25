// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package traffic_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/Ken-Technology/bobr/internal/fakevendor"
	"github.com/Ken-Technology/bobr/internal/fakevendor/traffic"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
)

// TestTrafficThroughGateway is acceptance step 12 in small: a run through a whole bobr server reaches the fake
// vendor with one system text per signature, and the ledger records every call.
func TestTrafficThroughGateway(t *testing.T) {
	srv := servertest.Start(t)
	a := fakevendor.Start(t)
	srv.RegisterSlice(t, a, nil)

	sum, err := traffic.Run(context.Background(), traffic.Config{
		Gateway: srv.URL, Key: srv.AdminKey, Op: "support.reply", Tenant: "t1",
		Calls: 12, Signatures: 3, Parallel: 3, StaticTokens: 300, DynamicTokens: 10,
	})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if sum.Calls != 12 || sum.Statuses[200] != 12 || sum.Errors != 0 || !sum.OK() {
		t.Fatalf("summary %+v, want 12 calls answered 200", sum)
	}

	systems := map[string]int{}
	chats := 0
	for _, r := range a.Requests() {
		if r.Path != "/v1/chat/completions" {
			continue
		}
		chats++
		if s := systemText(t, r.Body); s != "" {
			systems[s]++
		}
	}
	if chats != 12 {
		t.Errorf("the fake vendor got %d chat requests, want 12", chats)
	}
	if len(systems) != 3 {
		t.Errorf("the fake vendor saw %d distinct system texts, want 3", len(systems))
	}
	for sig := range 3 {
		if n := systems[traffic.StaticText("", sig, 300)]; n != 4 {
			t.Errorf("signature %d's static text reached the vendor %d times, want 4", sig, n)
		}
	}

	srv.Settle(t)
	var n int
	if err := srv.Store.Pool().QueryRow(context.Background(),
		`SELECT count(*) FROM calls WHERE operation = 'support.reply' AND status = 'ok'`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 12 {
		t.Errorf("%d ok calls in the ledger, want 12", n)
	}
}

// systemText is the text of the system message of an OpenAI chat body, whose content is a string or a list of
// text parts; "" when it has none.
func systemText(t *testing.T, body []byte) string {
	t.Helper()
	var in struct {
		Messages []struct {
			Role    string          `json:"role"`
			Content json.RawMessage `json:"content"`
		} `json:"messages"`
	}
	if err := json.Unmarshal(body, &in); err != nil {
		t.Fatalf("vendor request body: %v", err)
	}
	for _, m := range in.Messages {
		if m.Role != "system" {
			continue
		}
		var s string
		if json.Unmarshal(m.Content, &s) == nil {
			return s
		}
		var parts []struct {
			Text string `json:"text"`
		}
		_ = json.Unmarshal(m.Content, &parts)
		var b strings.Builder
		for _, p := range parts {
			b.WriteString(p.Text)
		}
		return b.String()
	}
	return ""
}
