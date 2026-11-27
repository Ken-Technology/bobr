// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

using System.Diagnostics;
using System.Globalization;
using System.Net;
using System.Text.Json;
using System.Text.Json.Nodes;
using System.Text.RegularExpressions;

namespace Bobr;

public sealed partial class BobrClient
{
    // DirectAsync is R8: with the gateway down, the call goes straight to the operation's first vendor, with the
    // cached config and the app's key. Either way it queues one ledger row (R11).
    async Task<CallResult> DirectAsync(CallRequest request, string down, CancellationToken cancellationToken)
    {
        var target = Direct.Plan(CachedConfig(request.Operation, request.Tenant, request.Entity, request.Variant, request.Pick, Tenancy.PrivacyHeader(request.Privacy)),
            _vendorKeys, request, down);
        // P8: a binding with no prompt is one bobr could not serve, which the gateway refuses with not_found; so does
        // this, before anything is sent or queued.
        if (target.Config.Prompt is null && OpenAi.Get(OpenAi.Get(target.Config.Raw, "settings"), "prompt") is { ValueKind: JsonValueKind.Object } binding)
        {
            var (name, label, version) = (OpenAi.Str(OpenAi.Get(binding, "name")), OpenAi.Str(OpenAi.Get(binding, "label")), OpenAi.Num(OpenAi.Get(binding, "version")));
            var reference = version > 0 ? $"{name}@v{version}" : $"{name}@{(label.Length > 0 ? label : "production")}";
            throw new BobrException("not_found",
                $"the gateway is down ({down}) and operation {request.Operation} binds prompt {reference}, which bobr could not serve when the config was cached", 0);
        }
        if (target.Config.Prompt is { } bound) // P8: render the bound prompt as the fill step would; a refusal sends nothing and queues no row
        {
            request = request with { Messages = PromptTemplate.FillMessages(bound, request.Variables ?? PromptTemplate.Empty, request.Messages) };
        }
        var body = OpenAi.ChatBody(request, target.Config.Settings, target.Model, target.MaxTokensKey);
        var message = new HttpRequestMessage(HttpMethod.Post, target.Endpoint.BaseUrl.TrimEnd('/') + "/chat/completions")
        {
            Content = OpenAi.JsonContent(body.ToJsonString()),
        };
        message.Headers.Accept.ParseAdd("application/json");
        var (keyHeader, keyValue) = string.IsNullOrEmpty(target.Endpoint.KeyHeader)
            ? ("Authorization", "Bearer " + target.Key)
            : (target.Endpoint.KeyHeader, target.Key);
        message.Headers.TryAddWithoutValidation(keyHeader, keyValue);

        var callId = Guid.CreateVersion7().ToString();
        var row = Direct.Row(target, request, callId, DateTime.UtcNow);
        var clock = Stopwatch.StartNew();
        try
        {
            var (response, noAnswer) = await SendAsync(message, cancellationToken);
            if (response is null)
            {
                throw new BobrException("vendor_error", $"vendor {target.Vendor} gave no answer: {noAnswer}", 0);
            }
            using (response)
            {
                var status = (int)response.StatusCode;
                string text;
                try
                {
                    text = await response.Content.ReadAsStringAsync(cancellationToken);
                }
                catch (Exception e) when (e is IOException or HttpRequestException or InvalidOperationException)
                {
                    row["http_status"] = status;
                    throw new BobrException("vendor_error", $"vendor {target.Vendor}: the answer could not be read: {e.Message}", status);
                }
                CallResult? result = null;
                if (response.StatusCode == HttpStatusCode.OK)
                {
                    try
                    {
                        result = OpenAi.ReadResult(JsonSerializer.Deserialize<JsonElement>(text), null, "direct");
                    }
                    catch (JsonException)
                    {
                        // Not a chat completion: an error like any other answer.
                    }
                }
                if (result is null)
                {
                    row["error_kind"] = Direct.ErrorKind(status, text);
                    row["http_status"] = status;
                    var why = OpenAi.ErrorMessage(text) is { Length: > 0 } m ? ": " + m : "";
                    throw new BobrException("vendor_error", $"vendor {target.Vendor} answered {status} {response.ReasonPhrase}{why}", status);
                }
                var (cost, source) = Direct.Cost(result.Usage, target.Price);
                row["status"] = "ok";
                row.Remove("error_kind");
                row["finish_reason"] = result.FinishReason;
                row["usage"] = Direct.UsageJson(result.Usage);
                row["cost_usd"] = cost;
                row["cost_source"] = source;
                return result with
                {
                    CallId = callId, Vendor = target.Vendor, Model = target.Config.ModelName, Variant = target.Config.Variant,
                    CostUsd = cost, FellBack = false, TraceId = (string)row["trace_id"]!, Budget = null, // no header from bobr, so no budget mark
                };
            }
        }
        catch (OperationCanceledException) when (cancellationToken.IsCancellationRequested)
        {
            row["error_kind"] = "canceled";
            throw;
        }
        finally
        {
            row["latency_ms"] = clock.ElapsedMilliseconds;
            await EnqueueAsync(row); // the row is in the queue file before the call returns (R12)
        }
    }
}

