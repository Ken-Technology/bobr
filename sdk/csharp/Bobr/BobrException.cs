// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

namespace Bobr;

/// <summary>
/// An error from bobr, from a vendor called directly, or from the client itself (R4). The client never
/// retries (R13): the app reads <see cref="Retryable"/> and <see cref="RetryAfter"/> and decides.
/// </summary>
public sealed class BobrException(string code, string message, int status, TimeSpan retryAfter = default, string callId = "", bool retryable = false)
    : Exception(message)
{
    /// <summary>
    /// The error kind on a call (rate_limit, server_error, ...), bobr's error code, "http_&lt;status&gt;" when the
    /// answer had none, or one of the client's codes: gateway_unreachable, vendor_error, timeout, stream_error, and
    /// bad_response (a 200 answer that is not a JSON object).
    /// </summary>
    public string Code { get; } = code;

    /// <summary>The HTTP status; 0 when there was no HTTP answer.</summary>
    public int Status { get; } = status;

    /// <summary>The Retry-After header in whole seconds; TimeSpan.Zero when absent.</summary>
    public TimeSpan RetryAfter { get; } = retryAfter;

    /// <summary>The X-Bobr-Call-Id header; "" when absent.</summary>
    public string CallId { get; } = callId;

    /// <summary>
    /// True only when the answer carried x-should-retry: true. Never for bobr's final codes privacy_unmet,
    /// pick_not_allowed, tenant_key_required and tenant_key_rejected: a retry, or a call on another key, cannot help.
    /// </summary>
    public bool Retryable { get; } = retryable;
}
