// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

using System.Diagnostics;

namespace Bobr;

// ActiveTrace is R15: a call whose caller set no traceparent takes it, and tracestate, from the activity current when
// the call starts. It reads Activity.Current and never starts an activity of its own.
internal static class ActiveTrace
{
    const int MaxTraceState = 512; // bytes; the W3C limit, and a header that may travel

    // Apply is the request every step of a call uses. A caller's traceparent wins: the request as given, with the
    // caller's trace state. Otherwise it is a copy with the current activity's pair when that activity is a valid W3C
    // one, else with neither: a trace state never goes without a traceparent. A value taken from the activity never
    // throws: a trace state that is empty, not printable ASCII or over 512 bytes is dropped.
    internal static CallRequest Apply(CallRequest request)
    {
        if (!string.IsNullOrEmpty(request.TraceParent))
        {
            return request;
        }
        var span = Activity.Current;
        var (traceId, spanId) = span is { IdFormat: ActivityIdFormat.W3C } ? (span.TraceId.ToHexString(), span.SpanId.ToHexString()) : ("", "");
        if (span is null || traceId.All(c => c == '0') || spanId.All(c => c == '0'))
        {
            return request.TraceState is null ? request : request with { TraceState = null };
        }
        var flags = span.ActivityTraceFlags.HasFlag(ActivityTraceFlags.Recorded) ? "01" : "00";
        var state = span.TraceStateString;
        return request with
        {
            TraceParent = $"00-{traceId}-{spanId}-{flags}",
            TraceState = state is { Length: > 0 and <= MaxTraceState } && state.All(c => c is >= ' ' and <= '~') ? state : null,
        };
    }
}
