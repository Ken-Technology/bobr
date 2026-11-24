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

// tenancyNeedsAdmin is the tenancy rule of NeedsAdmin: a write that can send data somewhere it did not go before
// needs admin. That is any change to a model route entry's privacy claims, and removing or widening a privacy
// requirement on a group, an operation, a variant or an override (deleting an object that holds one counts).
// Adding or narrowing a requirement, an allow-list and the tenant_keys setting need only the change role. Every
// other kind answers false: a change key cannot write it anyway. before and after are null or empty when the
// object does not exist on that side; a spec that does not decode needs admin.
func tenancyNeedsAdmin(kind Kind, before, after json.RawMessage) bool {
	switch kind {
	case KindModel:
		b, okB := claimView(before)
		a, okA := claimView(after)
		return !okB || !okA || b != a
	case KindGroup, KindOperation, KindOverride:
		b, okB := needScopes(kind, before)
		a, okA := needScopes(kind, after)
		if !okB || !okA {
			return true
		}
		for scope, need := range b {
			if looser(need, a[scope]) {
				return true
			}
		}
		return false
	}
	return false
}

// claimView is the claims of a model's route entries as one comparable string: for each entry with privacy set,
// "<tier index>/<vendor>/<lane>=<privacy as JSON>", sorted. A spec that is null or empty claims nothing.
func claimView(spec json.RawMessage) (string, bool) {
	// Anonymous on purpose, as in captureView. A privacy block decodes as any, so a change in any of its fields,
	// known or not, changes the view, and re-marshaling sorts its keys.
	var v struct {
		Route []struct {
			Vendors []struct {
				Vendor  string `json:"vendor"`
				Lane    string `json:"lane"`
				Privacy any    `json:"privacy"`
			} `json:"vendors"`
		} `json:"route"`
	}
	if t := bytes.TrimSpace(spec); len(t) > 0 && json.Unmarshal(t, &v) != nil {
		return "", false
	}
	var view []string
	for i, tier := range v.Route {
		for _, rv := range tier.Vendors {
			if rv.Privacy == nil {
				continue
			}
			b, err := json.Marshal(rv.Privacy)
			if err != nil {
				return "", false
			}
			lane := rv.Lane
			if lane == "" {
				lane = LaneSync
			}
			view = append(view, fmt.Sprintf("%d/%s/%s=%s", i, rv.Vendor, lane, b))
		}
	}
	slices.Sort(view)
	return strings.Join(view, "\x00"), true
}

// needScopes is each requirement a group, operation or override spec holds, by scope: "settings", and for an
// operation "variant <name>" for each variant. An override's scope also names its tenant, entity, operation and
// group, so moving an override that holds a requirement removes it from where it was. A scope with no privacy
// is left out: a scope missing on one side has the empty requirement there.
func needScopes(kind Kind, spec json.RawMessage) (map[string]*PrivacyNeed, bool) {
	var v struct {
		Tenant    string `json:"tenant"`
		Entity    string `json:"entity"`
		Operation string `json:"operation"`
		Group     string `json:"group"`
		Settings  struct {
			Privacy *PrivacyNeed `json:"privacy"`
		} `json:"settings"`
		Variants []struct {
			Name     string `json:"name"`
			Settings struct {
				Privacy *PrivacyNeed `json:"privacy"`
			} `json:"settings"`
		} `json:"variants"`
	}
	if t := bytes.TrimSpace(spec); len(t) > 0 && json.Unmarshal(t, &v) != nil {
		return nil, false
	}
	scopes := map[string]*PrivacyNeed{}
	settings := "settings"
	if kind == KindOverride {
		settings = strings.Join([]string{settings, v.Tenant, v.Entity, v.Operation, v.Group}, "\x00")
	}
	if v.Settings.Privacy != nil {
		scopes[settings] = v.Settings.Privacy
	}
	if kind == KindOperation {
		for _, vr := range v.Variants {
			if vr.Settings.Privacy != nil {
				scopes["variant "+vr.Name] = vr.Settings.Privacy
			}
		}
	}
	return scopes, true
}

// looser reports whether after requires less than before: it drops zdr or no-training, or before allows only
// some regions and after allows any, or a region before does not allow.
func looser(before, after *PrivacyNeed) bool {
	if before.Empty() {
		return false
	}
	if after == nil {
		after = &PrivacyNeed{}
	}
	if before.ZDR && !after.ZDR || before.NoTraining && !after.NoTraining {
		return true
	}
	if len(before.Regions) == 0 {
		return false
	}
	if len(after.Regions) == 0 {
		return true
	}
	for _, r := range after.Regions {
		if !RegionAllowed(r, before.Regions) {
			return true
		}
	}
	return false
}
