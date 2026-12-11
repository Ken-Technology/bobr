// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package batch

import (
	"context"
	"slices"
	"strconv"
	"strings"

	"github.com/Ken-Technology/bobr/internal/core"
)

// A row's own privacy is new since v0.2.5. A v0.2.5 process plans and runs a job's rows without reading it, so on
// sync it could call a vendor that does not meet the row's requirement. While such a process still runs on the
// database, during a rolling upgrade, a create or an add of rows that carry privacy is refused, and the caller
// retries once the upgrade is done.

// rowPrivacyRelease is the first release whose processes run a row under its own privacy: every release before
// it, v0.2.5 and older, ignores it.
var rowPrivacyRelease = [3]int{0, 2, 6}

// checkPrivacyNodes refuses rows when one of them carries privacy and a process seen in the last heartbeat window
// runs a release before rowPrivacyRelease. Rows without privacy never read the nodes.
func (j *jobs) checkPrivacyNodes(ctx context.Context, rows []core.BatchRowIn) error {
	i := slices.IndexFunc(rows, func(r core.BatchRowIn) bool { return r.Privacy.String() != "" })
	if i < 0 {
		return nil
	}
	nodes, err := j.e.Store.LiveNodes(ctx)
	if err != nil {
		return err
	}
	for _, n := range nodes {
		if releaseBefore(n.Version, rowPrivacyRelease) {
			return core.Errorf(core.ErrConflict, "row %q carries privacy, but a bobr %s process still runs on this database "+
				"and would run the row without it: retry once every process is upgraded", rows[i].CustomID, n.Version)
		}
	}
	return nil
}

// releaseBefore reports whether v, the version a process saves with its heartbeat, names a release before min:
// X.Y.Z, with an optional leading v, pre-release (-...) and build (+...), whose X.Y.Z is lower. A version that names
// no release, such as dev from a build that set none, is not before: bobr cannot tell how old that build is.
func releaseBefore(v string, min [3]int) bool {
	v = strings.TrimPrefix(v, "v")
	if i := strings.IndexAny(v, "-+"); i >= 0 {
		v = v[:i]
	}
	parts := strings.Split(v, ".")
	if len(parts) != 3 {
		return false
	}
	var got [3]int
	for k, p := range parts {
		n, err := strconv.Atoi(p) // no sign is left: the cut above took the first - or +
		if err != nil {
			return false
		}
		got[k] = n
	}
	return slices.Compare(got[:], min[:]) < 0
}
