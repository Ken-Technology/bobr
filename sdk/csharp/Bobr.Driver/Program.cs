// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The driver for the shared SDK cases (sdk/testcases): one JSON message per stdin line,
// one JSON answer per stdout line, in order. Logs go to stderr only.
using System.Diagnostics;
using System.Globalization;
using System.Text.Json;
using System.Text.Json.Nodes;
using System.Text.RegularExpressions;
using Bobr;
using OpenTelemetry;
using OpenTelemetry.Exporter;
using OpenTelemetry.Trace;

BobrClient? client = null;
TracerProvider? tracing = null; // the app's OpenTelemetry SDK: each span goes at once to bobr through the gateway (R21)

while (await Console.In.ReadLineAsync() is { } line)
{
    if (line.Trim().Length == 0)
    {
        continue;
    }
    JsonObject answer;
    try
    {
        answer = await Handle(JsonNode.Parse(line)!.AsObject());
    }
    catch (BobrException e)
    {
        answer = new JsonObject
        {
            ["ok"] = false,
            ["error"] = new JsonObject
            {
                ["code"] = e.Code, ["message"] = e.Message, ["status"] = e.Status,
                ["retry_after_ms"] = (long)e.RetryAfter.TotalMilliseconds, ["call_id"] = e.CallId, ["retryable"] = e.Retryable,
            },
        };
    }
    catch (Exception e)
    {
        answer = new JsonObject { ["ok"] = false, ["error"] = new JsonObject { ["code"] = "driver", ["message"] = e.ToString(), ["status"] = 0 } };
    }
    Console.Out.Write(answer.ToJsonString() + "\n");
    Console.Out.Flush();
}
await Close(client);
tracing?.Dispose();
return 0;

