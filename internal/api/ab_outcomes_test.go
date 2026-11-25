// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/api"
	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
)

// outcomeList is the answer of GET /admin/v1/outcomes.
type outcomeList struct {
	Outcomes   []core.Outcome `json:"outcomes"`
	NextCursor string         `json:"next_cursor"`
}

// listOutcomesOK lists outcomes with the admin key and the query q, or fails the test.
func listOutcomesOK(t *testing.T, srv *servertest.Server, q string) outcomeList {
	t.Helper()
	resp, body := srv.Do(t, "GET", "/admin/v1/outcomes"+q, "")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("list outcomes%s: %d %s", q, resp.StatusCode, body)
	}
	var out outcomeList
	if err := json.Unmarshal(body, &out); err != nil || out.Outcomes == nil {
		t.Fatalf("list outcomes%s: %v: %s", q, err, body)
	}
	return out
}

// postOutcomes posts body to /v1/outcomes with key.
func postOutcomes(t *testing.T, srv *servertest.Server, key, body string) (*http.Response, []byte) {
	t.Helper()
	return srv.Do(t, "POST", "/v1/outcomes", body, "Authorization", "Bearer "+key)
}

func TestPostOutcomesCallKey(t *testing.T) {
	srv := servertest.Start(t)
	key := rolesKeys(t, srv)[core.RoleCall]
	const one = `{"outcomes":[{"name":"reply","unit":"u0042","value":1,"at":"2026-11-24T10:03:00Z","external_id":"x1"}]}`
	for i, want := range []string{`{"inserted":1,"duplicates":0}`, `{"inserted":0,"duplicates":1}`} {
		resp, body := postOutcomes(t, srv, key, one)
		if resp.StatusCode != http.StatusOK || !sameJSON(t, decode(t, body), want) {
			t.Fatalf("post %d: %d %s, want %s", i+1, resp.StatusCode, body, want)
		}
	}
	got := listOutcomesOK(t, srv, "").Outcomes
	if len(got) != 1 || got[0].Name != "reply" || got[0].Unit != "u0042" || got[0].ExternalID != "x1" ||
		!got[0].At.Equal(time.Date(2026, 11, 24, 10, 3, 0, 0, time.UTC)) {
		t.Fatalf("outcomes = %+v", got)
	}
}

func TestPostOutcomesDefaults(t *testing.T) {
	srv := servertest.Start(t)
	resp, body := srv.Do(t, "POST", "/v1/outcomes", `{"outcomes":[{"name":"booked","tenant":"t1"}]}`)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("post: %d %s", resp.StatusCode, body)
	}
	got := listOutcomesOK(t, srv, "").Outcomes
	if len(got) != 1 || got[0].Value != 1 || got[0].Tenant != "t1" || got[0].At.Location() != time.UTC ||
		time.Since(got[0].At).Abs() > 10*time.Second {
		t.Fatalf("outcomes = %+v, want value 1 and at about now", got)
	}
}

