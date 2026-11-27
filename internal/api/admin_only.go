// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"encoding/json"
	"fmt"
	"maps"
	"slices"

	"github.com/Ken-Technology/bobr/internal/core"
)

// adminOnlySetting ends every refusal, so the caller learns which setting refused the write.
const adminOnlySetting = "(project setting admin_only)"

// opGroup is the one field of an operation spec the admin_only check reads.
type opGroup struct {
	Group string `json:"group"`
}

// overrideScope is the two fields of an override spec the admin_only check reads.
type overrideScope struct {
	Operation string `json:"operation"`
	Group     string `json:"group"`
}

// adminOnlyRefusal answers the 403 message when a write below admin touches what the project's
// admin_only setting locks, or "" when it does not. before is the stored spec (nil on create),
// after the new spec (nil on delete). It reads only snap.
//
// It locks a listed operation, an operation in a listed group before or after the write, a listed
// group, and an override that reaches one of those before or after the write: one that names a
// listed operation or an operation in a listed group, one that names a listed group or a group
// holding a listed operation, and one that names neither an operation nor a group. Models, vendors,
// the settings object and every other kind are never locked here. The message names objects only:
// never a tenant, an entity or a setting's value.
//
// It fails closed: while the project's settings object does not decode (snap.SkippedNames), the list
// cannot be read, so every operation, group and override write is refused.
func adminOnlyRefusal(snap *core.Snapshot, kind core.Kind, name string, before, after json.RawMessage) string {
	if snap == nil {
		return ""
	}
	if len(snap.SkippedNames[core.KindSettings]) > 0 {
		switch kind {
		case core.KindOperation, core.KindGroup, core.KindOverride:
			return fmt.Sprintf("%s %s cannot be checked: the project settings do not decode %s", kind, name, adminOnlySetting)
		}
		return ""
	}
	if len(snap.Settings.AdminOnly) == 0 {
		return ""
	}
	listed := make(map[string]bool, len(snap.Settings.AdminOnly))
	for _, n := range snap.Settings.AdminOnly {
		listed[n] = true
	}
	switch kind {
	case core.KindOperation:
		if listed[name] {
			return fmt.Sprintf("operation %s is admin-only %s", name, adminOnlySetting)
		}
		for _, spec := range []json.RawMessage{before, after} {
			var g opGroup
			if isJSONNull(spec) || json.Unmarshal(spec, &g) != nil {
				continue // a spec that does not decode is the store's 400 a moment later
			}
			if listed[g.Group] {
				return fmt.Sprintf("operation %s is in group %s, which is admin-only %s", name, g.Group, adminOnlySetting)
			}
		}
	case core.KindGroup:
		if listed[name] {
			return fmt.Sprintf("group %s is admin-only %s", name, adminOnlySetting)
		}
	case core.KindOverride:
		for _, spec := range []json.RawMessage{before, after} {
			var o overrideScope
			if isJSONNull(spec) || json.Unmarshal(spec, &o) != nil {
				continue
			}
			if msg := overrideReach(snap, listed, name, o); msg != "" {
				return msg
			}
		}
	}
	return ""
}

// overrideReach is adminOnlyRefusal for one side of an override write.
func overrideReach(snap *core.Snapshot, listed map[string]bool, name string, o overrideScope) string {
	switch {
	case o.Operation == "" && o.Group == "":
		return fmt.Sprintf("override %s applies to every operation, and the project has admin-only operations %s",
			name, adminOnlySetting)
	case o.Operation != "" && listed[o.Operation]:
		return fmt.Sprintf("override %s reaches operation %s, which is admin-only %s", name, o.Operation, adminOnlySetting)
	case o.Operation != "":
		if op, ok := snap.Operations[o.Operation]; ok && listed[op.Group] {
			return fmt.Sprintf("override %s reaches operation %s in group %s, which is admin-only %s",
				name, o.Operation, op.Group, adminOnlySetting)
		}
	}
	if o.Group == "" {
		return ""
	}
	if listed[o.Group] {
		return fmt.Sprintf("override %s reaches group %s, which is admin-only %s", name, o.Group, adminOnlySetting)
	}
	for _, opName := range slices.Sorted(maps.Keys(snap.Operations)) {
		if snap.Operations[opName].Group == o.Group && listed[opName] {
			return fmt.Sprintf("override %s reaches group %s, which holds admin-only operation %s %s",
				name, o.Group, opName, adminOnlySetting)
		}
	}
	return ""
}