async Task<JsonObject> Handle(JsonObject m)
{
    var op = (string?)m["op"];
    if (op == "config")
    {
        await Close(client);
        client = new BobrClient(new BobrOptions
        {
            Url = (string?)m["url"],
            Key = (string?)m["key"],
            VendorKeys = m["vendor_keys"]?.AsObject().ToDictionary(kv => kv.Key, kv => (string)kv.Value!) ?? new Dictionary<string, string>(),
            Timeout = TimeSpan.FromMilliseconds((double?)m["timeout_ms"] ?? 60000),
            ResolveTtl = TimeSpan.FromMilliseconds((double?)m["resolve_ttl_ms"] ?? 300000),
            ConfigPath = (string?)m["config_path"],
            PromptTtl = TimeSpan.FromMilliseconds((double?)m["prompt_ttl_ms"] ?? 60000),
            CacheDir = (string?)m["prompt_cache_dir"],
        });
        tracing?.Dispose();
        var otlp = BobrTracing.Otlp(client);
        tracing = Sdk.CreateTracerProviderBuilder().AddSource(BobrTracing.SourceName).AddOtlpExporter(o =>
        {
            o.Endpoint = otlp.Endpoint;
            o.Protocol = OtlpExportProtocol.HttpProtobuf;
            o.Headers = string.Join(",", otlp.Headers.Select(h => h.Key + "=" + h.Value));
            o.ExportProcessorType = ExportProcessorType.Simple;
        }).Build();
        // adapters runs the adapters- cases (R18), batch the cases that need the batch ops (R19), tracing the
        // cases that need the tracing helpers (R21)
        return new JsonObject { ["ok"] = true, ["features"] = new JsonArray("prompts", "adapters", "batch", "tracing") };
    }
    if (client is null)
    {
        throw new InvalidOperationException("the first message must be config");
    }
    switch (op)
    {
        case "call":
            var c = client;
            return await InSpan(m, async () => Ok(Wire(await c.CallAsync(await WithPrompt(c, m, Request(m))))));
        case "stream":
            var s = client;
            return await InSpan(m, async () => // the whole loop runs inside the span
            {
                var events = 0;
                var text = "";
                CallResult? result = null;
                await foreach (var ev in s.StreamAsync(await WithPrompt(s, m, Request(m))))
                {
                    if (ev.Text is not null)
                    {
                        events++;
                        text += ev.Text;
                    }
                    result = ev.Result ?? result;
                }
                if (result is null)
                {
                    throw new InvalidOperationException("the stream ended without a result");
                }
                return new JsonObject { ["ok"] = true, ["events"] = events, ["text"] = text, ["result"] = Wire(result) };
            });
        case "resolve":
            var resolved = await client.ResolveAsync(new ResolveQuery
            {
                Operation = (string)m["operation"]!, Model = (string?)m["model"],
                Tenant = (string?)m["tenant"], Entity = (string?)m["entity"], Variant = (string?)m["variant"],
                Pick = (string?)m["pick"], Privacy = Privacy(m["privacy"]),
            });
            return new JsonObject { ["ok"] = true, ["resolved"] = JsonNode.Parse(resolved.Raw.GetRawText()) };
        case "report":
            var rows = m["rows"]?.AsArray().Select(r => r!.DeepClone().AsObject()).ToList() ?? [];
            var report = await client.ReportAsync(rows);
            return new JsonObject { ["ok"] = true, ["inserted"] = report.Inserted, ["skipped"] = report.Skipped };
        case "flush":
            return new JsonObject { ["ok"] = true, ["pending"] = await client.FlushAsync() };
        case "evaluate":
            return Ok(WireEvaluate(await client.EvaluateAsync(EvaluateFrom(m))));
        case "ocr":
            return Ok(WireOcr(await client.OcrAsync(OcrFrom(m))));
        case "budget_check":
            var check = await client.CheckBudgetsAsync(new BudgetCheckQuery
            {
                Operation = (string)m["operation"]!, Tenant = (string?)m["tenant"], Entity = (string?)m["entity"],
            });
            return new JsonObject { ["ok"] = true, ["check"] = JsonNode.Parse(check.Raw.GetRawText()) };
        case "outcome":
            var outcome = await client.OutcomeAsync(new Outcome((string)m["name"]!)
            {
                Unit = (string?)m["unit"], Tenant = (string?)m["tenant"], Entity = (string?)m["entity"], CallId = (string?)m["call_id"],
                Value = (double?)m["value"], ExternalId = (string?)m["external_id"],
                At = (string?)m["at"] is { } at ? DateTimeOffset.Parse(at, CultureInfo.InvariantCulture) : null,
            });
            if (outcome.Error is not null)
            {
                throw outcome.Error; // answered as a failed method
            }
            return new JsonObject { ["ok"] = true, ["inserted"] = outcome.Inserted, ["duplicates"] = outcome.Duplicates };
        case "trace": // R21: the steps run inside the trace, then every span is exported before the answer
            try
            {
                return await Trace(client, m);
            }
            finally
            {
                tracing?.ForceFlush();
            }
        case "score":
            var input = new ScoreInput((string)m["name"]!, (double?)m["value"], (string?)m["choice"], (string?)m["comment"], (string?)m["external_id"]);
            var score = m["call_id"] is { } callId
                ? await client.ScoreAsync((string)callId!, input) // a call id given as a string is always sent, as in TypeScript
                : await client.ScoreAsync(new ScoreTarget(TraceId: (string?)m["trace_id"], SpanId: (string?)m["span_id"], SessionId: (string?)m["session_id"]), input);
            if (!score.Ok)
            {
                throw score.Error!; // answered as a failed method
            }
            return new JsonObject { ["ok"] = true, ["score"] = score.Score };
        case "score_delete":
            var deleted = await client.DeleteScoreAsync((string?)m["id"], (string?)m["external_id"]);
            if (!deleted.Ok)
            {
                throw deleted.Error!; // answered as a failed method
            }
            return new JsonObject { ["ok"] = true };
        case "prompt_get":
            return PromptAnswer(await client.Prompts.GetAsync((string)m["name"]!, Query(m)));
        case "prompt_render":
            var prompt = m["prompt"] is JsonObject given
                ? new Prompt(ResolvedPrompt.Parse(JsonSerializer.SerializeToElement(given)), (string?)given["label"] ?? "")
                : await client.Prompts.GetAsync((string)m["name"]!, Query(m));
            var values = Variables(m["variables"]) ?? new Dictionary<string, object?>();
            return prompt.Type == "chat"
                ? new JsonObject { ["ok"] = true, ["type"] = "chat", ["messages"] = new JsonArray([.. prompt.RenderMessages(values).Select(x => (JsonNode)new JsonObject { ["role"] = x.Role, ["content"] = x.Content })]) }
                : new JsonObject { ["ok"] = true, ["type"] = prompt.Type, ["text"] = prompt.RenderText(values) };
        case "prompt_preload":
            return new JsonObject { ["ok"] = true, ["count"] = await client.Prompts.PreloadAsync((string?)m["label"] ?? "production") };
        case "batch_submit":
            var submitted = await client.Batch.SubmitAsync(BatchSubmitFrom(m));
            if ((bool?)m["wait"] == true)
            {
                await submitted.WaitAsync();
            }
            return new JsonObject
            {
                ["ok"] = true, ["job_id"] = submitted.Id, ["job"] = JsonNode.Parse(submitted.Job.Raw.GetRawText()),
                ["added"] = submitted.Added, ["skipped"] = submitted.Skipped,
            };
        case "batch_show":
            var shown = await client.Batch.GetAsync((string)m["job_id"]!);
            return new JsonObject { ["ok"] = true, ["job_id"] = shown.Id, ["job"] = JsonNode.Parse(shown.Job.Raw.GetRawText()) };
        case "batch_results":
            var done = await client.Batch.GetAsync((string)m["job_id"]!);
            var results = new List<BatchRowResult>();
            await foreach (var result in done.ResultsAsync((string?)m["state"], (int?)m["limit"] ?? 1000))
            {
                results.Add(result);
            }
            return new JsonObject
            {
                ["ok"] = true,
                ["results"] = new JsonArray([.. results.OrderBy(x => x.CustomId, StringComparer.Ordinal).Select(x => JsonNode.Parse(x.Raw.GetRawText()))]),
            };
        default:
            return new JsonObject { ["ok"] = false, ["error"] = new JsonObject { ["code"] = "driver", ["message"] = $"unknown op {op}", ["status"] = 0 } };
    }
}

