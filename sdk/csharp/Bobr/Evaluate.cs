// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

using System.Net;
using System.Net.Http.Headers;
using System.Text.Json;
using System.Text.Json.Nodes;

namespace Bobr;

// The evaluation call of R18, and TypedCallAsync, the request that evaluation and OCR share.
public sealed partial class BobrClient
{
    /// <summary>
    /// Judges every item on every question through the gateway, in one request sent once. There is no direct fallback:
    /// when the gateway is down this throws gateway_unreachable and calls no vendor. A success starts no config refresh
    /// and posts no queued rows.
    /// </summary>
    /// <exception cref="ArgumentException">An item does not have exactly one of Text, Json and Parts, or a header value is
    /// not printable ASCII. Nothing was sent.</exception>
    /// <exception cref="BobrException">bobr refused or failed the evaluation, or did not answer (R4, R5).</exception>
    public async Task<EvaluateResult> EvaluateAsync(EvaluateRequest request, CancellationToken cancellationToken = default)
    {
        ArgumentNullException.ThrowIfNull(request);
        var headers = TypeHeaders(request.Operation, request.Tenant, request.Entity, request.Unit, request.Session, request.Run, request.Variant, request.TraceParent);
        return await TypedCallAsync("/v1/evaluations", EvaluateBody(request), request.Model, headers, ReadEvaluate, cancellationToken);
    }

    // TypedCallAsync is R18's request: one POST of the body, with the model when set, to a type's route with R2's
    // headers, its 200 answer read by read. It never falls back (R8 is chat only), and it starts no refresh (R7) and
    // no post of the queue (R11).
    async Task<T> TypedCallAsync<T>(string path, JsonObject body, string? model, (string Name, string? Value)[] headers,
        Func<JsonElement, HttpResponseHeaders, T> read, CancellationToken cancellationToken)
    {
        if (!string.IsNullOrEmpty(model))
        {
            body["model"] = model;
        }
        var message = WithHeaders(ToBobr(HttpMethod.Post, path, body.ToJsonString()), headers, "request");
        var (response, failure) = await SendAsync(message, cancellationToken);
        if (await DownAsync(response, failure, cancellationToken) is { } down)
        {
            response?.Dispose();
            throw Unreachable(down + "; evaluation and OCR never call a vendor directly");
        }
        using (response)
        {
            if (response!.StatusCode != HttpStatusCode.OK)
            {
                throw await OpenAi.ErrorFrom(response, cancellationToken);
            }
            return await ReadJsonAsync(response, root => read(root, response.Headers), cancellationToken);
        }
    }

    // TypeHeaders is R18's headers: the operation, and each scope field that is set.
    static (string Name, string? Value)[] TypeHeaders(string operation, string? tenant, string? entity, string? unit, string? session,
        string? run, string? variant, string? traceParent) =>
    [
        ("X-Bobr-Operation", operation), ("X-Bobr-Tenant", tenant), ("X-Bobr-Entity", entity), ("X-Bobr-Unit", unit),
        ("X-Bobr-Session", session), ("X-Bobr-Run", run), ("X-Bobr-Variant", variant), ("traceparent", traceParent),
    ];

    // EvaluateBody is the body of POST /v1/evaluations: only the fields that are set. An item without exactly one
    // body throws before anything is sent.
    static JsonObject EvaluateBody(EvaluateRequest request)
    {
        ArgumentNullException.ThrowIfNull(request.Items, "request.Items");
        ArgumentNullException.ThrowIfNull(request.Questions, "request.Questions");
        var body = new JsonObject
        {
            ["items"] = new JsonArray(request.Items.Select(i => (JsonNode)ItemBody(i)).ToArray()),
            ["questions"] = new JsonArray(request.Questions.Select(q => (JsonNode)QuestionBody(q)).ToArray()),
        };
        if (!string.IsNullOrEmpty(request.Context))
        {
            body["context"] = request.Context;
        }
        if (request.AllowAbstain)
        {
            body["allow_abstain"] = true;
        }
        if (request.Extra is not null)
        {
            body["extra"] = request.Extra.DeepClone(); // a node has one parent: the caller's stays theirs
        }
        return body;
    }

    static JsonObject ItemBody(EvalItem item)
    {
        var parts = item.Parts is { Count: > 0 } p ? p : null;
        if ((item.Text is null ? 0 : 1) + (item.Json is null ? 0 : 1) + (parts is null ? 0 : 1) != 1)
        {
            throw new ArgumentException($"an item has exactly one of Text, Json or Parts: item {item.Id} does not", "request");
        }
        var body = new JsonObject { ["id"] = item.Id };
        if (item.Text is not null)
        {
            body["text"] = item.Text;
        }
        if (item.Json is not null)
        {
            body["json"] = item.Json.DeepClone();
        }
        if (parts is not null)
        {
            body["parts"] = new JsonArray(parts.Select(part =>
            {
                var o = new JsonObject { ["type"] = part.Type };
                if (part.Text is not null)
                {
                    o["text"] = part.Text;
                }
                if (part.ImageUrl is not null)
                {
                    o["image_url"] = part.ImageUrl;
                }
                return (JsonNode)o;
            }).ToArray());
        }
        return body;
    }

