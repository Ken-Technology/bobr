// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

using System.Diagnostics;
using System.Net;
using System.Text.Json.Nodes;

namespace Bobr;

public sealed partial class BobrClient
{
    /// <summary>
    /// Posts one business result for a unit to POST /v1/outcomes, once (R16). It never throws into the app: a failure,
    /// no answer included, is returned as <see cref="OutcomeResult.Error"/> with both counts 0, and logged as one
    /// warning line that names the error code and status and nothing of the outcome. Retry with the same ExternalId:
    /// bobr stores it once.
    /// </summary>
    /// <exception cref="OperationCanceledException">Only when <paramref name="cancellationToken"/> asked for it.</exception>
    public async Task<OutcomeResult> OutcomeAsync(Outcome outcome, CancellationToken cancellationToken = default)
    {
        ArgumentNullException.ThrowIfNull(outcome);
        cancellationToken.ThrowIfCancellationRequested(); // nothing is sent once the app has cancelled
        BobrException error;
        try
        {
            var (response, failure) = await SendAsync(ToBobr(HttpMethod.Post, "/v1/outcomes", OutcomesBody(outcome)), cancellationToken);
            if (response is null)
            {
                throw Unreachable(failure);
            }
            using (response)
            {
                if (response.StatusCode != HttpStatusCode.OK)
                {
                    throw await OpenAi.ErrorFrom(response, cancellationToken);
                }
                return await ReadJsonAsync(response, root => new OutcomeResult(
                    (int)OpenAi.Num(OpenAi.Get(root, "inserted")), (int)OpenAi.Num(OpenAi.Get(root, "duplicates"))), cancellationToken);
            }
        }
        catch (OperationCanceledException) when (cancellationToken.IsCancellationRequested)
        {
            throw; // the app's own signal
        }
        catch (BobrException e)
        {
            error = e;
        }
        catch (Exception e)
        {
            error = new BobrException("client_error", e.Message, 0);
        }
        Trace.TraceWarning("bobr: outcome not stored: {0} (status {1})", error.Code, error.Status);
        return new OutcomeResult(0, 0, error);
    }

    // OutcomesBody is {"outcomes": [<the outcome>]} in bobr's snake_case, its empty fields left out.
    static string OutcomesBody(Outcome outcome)
    {
        var o = new JsonObject();
        foreach (var (name, value) in new[]
        {
            ("name", outcome.Name), ("unit", outcome.Unit), ("tenant", outcome.Tenant), ("entity", outcome.Entity), ("call_id", outcome.CallId),
        })
        {
            if (!string.IsNullOrEmpty(value))
            {
                o[name] = value;
            }
        }
        if (outcome.Value is { } v)
        {
            o["value"] = v;
        }
        if (outcome.At is { } at)
        {
            o["at"] = at.ToString("O");
        }
        if (!string.IsNullOrEmpty(outcome.ExternalId))
        {
            o["external_id"] = outcome.ExternalId;
        }
        return new JsonObject { ["outcomes"] = new JsonArray(o) }.ToJsonString();
    }
}
