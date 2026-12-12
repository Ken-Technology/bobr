// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

using System.Text.Json;
using System.Text.Json.Nodes;
using System.Text.Json.Serialization;

namespace Bobr;

/// <summary>How a <see cref="BobrClient"/> reaches bobr and, when the gateway is down, the vendors (R1).</summary>
public sealed class BobrOptions
{
    /// <summary>The gateway's root URL. Default: the BOBR_URL environment variable, else http://127.0.0.1:8080.</summary>
    public string? Url { get; init; }

    /// <summary>bobr's key, sent as Authorization: Bearer. Default: the BOBR_KEY environment variable.</summary>
    public string? Key { get; init; }

    /// <summary>Vendor name to the app's own key for it, used only for the direct call when the gateway is down.</summary>
    public IReadOnlyDictionary<string, string> VendorKeys { get; init; } = new Dictionary<string, string>();

    /// <summary>How long to wait for the response headers of any request.</summary>
    public TimeSpan Timeout { get; init; } = TimeSpan.FromSeconds(60);

    /// <summary>How long a resolved config counts as fresh.</summary>
    public TimeSpan ResolveTtl { get; init; } = TimeSpan.FromMinutes(5);

    /// <summary>A file that keeps the config cache across restarts (R12). Default none: memory only.</summary>
    public string? ConfigPath { get; init; }

    /// <summary>A folder that keeps the last good copy of each prompt across restarts (P4). Default none: memory only.</summary>
    public string? CacheDir { get; init; }

    /// <summary>How long a fetched prompt counts as fresh (P2); an older copy is served while one refresh runs.</summary>
    public TimeSpan PromptTtl { get; init; } = TimeSpan.FromSeconds(60);
}

/// <summary>One text message. Role is "system", "user" or "assistant".</summary>
public sealed record Message(string Role, string Content);

/// <summary>A chat call to a named operation.</summary>
public sealed record CallRequest
{
    public required string Operation { get; init; }
    public required IReadOnlyList<Message> Messages { get; init; }
    public string? Model { get; init; }
    public int? MaxTokens { get; init; }
    public double? Temperature { get; init; }

    /// <summary>"none", "minimal", "low", "medium", "high" or "max".</summary>
    public string? Thinking { get; init; }

    public string? Tenant { get; init; }
    public string? Entity { get; init; }
    public string? Unit { get; init; }
    public string? Session { get; init; }

    /// <summary>Sent as X-Bobr-Run: the eval run or climb the call belongs to.</summary>
    public string? Run { get; init; }

    /// <summary>Sent as traceparent: the W3C trace context of the caller's span.</summary>
    public string? TraceParent { get; init; }

    /// <summary>Sent as tracestate with a traceparent: the W3C trace state of the caller's span.</summary>
    public string? TraceState { get; init; }

    /// <summary>Sent as X-Bobr-Variant: run this variant of the operation instead of drawing one.</summary>
    public string? Variant { get; init; }

    /// <summary>Sent as X-Bobr-Pick: a model from the operation's allow-list.</summary>
    public string? Pick { get; init; }

    /// <summary>Sent as X-Bobr-Privacy: what the vendor that serves the call must meet.</summary>
    public PrivacyNeed? Privacy { get; init; }

    /// <summary>Sent as X-Bobr-Cache-Control: steers the gateway's response cache for this call.</summary>
    public CacheOptions? Cache { get; init; }

    /// <summary>
    /// Values for the prompt the operation binds: strings, numbers or booleans. Sent as bobr_variables, and rendered
    /// by the client itself on a direct call while the gateway is down (P7, P8). Never sent to a vendor.
    /// </summary>
    public IReadOnlyDictionary<string, object?>? Variables { get; init; }

    /// <summary>A prompt the app fetched and rendered into Messages itself. Sent as X-Bobr-Prompt, unless it is a fallback.</summary>
    public Prompt? Prompt { get; init; }
}

