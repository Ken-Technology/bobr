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
	HeaderOriginAt  = "X-Bobr-Origin-At"    // admin writes, admin keys only: when the written version was first made (RFC 3339)
	HeaderOriginBy  = "X-Bobr-Origin-By"    // admin writes, admin keys only: who first made it, at most 256 bytes
	// HeaderHop counts the bobr gateways a call has passed through. bobr sends
	// it on every vendor request, one above the value it received, and refuses
	// a call that arrives with more than 2 with 508, so a vendor pointed at
	// bobr itself cannot loop.
	HeaderHop = "X-Bobr-Hop"

	HeaderRun          = "X-Bobr-Run"           // the eval run or climb a call belongs to, recorded on its rows
	HeaderPrompt       = "X-Bobr-Prompt"        // the prompt version the app rendered, "name@version"
	HeaderCacheControl = "X-Bobr-Cache-Control" // no-cache, no-store, max-age=<seconds>, comma separated
	HeaderTraceParent  = "traceparent"          // W3C trace context: version-traceid-parentid-flags
	HeaderTraceState   = "tracestate"           // W3C vendor trace state, kept with a valid traceparent

	// "X-Bobr-Lane" is HeaderLane, in batch.go with the batch workstream's contract: it forces a call's lane.

	HeaderDeadline           = "X-Bobr-Deadline-Ms"             // the whole call's deadline in milliseconds, 1 to 600000
	HeaderFirstTokenDeadline = "X-Bobr-First-Token-Deadline-Ms" // streams: per attempt, the most milliseconds until the first content
	HeaderIdleDeadline       = "X-Bobr-Idle-Deadline-Ms"        // streams: per attempt, the longest gap between chunks in milliseconds
	HeaderReserve            = "X-Bobr-Reserve-Ms"              // the part of the deadline kept for the route's last tier, 0 to 600000; overrides reserve_ms

	// HeaderAttempts is a request header and the response header of the same name. "1" on a call asks for
	// the attempts of the call on its answer: a buffered answer, an error included, carries X-Bobr-Attempts,
	// the base64url (no padding) of the JSON array of the call's attempts in the native answer's form, cut to
	// the newest that fit in 2048 bytes, and X-Bobr-Attempts-Total, how many attempts the call made.
	HeaderAttempts      = "X-Bobr-Attempts"
	HeaderAttemptsTotal = "X-Bobr-Attempts-Total" // response only: every attempt of the call, counted

	// Response headers.
	HeaderCallID   = "X-Bobr-Call-Id"
	HeaderVendor   = "X-Bobr-Vendor"
	HeaderModel    = "X-Bobr-Model"
	HeaderVariant  = "X-Bobr-Variant"
	HeaderCache    = "X-Bobr-Cache"     // "off" | "hit" | "miss" | "partial" | "bypass" | "refresh"
	HeaderCost     = "X-Bobr-Cost"      // USD, decimal; absent on streamed answers, whose headers go out before the cost is known
	HeaderFellBack = "X-Bobr-Fell-Back" // "true" when an earlier attempt failed
	// HeaderShouldRetry is on every error answer of a call route. The official
	// OpenAI and Anthropic SDKs read it before their own retry rules: "false"
	// when bobr already walked the route, ran out an entry's retry_ms, or
	// the request itself is wrong,
	// "true" only for limited, circuit_open and rate_limited, which come with Retry-After.
	HeaderShouldRetry = "x-should-retry"

	// On GET /v1/realtime/{kind}, whose caller often reads a refused upgrade's status and headers, never its body.
	HeaderError     = "X-Bobr-Error"      // a realtime answer that is not a 101: the body's error.code
	HeaderErrorKind = "X-Bobr-Error-Kind" // with it, the body's error.kind when it names one

	HeaderCacheAge    = "X-Bobr-Cache-Age"    // on a cache hit: the stored answer's age in whole seconds
	HeaderCacheReason = "X-Bobr-Cache-Reason" // why the cache bypassed, refreshed or did not store
	HeaderBudget      = "X-Bobr-Budget"       // the budget closest to its limit, as an RFC 8941 dictionary
	HeaderTraceID     = "X-Bobr-Trace-Id"     // the call's trace id, on every answer
	HeaderOverheadMS  = "X-Bobr-Overhead-Ms"  // bobr's own time for the call, in whole milliseconds; a trailer on a streamed answer
	HeaderRateWait    = "X-Bobr-Rate-Wait"    // rate limits: how long the call waited for room, in whole milliseconds; only when it waited
	HeaderRateLimit   = "X-Bobr-Rate-Limit"   // rate limits: the limit that waited, refused or would have acted, as an RFC 8941 dictionary
	// HeaderThinkingOverride is on every answer of a call whose registry's thinking level replaced a
	// different level the request asked for: "caller=<the request's level>, registry=<the registry's level>".
	HeaderThinkingOverride = "X-Bobr-Thinking-Override"
	// HeaderRenamed is on the answer of a call or a prompt read that named an operation, a model or a prompt by a
	// former name, and of a picks route that named an operation or a group by one, one value each: "<kind> <old> is
	// now <new>" (RenamedNote).
	HeaderRenamed = "X-Bobr-Renamed"

	// Webhook headers.
	HeaderSignature = "X-Bobr-Signature" // change webhooks: "sha256=" and the hex HMAC-SHA256 of the raw body, when the settings name a webhook_secret_ref
	HeaderDelivery  = "X-Bobr-Delivery"  // change webhooks: the change id, the same on every try of that change
)

// The tenancy headers. They are in this file because internal/doclint reads the header names that exist from it.
const (
	HeaderPick    = "X-Bobr-Pick"    // the model a call picks
	HeaderPrivacy = "X-Bobr-Privacy" // a call's own privacy requirement: zdr, no-training, region=<label>, comma-separated
	HeaderPayer   = "X-Bobr-Payer"   // on a call's answer: who paid for its last attempt, operator or tenant
)
