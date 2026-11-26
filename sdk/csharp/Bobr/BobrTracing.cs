// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

using System.Collections;
using System.Diagnostics;
using System.Text;
using System.Text.Encodings.Web;
using System.Text.Json;
using System.Text.Json.Nodes;

namespace Bobr;

/// <summary>The kind of work a span records (R21), written lowercase as <c>bobr.span.type</c>.</summary>
public enum SpanType { Span, Generation, Embedding, Agent, Tool, Retriever, Chain, Evaluator, Guardrail, Event }

/// <summary>The endpoint and headers for the app's own OTLP exporter: bobr's /otlp/v1/traces with the client's key.</summary>
public sealed record OtlpConfig(Uri Endpoint, IReadOnlyDictionary<string, string> Headers);

/// <summary>
/// The tracing helpers of R21: Trace, Span, Tool and Retrieval start activities on the source <see cref="SourceName"/>,
/// with the bobr.* and gen_ai.* attributes bobr reads, so the app's OpenTelemetry SDK (with
/// <c>.AddSource(BobrTracing.SourceName)</c> and an OTLP exporter pointed at bobr with <see cref="Otlp"/>) sends a
/// trace bobr stores. With no listener on the source they run the function and record nothing. Tracing never throws
/// into the app: an attribute that cannot be written is left out.
/// </summary>
public static class BobrTracing
{
    /// <summary>The name of the activity source the helpers start their activities on.</summary>
    public const string SourceName = "Bobr";

    internal const int MaxValue = 1_048_576; // bytes: every value is cut at 1 MiB on a UTF-8 boundary

    internal static readonly ActivitySource Source = new(SourceName);

    // The scope of the helpers' activities: the session of the nearest trace that set one, and whether a helper
    // above was sensitive.
    internal static readonly AsyncLocal<Scope?> Current = new();

    internal sealed record Scope(string? Session, bool Sensitive);

    /// <summary>The session of the nearest enclosing trace that set one: a call that sets none sends it.</summary>
    internal static string? CurrentSession => Current.Value?.Session;

    static readonly JsonSerializerOptions Json = new() { Encoder = JavaScriptEncoder.UnsafeRelaxedJsonEscaping };

    /// <summary>
    /// Starts a trace: the root of an agent's work, or a child of the current activity. Dispose it to end it; call
    /// <see cref="BobrTrace.Fail"/> first when the work failed. Calls through a <see cref="BobrClient"/> inside it join
    /// it, and send <paramref name="session"/> when they set none.
    /// </summary>
    public static BobrTrace Trace(string name, SpanType type = SpanType.Agent, string? session = null, string? user = null,
        IReadOnlyList<string>? tags = null, IReadOnlyDictionary<string, string>? metadata = null,
        string? environment = null, string? release = null, object? input = null, bool sensitive = false)
    {
        var t = BobrTrace.Open(name, type, string.IsNullOrEmpty(session) ? null : session, sensitive);
        try
        {
            t.Set("bobr.trace.name", name);
            t.Set("bobr.session", session);
            t.Set("bobr.user", user);
            t.Set("bobr.environment", environment);
            t.Set("bobr.release", release);
            if (tags is not null)
            {
                t.SetRaw("bobr.tags", tags.Where(x => x is not null).Select(Cut).ToArray()); // a null tag is left out
            }
            foreach (var (k, v) in metadata ?? new Dictionary<string, string>())
            {
                t.Set("bobr.metadata." + k, v);
            }
            t.SetText("bobr.input", input);
        }
        catch
        {
            // tracing never throws into the app: the caller still gets the trace, and its Dispose restores the scope
        }
        return t;
    }

    /// <summary>Runs one step of the work in a span, a child of the current activity.</summary>
    public static async Task<T> Span<T>(string name, Func<Task<T>> fn, SpanType type = SpanType.Span, object? input = null, bool sensitive = false)
    {
        ArgumentNullException.ThrowIfNull(fn);
        using var t = BobrTrace.Open(name, type, null, sensitive);
        t.SetText("bobr.input", input);
        return await t.Run(fn, null);
    }

    /// <summary>Runs one tool call in a span that records its arguments and its result.</summary>
    public static async Task<T> Tool<T>(string name, object? args, Func<Task<T>> fn, bool sensitive = false)
    {
        ArgumentNullException.ThrowIfNull(fn);
        using var t = BobrTrace.Open("execute_tool " + name, SpanType.Tool, null, sensitive);
        t.Set("gen_ai.operation.name", "execute_tool");
        t.Set("gen_ai.tool.name", name);
        t.SetText("gen_ai.tool.call.arguments", args);
        return await t.Run(fn, result => t.SetText("gen_ai.tool.call.result", result));
    }