/// <summary>
/// What a call requires of the vendor that serves it. No vendor that meets it is a refusal (privacy_unmet), never a
/// fallback. Sent as X-Bobr-Privacy: zdr, no-training, then region=&lt;label&gt; for each region in the order given.
/// </summary>
public sealed record PrivacyNeed
{
    /// <summary>Zero data retention.</summary>
    public bool Zdr { get; init; }

    /// <summary>The vendor never trains on the prompt.</summary>
    public bool NoTraining { get; init; }

    /// <summary>The regions the vendor may process it in: each 1 to 64 of a-z, 0-9 and -, starting with a letter or digit.</summary>
    public IReadOnlyList<string>? Regions { get; init; }
}

/// <summary>Per-call response cache controls, sent as X-Bobr-Cache-Control on calls through the gateway.</summary>
public sealed record CacheOptions
{
    /// <summary>Skip the stored answer and store the fresh one.</summary>
    public bool NoCache { get; init; }
    /// <summary>Do not store this answer.</summary>
    public bool NoStore { get; init; }
    /// <summary>Accept only a stored answer younger than this; a whole number from 0 to 31536000.</summary>
    public int? MaxAgeSeconds { get; init; }
}

/// <summary>What the gateway's response cache did. Status is "off" when the gateway did not say (a direct call).</summary>
public sealed record CacheResult(string Status, string Reason, int AgeSeconds)
{
    public static readonly CacheResult Off = new("off", "", 0);
}

/// <summary>Token counts in six disjoint classes: a token is in exactly one of them (R10).</summary>
public sealed record Usage(long InputTokens, long CacheReadTokens, long CacheWriteTokens, long CacheWriteLongTokens, long ReasoningTokens, long OutputTokens)
{
    internal static readonly Usage Zero = new(0, 0, 0, 0, 0, 0);
}

/// <summary>The result of a call. Every member is always set: "" and 0 for what is unknown.</summary>
public sealed record CallResult
{
    public required string Text { get; init; }
    public required string FinishReason { get; init; }
    public required Usage Usage { get; init; }
    public required string CallId { get; init; }
    public required string Vendor { get; init; }
    public required string Model { get; init; }
    public required string Variant { get; init; }

    /// <summary>What the call cost in USD; null when bobr sent no cost (a stream).</summary>
    public double? CostUsd { get; init; }

    /// <summary>True when the gateway tried another vendor after an earlier attempt failed.</summary>
    public bool FellBack { get; init; }

    /// <summary>"gateway", or "direct" when the client called the vendor itself because the gateway was down.</summary>
    public required string Via { get; init; }

    /// <summary>bobr's X-Bobr-Trace-Id ("" when absent); on a direct call, the trace_id of its ledger row.</summary>
    public string TraceId { get; init; } = "";

    /// <summary>operator or tenant, from X-Bobr-Payer; "" on a stream and a direct call.</summary>
    public string Payer { get; init; } = "";

    /// <summary>The requirement met, from X-Bobr-Privacy; "" for none.</summary>
    public string Privacy { get; init; } = "";

    /// <summary>What the response cache did: X-Bobr-Cache, its reason and its age; off on a direct call.</summary>
    public CacheResult Cache { get; init; } = CacheResult.Off;

    /// <summary>How a budget acted on the call, from X-Bobr-Budget (R17); null when no budget did, and on a direct call.</summary>
    public BudgetMark? Budget { get; init; }
}

/// <summary>
/// How a budget acted on a call: X-Bobr-Budget, parsed (R17). Bucket is "" when the header has none. Used is the share
/// of the limit used, Remaining is in the budget's metric, Resets is in Unix seconds (null for a total window), and
/// Action is "rerouted", "switched", "over" or "blocked", read as a plain string (R14).
/// </summary>
public sealed record BudgetMark(string Name, string Bucket, double Used, double Remaining, long? Resets, string Action);

/// <summary>What to check: one call of the operation, with the tenant and entity it would carry (R17).</summary>
public sealed record BudgetCheckQuery
{
    public required string Operation { get; init; }
    public string? Tenant { get; init; }
    public string? Entity { get; init; }
}