static CallRequest Request(JsonObject m) => new()
{
    Operation = (string)m["operation"]!,
    Messages = m["messages"]?.AsArray().Select(x => new Message((string)x!["role"]!, (string)x["content"]!)).ToList() ?? [],
    Model = (string?)m["model"],
    MaxTokens = (int?)m["max_tokens"],
    Temperature = (double?)m["temperature"],
    Thinking = (string?)m["thinking"],
    Tenant = (string?)m["tenant"],
    Entity = (string?)m["entity"],
    Unit = (string?)m["unit"],
    Session = (string?)m["session"],
    Run = (string?)m["run"],
    Variant = (string?)m["variant"],
    TraceParent = (string?)m["traceparent"],
    TraceState = (string?)m["tracestate"],
    Pick = (string?)m["pick"],
    Privacy = Privacy(m["privacy"]),
    Cache = m["cache"] is JsonObject cache
        ? new CacheOptions { NoCache = (bool?)cache["no_cache"] ?? false, NoStore = (bool?)cache["no_store"] ?? false, MaxAgeSeconds = (int?)cache["max_age_seconds"] }
        : null,
    Variables = Variables(m["variables"]),
};

// WithPrompt gets the prompt a call or stream names ({"name", "label" or "version"}, P1) and passes it to the call (P7).
static async Task<CallRequest> WithPrompt(BobrClient c, JsonObject m, CallRequest r) =>
    m["prompt"] is JsonObject p ? r with { Prompt = await c.Prompts.GetAsync((string)p["name"]!, Query(p)) } : r;

// Variables are the protocol's variables as JsonElement values, the way the driver passes them (P6, P7); a JSON null stays null.
static Dictionary<string, object?>? Variables(JsonNode? v) => v is JsonObject o
    ? o.ToDictionary(kv => kv.Key, kv => kv.Value is null ? null : (object?)JsonSerializer.SerializeToElement(kv.Value))
    : null;

// Query is a prompt_get's label, version and fallback: a text, or [{"role", "content"}].
static PromptQuery Query(JsonObject m) => new()
{
    Label = (string?)m["label"],
    Version = (long?)m["version"],
    Fallback = m["fallback"] is JsonValue text ? (string?)text : null,
    FallbackMessages = m["fallback"] is JsonArray messages ? [.. messages.Select(x => new Message((string)x!["role"]!, (string)x["content"]!))] : null,
};

