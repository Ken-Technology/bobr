// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package tenancy

import (
	"fmt"
	"slices"
	"strings"

	"github.com/Ken-Technology/bobr/internal/core"
	"github.com/Ken-Technology/bobr/internal/registry"
)

// privacy drops each route entry that does not meet the call's privacy requirement: the registry's
// (Settings.Privacy) narrowed with the call's own (ResolveInput.Privacy). An entry's claims are its own privacy when
// set, else its vendor's. A kept entry that relies on a "request" claim carries the claim's fields in Send. With no
// entry left the call is refused with a *core.PrivacyUnmet, and nothing is sent. A call that a skipped object whose
// requirement could not be read reaches is refused with ErrUnreadable first: what it requires is not known.
func (st *state) privacy() error {
	if _, name := registry.SkippedPrivacy(st.snap, st.in.Operation, st.res.Group, st.in.Tenant, st.in.Entity); name != "" {
		return core.Errorf(core.ErrUnreadable, "privacy cannot be checked: %s is stored in a form this server cannot read", name)
	}
	need := core.Narrow(st.res.Settings.Privacy, st.in.Privacy)
	if need.Empty() {
		st.res.Privacy = nil
		return nil
	}
	st.res.Privacy = need
	var drops []core.RouteDrop
	route := make([]core.Tier, 0, len(st.res.Model.Route))
	for _, tier := range st.res.Model.Route {
		var kept []core.RouteVendor // a new slice per tier: no tier shares another's entries
		for _, rv := range tier.Vendors {
			vendor := st.snap.Vendors[rv.Vendor]
			claims := rv.Privacy
			if claims == nil {
				claims = vendor.Privacy
			}
			send, reason, ok := core.CheckPrivacy(need, claims, vendor.Adapter)
			if !ok {
				drops = append(drops, core.RouteDrop{Vendor: rv.Vendor, Credential: rv.Credential, Reason: reason})
				continue
			}
			rv.Send = send
			kept = append(kept, rv)
		}
		if len(kept) > 0 {
			route = append(route, core.Tier{Vendors: kept, Pool: tier.Pool})
		}
	}
	st.res.Model.Route = route
	st.dropped = append(st.dropped, drops...)
	if len(route) == 0 && len(drops) > 0 {
		// Each vendor once with its reason: never a key, a prompt or free text.
		var parts []string
		for _, d := range drops {
			if p := d.Vendor + " (" + d.Reason + ")"; !slices.Contains(parts, p) {
				parts = append(parts, p)
			}
		}
		return privacyUnmet(need, fmt.Sprintf("no vendor of model %s meets %s: %s", st.res.ModelName, need, strings.Join(parts, ", ")))
	}
	return nil
}

// privacyUnmet is the refusal of a call no route entry meets: kind privacy, which the pipeline answers 400
// privacy_unmet, with the requirement in header form for the row.
func privacyUnmet(need *core.PrivacyNeed, msg string) error {
	return &core.PrivacyUnmet{Need: need.String(), Err: &core.VendorError{Kind: core.ErrPrivacy, Message: msg}}
}