// Direct holds the rules of the direct call: which vendor and key (R8), what it cost (R9) and its ledger row (R11).
static partial class Direct
{
    // Target is the vendor a direct call goes to.
    internal sealed record Target(Resolved Config, RouteVendor Route, VendorEndpoint Endpoint, string Key)
    {
        public string Vendor => Route.Vendor;
        public string Model => string.IsNullOrEmpty(Route.VendorModel) ? Config.ModelName : Route.VendorModel;
        public string MaxTokensKey => string.IsNullOrEmpty(Endpoint.MaxTokensField) ? "max_tokens" : Endpoint.MaxTokensField;
        public Price? Price => Route.Price ?? Config.Model?.Price; // the route vendor's price replaces the model's whole price
    }

    // Plan is R8 steps 1 to 4: the cached config, its first vendor, an openai endpoint and the app's key for it.
    internal static Target Plan(Resolved? config, IReadOnlyDictionary<string, string> vendorKeys, CallRequest request, string down)
    {
        BobrException Unreachable(string why) => new("gateway_unreachable", $"the gateway is down ({down}) and {why}", 0);
        var operation = request.Operation;
        if (config is null)
        {
            // The scope the cache is keyed by, so a miss for a variant does not read as a miss for the operation.
            var scope = new (string Name, string? Value)[]
            {
                ("tenant", request.Tenant), ("entity", request.Entity), ("variant", request.Variant), ("pick", request.Pick),
                ("privacy", Tenancy.PrivacyHeader(request.Privacy)),
            }.Where(p => !string.IsNullOrEmpty(p.Value)).Select(p => $"{p.Name} \"{p.Value}\"").ToList();
            throw Unreachable($"no config is cached for operation {operation}" + (scope.Count > 0 ? $" ({string.Join(", ", scope)})" : ""));
        }
        if (config.NoDirectFallback)
        {
            throw Unreachable($"the cached config of operation {operation} says no_direct_fallback: it never goes to a vendor directly");
        }
        var route = config.Model?.Route is { Count: > 0 } tiers && tiers[0]?.Vendors is { Count: > 0 } vendors ? vendors[0] : null;
        if (route is null)
        {
            throw Unreachable($"the cached config of operation {operation} has no route");
        }
        if (config.Vendors?.GetValueOrDefault(route.Vendor) is not { } endpoint)
        {
            throw Unreachable($"the cached config names no endpoint for vendor {route.Vendor}");
        }
        // A user name and password would be printed by the refusal below, and land in the app's logs.
        if (!Uri.TryCreate(endpoint.BaseUrl, UriKind.Absolute, out var url) || (url.Scheme != Uri.UriSchemeHttp && url.Scheme != Uri.UriSchemeHttps) ||
            url.UserInfo.Length > 0)
        {
            throw Unreachable($"the cached config's endpoint for vendor {route.Vendor} is not a valid http or https URL");
        }
        if (url.Scheme != Uri.UriSchemeHttps && !url.IsLoopback)
        {
            throw Unreachable($"the SDK sends a vendor key only over https or to a loopback address, and the endpoint of vendor {route.Vendor} is {url.GetLeftPart(UriPartial.Authority)}");
        }
        if (endpoint.Adapter != "openai")
        {
            throw Unreachable($"this SDK cannot call the {endpoint.Adapter} adapter of vendor {route.Vendor} directly");
        }
        if (vendorKeys.GetValueOrDefault(route.Vendor) is not { Length: > 0 } key)
        {
            throw Unreachable($"the app holds no key for vendor {route.Vendor}");
        }
        return new Target(config, route, endpoint, key);
    }

    // Cost is R9, the gateway's own pricing: each token class at its rate, USD per million tokens, rounded to 9 places.
    internal static (double Usd, string Source) Cost(Usage usage, Price? price)
    {
        var p = price ?? new Price();
        var tokens = usage.InputTokens + usage.CacheReadTokens + usage.CacheWriteTokens + usage.CacheWriteLongTokens + usage.ReasoningTokens + usage.OutputTokens;
        var tokenPrice = p.Input != 0 || p.CacheRead != 0 || p.CacheWrite != 0 || p.CacheWriteLong != 0 || p.Reasoning != 0 || p.Output != 0;
        if (tokens == 0 || (!tokenPrice && p.PerUnit == 0))
        {
            return (0, "none");
        }
        if (!tokenPrice)
        {
            return (0, "estimate");
        }
        var estimate = false;
        // Rate is the class's price, or fallback when it is 0. A cache class with tokens that falls back, or a
        // class with tokens that ends at 0, makes the cost an estimate.
        double Rate(double rate, double fallback, long count, bool cache)
        {
            if (count != 0 && ((rate == 0 && cache) || (rate == 0 && fallback == 0)))
            {
                estimate = true;
            }
            return rate != 0 ? rate : fallback;
        }
        var cacheWrite = Rate(p.CacheWrite, p.Input, usage.CacheWriteTokens, true);
        var usd = usage.InputTokens * Rate(p.Input, 0, usage.InputTokens, false)
            + usage.CacheReadTokens * Rate(p.CacheRead, p.Input, usage.CacheReadTokens, true)
            + usage.CacheWriteTokens * cacheWrite
            + usage.CacheWriteLongTokens * Rate(p.CacheWriteLong, cacheWrite, usage.CacheWriteLongTokens, true)
            + usage.ReasoningTokens * Rate(p.Reasoning, p.Output, usage.ReasoningTokens, false)
            + usage.OutputTokens * Rate(p.Output, 0, usage.OutputTokens, false);
        return (Math.Round(usd / 1_000_000, 9, MidpointRounding.AwayFromZero), estimate ? "estimate" : "price_table");
    }