func TestPostOutcomesValidation(t *testing.T) {
	srv := servertest.Start(t)
	many := func(n int) string {
		outs := make([]string, n)
		for i := range outs {
			outs[i] = fmt.Sprintf(`{"name":"reply","unit":"u%d"}`, i)
		}
		return `{"outcomes":[` + strings.Join(outs, ",") + `]}`
	}
	// third puts o after two good outcomes, so the message names outcomes[2].
	third := func(o string) string {
		return `{"outcomes":[{"name":"reply","unit":"u1"},{"name":"reply","unit":"u2"},` + o + `]}`
	}
	for _, tc := range []struct{ name, body, msg string }{
		{"no subject", third(`{"name":"reply"}`), "outcomes[2]: set exactly one of unit, tenant, entity and call_id"},
		{"two subjects", third(`{"name":"reply","unit":"u3","tenant":"t1"}`), "outcomes[2]: set exactly one of unit, tenant, entity and call_id"},
		{"bad name", third(`{"name":"Reply!","unit":"u3"}`), "outcomes[2]: name must be"},
		{"no name", third(`{"unit":"u3"}`), "outcomes[2]: name must be"},
		{"long unit", third(`{"name":"reply","unit":"` + strings.Repeat("u", 257) + `"}`), "outcomes[2]: unit must be at most 256 bytes"},
		{"control character", third(`{"name":"reply","unit":"u\u0007"}`), "outcomes[2]: unit must be at most 256 bytes"},
		{"bad external id", third(`{"name":"reply","unit":"u3","external_id":"x\n1"}`), "outcomes[2]: external_id must be"},
		{"501 outcomes", many(501), "outcomes must hold 1 to 500 outcomes"},
		{"empty list", `{"outcomes":[]}`, "outcomes must hold 1 to 500 outcomes"},
		{"no list", `{}`, "outcomes must hold 1 to 500 outcomes"},
		{"unknown field", `{"outcomes":[{"name":"reply","unit":"u1","text":"hello"}]}`, "unknown field"},
		{"bad time", third(`{"name":"reply","unit":"u3","at":"secret-text-here"}`), "outcomes[2]: at must be an RFC 3339 time"},
		{"time not a string", third(`{"name":"reply","unit":"u3","at":5}`), "the body is not the JSON"},
		{"not JSON", `outcomes`, "the body is not the JSON"},
	} {
		resp, body := srv.Do(t, "POST", "/v1/outcomes", tc.body)
		if resp.StatusCode != http.StatusBadRequest || at(decode(t, body), "error", "code") != "invalid" {
			t.Errorf("%s: %d %s, want 400 invalid", tc.name, resp.StatusCode, body)
			continue
		}
		if msg, _ := at(decode(t, body), "error", "message").(string); !strings.Contains(msg, tc.msg) {
			t.Errorf("%s: message %q, want it to hold %q", tc.name, msg, tc.msg)
		}
		if strings.Contains(string(body), "secret-text-here") {
			t.Errorf("%s: the answer repeats a value of the request: %s", tc.name, body)
		}
	}
	if got := listOutcomesOK(t, srv, "").Outcomes; len(got) != 0 {
		t.Fatalf("refused posts stored %+v", got)
	}
	// 500 outcomes is the most a post takes.
	resp, body := srv.Do(t, "POST", "/v1/outcomes", many(500))
	if resp.StatusCode != http.StatusOK || !sameJSON(t, decode(t, body), `{"inserted":500,"duplicates":0}`) {
		t.Fatalf("500 outcomes: %d %s", resp.StatusCode, body)
	}
}

// heldLedger holds the rows calls record until Flush, like a ledger writer that has not written them yet.
type heldLedger struct {
	core.Ledger // the real writer
	mu          sync.Mutex
	rows        []core.CallRow
}

func (l *heldLedger) Record(row core.CallRow) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.rows = append(l.rows, row)
}

// Flush passes the held rows to the real writer and waits until it has written them.
func (l *heldLedger) Flush(ctx context.Context) error {
	l.mu.Lock()
	rows := l.rows
	l.rows = nil
	l.mu.Unlock()
	for _, row := range rows {
		l.Ledger.Record(row)
	}
	return l.Ledger.(interface{ Flush(context.Context) error }).Flush(ctx)
}

func (l *heldLedger) Close(ctx context.Context) error {
	_ = l.Flush(ctx)
	return l.Ledger.Close(ctx)
}

// TestPostOutcomesByCallID posts an outcome by call id before the ledger has written the call's row, the way
// an app posts right after its call: the post waits for the ledger, so the outcome takes the call's unit.
func TestPostOutcomesByCallID(t *testing.T) {
	srv, _ := nativeStart(t, func(p *api.Parts) { p.Ledger = &heldLedger{Ledger: p.Ledger} })
	resp, body := srv.Do(t, "POST", "/v1/calls", nativeBody("support.reply", "", ""), core.HeaderUnit, "u0042")
	callID := resp.Header.Get(core.HeaderCallID)
	if resp.StatusCode != http.StatusOK || !core.ValidID(callID) {
		t.Fatalf("native call: %d %q %s", resp.StatusCode, callID, body)
	}
	// Not srv.Do, which settles the ledger first: the call's row is still held.
	req, err := http.NewRequest("POST", srv.URL+"/v1/outcomes",
		strings.NewReader(`{"outcomes":[{"name":"reply","call_id":"`+callID+`"}]}`))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+srv.AdminKey)
	req.Header.Set("Content-Type", "application/json")
	resp, err = http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	body, err = io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if err != nil || resp.StatusCode != http.StatusOK || !sameJSON(t, decode(t, body), `{"inserted":1,"duplicates":0}`) {
		t.Fatalf("post: %d %s %v", resp.StatusCode, body, err)
	}
	got := listOutcomesOK(t, srv, "?unit=u0042").Outcomes
	if len(got) != 1 || got[0].CallID != callID || got[0].Unit != "u0042" {
		t.Fatalf("outcomes of unit u0042 = %+v, want the one by call id", got)
	}
}

