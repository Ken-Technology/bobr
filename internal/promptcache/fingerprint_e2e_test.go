// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package promptcache_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/fakevendor"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
)

// TestFingerprintsEndToEnd: three chat calls through the gateway with one system text are fingerprinted off the
// call path, read back joined to the ledger with one signature, and no text reaches call_prefixes.
func TestFingerprintsEndToEnd(t *testing.T) {
	srv := servertest.Start(t)
	a := fakevendor.Start(t)
	srv.RegisterSlice(t, a, nil)

	var system strings.Builder
	words := []string{"zebracorn", "lantern", "meadow", "quartz", "pillow", "orbit", "saffron", "tundra"}
	for i := 0; system.Len() < 3000; i++ {
		fmt.Fprintf(&system, "%s rule %d. ", words[i%len(words)], i)
	}
	for _, user := range []string{"Where is my zebracorn?", "Can I return a lantern?", "Is the meadow open on Sunday?"} {
		body, err := json.Marshal(map[string]any{"model": "small-1", "messages": []map[string]string{
			{"role": "system", "content": system.String()}, {"role": "user", "content": user}}})
		if err != nil {
			t.Fatal(err)
		}
		resp, out := srv.Do(t, "POST", "/v1/chat/completions", string(body), core.HeaderOperation, "support.reply")
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("chat: %d %s", resp.StatusCode, out)
		}
	}
	srv.Settle(t)

	ctx := context.Background()
	var calls []core.PrefixCall
	deadline := time.Now().Add(5 * time.Second)
	for {
		var err error
		calls, err = srv.Store.PrefixCalls(ctx, core.PrefixQuery{Project: "demo", Operation: "support.reply"})
		if err != nil {
			t.Fatal(err)
		}
		if len(calls) >= 3 || time.Now().After(deadline) {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	if len(calls) != 3 {
		t.Fatalf("%d fingerprinted calls, want 3", len(calls))
	}
	for _, c := range calls {
		if c.Vendor != "fake-a" || c.Signature != calls[0].Signature || c.PromptBytes < 3000 || len(c.Marks) == 0 {
			t.Errorf("call %s: vendor %s signature %x, %d bytes, %d marks; want fake-a and one signature",
				c.CallID, c.Vendor, c.Signature, c.PromptBytes, len(c.Marks))
		}
	}
	if calls[0].Marks[len(calls[0].Marks)-1].Hash == calls[1].Marks[len(calls[1].Marks)-1].Hash {
		t.Error("two different user texts end with one mark")
	}

	var n int
	if err := srv.Store.Pool().QueryRow(ctx, `SELECT count(*) FROM call_prefixes
		WHERE position(convert_to('zebracorn', 'UTF8') in marks) > 0 OR position(convert_to('zebracorn', 'UTF8') in key_parts) > 0`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 0 {
		t.Errorf("%d fingerprints hold the prompt's text", n)
	}
}