    // Row is R11's ledger row of a direct call, as an error until the call succeeds.
    internal static JsonObject Row(Target target, CallRequest request, string callId, DateTime startedUtc)
    {
        var row = new JsonObject
        {
            ["id"] = callId,
            ["call_id"] = callId,
            ["attempt"] = 1,
            ["started_at"] = startedUtc.ToString("O", CultureInfo.InvariantCulture),
            ["operation"] = request.Operation,
            ["group"] = target.Config.Group,
            ["variant"] = target.Config.Variant,
            ["type"] = "chat",
            ["model"] = target.Config.ModelName,
            ["model_version"] = target.Config.ModelVersion,
            ["vendor"] = target.Vendor,
            ["vendor_model"] = target.Model,
            ["status"] = "error",
            ["error_kind"] = "server_error",
            ["usage"] = UsageJson(Usage.Zero),
            ["cost_usd"] = 0.0,
            ["cost_source"] = "none",
            ["latency_ms"] = 0,
            ["cache_status"] = "off",
            ["tenant"] = request.Tenant ?? "",
            ["entity"] = request.Entity ?? "",
            ["unit_key"] = request.Unit ?? "",
            ["config_hash"] = target.Config.ConfigHash,
            ["external_id"] = callId,
            ["trusted"] = false,
            ["source"] = "ingest",
            ["trace_id"] = TraceId(request.TraceParent, callId),
        };
        if (TraceIds(request.TraceParent) is { } ids)
        {
            row["parent_span_id"] = ids.SpanId;
        }
        if (!string.IsNullOrEmpty(request.Session))
        {
            row["session_id"] = request.Session;
        }
        if (!string.IsNullOrEmpty(request.Run))
        {
            row["run"] = request.Run;
        }
        if (!string.IsNullOrEmpty(request.Variant))
        {
            row["variant_forced"] = true;
        }
        // P8: the bound prompt's version, else the fetched one the app rendered (P7); a fallback has none.
        var (promptName, promptVersion) = target.Config.Prompt is { } bound ? (bound.Name, bound.Version)
            : request.Prompt is { IsFallback: false } fetched ? (fetched.Name, fetched.Version) : ("", 0L);
        if (promptName.Length > 0)
        {
            row["prompt_name"] = promptName;
            row["prompt_version"] = promptVersion;
        }
        return row;
    }

    // TraceId is R11's trace_id: the trace id of a valid version-00 traceparent, else the call id without dashes.
    internal static string TraceId(string? traceparent, string callId) => TraceIds(traceparent)?.TraceId ?? callId.Replace("-", "");

    // TraceIds are the trace id and span id of a valid version-00 traceparent (R11): neither id all zeros. Else null.
    internal static (string TraceId, string SpanId)? TraceIds(string? traceparent)
    {
        var m = TraceParentPattern().Match(traceparent ?? "");
        return m.Success && m.Groups[1].Value.Any(c => c != '0') && m.Groups[2].Value.Any(c => c != '0')
            ? (m.Groups[1].Value, m.Groups[2].Value)
            : null;
    }

    [GeneratedRegex(@"^00-([0-9a-f]{32})-([0-9a-f]{16})-[0-9a-f]{2}\z")]
    private static partial Regex TraceParentPattern();

    internal static JsonObject UsageJson(Usage u) => new()
    {
        ["input_tokens"] = u.InputTokens,
        ["cache_read_tokens"] = u.CacheReadTokens,
        ["cache_write_tokens"] = u.CacheWriteTokens,
        ["cache_write_long_tokens"] = u.CacheWriteLongTokens,
        ["reasoning_tokens"] = u.ReasoningTokens,
        ["output_tokens"] = u.OutputTokens,
    };

    // ErrorKind is R11's error kind of a vendor's answer that is not a success.
    internal static string ErrorKind(int status, string body) => status switch
    {
        429 => "rate_limit",
        401 or 403 => "auth",
        404 => "unavailable",
        400 when ErrorCode(body) == "context_length_exceeded" => "context_length",
        >= 400 and < 500 => "bad_request",
        _ => "server_error",
    };

    static string ErrorCode(string body)
    {
        try
        {
            return OpenAi.Str(OpenAi.Get(OpenAi.Get(JsonSerializer.Deserialize<JsonElement>(body), "error"), "code"));
        }
        catch (JsonException)
        {
            return "";
        }
    }
}
