// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

using System.Diagnostics;
using System.Net;
using System.Text.Json;
using System.Text.Json.Nodes;

namespace Bobr;

public sealed partial class BobrClient
{
    /// <summary>
    /// Posts one score on a call to POST /v1/scores, once (R19): a thumbs up, a thumbs down or "sent unedited". It never
    /// throws into the app: a failure, no answer included, is returned with Ok false and its error, and logged as one
    /// warning line that names the error code and status and never the comment.
    /// </summary>
    /// <exception cref="OperationCanceledException">Only when <paramref name="cancellationToken"/> asked for it.</exception>
    public async Task<ScoreResult> ScoreAsync(string callId, ScoreInput input, CancellationToken cancellationToken = default)
    {
        cancellationToken.ThrowIfCancellationRequested(); // nothing is sent once the app has cancelled
        BobrException error;
        try
        {
            ArgumentNullException.ThrowIfNull(input);
            var (response, failure) = await SendAsync(ToBobr(HttpMethod.Post, "/v1/scores", ScoresBody(callId, input)), cancellationToken);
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
                var score = await ReadJsonAsync(response, FirstScore, cancellationToken);
                return score is null
                    ? throw new BobrException("bad_response", "bobr's scores answer holds no score", 200)
                    : new ScoreResult(true, score, null);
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
            error = new BobrException("local", e.Message, 0);
        }
        Trace.TraceWarning("bobr: score failed: {0} ({1})", error.Code, error.Status);
        return new ScoreResult(false, null, error);
    }

    // FirstScore is the first element of the answer's scores as a JSON object, or null when there is none.
    static JsonObject? FirstScore(JsonElement root) =>
        root.ValueKind == JsonValueKind.Object && root.TryGetProperty("scores", out var scores) &&
        scores.ValueKind == JsonValueKind.Array && scores.GetArrayLength() > 0 && scores[0].ValueKind == JsonValueKind.Object
            ? JsonObject.Create(scores[0].Clone())
            : null;

    // ScoresBody is {"scores": [<the score>]} in bobr's snake_case, with only the fields that are set.
    static string ScoresBody(string callId, ScoreInput input)
    {
        var s = new JsonObject { ["call_id"] = callId, ["name"] = input.Name };
        if (input.Value is { } v)
        {
            s["value"] = v;
        }
        foreach (var (name, value) in new[] { ("choice", input.Choice), ("comment", input.Comment), ("external_id", input.ExternalId) })
        {
            if (!string.IsNullOrEmpty(value))
            {
                s[name] = value;
            }
        }
        return new JsonObject { ["scores"] = new JsonArray(s) }.ToJsonString();
    }
}
