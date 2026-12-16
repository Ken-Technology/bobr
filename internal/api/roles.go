// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"

	"github.com/Ken-Technology/bobr/internal/core"
)

// RoleAtLeast reports whether a principal with role have may use something that needs role need.
// The order is call < read < change < admin. need RoleNone allows any have; an unknown role is
// below every role.
func RoleAtLeast(have, need core.Role4Key) bool {
	if need == RoleNone {
		return true
	}
	h, n := roleRank(have), roleRank(need)
	return h > 0 && n > 0 && h >= n
}

// roleRank is a role's place in the order: call 1, read 2, change 3, admin 4, anything else 0.
func roleRank(r core.Role4Key) int {
	switch r {
	case core.RoleCall:
		return 1
	case core.RoleRead:
		return 2
	case core.RoleChange:
		return 3
	case core.RoleAdmin:
		return 4
	}
	return 0
}

// checkRole answers 403 in rt.Format and returns false when p's role is below rt.Role, or when p's key is
// bound to a tenant and may not use rt (tenantBoundRoute).
// wrap calls it for every route that needs a key, right after the principal is known.
func (a *API) checkRole(w http.ResponseWriter, rt Route, p core.Principal) bool {
	if RoleAtLeast(p.Role, rt.Role) {
		if !tenantBoundRoute(rt, p) { // tenancy: a key bound to a tenant reaches only the routes it may use
			writeError(w, rt.Format, http.StatusForbidden, "forbidden", "a key bound to a tenant may not use this route")
			return false
		}
		return true
	}
	writeError(w, rt.Format, http.StatusForbidden, "forbidden",
		fmt.Sprintf("needs the %s role; the caller has %s", rt.Role, p.Role))
	return false
}

// checkAdmin answers 403 and returns false when the caller is below admin and the write in either touches
// what the project setting admin_only locks (adminOnlyRefusal, read from the project's snapshot; checked first,
// so its message wins) or needs admin by core.NeedsAdmin (its before is the live object's spec), except a
// NeedsAdmin write budgetGrantWrite allows. Below admin, it first answers 409 when in expects another version
// than the one read here, so the rules always judge the version the write lands on. It writes nothing, dry run
// or not. A store error, reading the object or the snapshot, is answered too, and returns false. version is
// the version of the object it read, 0 when there is none; an admin skips the read and gets 0.
//
// A rename (in.RenameFrom set) is judged on the object it moves, read under in.RenameFrom, and admin_only is
// checked under both names: moving an object out of a locked name or into one both need admin.
func (a *API) checkAdmin(w http.ResponseWriter, r *http.Request, in core.PutObject) (version int64, ok bool) {
	if RoleAtLeast(principal(r).Role, core.RoleAdmin) {
		return 0, true // the rule cannot refuse an admin: skip the read
	}
	name, names := in.Name, []string{in.Name}
	if in.RenameFrom != "" {
		name, names = in.RenameFrom, []string{in.RenameFrom, in.Name}
	}
	var before, after json.RawMessage
	switch obj, err := a.p.Store.GetObject(r.Context(), in.Project, in.Kind, name); {
	case err == nil:
		before, version = obj.Spec, obj.Version
	case !errors.Is(err, core.ErrNotFound):
		a.writeStoreError(w, FormatAdmin, err)
		return 0, false
	}
	if in.ExpectedVersion != nil && *in.ExpectedVersion != version {
		state := fmt.Sprintf("is at version %d", version)
		switch {
		case version == 0:
			state = "does not exist"
		case *in.ExpectedVersion == 0:
			state = fmt.Sprintf("already exists, at version %d", version)
		}
		a.writeStoreError(w, FormatAdmin, core.Errorf(core.ErrVersionConflict, "%s %s %s; the write expected version %d",
			in.Kind, name, state, *in.ExpectedVersion))
		return 0, false
	}
	if !in.Delete {
		after = in.Spec
	}
	// tenancy: what the project's admin_only setting locks, before NeedsAdmin so its message wins.
	snap, err := a.p.Registry.Snapshot(in.Project)
	if err != nil {
		a.writeStoreError(w, FormatAdmin, err)
		return 0, false
	}
	for _, n := range names {
		if msg := adminOnlyRefusal(snap, in.Kind, n, before, after); msg != "" {
			writeError(w, FormatAdmin, http.StatusForbidden, "forbidden", msg)
			return 0, false
		}
	}
	if !core.NeedsAdmin(in.Kind, before, after) {
		return version, true
	}
	if budgetGrantWrite(r, in, before, after) { // budgets, rate limits: a limits grant, held to the version read here
		return version, true
	}
	writeError(w, FormatAdmin, http.StatusForbidden, "forbidden",
		fmt.Sprintf("this change to %s %s needs the admin role", in.Kind, in.Name))
	return 0, false
}
