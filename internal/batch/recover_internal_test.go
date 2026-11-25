// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package batch

import (
	"testing"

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
