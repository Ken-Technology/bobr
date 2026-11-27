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