/// <summary>One bucket a checked call would add to: its budget, what it has spent and has left, and whether it is hard.</summary>
public sealed record BudgetCheckBucket(string Budget, string Bucket, string Metric, double Limit, double Spent, double Remaining, bool Hard);

/// <summary>How the budgets would treat one call now: the typed fields, and Raw, bobr's JSON as it was sent.</summary>
public sealed class BudgetCheck
{
    /// <summary>False when a hard budget would refuse the call now.</summary>
    public bool WouldAdmit { get; init; }

    /// <summary>The cheaper model the call would run on, when a switch applies.</summary>
    public string? SwitchTo { get; init; }

    public IReadOnlyList<BudgetCheckBucket> Budgets { get; init; } = [];

    [JsonIgnore] public JsonElement Raw { get; init; }

    // Parse reads bobr's BudgetCheck JSON: the typed fields, and the JSON itself as Raw. A root that is not a JSON
    // object throws JsonException.
    internal static BudgetCheck Parse(JsonElement root)
    {
        if (root.ValueKind != JsonValueKind.Object)
        {
            throw new JsonException("the budget check answer is not a JSON object");
        }
        var budgets = OpenAi.Get(root, "budgets");
        return new BudgetCheck
        {
            WouldAdmit = OpenAi.Get(root, "would_admit").ValueKind == JsonValueKind.True,
            SwitchTo = OpenAi.Str(OpenAi.Get(root, "switch_to")) is { Length: > 0 } to ? to : null,
            Budgets = budgets.ValueKind != JsonValueKind.Array ? [] : [.. budgets.EnumerateArray().Select(b => new BudgetCheckBucket(
                OpenAi.Str(OpenAi.Get(b, "budget")), OpenAi.Str(OpenAi.Get(b, "bucket")), OpenAi.Str(OpenAi.Get(b, "metric")),
                Number(OpenAi.Get(b, "limit")), Number(OpenAi.Get(b, "spent")), Number(OpenAi.Get(b, "remaining")),
                OpenAi.Get(b, "hard").ValueKind == JsonValueKind.True))],
            Raw = root.Clone(),
        };
    }

    static double Number(JsonElement e) => e.ValueKind == JsonValueKind.Number ? e.GetDouble() : 0;
}

/// <summary>A stream yields text events as they arrive, then exactly one event with Result and no Text.</summary>
public sealed record StreamEvent(string? Text, CallResult? Result);

/// <summary>
/// What to resolve: an operation, and the scope a call would carry. With no Variant, bobr answers the operation's
/// stable variant (fallback=true), the config an outage runs; a resolve never draws a unit's A/B arm.
/// </summary>
public sealed record ResolveQuery
{
    public required string Operation { get; init; }
    public string? Model { get; init; }
    public string? Tenant { get; init; }
    public string? Entity { get; init; }

    /// <summary>The variant to resolve, sent as variant=; null resolves the stable one.</summary>
    public string? Variant { get; init; }

    /// <summary>Sent as pick=: the config of a call that picks this model.</summary>
    public string? Pick { get; init; }

    /// <summary>Sent as privacy= in its header form: the config of a call with this requirement.</summary>
    public PrivacyNeed? Privacy { get; init; }
}

/// <summary>The resolved config: the fields the fallback reads, and Raw, bobr's JSON as it was sent.</summary>
public sealed class Resolved
{
    public string Operation { get; init; } = "";
    public string Group { get; init; } = "";
    public string Variant { get; init; } = "";
    public ResolvedSettings Settings { get; init; } = new();
    public string ModelName { get; init; } = "";
    public long ModelVersion { get; init; }
    public ResolvedModel Model { get; init; } = new();
    public string ConfigHash { get; init; } = "";
    public IReadOnlyDictionary<string, VendorEndpoint> Vendors { get; init; } = new Dictionary<string, VendorEndpoint>();

    /// <summary>True: never call a vendor directly for this config, even while the gateway is down.</summary>
    public bool NoDirectFallback { get; init; }

    [JsonIgnore] public JsonElement Raw { get; init; }

