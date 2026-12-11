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
    /// Posts one score on a call to POST /v1/scores, once (R20): a thumbs up, a thumbs down or "sent unedited". It never
    /// throws into the app: a failure, no answer included, is returned with Ok false and its error, and logged as one
    /// warning line that names the error code and status and never the comment.
    /// </summary>
    /// <exception cref="OperationCanceledException">Only when <paramref name="cancellationToken"/> asked for it.</exception>
    public Task<ScoreResult> ScoreAsync(string callId, ScoreInput input, CancellationToken cancellationToken = default) =>
        PostScoreAsync(new ScoreTarget(CallId: callId ?? ""), true, input, cancellationToken);

    /// <summary>
    /// Posts one score to POST /v1/scores, once (R20), on its target: a call, a trace (or one of its spans with SpanId),
    /// or a session. It never throws into the app, as the call id overload.
    /// </summary>
    /// <exception cref="OperationCanceledException">Only when <paramref name="cancellationToken"/> asked for it.</exception>
    public Task<ScoreResult> ScoreAsync(ScoreTarget target, ScoreInput input, CancellationToken cancellationToken = default) =>
        PostScoreAsync(target, false, input, cancellationToken);

    // PostScoreAsync is both overloads: callIdAlways sends the call id even when it is "" (a call id given as a string).
    async Task<ScoreResult> PostScoreAsync(ScoreTarget target, bool callIdAlways, ScoreInput input, CancellationToken cancellationToken)
    {
        cancellationToken.ThrowIfCancellationRequested(); // nothing is sent once the app has cancelled
        BobrException error;
        try
        {
            ArgumentNullException.ThrowIfNull(target);
            ArgumentNullException.ThrowIfNull(input);
            var (response, failure) = await SendAsync(ToBobr(HttpMethod.Post, "/v1/scores", ScoresBody(target, callIdAlways, input)), cancellationToken);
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
        Trace.TraceWarning("bobr: score failed: {0} ({1})", LogCode(error), error.Status);
        return new ScoreResult(false, null, error);
    }

    /// <summary>
    /// Withdraws a score the app posted (R20), once: by bobr's <paramref name="id"/>, or by the
    /// <paramref name="externalId"/> it was posted with (which wins when both are given), such as when a person clears a
    /// rating. It never throws into the app: a failure, not_found for a score bobr does not hold among them, is returned
    /// with Ok false and its error, and logged as one warning line, as a score's is. A withdrawn score's result is Ok
    /// with no score.
    /// </summary>
    /// <exception cref="OperationCanceledException">Only when <paramref name="cancellationToken"/> asked for it.</exception>
    public async Task<ScoreResult> DeleteScoreAsync(string? id = null, string? externalId = null, CancellationToken cancellationToken = default)
    {
        cancellationToken.ThrowIfCancellationRequested(); // nothing is sent once the app has cancelled
        BobrException error;
        try
        {
            var path = string.IsNullOrEmpty(externalId)
                ? "/v1/scores/" + Uri.EscapeDataString(id ?? "")
                : "/v1/scores?external_id=" + Uri.EscapeDataString(externalId);
            var (response, failure) = await SendAsync(ToBobr(HttpMethod.Delete, path, null), cancellationToken);
            if (response is null)
            {
                throw Unreachable(failure);
            }
            using (response)
            {
                return response.StatusCode == HttpStatusCode.NoContent
                    ? new ScoreResult(true, null, null)
                    : throw await OpenAi.ErrorFrom(response, cancellationToken);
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
        Trace.TraceWarning("bobr: score failed: {0} ({1})", LogCode(error), error.Status);
        return new ScoreResult(false, null, error);
    }

    // FirstScore is the first element of the answer's scores as a JSON object, or null when there is none.
    static JsonObject? FirstScore(JsonElement root) =>
        root.ValueKind == JsonValueKind.Object && root.TryGetProperty("scores", out var scores) &&
        scores.ValueKind == JsonValueKind.Array && scores.GetArrayLength() > 0 && scores[0].ValueKind == JsonValueKind.Object
            ? JsonObject.Create(scores[0].Clone())
            : null;

    // ScoresBody is {"scores": [<the score>]} in bobr's snake_case, with only the fields that are set (a call id given
    // as a string is always sent).
    static string ScoresBody(ScoreTarget target, bool callIdAlways, ScoreInput input)
    {
        var s = new JsonObject();
        if (callIdAlways ? target.CallId is not null : !string.IsNullOrEmpty(target.CallId))
        {
            s["call_id"] = target.CallId;
        }
        foreach (var (name, value) in new[] { ("trace_id", target.TraceId), ("span_id", target.SpanId), ("session_id", target.SessionId) })
        {
            if (!string.IsNullOrEmpty(value))
            {
                s[name] = value;
            }
        }
        s["name"] = input.Name;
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
