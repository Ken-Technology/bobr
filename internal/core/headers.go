// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

package core

// HTTP headers bobr reads on requests and writes on responses and webhooks.
// Authentication on every route is "Authorization: Bearer <key>". The Anthropic
// inbound route also accepts "x-api-key: <key>".
const (
	// Request headers.
	HeaderOperation = "X-Bobr-Operation"
	HeaderTenant    = "X-Bobr-Tenant"
	HeaderEntity    = "X-Bobr-Entity"
	HeaderUnit      = "X-Bobr-Unit"
	HeaderSession   = "X-Bobr-Session"      // chat calls: the session the route engine pins to one vendor
	HeaderReason    = "X-Bobr-Reason"       // admin writes: why
	HeaderOnBehalf  = "X-Bobr-On-Behalf-Of" // admin writes: the issue or person an agent acts for

	// Response headers.
	HeaderCallID   = "X-Bobr-Call-Id"
	HeaderVendor   = "X-Bobr-Vendor"
	HeaderModel    = "X-Bobr-Model"
	HeaderVariant  = "X-Bobr-Variant"
	HeaderCache    = "X-Bobr-Cache"     // "off" | "hit" | "miss"
	HeaderCost     = "X-Bobr-Cost"      // USD, decimal; absent on streamed answers, whose headers go out before the cost is known
	HeaderFellBack = "X-Bobr-Fell-Back" // "true" when an earlier attempt failed

	// Webhook headers.
	HeaderSignature = "X-Bobr-Signature" // change webhooks: "sha256=" and the hex HMAC-SHA256 of the raw body, when the settings name a webhook_secret_ref
)
