// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package registry

import (
	"cmp"
	"slices"

	"github.com/Ken-Technology/bobr/internal/core"
)

// GroupSettings is what a call in group gets before its operation: the project defaults, the group, then the
// overrides that match a call in that group with no operation for tenant and entity, widest first. A group pick has
// no operation, so ResolveFrom cannot give its allow-list; this does, with the same match and rank rules ResolveFrom
// uses. It never writes to snap.
func GroupSettings(snap *core.Snapshot, group, tenant, entity string) core.Settings {
	s := snap.Settings.Defaults
	if g, ok := snap.Groups[group]; ok {
		s = core.MergeSettings(s, g.Settings)
	}
	var matched []core.OverrideSpec
	for _, o := range snap.Overrides {
		if overrideMatches(o, "", group, tenant, entity) {
			matched = append(matched, o)
		}
	}
	slices.SortStableFunc(matched, func(a, b core.OverrideSpec) int { return cmp.Compare(overrideRank(a), overrideRank(b)) })
	for _, o := range matched {
		s = core.MergeSettings(s, o.Settings)
	}
	return s
}
