// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package store_test

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/testdb"
)

// TestSensitivePurgeOnWrite checks that the write marking an operation sensitive deletes its captures and response
// cache entries, through Put and PutMany, and leaves every other operation's and project's text, and that a dry run
// deletes nothing.
func TestSensitivePurgeOnWrite(t *testing.T) {
	ctx := context.Background()
	st := testdb.Store(t)
	newProject(t, st, "demo")
	put := func(name, spec string, dryRun bool) core.PutObject {
		return core.PutObject{Project: "demo", Kind: core.KindOperation, Name: name, Spec: json.RawMessage(spec),
			DryRun: dryRun, Reason: "test", Actor: "admin", ActorKind: "key"}
	}
	if _, _, err := st.Put(ctx, core.PutObject{Project: "demo", Kind: core.KindGroup, Name: "support", Spec: json.RawMessage(`{}`),
		Reason: "test", Actor: "admin", ActorKind: "key"}); err != nil {
		t.Fatal(err)
	}
	for _, op := range []string{"support.reply", "support.other"} {
		if _, _, err := st.Put(ctx, put(op, `{"group":"support","type":"chat"}`, false)); err != nil {
			t.Fatal(err)
		}
	}

	// stored is one call of op in project, with a capture and a response cache entry.
	type stored struct {
		project, callID string
		entry           core.CacheEntry
	}
	key := byte(1)
	seed := func(project, op string) stored {
		t.Helper()
		now := time.Now()
		s := stored{project: project, callID: core.NewID(), entry: testCacheEntry(key)}
		key += 2
		row := callRow(s.callID, 1, op, now)
		row.Project, row.HasCapture = project, true
		if _, err := st.InsertCalls(ctx, []core.CallRow{row}); err != nil {
			t.Fatal(err)
		}
		c := core.Capture{CallID: s.callID, Project: project, CreatedAt: now, ExpiresAt: now.Add(time.Hour)}
		if err := st.PutCapture(ctx, c, []byte("req"), []byte("resp")); err != nil {
			t.Fatal(err)
		}
		s.entry.Project, s.entry.Operation, s.entry.SourceCallID = project, op, s.callID
		s.entry.ExpiresAt = now.Add(time.Hour)
		if err := st.PutCacheEntries(ctx, []core.CacheEntry{s.entry}); err != nil {
			t.Fatal(err)
		}
		return s
	}
	// kept reports whether s's capture and cache entry are both still there; it fails the test when only one is.
	kept := func(s stored) bool {
		t.Helper()
		_, _, capErr := st.GetCapture(ctx, s.project, s.callID)
		_, cacheErr := st.GetCacheEntry(ctx, s.project, s.entry.Scope, s.entry.Key)
		for _, err := range []error{capErr, cacheErr} {
			if err != nil && !errors.Is(err, core.ErrNotFound) {
				t.Fatal(err)
			}
		}
		if (capErr == nil) != (cacheErr == nil) {
			t.Fatalf("call %s of %s: capture error %v, cache entry error %v", s.callID, s.project, capErr, cacheErr)
		}
		return capErr == nil
	}

	reply, other, elsewhere := seed("demo", "support.reply"), seed("demo", "support.other"), seed("other-project", "support.reply")
	sensitive := `{"group":"support","type":"chat","sensitive":true}`

	if _, _, err := st.Put(ctx, put("support.reply", sensitive, true)); err != nil {
		t.Fatal(err)
	}
	if !kept(reply) {
		t.Fatal("a dry run deleted support.reply's text")
	}

	if _, _, err := st.Put(ctx, put("support.reply", sensitive, false)); err != nil {
		t.Fatal(err)
	}
	if kept(reply) {
		t.Error("marking support.reply sensitive kept its capture and cache entry")
	}
	if !kept(other) || !kept(elsewhere) {
		t.Errorf("marking support.reply sensitive deleted other text: support.other kept %v, another project's support.reply kept %v",
			kept(other), kept(elsewhere))
	}

	if _, _, err := st.PutMany(ctx, []core.PutObject{put("support.other", sensitive, false)}); err != nil {
		t.Fatal(err)
	}
	if kept(other) {
		t.Error("marking support.other sensitive in a batch kept its capture and cache entry")
	}
	if !kept(elsewhere) {
		t.Error("marking support.other sensitive deleted another project's text")
	}
}

// TestSensitiveHoldsTextWrittenAround checks the text written around the flag's write. A capture stored before it
// whose call row the ledger has not written yet is deleted by it. A capture or cache entry written after it, by a call
// resolved before it, is left out with no error. Another operation's text is stored as before.
func TestSensitiveHoldsTextWrittenAround(t *testing.T) {
	ctx := context.Background()
	st := testdb.Store(t)
	newProject(t, st, "demo")
	put := func(name, spec string) {
		t.Helper()
		if _, _, err := st.Put(ctx, core.PutObject{Project: "demo", Kind: core.KindOperation, Name: name, Spec: json.RawMessage(spec),
			Reason: "test", Actor: "admin", ActorKind: "key"}); err != nil {
			t.Fatal(err)
		}
	}
	if _, _, err := st.Put(ctx, core.PutObject{Project: "demo", Kind: core.KindGroup, Name: "support", Spec: json.RawMessage(`{}`),
		Reason: "test", Actor: "admin", ActorKind: "key"}); err != nil {
		t.Fatal(err)
	}
	put("support.reply", `{"group":"support","type":"chat"}`)
	put("support.other", `{"group":"support","type":"chat"}`)

	now := time.Now()
	capture := func(op string) string {
		t.Helper()
		c := core.Capture{CallID: core.NewID(), Project: "demo", Operation: op, CreatedAt: now, ExpiresAt: now.Add(time.Hour)}
		if err := st.PutCapture(ctx, c, []byte("req"), []byte("resp")); err != nil {
			t.Fatal(err)
		}
		return c.CallID
	}
	captured := func(callID string) bool {
		t.Helper()
		_, _, err := st.GetCapture(ctx, "demo", callID)
		if err != nil && !errors.Is(err, core.ErrNotFound) {
			t.Fatal(err)
		}
		return err == nil
	}
	key := byte(1)
	entry := func(op string) core.CacheEntry {
		t.Helper()
		e := testCacheEntry(key)
		key += 2
		e.Operation, e.CreatedAt, e.ExpiresAt = op, now, now.Add(time.Hour)
		if err := st.PutCacheEntries(ctx, []core.CacheEntry{e}); err != nil {
			t.Fatal(err)
		}
		return e
	}
	cached := func(e core.CacheEntry) bool {
		t.Helper()
		_, err := st.GetCacheEntry(ctx, e.Project, e.Scope, e.Key)
		if err != nil && !errors.Is(err, core.ErrNotFound) {
			t.Fatal(err)
		}
		return err == nil
	}

	early := capture("support.reply") // its call row is not written yet
	put("support.reply", `{"group":"support","type":"chat","sensitive":true}`)
	if captured(early) {
		t.Error("a capture stored before the flag, whose call row was not written yet, was kept")
	}
	if late := capture("support.reply"); captured(late) {
		t.Error("a capture written after the flag was stored")
	}
	if e := entry("support.reply"); cached(e) {
		t.Error("a cache entry written after the flag was stored")
	}
	if other := capture("support.other"); !captured(other) {
		t.Error("another operation's capture was not stored")
	}
	if e := entry("support.other"); !cached(e) {
		t.Error("another operation's cache entry was not stored")
	}
}
