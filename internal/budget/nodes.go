// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package budget

import (
	"cmp"
	"context"
	"runtime/debug"
	"sync"
	"time"

	"github.com/Ken-Technology/bobr/internal/api"
	"github.com/Ken-Technology/bobr/internal/core"
)

// Process nodes: each process keeps its row in budget_nodes fresh, so the others can count the live
// processes and a new one starts each pool member at its share of what they learned. A process silent
// for 30 seconds is no longer live; Close removes the row of one that shuts down cleanly.

func init() {
	register("nodes", 10*time.Second, true, func(ctx context.Context, s *Service, _ *api.API) error {
		return s.store.Heartbeat(ctx, core.NodeInfo{ID: s.node, Version: cmp.Or(s.version, buildVersion())})
	})
}

// buildVersion is the main module's version from the build info, or "devel" when the build has none.
// It is read once. A node saves it only when Options.Version is empty, as in tests.
var buildVersion = sync.OnceValue(func() string {
	if info, ok := debug.ReadBuildInfo(); ok && info.Main.Version != "" && info.Main.Version != "(devel)" {
		return info.Main.Version
	}
	return "devel"
})
