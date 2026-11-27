// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package tenancy

import (
	"encoding/json"
	"maps"
	"net/http"
	"slices"
	"strings"

	"github.com/Ken-Technology/bobr/internal/core"
)

// reasonOwnKey is the reason of every operator entry a call that stays on tenant keys leaves out.
const reasonOwnKey = "operator key not used: tenant has its own key"

// callPathOpensKeys reports whether the call path opens tenant keys (task 03): until then PayerOf
// answers operator for every entry, and a tenant-key entry would be sent on the operator's key.
// The guard lifts itself when task 03 fills PayerOf. Tests in this package replace it.
var callPathOpensKeys = func() bool {
	p, _ := core.PayerOf(core.RouteVendor{Credential: "tk_probe"})
	return p == core.PayerTenant
}

// keys puts a copy of each route entry whose vendor the call's tenant has a live key for on that key, and lets the
// tenant_keys setting and each key's mode decide what happens to the operator's entries (keyRoute). ForceKey (an
// own_key pick) makes the setting required. It reads the snapshot and the state only: no database read, no
// network call, no log line.
func (st *state) keys() error {
	snap, tenant := st.snap, st.in.Tenant
	use := st.res.Settings.TenantKeys
	if tenant == "" {
		if st.ForceKey || use == core.TenantKeysRequired {
			return keyRequired(st.res.Operation, st.res.ModelName, st.ForceKey, "the call names no tenant")
		}
		return nil
	}
	keyOf := func(vendor string) (string, core.TenantKeyMode, bool) {
		id, ok := snap.TenantKeyIDs[tenant+"\x00"+vendor]
		if !ok {
			return "", "", false
		}
		key, live := snap.TenantKeys[id]
		if !live {
			// A snapshot loaded mid-change: the vendor still counts as keyed, and the call fails on that entry
			// rather than moving to the operator's key.
			return id, core.KeyModeExclusive, true
		}
		return id, key.Mode, true
	}
	claims := func(e core.RouteVendor, id string) *core.VendorPrivacy {
		base := e.Privacy
		if base == nil {
			base = snap.Vendors[e.Vendor].Privacy
		}
		var own *core.VendorPrivacy
		if key, ok := snap.TenantKeys[id]; ok {
			own = key.Privacy
		}
		return keyClaims(base, own)
	}
	route, drops, keyed, refusal := keyRoute(st.res.Model.Route, use, st.ForceKey, keyOf, claims, st.res.Operation, st.res.ModelName)
	if refusal != nil {
		return refusal
	}
	if !keyed {
		return nil
	}
	if !callPathOpensKeys() {
		// The contract stub's refusal: before task 03 a tenant-key entry would be sent, and paid, on the
		// operator's key.
		return core.Errorf(core.ErrInvalid, "tenant keys are not built yet")
	}
	st.res.Model.Route = route
	st.dropped = append(st.dropped, drops...)
	return nil
}

