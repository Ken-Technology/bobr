// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package batch

import (
	"testing"
	"time"

	"github.com/Ken-Technology/bobr/internal/core"
)

// A job's creating key is live while a key of that name in the job's project is in the snapshot; a user's job is
// always live. In package batch, as keyLive is not exported; the step's other tests start a server, which this
// package's own tests cannot import.
func TestKeyLive(t *testing.T) {
	keys := map[string]core.APIKey{
		"h1": {ID: "1", Project: "p1", Name: "k1", Role: core.RoleCall},
		"h2": {ID: "2", Project: "p2", Name: "k2", Role: core.RoleCall},
	}
	snap := &core.Snapshot{Project: "p1", Keys: keys}
	for _, tc := range []struct {
		name string
		job  core.BatchJob
		snap *core.Snapshot
		live bool
	}{
		{"a user's job", core.BatchJob{Project: "p1", CreatedBy: "ana@example.com", CreatedByKind: "user"}, snap, true},
		{"a live key", core.BatchJob{Project: "p1", CreatedBy: "k1", CreatedByKind: "key"}, snap, true},
		{"a revoked key", core.BatchJob{Project: "p1", CreatedBy: "k9", CreatedByKind: "key"}, snap, false},
		{"a key of another project only", core.BatchJob{Project: "p1", CreatedBy: "k2", CreatedByKind: "key"}, snap, false},
		{"an empty key list", core.BatchJob{Project: "p1", CreatedBy: "k1", CreatedByKind: "key"}, &core.Snapshot{Keys: map[string]core.APIKey{}}, false},
	} {
		if got := keyLive(tc.snap, tc.job); got != tc.live {
			t.Errorf("%s: keyLive %v, want %v", tc.name, got, tc.live)
		}
	}
}

// A key logs once per period; another key logs on its own, and a key logs again once its period has passed.
func TestWarnLimit(t *testing.T) {
	w := warnLimit{last: map[string]time.Time{}}
	at := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	for _, step := range []struct {
		key   string
		after time.Duration
		allow bool
	}{
		{"c1", 0, true},
		{"c1", 10 * time.Second, false},
		{"c2", 10 * time.Second, true},
		{"c1", 4 * time.Minute, false},
		{"c1", 5 * time.Minute, true},
	} {
		if got := w.allow(step.key, at.Add(step.after), 5*time.Minute); got != step.allow {
			t.Errorf("%s at +%s: allow %v, want %v", step.key, step.after, got, step.allow)
		}
	}
	if !w.allow("c3", at.Add(20*time.Minute), 5*time.Minute) || len(w.last) != 1 {
		t.Errorf("%d keys kept, want only the last period's", len(w.last))
	}
}