    /// <summary>
    /// Runs one search in a span that records its query and the documents it found: a list whose every item has a
    /// string id and a numeric score is written as <c>[{id, score}]</c>, any other result as the output.
    /// </summary>
    public static async Task<T> Retrieval<T>(string query, Func<Task<T>> fn, string? source = null, bool sensitive = false)
    {
        ArgumentNullException.ThrowIfNull(fn);
        using var t = BobrTrace.Open(string.IsNullOrEmpty(source) ? "retrieval" : "retrieval " + source, SpanType.Retriever, null, sensitive);
        t.Set("gen_ai.operation.name", "retrieval");
        t.Set("gen_ai.data_source.id", source);
        t.SetText("gen_ai.retrieval.query.text", query);
        return await t.Run(fn, result =>
        {
            if (Documents(result) is { } docs)
            {
                t.SetText("gen_ai.retrieval.documents", docs);
            }
            else
            {
                t.SetText("bobr.output", result);
            }
        });
    }

    /// <summary>The endpoint and header for the app's own OTLP exporter. The key goes in the header, never in a span.</summary>
    public static OtlpConfig Otlp(BobrClient client)
    {
        ArgumentNullException.ThrowIfNull(client);
        return client.Otlp();
    }

    // Encode is a value as written: a string as it is, any other value as its compact JSON, cut at 1 MiB. Null when it
    // cannot be encoded, or when it is a lazy sequence.
    internal static string? Encode(object? value)
    {
        try
        {
            return value switch
            {
                null => null,
                string s => Cut(s),
                _ when Lazy(value) => null,
                _ => Cut(JsonSerializer.Serialize(value, value.GetType(), Json)),
            };
        }
        catch
        {
            return null;
        }
    }

    // Documents is the JSON of [{id, score}] when value is a list whose every item has a string id and a numeric score
    // (property names compared without case), else null.
    static string? Documents(object? value)
    {
        try
        {
            if (value is null or string || Lazy(value) || JsonSerializer.SerializeToElement(value, value.GetType(), Json) is not { ValueKind: JsonValueKind.Array } list)
            {
                return null;
            }
            var docs = new JsonArray();
            foreach (var item in list.EnumerateArray())
            {
                if (item.ValueKind != JsonValueKind.Object)
                {
                    return null;
                }
                var props = item.EnumerateObject().ToList();
                var id = props.FirstOrDefault(p => p.Name.Equals("id", StringComparison.OrdinalIgnoreCase)).Value;
                var score = props.FirstOrDefault(p => p.Name.Equals("score", StringComparison.OrdinalIgnoreCase)).Value;
                if (id.ValueKind != JsonValueKind.String || score.ValueKind != JsonValueKind.Number)
                {
                    return null;
                }
                docs.Add(new JsonObject { ["id"] = id.GetString(), ["score"] = score.GetDouble() });
            }
            return docs.ToJsonString(Json);
        }
        catch
        {
            return null;
        }
    }

    // Lazy is true for a sequence that is not held in memory, such as an iterator or a LINQ or EF query: writing it would
    // run it again, and a one-shot iterator would give the app nothing back, so it is left out.
    static bool Lazy(object value) =>
        value is IEnumerable and not (string or ICollection) &&
        !value.GetType().GetInterfaces().Any(i => i.IsGenericType &&
            (i.GetGenericTypeDefinition() == typeof(ICollection<>) || i.GetGenericTypeDefinition() == typeof(IReadOnlyCollection<>)));

    // Cut is s cut to at most 1 MiB of UTF-8, at a character boundary.
    internal static string Cut(string s)
    {
        if (s.Length * 3 <= MaxValue)
        {
            return s; // fits whatever its characters
        }
        var bytes = Encoding.UTF8.GetBytes(s);
        if (bytes.Length <= MaxValue)
        {
            return s;
        }
        var n = MaxValue;
        while (n > 0 && (bytes[n] & 0xC0) == 0x80)
        {
            n--; // bytes[n] continues a character that starts before it
        }
        return Encoding.UTF8.GetString(bytes, 0, n);
    }

    internal static string Lower(SpanType type) => type.ToString().ToLowerInvariant();
}