    /// <summary>The prompt the operation binds, expanded; null when it binds none.</summary>
    [JsonIgnore] public ResolvedPrompt? Prompt { get; init; }

    // Parse reads bobr's Resolved JSON: the typed fields, and the JSON itself as Raw.
    internal static Resolved Parse(JsonElement root)
    {
        var r = root.Deserialize<Resolved>(Wire.Options) ?? throw new JsonException("the resolved config is null");
        return new Resolved
        {
            Operation = r.Operation ?? "",
            Group = r.Group ?? "",
            Variant = r.Variant ?? "",
            Settings = r.Settings ?? new(),
            ModelName = r.ModelName ?? "",
            ModelVersion = r.ModelVersion,
            Model = r.Model ?? new(),
            ConfigHash = r.ConfigHash ?? "",
            Vendors = r.Vendors ?? new Dictionary<string, VendorEndpoint>(),
            NoDirectFallback = r.NoDirectFallback,
            Raw = root.Clone(),
            Prompt = OpenAi.Get(root, "prompt") is { ValueKind: JsonValueKind.Object } prompt ? ResolvedPrompt.Parse(prompt) : null,
        };
    }
}

/// <summary>Which version of a prompt to get, and what to use when bobr is down and no copy is cached.</summary>
public sealed class PromptQuery
{
    /// <summary>The label to get; "production" when neither Label nor Version is set. Never both.</summary>
    public string? Label { get; init; }

    /// <summary>The version to get, instead of a label.</summary>
    public long? Version { get; init; }

    /// <summary>A text prompt to use while bobr is down and no copy is cached.</summary>
    public string? Fallback { get; init; }

    /// <summary>A chat prompt to use while bobr is down and no copy is cached, when Fallback is not set.</summary>
    public IReadOnlyList<Message>? FallbackMessages { get; init; }
}

/// <summary>One prompt version as bobr serves it, its includes expanded: the fields, and Raw, bobr's JSON as it was sent.</summary>
public sealed class ResolvedPrompt
{
    public string Name { get; init; } = "";
    public long Version { get; init; }

    /// <summary>The label asked; null when a version was asked.</summary>
    public string? Label { get; init; }

    /// <summary>"text" or "chat", read as a plain string (R14).</summary>
    public string Type { get; init; } = "";

    public string? Text { get; init; }
    public IReadOnlyList<PromptMessage> Messages { get; init; } = [];

    /// <summary>The variables of the whole expanded template.</summary>
    public IReadOnlyList<PromptVariable> Variables { get; init; } = [];

    public string Hash { get; init; } = "";

    [JsonIgnore] public JsonElement Raw { get; init; }

    // Parse reads bobr's ResolvedPrompt JSON: the typed fields, and the JSON itself as Raw.
    internal static ResolvedPrompt Parse(JsonElement root)
    {
        var p = root.Deserialize<ResolvedPrompt>(Wire.Options) ?? throw new JsonException("the prompt is null");
        return new ResolvedPrompt
        {
            Name = p.Name ?? "", Version = p.Version, Label = p.Label, Type = p.Type ?? "", Text = p.Text,
            Messages = p.Messages ?? [], Variables = p.Variables ?? [], Hash = p.Hash ?? "", Raw = root.Clone(),
        };
    }
}

/// <summary>One message of a chat prompt, or a placeholder (Placeholder set, no Role or Content) for the caller's messages.</summary>
public sealed class PromptMessage
{
    public string? Role { get; init; }
    public string? Content { get; init; }
    public string? Placeholder { get; init; }
}

/// <summary>One variable of a prompt. Required null means true; a missing optional variable takes its Default, else "".</summary>
public sealed class PromptVariable
{
    public string Name { get; init; } = "";
    public bool? Required { get; init; }
    public string? Default { get; init; }
    public string? Description { get; init; }
}

public sealed class ResolvedSettings
{
    public string? Model { get; init; }
    public string? Thinking { get; init; }
    public int? MaxTokens { get; init; }
    public double? Temperature { get; init; }
}