// outcomesDownStore is a store whose outcome writes cannot reach the database.
type outcomesDownStore struct{ core.Store }

func (outcomesDownStore) InsertOutcomes(context.Context, string, []core.Outcome) (int64, int64, error) {
	return 0, 0, errors.New("connection refused")
}

func TestPostOutcomesStoreDown(t *testing.T) {
	srv := servertest.Start(t, func(p *api.Parts) { p.Store = outcomesDownStore{p.Store} })
	resp, body := srv.Do(t, "POST", "/v1/outcomes", `{"outcomes":[{"name":"reply","unit":"u1"}]}`)
	wantError(t, resp, body, http.StatusServiceUnavailable, "unavailable", "")
	if strings.Contains(string(body), "connection refused") {
		t.Fatalf("the answer holds the store's error: %s", body)
	}
}

func TestListOutcomesRoles(t *testing.T) {
	srv := servertest.Start(t)
	keys := rolesKeys(t, srv)
	resp, body := srv.Do(t, "GET", "/admin/v1/outcomes", "", "Authorization", "Bearer "+keys[core.RoleRead])
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("a read key: %d %s", resp.StatusCode, body)
	}
	resp, body = srv.Do(t, "GET", "/admin/v1/outcomes", "", "Authorization", "Bearer "+keys[core.RoleCall])
	wantError(t, resp, body, http.StatusForbidden, "forbidden", "")
}

func TestListOutcomesQuery(t *testing.T) {
	srv := servertest.Start(t)
	resp, body := srv.Do(t, "POST", "/v1/outcomes", `{"outcomes":[`+
		`{"name":"reply","unit":"u1","at":"2026-11-24T10:00:01Z"},`+
		`{"name":"reply","unit":"u2","at":"2026-11-24T10:00:02Z"},`+
		`{"name":"booked","unit":"u1","at":"2026-11-24T10:00:03Z","value":2.5}]}`)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("post: %d %s", resp.StatusCode, body)
	}
	for _, tc := range []struct{ q, msg string }{
		{"?limit=0", "limit must be"},
		{"?limit=501", "limit must be"},
		{"?limit=two", "limit must be"},
		{"?since=yesterday", "since must be"},
		{"?cursor=nope", "cursor"},
		{"?unit=" + strings.Repeat("u", 257), "unit must be"},
		{"?name=a%07b", "name must be"},
	} {
		resp, body := srv.Do(t, "GET", "/admin/v1/outcomes"+tc.q, "")
		if resp.StatusCode != http.StatusBadRequest || at(decode(t, body), "error", "code") != "invalid" {
			t.Errorf("%s: %d %s, want 400 invalid", tc.q, resp.StatusCode, body)
			continue
		}
		if msg, _ := at(decode(t, body), "error", "message").(string); !strings.Contains(msg, tc.msg) {
			t.Errorf("%s: message %q, want it to hold %q", tc.q, msg, tc.msg)
		}
	}

	page := listOutcomesOK(t, srv, "?limit=2")
	if len(page.Outcomes) != 2 || page.Outcomes[0].Name != "booked" || page.Outcomes[0].Value != 2.5 || page.NextCursor == "" {
		t.Fatalf("page 1 = %+v", page)
	}
	page = listOutcomesOK(t, srv, "?limit=2&cursor="+page.NextCursor)
	if len(page.Outcomes) != 1 || page.Outcomes[0].Unit != "u1" || page.Outcomes[0].Name != "reply" || page.NextCursor != "" {
		t.Fatalf("page 2 = %+v", page)
	}
	if got := listOutcomesOK(t, srv, "?name=reply&since=2026-11-24T10:00:02Z").Outcomes; len(got) != 1 || got[0].Unit != "u2" {
		t.Fatalf("name reply since 10:00:02 = %+v", got)
	}
	if got := listOutcomesOK(t, srv, "?unit=u1").Outcomes; len(got) != 2 {
		t.Fatalf("unit u1 = %+v", got)
	}
}