/// <summary>
/// An open trace or span. Its ids are "" when nothing listens on <see cref="BobrTracing.SourceName"/>. Dispose ends it
/// and restores the scope it replaced.
/// </summary>
public sealed class BobrTrace : IDisposable
{
    readonly Activity? _activity;
    readonly BobrTracing.Scope? _previous;
    readonly bool _sensitive;
    bool _disposed;

    BobrTrace(Activity? activity, BobrTracing.Scope? previous, bool sensitive)
    {
        _activity = activity;
        _previous = previous;
        _sensitive = sensitive;
    }

    /// <summary>The trace id, 32 lowercase hex; "" with no activity.</summary>
    public string TraceId => _activity?.TraceId.ToHexString() ?? "";

    /// <summary>The span id, 16 lowercase hex; "" with no activity.</summary>
    public string SpanId => _activity?.SpanId.ToHexString() ?? "";

    // Open starts an activity as a child of the current one and sets the scope for its body: the session a trace
    // sets, else the scope's; sensitive when it or a helper above is. With no listener there is no activity and no scope.
    internal static BobrTrace Open(string name, SpanType type, string? session, bool sensitive)
    {
        var previous = BobrTracing.Current.Value;
        Activity? activity = null;
        try
        {
            activity = BobrTracing.Source.StartActivity(name, ActivityKind.Internal);
        }
        catch
        {
            // tracing never throws into the app
        }
        if (activity is null)
        {
            return new BobrTrace(null, previous, false);
        }
        var scope = new BobrTracing.Scope(session ?? previous?.Session, sensitive || previous?.Sensitive == true);
        BobrTracing.Current.Value = scope;
        var t = new BobrTrace(activity, previous, scope.Sensitive);
        t.Set("bobr.span.type", BobrTracing.Lower(type));
        if (scope.Sensitive)
        {
            t.SetRaw("bobr.sensitive", true);
        }
        return t;
    }

    /// <summary>Sets the output; left out when the span is sensitive.</summary>
    public void Output(object? value) => SetText("bobr.output", value);

    /// <summary>
    /// Records the error: status ERROR with its message and an exception event with its type, message and stack trace;
    /// on a sensitive span, no message and an event with the type only. Dispose still ends the span.
    /// </summary>
    public void Fail(Exception error)
    {
        if (_activity is null || error is null)
        {
            return;
        }
        try
        {
            var tags = new ActivityTagsCollection { ["exception.type"] = error.GetType().FullName ?? error.GetType().Name };
            if (_sensitive)
            {
                _activity.SetStatus(ActivityStatusCode.Error);
            }
            else
            {
                _activity.SetStatus(ActivityStatusCode.Error, BobrTracing.Cut(error.Message));
                tags["exception.message"] = BobrTracing.Cut(error.Message);
                tags["exception.stacktrace"] = BobrTracing.Cut(error.ToString());
            }
            _activity.AddEvent(new ActivityEvent("exception", tags: tags));
        }
        catch
        {
            // tracing never throws into the app
        }
    }

    /// <summary>Ends the span and restores the scope it replaced.</summary>
    public void Dispose()
    {
        if (_disposed || _activity is null)
        {
            return;
        }
        _disposed = true;
        try
        {
            _activity.Dispose();
        }
        catch
        {
            // tracing never throws into the app
        }
        BobrTracing.Current.Value = _previous;
    }

    // Run runs fn, records its result with onResult (when it is not null and the span is not sensitive) or its error,
    // and gives back the result or throws the error again, unchanged.
    internal async Task<T> Run<T>(Func<Task<T>> fn, Action<object>? onResult)
    {
        T result;
        try
        {
            result = await fn();
        }
        catch (Exception e)
        {
            Fail(e);
            throw;
        }
        if (result is not null && onResult is not null)
        {
            onResult(result);
        }
        return result;
    }

    // Set writes a string attribute; null and "" are left out.
    internal void Set(string key, string? value)
    {
        if (!string.IsNullOrEmpty(value))
        {
            SetRaw(key, BobrTracing.Cut(value));
        }
    }

    // SetText writes a value that is text from the app (an input, an output, arguments, a result): never on a
    // sensitive span.
    internal void SetText(string key, object? value)
    {
        if (!_sensitive && BobrTracing.Encode(value) is { } s)
        {
            SetRaw(key, s);
        }
    }

    internal void SetRaw(string key, object value)
    {
        try
        {
            _activity?.SetTag(key, value);
        }
        catch
        {
            // an attribute that cannot be written is left out
        }
    }
}