// keyRoute applies the tenant_keys setting use, and each key's mode, to route for one tenant. keyOf answers the
// live key id of a vendor for that tenant and that key's mode. It answers the new route, the operator entries it
// dropped, and whether any entry runs on a key. force is ForceKey. A nil route and a non-nil *core.Refusal mean
// refused; operation and model name it.
//
//   - off: the route as it is.
//   - required (or force): only the tenant-key entries, whatever their mode; every operator entry dropped. No key
//     is a refusal.
//   - use ("" too): with no key, the route as it is. With every key in fallback mode, the tenant-key tiers, then
//     every tier of the route as it was. With any key in exclusive mode (or a mode it does not know), only the
//     tenant-key entries, as for required.
//
// It keeps the order of tiers and of entries in a tier, and removes a tier left with no entry. With off, or no key
// in the route, it answers route itself; otherwise every tier and entry slice it answers is new. It never writes
// into route.
func keyRoute(route []core.Tier, use core.TenantKeyUse, force bool,
	keyOf func(vendor string) (id string, mode core.TenantKeyMode, ok bool),
	claims func(entry core.RouteVendor, keyID string) *core.VendorPrivacy,
	operation, model string) ([]core.Tier, []core.RouteDrop, bool, *core.Refusal) {
	if force {
		use = core.TenantKeysRequired
	}
	if use == core.TenantKeysOff {
		return route, nil, false, nil
	}
	var keyTiers []core.Tier
	var drops []core.RouteDrop
	keyed, exclusive := false, false
	for _, tier := range route {
		var kept []core.RouteVendor // a new slice per tier: no tier shares the route's entries
		for _, rv := range tier.Vendors {
			drops = append(drops, core.RouteDrop{Vendor: rv.Vendor, Reason: reasonOwnKey})
			id, mode, ok := keyOf(rv.Vendor)
			if !ok {
				continue
			}
			keyed = true
			if mode != "" && mode != core.KeyModeFallback {
				exclusive = true // only a fallback key lets a call move to the operator's key
			}
			cp := rv
			cp.Credential, cp.Privacy = id, claims(rv, id)
			kept = append(kept, cp)
		}
		if len(kept) > 0 {
			keyTiers = append(keyTiers, core.Tier{Vendors: kept, Pool: tier.Pool})
		}
	}
	switch {
	case !keyed && use == core.TenantKeysRequired:
		return nil, nil, false, keyRequired(operation, model, force, "the tenant has none for "+strings.Join(routeVendorNames(route), ", "))
	case !keyed:
		return route, nil, false, nil
	case use == core.TenantKeysRequired || exclusive:
		return keyTiers, drops, true, nil
	}
	out := make([]core.Tier, 0, len(keyTiers)+len(route))
	out = append(out, keyTiers...)
	for _, tier := range route {
		out = append(out, core.Tier{Vendors: slices.Clone(tier.Vendors), Pool: tier.Pool})
	}
	return out, nil, true, nil
}

// keyRequired is the refusal of a call that must run on the tenant's own key and has none. It names the operation
// (the model for an own_key pick, or for a call with no operation) and ending names the route's vendors, never the
// tenant.
func keyRequired(operation, model string, force bool, ending string) *core.Refusal {
	var msg string
	switch {
	case force:
		msg = "model " + model + " runs only on the tenant's own key, and " + ending
	case operation == "":
		msg = "model " + model + " requires the tenant's own key, and " + ending
	default:
		msg = "operation " + operation + " requires the tenant's own key, and " + ending
	}
	return &core.Refusal{Status: http.StatusBadRequest, Code: core.CodeTenantKeyRequired, Kind: core.ErrBadRequest, Message: msg}
}

// routeVendorNames is each distinct vendor of route, in route order.
func routeVendorNames(route []core.Tier) []string {
	var names []string
	for _, tier := range route {
		for _, rv := range tier.Vendors {
			if !slices.Contains(names, rv.Vendor) {
				names = append(names, rv.Vendor)
			}
		}
	}
	return names
}

// keyClaims builds a tenant-key entry's claims: the key's own, plus the base claims' request offers.
// It never answers nil, and it shares no slice or map with the snapshot.
//
// The base claims' account claims, regions and evidence describe the operator's account with the vendor, so they
// never carry over. A request claim is a feature of the vendor's API, so it does, with its fields to send. A key
// claim other than account (task 07 refuses one) counts as none.
func keyClaims(base *core.VendorPrivacy, key *core.VendorPrivacy) *core.VendorPrivacy {
	out := &core.VendorPrivacy{}
	if key != nil {
		if key.ZDR == core.PrivacyAccount {
			out.ZDR = core.PrivacyAccount
		}
		if key.NoTraining == core.PrivacyAccount {
			out.NoTraining = core.PrivacyAccount
		}
		out.Regions, out.Evidence = slices.Clone(key.Regions), key.Evidence
	}
	if base == nil {
		return out
	}
	if out.ZDR == core.PrivacyNone && base.ZDR == core.PrivacyRequest {
		out.ZDR = core.PrivacyRequest
	}
	if out.NoTraining == core.PrivacyNone && base.NoTraining == core.PrivacyRequest {
		out.NoTraining = core.PrivacyRequest
	}
	if (out.ZDR == core.PrivacyRequest || out.NoTraining == core.PrivacyRequest) && base.Request != nil {
		out.Request = &core.SendExtra{Headers: maps.Clone(base.Request.Headers)}
		if base.Request.Body != nil {
			out.Request.Body = make(map[string]json.RawMessage, len(base.Request.Body))
			for name, value := range base.Request.Body {
				out.Request.Body[name] = slices.Clone(value)
			}
		}
	}
	return out
}