    static JsonObject QuestionBody(EvalQuestion question)
    {
        var body = new JsonObject { ["id"] = question.Id, ["kind"] = question.Kind, ["instructions"] = question.Instructions };
        if (question.Options is not null)
        {
            body["options"] = new JsonArray(question.Options.Select(o => (JsonNode?)o).ToArray());
        }
        if (question.Levels is not null)
        {
            body["levels"] = new JsonArray(question.Levels.Select(l => (JsonNode?)l).ToArray());
        }
        if (question.Criteria is not null)
        {
            body["criteria"] = question.Criteria;
        }
        return body;
    }

    // ReadEvaluate reads a 200 answer of POST /v1/evaluations, and the call fields from bobr's headers as a call's
    // result reads them. Each field is read with its own type; a verdict or answer that is not an object is skipped,
    // and an unknown field is ignored (R14). An answer without a verdicts array is not an evaluation: bad_response.
    static EvaluateResult ReadEvaluate(JsonElement root, HttpResponseHeaders headers)
    {
        var verdicts = OpenAi.Get(root, "verdicts");
        if (verdicts.ValueKind != JsonValueKind.Array)
        {
            throw new JsonException("the answer has no verdicts array");
        }
        var usage = OpenAi.Get(root, "usage");
        var call = OpenAi.FromHeaders(headers, "gateway");
        return new EvaluateResult
        {
            Id = OpenAi.Str(OpenAi.Get(root, "id")),
            Verdicts = [.. Objects(verdicts).Select(v => new Verdict(OpenAi.Str(OpenAi.Get(v, "item")), [.. Objects(OpenAi.Get(v, "answers")).Select(ReadAnswer)]))],
            Usage = new EvalUsage
            {
                InputTokens = Count(OpenAi.Get(usage, "input_tokens"), long.MaxValue),
                CacheReadTokens = Count(OpenAi.Get(usage, "cache_read_tokens"), long.MaxValue),
                CacheWriteTokens = Count(OpenAi.Get(usage, "cache_write_tokens"), long.MaxValue),
                CacheWriteLongTokens = Count(OpenAi.Get(usage, "cache_write_long_tokens"), long.MaxValue),
                ReasoningTokens = Count(OpenAi.Get(usage, "reasoning_tokens"), long.MaxValue),
                OutputTokens = Count(OpenAi.Get(usage, "output_tokens"), long.MaxValue),
                Units = Number(OpenAi.Get(usage, "units")) ?? 0,
                UnitKind = OpenAi.Str(OpenAi.Get(usage, "unit_kind")),
                UnitsCounted = OpenAi.Get(usage, "units_counted").ValueKind == JsonValueKind.True,
            },
            CallId = call.CallId,
            Vendor = call.Vendor,
            Model = call.Model,
            Variant = call.Variant,
            CostUsd = call.CostUsd,
            FellBack = call.FellBack,
        };
    }

    static Answer ReadAnswer(JsonElement answer)
    {
        Dictionary<string, double>? probabilities = null;
        if (OpenAi.Get(answer, "probabilities") is { ValueKind: JsonValueKind.Object } p)
        {
            probabilities = [];
            foreach (var option in p.EnumerateObject())
            {
                if (Number(option.Value) is { } n)
                {
                    probabilities[option.Name] = n; // a key sent twice keeps its last value
                }
            }
        }
        return new Answer
        {
            Question = OpenAi.Str(OpenAi.Get(answer, "question")),
            Kind = OpenAi.Str(OpenAi.Get(answer, "kind")),
            Boolean = OpenAi.Get(answer, "boolean").ValueKind switch { JsonValueKind.True => true, JsonValueKind.False => false, _ => null },
            Probability = Number(OpenAi.Get(answer, "probability")),
            Choice = Text(OpenAi.Get(answer, "choice")),
            Probabilities = probabilities,
            Confidence = Number(OpenAi.Get(answer, "confidence")),
            Score = Number(OpenAi.Get(answer, "score")),
            Level = Text(OpenAi.Get(answer, "level")),
            Abstained = OpenAi.Get(answer, "abstained").ValueKind == JsonValueKind.True,
            Reason = Text(OpenAi.Get(answer, "reason")),
        };
    }

    // Objects is the members of a JSON array that are objects; none when it is not an array.
    static IEnumerable<JsonElement> Objects(JsonElement array) =>
        array.ValueKind == JsonValueKind.Array ? array.EnumerateArray().Where(e => e.ValueKind == JsonValueKind.Object) : [];

    static double? Number(JsonElement e) => e.ValueKind == JsonValueKind.Number && e.TryGetDouble(out var n) && double.IsFinite(n) ? n : null;

    // Count is a count or an index bobr sent: its whole part, 0 when it is absent, not a finite number or below 0, and
    // max when it is larger, so a broken answer never wraps it and never fails the read.
    static long Count(JsonElement e, long max)
    {
        var n = Number(e) ?? 0;
        return n <= 0 ? 0 : n >= max ? max : (long)n;
    }

    static string? Text(JsonElement e) => e.ValueKind == JsonValueKind.String ? e.GetString() : null;
}