public sealed class ResolvedModel
{
    public Price? Price { get; init; }
    public IReadOnlyList<RouteTier> Route { get; init; } = [];
}

public sealed class RouteTier
{
    public IReadOnlyList<RouteVendor> Vendors { get; init; } = [];
}

public sealed class RouteVendor
{
    public string Vendor { get; init; } = "";
    public string VendorModel { get; init; } = "";

    /// <summary>When set, it replaces the model's whole price for this vendor.</summary>
    public Price? Price { get; init; }
}

/// <summary>A price in USD per million tokens, or per unit for work not billed by token.</summary>
public sealed class Price
{
    public double Input { get; init; }
    public double CacheRead { get; init; }
    public double CacheWrite { get; init; }
    public double CacheWriteLong { get; init; }
    public double Reasoning { get; init; }
    public double Output { get; init; }
    public double PerUnit { get; init; }
}

/// <summary>Where a vendor's API is and how to call it. It never holds a key.</summary>
public sealed class VendorEndpoint
{
    public string Adapter { get; init; } = "";
    public string BaseUrl { get; init; } = "";
    public string? KeyHeader { get; init; }
    public string? MaxTokensField { get; init; }
}

/// <summary>What the ledger did with reported rows: a row already stored is skipped.</summary>
public sealed record ReportResult(int Inserted, int Skipped);

/// <summary>One business result for a unit. Set exactly one subject: Unit, Tenant, Entity or CallId.</summary>
public sealed record Outcome(string Name)
{
    public string? Unit { get; init; }
    public string? Tenant { get; init; }
    public string? Entity { get; init; }

    /// <summary>X-Bobr-Call-Id of a call; bobr copies that call's unit, tenant and entity.</summary>
    public string? CallId { get; init; }

    /// <summary>Default 1 on the server.</summary>
    public double? Value { get; init; }

    /// <summary>When it happened. Default: when bobr receives it.</summary>
    public DateTimeOffset? At { get; init; }

    /// <summary>A repeat with the same id is stored once.</summary>
    public string? ExternalId { get; init; }
}

/// <summary>What bobr stored. Error is set, and both counts are 0, when the outcome was not stored.</summary>
public sealed record OutcomeResult(int Inserted, int Duplicates, BobrException? Error = null);

/// <summary>One score on a call (R20): set Value or Choice, not both. The comment is sealed at rest and never logged;
/// a repeat with the same ExternalId replaces the score.</summary>
public sealed record ScoreInput(string Name, double? Value = null, string? Choice = null, string? Comment = null, string? ExternalId = null);

/// <summary>What a score is on (R20): a call, a trace (or one of its spans with SpanId), or a session. Set one of
/// CallId, TraceId and SessionId.</summary>
public sealed record ScoreTarget(string? CallId = null, string? TraceId = null, string? SpanId = null, string? SessionId = null);

/// <summary>The score as bobr stored it, its JSON as bobr sent it (snake_case, R14), when Ok; else the error that kept
/// it from being stored.</summary>
public sealed record ScoreResult(bool Ok, JsonObject? Score, BobrException? Error);

// Wire holds the one JSON setup that reads bobr's snake_case JSON.
static class Wire
{
    internal static readonly JsonSerializerOptions Options = new()
    {
        PropertyNamingPolicy = JsonNamingPolicy.SnakeCaseLower,
        DefaultIgnoreCondition = JsonIgnoreCondition.WhenWritingNull,
    };
}

// Evaluation and OCR (R18). Each answer kind has its own typed fields, so no type here is a union of kinds. Every
// string bobr sends (a kind, a unit kind) is read as a plain string, and a field bobr adds later is ignored (R14).

/// <summary>An evaluation through the gateway: every item judged on every question, in one call.</summary>
public sealed record EvaluateRequest
{
    public required string Operation { get; init; }
    public required IReadOnlyList<EvalItem> Items { get; init; }
    public required IReadOnlyList<EvalQuestion> Questions { get; init; }

    /// <summary>Text every question shares.</summary>
    public string? Context { get; init; }

