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
	// HeaderHop counts the bobr gateways a call has passed through. bobr sends
	// it on every vendor request, one above the value it received, and refuses
	// a call that arrives with more than 2 with 508, so a vendor pointed at
	// bobr itself cannot loop.
	HeaderHop = "X-Bobr-Hop"

	// Response headers.
	HeaderCallID   = "X-Bobr-Call-Id"
	HeaderVendor   = "X-Bobr-Vendor"
	HeaderModel    = "X-Bobr-Model"
	HeaderVariant  = "X-Bobr-Variant"
	HeaderCache    = "X-Bobr-Cache"     // "off" | "hit" | "miss"
	HeaderCost     = "X-Bobr-Cost"      // USD, decimal; absent on streamed answers, whose headers go out before the cost is known
	HeaderFellBack = "X-Bobr-Fell-Back" // "true" when an earlier attempt failed
	// HeaderShouldRetry is on every error answer of a call route. The official
	// OpenAI and Anthropic SDKs read it before their own retry rules: "false"
	// when bobr already walked the route or the request itself is wrong,
	// "true" only for limited and circuit_open, which come with Retry-After.
	HeaderShouldRetry = "x-should-retry"

	// Webhook headers.
	HeaderSignature = "X-Bobr-Signature" // change webhooks: "sha256=" and the hex HMAC-SHA256 of the raw body, when the settings name a webhook_secret_ref
)
