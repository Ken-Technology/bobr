// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package tenancy

import (
	"fmt"
	"net/http"
	"slices"
	"strings"

	"github.com/Ken-Technology/bobr/internal/core"
)

// pickCall applies the call's own pick (ResolveInput.Pick, from X-Bobr-Pick) against the effective allow-list,
// Settings.Picks after the inner resolve, with the model the inner resolve chose as the own model, which is always
// allowed. A pick of the own model keeps it and sets Picked; any other allowed pick switches the call to that model
// (usePick). A pick the list does not allow, or a listed model that cannot run this call, is 400 pick_not_allowed;
// an own_key model the tenant has no live key for is 400 tenant_key_required, and with a key it sets ForceKey, so
// the key step runs the call on the tenant's key only. Each refusal sends nothing.
func (st *state) pickCall() error {
	own, policy, pick := st.res.ModelName, st.res.Settings.Picks, st.in.Pick
	if !core.ValidName(pick) {
		// The API refuses such a value first; it is caller text, so it is never echoed.
		return badRequest(core.CodePickNotAllowed, "the pick is not a model name")
	}
	pm, ok := core.AllowedPick(policy, own, pick)
	if !ok {
		return pickRefusal(st.res.Operation, policy, own, pick)
	}
	if pick == own {
		st.res.Picked = own
		return nil
	}
	if err := st.usePick(pick); err != nil {
		// A listed model that is gone or does not serve the call's type: the error names the model and why.
		return badRequest(core.CodePickNotAllowed, err.Error())
	}
	if pm.OwnKey {
		if !st.tenantHasKey(st.res.Model.Route) {
			return ownKeyRefusal(pick, st.in.Tenant, st.res.Model.Route)
		}
		st.ForceKey = true
	}
	return nil
}

// pickRefusal is the refusal of a pick that the effective list does not allow, naming what it allows: the own
// model first, then the listed models in order.
func pickRefusal(operation string, policy *core.PickPolicy, own, model string) *core.Refusal {
	scope := "operation " + operation
	if operation == "" {
		scope = "the call"
	}
	if policy == nil || len(policy.Models) == 0 {
		return badRequest(core.CodePickNotAllowed, scope+" allows no picks")
	}
	var allowed []string
	if own != "" {
		allowed = append(allowed, own)
	}
	for _, m := range policy.Models {
		if !slices.Contains(allowed, m.Model) {
			allowed = append(allowed, m.Model)
		}
	}
	return badRequest(core.CodePickNotAllowed,
		fmt.Sprintf("model %s is not allowed for %s; allowed: %s", model, scope, strings.Join(allowed, ", ")))
}

// ownKeyRefusal is the refusal of an own_key pick for a tenant with no live key for any vendor of the model's route.
// It names the model and the vendors, never the tenant.
func ownKeyRefusal(model, tenant string, route []core.Tier) *core.Refusal {
	if tenant == "" {
		return badRequest(core.CodeTenantKeyRequired, fmt.Sprintf("model %s runs only on the tenant's own key, and the call names no tenant", model))
	}
	var vendors []string
	for _, tier := range route {
		for _, rv := range tier.Vendors {
			if !slices.Contains(vendors, rv.Vendor) {
				vendors = append(vendors, rv.Vendor)
			}
		}
	}
	return badRequest(core.CodeTenantKeyRequired,
		fmt.Sprintf("model %s runs only on the tenant's own key, and the tenant has none for %s", model, strings.Join(vendors, ", ")))
}

// badRequest is a 400 of kind bad_request with this code and message.
func badRequest(code, msg string) *core.Refusal {
	return &core.Refusal{Status: http.StatusBadRequest, Code: code, Kind: core.ErrBadRequest, Message: msg}
}