    /// <summary>Sent as allow_abstain: an answer may abstain.</summary>
    public bool AllowAbstain { get; init; }

    /// <summary>Passed to the vendor as it is.</summary>
    public JsonObject? Extra { get; init; }

    /// <summary>The model to run, sent in the body.</summary>
    public string? Model { get; init; }

    public string? Tenant { get; init; }
    public string? Entity { get; init; }
    public string? Unit { get; init; }
    public string? Session { get; init; }
    public string? Run { get; init; }
    public string? Variant { get; init; }

    /// <summary>Sent as traceparent: the W3C trace context of the caller's span.</summary>
    public string? TraceParent { get; init; }
}

/// <summary>One item to judge, with exactly one of Text, Json and Parts.</summary>
public sealed record EvalItem
{
    public required string Id { get; init; }
    public string? Text { get; init; }

    /// <summary>Any JSON value; null counts as absent.</summary>
    public JsonNode? Json { get; init; }

    public IReadOnlyList<EvalPart>? Parts { get; init; }
}

/// <summary>A part of an item: Type "text" with Text, or "image_url" with ImageUrl, a URL or a data URI.</summary>
public sealed record EvalPart
{
    public required string Type { get; init; }
    public string? Text { get; init; }
    public string? ImageUrl { get; init; }
}

/// <summary>One question every item is judged on: Kind "boolean", "choice" (with Options) or "score" (with Levels, lowest first).</summary>
public sealed record EvalQuestion
{
    public required string Id { get; init; }
    public required string Kind { get; init; }
    public required string Instructions { get; init; }
    public IReadOnlyList<string>? Options { get; init; }
    public IReadOnlyList<string>? Levels { get; init; }
    public string? Criteria { get; init; }
}

/// <summary>The verdicts of an evaluation, its usage, and the call fields of bobr's headers.</summary>
public sealed record EvaluateResult
{
    /// <summary>The evaluation's id, the same as CallId.</summary>
    public required string Id { get; init; }

    public required IReadOnlyList<Verdict> Verdicts { get; init; }
    public required EvalUsage Usage { get; init; }
    public required string CallId { get; init; }
    public required string Vendor { get; init; }
    public required string Model { get; init; }
    public required string Variant { get; init; }

    /// <summary>What the call cost in USD, from X-Bobr-Cost; null when bobr sent none.</summary>
    public double? CostUsd { get; init; }

    /// <summary>True when the gateway tried another vendor after an earlier attempt failed.</summary>
    public bool FellBack { get; init; }

    /// <summary>Always "gateway": an evaluation never calls a vendor directly.</summary>
    public string Via { get; init; } = "gateway";
}

/// <summary>The answers on one item, one per question.</summary>
public sealed record Verdict(string Item, IReadOnlyList<Answer> Answers);

/// <summary>One verdict on one question: only the fields of its kind are set.</summary>
public sealed record Answer
{
    /// <summary>The question's id.</summary>
    public required string Question { get; init; }

    /// <summary>"boolean", "choice", "score", or a kind added later, read as a plain string (R14).</summary>
    public required string Kind { get; init; }

    public bool? Boolean { get; init; }

    /// <summary>P(true), for a boolean.</summary>
    public double? Probability { get; init; }

    public string? Choice { get; init; }

    /// <summary>For a choice, over its options; for a score, over its levels.</summary>
    public IReadOnlyDictionary<string, double>? Probabilities { get; init; }

    /// <summary>P(chosen), for a choice.</summary>
    public double? Confidence { get; init; }

    /// <summary>The expected level index, 0 the first, for a score.</summary>
    public double? Score { get; init; }

    /// <summary>The most likely level, for a score.</summary>
    public string? Level { get; init; }

    /// <summary>The model gave no answer; only when the request set AllowAbstain.</summary>
    public bool Abstained { get; init; }

    /// <summary>The model's reason, when it gave one. It goes back to the caller and nowhere else.</summary>
    public string? Reason { get; init; }
}