// PromptAnswer is prompt_get's answer: the prompt's fields flat, its messages and variables as bobr's JSON writes them.
static JsonObject PromptAnswer(Prompt p) => new()
{
    ["ok"] = true, ["name"] = p.Name, ["version"] = p.Version, ["label"] = p.Label, ["type"] = p.Type, ["text"] = p.Text,
    ["messages"] = JsonSerializer.SerializeToNode(p.Messages, Bobr.Wire.Options), ["variables"] = JsonSerializer.SerializeToNode(p.Variables, Bobr.Wire.Options),
    ["hash"] = p.Hash, ["is_fallback"] = p.IsFallback,
};

// Privacy is the protocol's privacy requirement (snake_case) as the client's PrivacyNeed.
static PrivacyNeed? Privacy(JsonNode? p) => p is JsonObject o
    ? new PrivacyNeed
    {
        Zdr = (bool?)o["zdr"] ?? false, NoTraining = (bool?)o["no_training"] ?? false,
        Regions = o["regions"]?.AsArray().Select(r => (string)r!).ToList(),
    }
    : null;

static JsonObject Wire(CallResult r) => new()
{
    ["text"] = r.Text,
    ["finish_reason"] = r.FinishReason,
    ["usage"] = new JsonObject
    {
        ["input_tokens"] = r.Usage.InputTokens, ["cache_read_tokens"] = r.Usage.CacheReadTokens,
        ["cache_write_tokens"] = r.Usage.CacheWriteTokens, ["cache_write_long_tokens"] = r.Usage.CacheWriteLongTokens,
        ["reasoning_tokens"] = r.Usage.ReasoningTokens, ["output_tokens"] = r.Usage.OutputTokens,
    },
    ["call_id"] = r.CallId,
    ["vendor"] = r.Vendor,
    ["model"] = r.Model,
    ["variant"] = r.Variant,
    ["cost_usd"] = r.CostUsd,
    ["fell_back"] = r.FellBack,
    ["via"] = r.Via,
    ["trace_id"] = r.TraceId,
    ["payer"] = r.Payer,
    ["privacy"] = r.Privacy,
    ["cache"] = new JsonObject { ["status"] = r.Cache.Status, ["reason"] = r.Cache.Reason, ["age_seconds"] = r.Cache.AgeSeconds },
    ["budget"] = r.Budget is not { } b ? null : new JsonObject
    {
        ["name"] = b.Name, ["bucket"] = b.Bucket, ["used"] = b.Used, ["remaining"] = b.Remaining, ["resets"] = b.Resets, ["action"] = b.Action,
    },
};

// EvaluateFrom is an evaluate message (R18) as the client's EvaluateRequest: the items and questions are bobr's JSON.
static EvaluateRequest EvaluateFrom(JsonObject m) => new()
{
    Operation = (string)m["operation"]!,
    Items = m["items"]?.AsArray().Select(i => new EvalItem
    {
        Id = (string)i!["id"]!,
        Text = (string?)i["text"],
        Json = i["json"]?.DeepClone(),
        Parts = i["parts"]?.AsArray().Select(p => new EvalPart { Type = (string)p!["type"]!, Text = (string?)p["text"], ImageUrl = (string?)p["image_url"] }).ToList(),
    }).ToList() ?? [],
    Questions = m["questions"]?.AsArray().Select(q => new EvalQuestion
    {
        Id = (string)q!["id"]!,
        Kind = (string)q["kind"]!,
        Instructions = (string)q["instructions"]!,
        Options = q["options"]?.AsArray().Select(o => (string)o!).ToList(),
        Levels = q["levels"]?.AsArray().Select(l => (string)l!).ToList(),
        Criteria = (string?)q["criteria"],
    }).ToList() ?? [],
    Context = (string?)m["context"],
    AllowAbstain = (bool?)m["allow_abstain"] ?? false,
    Extra = m["extra"] is JsonObject extra ? extra.DeepClone().AsObject() : null,
    Model = (string?)m["model"],
    Tenant = (string?)m["tenant"],
    Entity = (string?)m["entity"],
    Unit = (string?)m["unit"],
    Session = (string?)m["session"],
    Run = (string?)m["run"],
    Variant = (string?)m["variant"],
    TraceParent = (string?)m["traceparent"],
};

