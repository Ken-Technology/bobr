// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package core

import (
	"bytes"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
)

// tenancyNeedsAdmin is the tenancy rule of NeedsAdmin: a write to a model, group, operation or override that
// changes what the spec says about privacy needs admin. Every other kind answers false: a change key cannot
// write it anyway. The tenant_keys setting is left out on purpose: setting it needs only the change role.
// before and after are null or empty when the object does not exist on that side; a spec that does not
// decode needs admin. Task 04 replaces the body with "loosening, or any route-entry claim change, needs
// admin"; until then every privacy change does.
func tenancyNeedsAdmin(kind Kind, before, after json.RawMessage) bool {
	switch kind {
	case KindModel, KindGroup, KindOperation, KindOverride:
	default:
		return false
	}
	b, okB := tenancyView(kind, before)
	a, okA := tenancyView(kind, after)
	return !okB || !okA || b != a
}

// tenancyView is the part of a spec that says what a call requires or what a vendor claims, as one comparable
// string: for a model, each route entry's privacy, in route order; for a group, an operation or an override,
// settings.privacy and, for an operation, each variant's settings.privacy by variant name. A spec that is null
// or empty has the view of one that sets none of them.
func tenancyView(kind Kind, spec json.RawMessage) (string, bool) {
	// Anonymous on purpose, as in captureView. A privacy block decodes as any, so a change in any of its
	// fields, known or not, changes the view, and re-marshaling sorts its keys.
	var v struct {
		Route []struct {
			Vendors []struct {
				Vendor  string `json:"vendor"`
				Lane    string `json:"lane"`
				Privacy any    `json:"privacy"`
			} `json:"vendors"`
		} `json:"route"`
		Settings struct {
			Privacy any `json:"privacy"`
		} `json:"settings"`
		Variants []struct {
			Name     string `json:"name"`
			Settings struct {
				Privacy any `json:"privacy"`
			} `json:"settings"`
		} `json:"variants"`
	}
	if t := bytes.TrimSpace(spec); len(t) > 0 && json.Unmarshal(t, &v) != nil {
		return "", false
	}
	show := func(p any) string {
		if p == nil {
			return "-"
		}
		b, err := json.Marshal(p)
		if err != nil {
			return "?"
		}
		return string(b)
	}
	if kind == KindModel {
		var view []string
		for i, tier := range v.Route {
			for _, rv := range tier.Vendors {
				if rv.Privacy != nil {
					view = append(view, fmt.Sprintf("%d %s %s=%s", i, rv.Vendor, rv.Lane, show(rv.Privacy)))
				}
			}
		}
		return strings.Join(view, "\x00"), true
	}
	view := []string{show(v.Settings.Privacy)}
	if kind == KindOperation {
		for _, vr := range v.Variants {
			if vr.Settings.Privacy != nil {
				view = append(view, vr.Name+"="+show(vr.Settings.Privacy))
			}
		}
		slices.Sort(view[1:])
	}
	return strings.Join(view, "\x00"), true
}