/// <summary>
/// An evaluation's usage as bobr sent it: the token counts, in R10's six disjoint classes, of an evaluation run through
/// a chat model, and the units of work not billed by token, in the price's unit kind. A field bobr did not send is 0
/// or "".
/// </summary>
public sealed record EvalUsage
{
    /// <summary>Input tokens, not counting cache reads and writes.</summary>
    public long InputTokens { get; init; }

    public long CacheReadTokens { get; init; }

    /// <summary>Tokens written to the cache with its short or default lifetime.</summary>
    public long CacheWriteTokens { get; init; }

    /// <summary>Tokens written to the cache with its long lifetime; not counted in CacheWriteTokens.</summary>
    public long CacheWriteLongTokens { get; init; }

    /// <summary>Reasoning tokens; not counted again in OutputTokens.</summary>
    public long ReasoningTokens { get; init; }

    public long OutputTokens { get; init; }

    public double Units { get; init; }
    public string UnitKind { get; init; } = "";

    /// <summary>True when bobr counted the usage itself: the vendor reported none.</summary>
    public bool UnitsCounted { get; init; }
}

/// <summary>An OCR call through the gateway: a document or an image in, Markdown pages out.</summary>
public sealed record OcrRequest
{
    public required string Operation { get; init; }
    public required OcrDocument Document { get; init; }

    /// <summary>The model to run, sent in the body.</summary>
    public string? Model { get; init; }

    /// <summary>0-based page indexes; null or empty reads every page.</summary>
    public IReadOnlyList<int>? Pages { get; init; }

    /// <summary>Sent as include_image_base64: each page's images come back with their data.</summary>
    public bool IncludeImageBase64 { get; init; }

    public string? Tenant { get; init; }
    public string? Entity { get; init; }
    public string? Unit { get; init; }
    public string? Session { get; init; }
    public string? Run { get; init; }
    public string? Variant { get; init; }

    /// <summary>Sent as traceparent: the W3C trace context of the caller's span.</summary>
    public string? TraceParent { get; init; }
}

/// <summary>The document to read: Type "document_url" with DocumentUrl, or "image_url" with ImageUrl, each a URL or a data URI.</summary>
public sealed record OcrDocument
{
    public required string Type { get; init; }
    public string? DocumentUrl { get; init; }
    public string? ImageUrl { get; init; }
    public string? DocumentName { get; init; }

    /// <summary>A document, such as a PDF, by its URL or data URI, with its file name when given.</summary>
    public static OcrDocument FromDocumentUrl(string url, string? name = null) => new() { Type = "document_url", DocumentUrl = url, DocumentName = name };

    /// <summary>An image by its URL or data URI.</summary>
    public static OcrDocument FromImageUrl(string url) => new() { Type = "image_url", ImageUrl = url };
}

/// <summary>The pages an OCR call read, its usage, and the call fields of bobr's headers.</summary>
public sealed record OcrResult
{
    public required IReadOnlyList<OcrPage> Pages { get; init; }

    /// <summary>bobr's model, from X-Bobr-Model, as on every call result.</summary>
    public required string Model { get; init; }

    public required OcrUsage Usage { get; init; }
    public required string CallId { get; init; }
    public required string Vendor { get; init; }
    public required string Variant { get; init; }

    /// <summary>What the call cost in USD, from X-Bobr-Cost; null when bobr sent none.</summary>
    public double? CostUsd { get; init; }

    /// <summary>True when the gateway tried another vendor after an earlier attempt failed.</summary>
    public bool FellBack { get; init; }

    /// <summary>Always "gateway": OCR never calls a vendor directly.</summary>
    public string Via { get; init; } = "gateway";
}

/// <summary>One page read: its 0-based index, its Markdown, and the vendor's image objects as bobr sent them.</summary>
public sealed record OcrPage
{
    public required int Index { get; init; }
    public required string Markdown { get; init; }
    public IReadOnlyList<JsonElement> Images { get; init; } = [];
}

/// <summary>How many pages the vendor read.</summary>
public sealed record OcrUsage
{
    /// <summary>usage_info.pages_processed: 0 when absent.</summary>
    public int PagesProcessed { get; init; }
}