// BatchSubmitFrom is a batch_submit message (R19) as the client's BatchSubmit: the rows are bobr's BatchRowIn JSON, sent as given.
static BatchSubmit BatchSubmitFrom(JsonObject m) => new()
{
    Operation = (string)m["operation"]!,
    Within = (string?)m["within"],
    Deadline = (string?)m["deadline"] is { } deadline ? DateTimeOffset.Parse(deadline, CultureInfo.InvariantCulture) : null,
    Lanes = m["lanes"]?.AsArray().Select(l => (string)l!).ToList(),
    Escalate = (string?)m["escalate"],
    MaxCostUsd = (double?)m["max_cost_usd"],
    Confidence = (double?)m["confidence"],
    MaxConcurrency = (int?)m["max_concurrency"],
    Rows = m["rows"]?.AsArray().Select(r => r!.AsObject()).ToList() ?? [],
    PageRows = (int?)m["page_rows"] ?? 10_000,
};

// OcrFrom is an ocr message (R18) as the client's OcrRequest.
static OcrRequest OcrFrom(JsonObject m) => new()
{
    Operation = (string)m["operation"]!,
    Document = m["document"] is JsonObject d
        ? new OcrDocument { Type = (string?)d["type"] ?? "", DocumentUrl = (string?)d["document_url"], ImageUrl = (string?)d["image_url"], DocumentName = (string?)d["document_name"] }
        : throw new ArgumentException("an ocr message needs a document"),
    Pages = m["pages"]?.AsArray().Select(p => (int)p!).ToList(),
    IncludeImageBase64 = (bool?)m["include_image_base64"] ?? false,
    Model = (string?)m["model"],
    Tenant = (string?)m["tenant"],
    Entity = (string?)m["entity"],
    Unit = (string?)m["unit"],
    Session = (string?)m["session"],
    Run = (string?)m["run"],
    Variant = (string?)m["variant"],
    TraceParent = (string?)m["traceparent"],
};

// WireEvaluate is the evaluate answer of R18: each answer with question, kind, abstained and the fields it carries.
static JsonObject WireEvaluate(EvaluateResult r) => new()
{
    ["id"] = r.Id,
    ["verdicts"] = new JsonArray(r.Verdicts.Select(v => (JsonNode)new JsonObject
    {
        ["item"] = v.Item,
        ["answers"] = new JsonArray(v.Answers.Select(a => (JsonNode)WireAnswer(a)).ToArray()),
    }).ToArray()),
    ["usage"] = new JsonObject { ["units"] = r.Usage.Units, ["unit_kind"] = r.Usage.UnitKind, ["units_counted"] = r.Usage.UnitsCounted },
    ["call_id"] = r.CallId,
    ["vendor"] = r.Vendor,
    ["model"] = r.Model,
    ["variant"] = r.Variant,
    ["cost_usd"] = r.CostUsd,
    ["fell_back"] = r.FellBack,
    ["via"] = r.Via,
};

static JsonObject WireAnswer(Answer a)
{
    var o = new JsonObject { ["question"] = a.Question, ["kind"] = a.Kind };
    if (a.Boolean is { } boolean)
    {
        o["boolean"] = boolean;
    }
    if (a.Probability is { } probability)
    {
        o["probability"] = probability;
    }
    if (a.Choice is { } choice)
    {
        o["choice"] = choice;
    }
    if (a.Probabilities is { } probabilities)
    {
        o["probabilities"] = new JsonObject(probabilities.Select(kv => KeyValuePair.Create(kv.Key, (JsonNode?)kv.Value)));
    }
    if (a.Confidence is { } confidence)
    {
        o["confidence"] = confidence;
    }
    if (a.Score is { } score)
    {
        o["score"] = score;
    }
    if (a.Level is { } level)
    {
        o["level"] = level;
    }
    o["abstained"] = a.Abstained;
    if (a.Reason is { } reason)
    {
        o["reason"] = reason;
    }
    return o;
}

