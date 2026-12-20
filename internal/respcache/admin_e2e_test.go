// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package respcache_test

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/respcache"
	"github.com/Ken-Technology/bobr/internal/server/servertest"
)

// prompt is a chat body asking about one name.
func prompt(name string) string {
	return fmt.Sprintf(`{"model":"small-1","messages":[{"role":"user","content":"Say hi to %s"}]}`, name)
}

// waitEntries waits until response_cache holds n entries of op: the cache writes its answers a moment after
// the call, from its write-behind buffer.
func waitEntries(t *testing.T, srv *servertest.Server, op string, n int) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		var got int
		if err := srv.Store.Pool().QueryRow(context.Background(),
			`SELECT count(*) FROM response_cache WHERE operation = $1`, op).Scan(&got); err != nil {
			t.Fatal(err)
		}
		if got == n {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("response_cache holds %d entries of %s, want %d", got, op, n)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// cacheStats runs bobr cache stats --op op --json and returns the operation's row.
func cacheStats(t *testing.T, srv *servertest.Server, op string) core.CacheOperationStats {
	t.Helper()
	var stats core.CacheStats
	out := srv.MustCLI(t, "cache", "stats", "--op", op, "--json")
	if err := json.Unmarshal([]byte(out), &stats); err != nil || len(stats.Operations) != 1 || stats.Operations[0].Operation != op {
		t.Fatalf("cache stats --op %s: %v\n%s", op, err, out)
	}
	return stats.Operations[0]
}

// purge runs bobr cache purge with args and --json, and returns its answer.
func purge(t *testing.T, srv *servertest.Server, args ...string) core.CachePurgeResult {
	t.Helper()
	var res core.CachePurgeResult
	out := srv.MustCLI(t, append([]string{"cache", "purge", "--json"}, args...)...)
	if err := json.Unmarshal([]byte(out), &res); err != nil {
		t.Fatalf("cache purge %v: %v\n%s", args, err, out)
	}
	return res
}

// TestCachePurgeTenant is acceptance step 8: a tenant purge counts on a dry run, then deletes that tenant's
// entries and no other tenant's, writes a cache change, and needs the change role.
func TestCachePurgeTenant(t *testing.T) {
	srv, _ := cachedSlice(t)
	for _, name := range []string{"Ana", "Bo", "Cy"} {
		resp, _ := chat(t, srv, "t1", prompt(name))
		wantCache(t, resp, "miss", "not_found")
		resp, _ = chat(t, srv, "t1", prompt(name))
		wantCache(t, resp, "hit", "")
	}
	resp, _ := chat(t, srv, "t2", prompt("Di"))
	wantCache(t, resp, "miss", "not_found")
	waitEntries(t, srv, "support.reply", 4)

	if res := purge(t, srv, "--tenant", "t1", "--reason", "test", "--dry-run"); res.Deleted != 3 || res.ChangeID != 0 {
		t.Fatalf("dry run: %+v, want 3 and change 0", res)
	}
	resp, _ = chat(t, srv, "t1", prompt("Ana"))
	wantCache(t, resp, "hit", "")

	res := purge(t, srv, "--tenant", "t1", "--reason", "test")
	if res.Deleted != 3 || res.ChangeID <= 0 {
		t.Fatalf("purge: %+v, want 3 and a change", res)
	}
	resp, _ = chat(t, srv, "t1", prompt("Ana"))
	wantCache(t, resp, "miss", "not_found")
	resp, _ = chat(t, srv, "t2", prompt("Di"))
	wantCache(t, resp, "hit", "")

	var changes struct {
		Changes []core.Change `json:"changes"`
	}
	if out := srv.MustCLI(t, "audit", "list", "--json"); json.Unmarshal([]byte(out), &changes) != nil {
		t.Fatalf("audit list: %s", out)
	}
	found := false
	for _, ch := range changes.Changes {
		if ch.Kind == core.KindCache {
			found = found || ch.ID == res.ChangeID && ch.Reason == "test" && ch.Name == "tenant:t1"
		}
	}
	if !found {
		t.Fatalf("audit list has no cache change %d with reason test: %+v", res.ChangeID, changes.Changes)
	}

	// A read key may not purge.
	r, body := srv.Do(t, "POST", "/admin/v1/keys", `{"name":"reader","role":"read"}`, core.HeaderReason, "test")
	var key struct {
		Key string `json:"key"`
	}
	if r.StatusCode != http.StatusCreated || json.Unmarshal(body, &key) != nil {
		t.Fatalf("create a read key: %d %s", r.StatusCode, body)
	}
	r, body = srv.Do(t, "POST", "/admin/v1/cache/purge", `{"tenant":"t1"}`, "Authorization", "Bearer "+key.Key, core.HeaderReason, "test")
	if r.StatusCode != http.StatusForbidden {
		t.Fatalf("purge with a read key: %d %s, want 403", r.StatusCode, body)
	}
}

// TestCacheStatsCounts is acceptance steps 10 and 4: the stats count each call once by status, the hit rate,
// the bypass reasons and what hits saved, and a sensitive operation never holds an entry.
func TestCacheStatsCounts(t *testing.T) {
	srv, _ := cachedSlice(t)
	resp, _ := chat(t, srv, "t1", sayHi)
	wantCache(t, resp, "miss", "not_found")
	hit, _ := chat(t, srv, "t1", sayHi)
	wantCache(t, hit, "hit", "")
	resp, _ = chat(t, srv, "t1", sayHi, core.HeaderCacheControl, "no-cache")
	wantCache(t, resp, "refresh", "no_cache")
	resp, _ = chat(t, srv, "t1", `{"model":"small-1","messages":[{"role":"user","content":"Say hi to Ana"}],`+
		`"tools":[{"type":"function","function":{"name":"lookup","parameters":{"type":"object"}}}]}`)
	wantCache(t, resp, "bypass", "tools")
	resp, _ = chat(t, srv, "", sayHi)
	wantCache(t, resp, "bypass", "no_tenant")
	waitEntries(t, srv, "support.reply", 1)

	s := cacheStats(t, srv, "support.reply")
	if s.Calls != 5 || s.Statuses["hit"] != 1 || s.Statuses["miss"] != 1 || s.Statuses["refresh"] != 1 || s.Statuses["bypass"] != 2 ||
		s.Statuses["off"] != 0 || s.Statuses["partial"] != 0 {
		t.Errorf("calls %d, statuses %v", s.Calls, s.Statuses)
	}
	if math.Abs(s.HitRate-1.0/3.0) > 1e-9 {
		t.Errorf("hit rate %v, want 1/3", s.HitRate)
	}
	if len(s.BypassReasons) != 2 || s.BypassReasons["tools"] != 1 || s.BypassReasons["no_tenant"] != 1 {
		t.Errorf("bypass reasons %v", s.BypassReasons)
	}
	if row := rowOf(t, srv, hit); row.SavedUSD <= 0 || s.SavedUSD != row.SavedUSD {
		t.Errorf("saved %v, want the hit row's %v", s.SavedUSD, row.SavedUSD)
	}
	if s.SavedMS < 0 || s.Entries != 1 || s.Bytes <= 0 {
		t.Errorf("saved %d ms, entries %d, bytes %d; want one entry", s.SavedMS, s.Entries, s.Bytes)
	}

	srv.MustCLI(t, "op", "add", "support.secret", "--group", "support", "--model", "small-1", "--temperature", "0", "--sensitive")
	srv.MustCLI(t, "op", "set", "support.secret", "--cache-response", "on", "--reason", "t")
	for range 2 {
		resp, _ := call(t, srv, "/v1/chat/completions", "t1", sayHi, core.HeaderOperation, "support.secret")
		wantCache(t, resp, "bypass", "sensitive")
	}
	if s := cacheStats(t, srv, "support.secret"); s.Entries != 0 || s.Statuses["bypass"] != 2 || s.BypassReasons["sensitive"] != 2 {
		t.Errorf("support.secret: entries %d, statuses %v, bypass reasons %v; want 0 entries and 2 bypasses", s.Entries, s.Statuses, s.BypassReasons)
	}
}

// TestCacheSweepExpires: an entry past its lifetime is gone after a sweep.
func TestCacheSweepExpires(t *testing.T) {
	srv, _ := cachedSlice(t)
	srv.MustCLI(t, "op", "set", "support.reply", "--cache-ttl", "1s", "--reason", "t")
	resp, _ := chat(t, srv, "t1", sayHi)
	wantCache(t, resp, "miss", "not_found")
	waitEntries(t, srv, "support.reply", 1)
	if s := cacheStats(t, srv, "support.reply"); s.Entries != 1 {
		t.Fatalf("entries %d before the sweep, want 1", s.Entries)
	}

	time.Sleep(2 * time.Second)
	if _, _, err := respcache.Sweep(context.Background(), srv.Store, srv.Parts.Registry, time.Now(), nil); err != nil {
		t.Fatal(err)
	}
	if s := cacheStats(t, srv, "support.reply"); s.Entries != 0 {
		t.Fatalf("entries %d after the sweep, want 0", s.Entries)
	}
}

// TestCacheAdminRefuses: the two routes answer 400 invalid to a bad window, operation, filter or tenant, and
// to a purge whose note is over 1,000 bytes; a purge with no note is made, its change with an empty note; a good
// window is echoed back.
func TestCacheAdminRefuses(t *testing.T) {
	srv, _ := cachedSlice(t)
	for _, c := range []struct{ method, path, body, reason string }{
		{"GET", "/admin/v1/cache/stats?since=yesterday", "", ""},
		{"GET", "/admin/v1/cache/stats?until=2026-10-01", "", ""},
		{"GET", "/admin/v1/cache/stats?since=2026-10-02T00:00:00Z&until=2026-10-01T00:00:00Z", "", ""},
		{"GET", "/admin/v1/cache/stats?operation=Not%20A%20Name", "", ""},
		{"POST", "/admin/v1/cache/purge", `{"all":true}`, strings.Repeat("a", 1001)},
		{"POST", "/admin/v1/cache/purge", `{}`, "test"},
		{"POST", "/admin/v1/cache/purge", `{"operation":"support.reply","all":true}`, "test"},
		{"POST", "/admin/v1/cache/purge", `{"tenant":"t\u0001"}`, "test"},
		{"POST", "/admin/v1/cache/purge", `{"operation":"Not A Name"}`, "test"},
		{"POST", "/admin/v1/cache/purge", `{"scope":"p"}`, "test"},
		{"POST", "/admin/v1/cache/purge?dry_run=maybe", `{"all":true}`, "test"},
	} {
		r, body := srv.Do(t, c.method, c.path, c.body, core.HeaderReason, c.reason)
		var ans struct {
			Error struct {
				Code string `json:"code"`
			} `json:"error"`
		}
		if r.StatusCode != http.StatusBadRequest || json.Unmarshal(body, &ans) != nil || ans.Error.Code != "invalid" {
			t.Errorf("%s %s %s: %d %s, want 400 invalid", c.method, c.path, c.body, r.StatusCode, body)
		}
	}

	// The note is optional: a purge with none is made, and its change has an empty note.
	r, body := srv.Do(t, "POST", "/admin/v1/cache/purge", `{"all":true}`)
	var purged struct {
		ChangeID int64 `json:"change_id"`
	}
	if r.StatusCode != http.StatusOK || json.Unmarshal(body, &purged) != nil || purged.ChangeID == 0 {
		t.Fatalf("a purge with no note: %d %s, want 200 with a change", r.StatusCode, body)
	}
	chs, err := srv.Store.ListChanges(context.Background(), srv.Project, "", "", 0, 1)
	if err != nil || len(chs) != 1 || chs[0].ID != purged.ChangeID || chs[0].Reason != "" {
		t.Fatalf("the purge's change: %+v, %v; want change %d with no note", chs, err, purged.ChangeID)
	}

	r, body = srv.Do(t, "GET", "/admin/v1/cache/stats?since=2026-10-01T00:00:00Z&until=2026-10-08T00:00:00Z", "")
	var stats core.CacheStats
	if r.StatusCode != http.StatusOK || json.Unmarshal(body, &stats) != nil ||
		!stats.Since.Equal(time.Date(2026, 10, 1, 0, 0, 0, 0, time.UTC)) || !stats.Until.Equal(time.Date(2026, 10, 8, 0, 0, 0, 0, time.UTC)) ||
		stats.Operations == nil {
		t.Fatalf("stats of a window: %d %s", r.StatusCode, body)
	}
}
