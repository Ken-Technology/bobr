// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package core

// PayerOf says who pays for an attempt on rv: the operator, with the project's own vendor key,
// or a tenant, with a key that tenant stored, and that key's id. Every reader of the payer calls
// it (budgets' billing hold, evals' test spend, the ledger row), so tenant keys change one body.
// An entry with a Credential runs on that tenant key; every other entry runs on the operator's key.
func PayerOf(rv RouteVendor) (payer, keyID string) {
	if rv.Credential != "" {
		return PayerTenant, rv.Credential
	}
	return PayerOperator, ""
}