// WireOcr is the ocr answer of R18: each page's index and markdown, and the pages processed.
static JsonObject WireOcr(OcrResult r) => new()
{
    ["pages"] = new JsonArray(r.Pages.Select(p => (JsonNode)new JsonObject { ["index"] = p.Index, ["markdown"] = p.Markdown }).ToArray()),
    ["pages_processed"] = r.Usage.PagesProcessed,
    ["call_id"] = r.CallId,
    ["vendor"] = r.Vendor,
    ["model"] = r.Model,
    ["variant"] = r.Variant,
    ["cost_usd"] = r.CostUsd,
    ["fell_back"] = r.FellBack,
    ["via"] = r.Via,
};

// InSpan runs run inside a new activity that is a child of m["active_span"] (R15): the same trace id and flags, its
// trace state and a new span id. It answers run's answer with the child's span id as active_span_id. An activity
// cannot be given its own span id, which is why the driver makes a child and reports its id.
static async Task<JsonObject> InSpan(JsonObject m, Func<Task<JsonObject>> run)
{
    if (m["active_span"] is not JsonObject active)
    {
        return await run();
    }
    var traceparent = (string?)active["traceparent"] ?? "";
    if (!Regex.IsMatch(traceparent, "^00-[0-9a-f]{32}-[0-9a-f]{16}-[0-9a-f]{2}$"))
    {
        throw new ArgumentException("active_span.traceparent is not a valid version-00 traceparent");
    }
    var span = new Activity("bobr.driver");
    span.SetIdFormat(ActivityIdFormat.W3C);
    span.SetParentId(traceparent);
    span.ActivityTraceFlags = (ActivityTraceFlags)Convert.ToByte(traceparent[^2..], 16);
    span.TraceStateString = (string?)active["tracestate"];
    span.Start();
    try
    {
        var answer = await run();
        answer["active_span_id"] = span.SpanId.ToHexString();
        return answer;
    }
    finally
    {
        span.Stop();
    }
}

// Trace runs a trace op's steps inside BobrTracing.Trace: a tool through BobrTracing.Tool, a call through CallAsync.
static async Task<JsonObject> Trace(BobrClient c, JsonObject m)
{
    var steps = new JsonArray();
    using var t = BobrTracing.Trace((string)m["name"]!, session: (string?)m["session"], user: (string?)m["user"], input: Value(m["input"]),
        sensitive: (bool?)m["sensitive"] ?? false);
    try
    {
        foreach (var step in m["steps"]?.AsArray() ?? [])
        {
            var s = step!.AsObject();
            switch ((string?)s["op"])
            {
                case "tool":
                    var result = Value(s["result"]);
                    var got = await BobrTracing.Tool((string)s["name"]!, Value(s["args"]), () => Task.FromResult(result));
                    steps.Add(new JsonObject { ["ok"] = true, ["result"] = JsonSerializer.SerializeToNode(got) });
                    break;
                case "call":
                    steps.Add(Ok(Wire(await c.CallAsync(Request(s)))));
                    break;
                default:
                    throw new InvalidOperationException($"a trace step is a tool or a call, not {s["op"]}");
            }
        }
        if (m["output"] is { } output)
        {
            t.Output(Value(output));
        }
    }
    catch (Exception e)
    {
        t.Fail(e);
        throw;
    }
    return new JsonObject { ["ok"] = true, ["trace_id"] = t.TraceId, ["span_id"] = t.SpanId, ["steps"] = steps };
}

// Value is a protocol value as an app would hold it: a JSON string as a string, anything else as its JSON node. The
// cast keeps the string a string: JsonNode converts from one implicitly.
static object? Value(JsonNode? n) => n?.GetValueKind() == JsonValueKind.String ? (object)n.GetValue<string>() : n?.DeepClone();

// Close waits for the prompt refreshes in flight (P2), so none writes to a case's folder after the case, then disposes.
static async Task Close(BobrClient? c)
{
    if (c is not null)
    {
        await c.Prompts.IdleAsync();
        c.Dispose();
    }
}

static JsonObject Ok(JsonObject o)
{
    o["ok"] = true;
    return o;
}
