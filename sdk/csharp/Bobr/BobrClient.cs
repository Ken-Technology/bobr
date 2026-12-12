// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

using System.Globalization;
using System.Net;
using System.Runtime.CompilerServices;
using System.Text;
using System.Text.Json;
using System.Text.Json.Nodes;
using System.Text.RegularExpressions;

namespace Bobr;

/// <summary>
/// A thin client for one bobr gateway: call, stream, resolve, report, flush, outcome, score and check budgets. When the
/// gateway is down, a call goes straight to the operation's first vendor with the last resolved config and the app's own
/// key for it, and its ledger row is posted once the gateway answers again. The client never retries.
/// </summary>
public sealed partial class BobrClient : IDisposable
{
    const int QueueMax = 1000;
    const int PostBatch = 100;

    readonly string _url;
    readonly string _key;
    readonly IReadOnlyDictionary<string, string> _vendorKeys;
    readonly TimeSpan _timeout;
    readonly TimeSpan _ttl;
    readonly string? _configPath;
    readonly string? _queuePath; // R12: the queue of R11 next to the config file
    readonly HttpClient _http;
    readonly bool _ownsHttp;

    readonly Lock _lock = new(); // guards _cache, _refreshing, _queue, _queueWrite and _queueWriteWaits
    readonly Dictionary<string, Cached> _cache = [];
    readonly Dictionary<string, Task> _refreshing = []; // R7: the refresh in flight, by cache key
    readonly List<JsonObject> _queue = [];
    readonly SemaphoreSlim _posting = new(1, 1); // one post of the queue at a time
    readonly SemaphoreSlim _writing = new(1, 1); // one write of the config file at a time
    Task _queueWrite = Task.CompletedTask; // the last write of the queue file; each starts after the one before
    bool _queueWriteWaits; // _queueWrite has not started yet, so it will hold every row queued now

    sealed record Cached(Resolved Resolved, DateTimeOffset At);

    /// <param name="options">The connection (R1); null takes every default.</param>
    /// <param name="http">When given, the client uses it as is and never disposes it. Give it
    /// Timeout = InfiniteTimeSpan: the client applies its own timeout. When null, the client makes and owns one,
    /// which never follows a redirect: a redirected call would be sent twice (R13), and a custom key header would go along.
    /// Nor does it add trace headers of its own: the client sends exactly the trace context of R15. A given client whose
    /// handler propagates the current activity (the .NET default) may add its tracestate beside your own traceparent;
    /// set SocketsHttpHandler.ActivityHeadersPropagator to null to prevent that.</param>
    /// <exception cref="ArgumentException">The key is not printable ASCII.</exception>
    public BobrClient(BobrOptions? options = null, HttpClient? http = null)
    {
        options ??= new BobrOptions();
        var url = !string.IsNullOrEmpty(options.Url) ? options.Url : Environment.GetEnvironmentVariable("BOBR_URL");
        _url = (string.IsNullOrEmpty(url) ? "http://127.0.0.1:8080" : url).TrimEnd('/');
        _key = (!string.IsNullOrEmpty(options.Key) ? options.Key : Environment.GetEnvironmentVariable("BOBR_KEY")) ?? "";
        if (!Printable(_key))
        {
            throw new ArgumentException("the key (BobrOptions.Key or BOBR_KEY) must be printable ASCII: it travels as a header", nameof(options));
        }
        _vendorKeys = options.VendorKeys ?? new Dictionary<string, string>();
        _timeout = options.Timeout;
        _ttl = options.ResolveTtl;
        _configPath = string.IsNullOrEmpty(options.ConfigPath) ? null : options.ConfigPath;
        _queuePath = _configPath is null ? null : _configPath + ".queue";
        _ownsHttp = http is null;
        _http = http ?? new HttpClient(new SocketsHttpHandler { AllowAutoRedirect = false, ActivityHeadersPropagator = null }) { Timeout = Timeout.InfiniteTimeSpan };
        LoadConfigFile();
        LoadQueueFile();
        TenantKeys = new TenantKeys(AdminAsync);
        Picks = new Picks(AdminAsync);
        Prompts = new Prompts(this, string.IsNullOrEmpty(options.CacheDir) ? null : options.CacheDir, options.PromptTtl < TimeSpan.Zero ? TimeSpan.FromSeconds(60) : options.PromptTtl);
        Batch = new BatchClient(this);
    }

    /// <summary>Gets, preloads and caches prompts (P1 to P5): in memory, on disk with CacheDir, and while bobr is down.</summary>
    public Prompts Prompts { get; }

    internal string Url => _url; // for Prompts
    internal TimeSpan RequestTimeout => _timeout;

    // Otlp is the endpoint and header for the app's own OTLP exporter (R21): bobr's /otlp/v1/traces with the key.
    internal OtlpConfig Otlp() =>
        new(new Uri(_url + "/otlp/v1/traces"), new Dictionary<string, string> { ["Authorization"] = "Bearer " + _key });

    // WithTraceSession is the request with the session of the nearest enclosing trace (R21) when it sets none.
    static CallRequest WithTraceSession(CallRequest request) =>
        string.IsNullOrEmpty(request.Session) && BobrTracing.CurrentSession is { } session ? request with { Session = session } : request;

    /// <summary>Sets, lists and revokes tenants' own vendor keys: one request to bobr's admin API each, never retried.</summary>
    public TenantKeys TenantKeys { get; }

    /// <summary>Stores, lists and deletes picks: one request to bobr's admin API each, never retried.</summary>
    public Picks Picks { get; }

    /// <summary>Batch jobs (R19): submit, open, plan and get. No fallback: with bobr down, each method throws gateway_unreachable.</summary>
    public BatchClient Batch { get; }

    // SendBatchAsync sends one request to a batch job route (R19): once (R13), never to a vendor, never queued. It
    // answers bobr's JSON object on a 200 or 201, or throws R4's error; bobr down (R5, its final codes included) is
    // gateway_unreachable with status 0.
    internal async Task<JsonElement> SendBatchAsync(HttpMethod method, string pathAndQuery, string? json, CancellationToken cancellationToken)
    {
        var (response, failure) = await SendAsync(ToBobr(method, pathAndQuery, json), cancellationToken);
        if (await DownAsync(response, failure, cancellationToken) is { } down)
        {
            response?.Dispose();
            throw Unreachable(down);
        }
        using (response)
        {
            if (response!.StatusCode is not (HttpStatusCode.OK or HttpStatusCode.Created))
            {
                throw await OpenAi.ErrorFrom(response, cancellationToken);
            }
            return await ReadJsonAsync(response, root => root.ValueKind == JsonValueKind.Object ? root : throw new JsonException("not a JSON object"), cancellationToken);
        }
    }

    /// <summary>Calls the operation through the gateway, or its first vendor directly when the gateway is down.</summary>
    /// <exception cref="BobrException">bobr, the vendor or the client refused or failed the call.</exception>
    public async Task<CallResult> CallAsync(CallRequest request, CancellationToken cancellationToken = default)
    {
        ArgumentNullException.ThrowIfNull(request);
        request = ActiveTrace.Apply(request); // R15: the current activity's trace context
        request = WithTraceSession(request); // R21: the session of the trace the call runs in
        var (response, failure) = await SendAsync(GatewayCall(request, stream: false), cancellationToken);
        if (await DownAsync(response, failure, cancellationToken) is { } down)
        {
            response?.Dispose();
            return await DirectAsync(request, down, cancellationToken);
        }
        CallResult result;
        using (response)
        {
            if (response!.StatusCode != HttpStatusCode.OK)
            {
                throw await OpenAi.ErrorFrom(response, cancellationToken);
            }
            result = await ReadJsonAsync(response, root => OpenAi.ReadResult(root, response.Headers, "gateway"), cancellationToken);
        }
        await AfterSuccessAsync(request, cancellationToken);
        return result;
    }

    /// <summary>
    /// Streams the operation through the gateway: text events as they arrive, then one event with the result.
    /// When the gateway is down, the direct call is not streamed: its whole text is one event.
    /// </summary>
    public async IAsyncEnumerable<StreamEvent> StreamAsync(CallRequest request, [EnumeratorCancellation] CancellationToken cancellationToken = default)
    {
        ArgumentNullException.ThrowIfNull(request);
        request = ActiveTrace.Apply(request); // R15: read when the stream starts, on the consumer's first MoveNextAsync
        request = WithTraceSession(request); // R21
        var (response, direct) = await OpenStreamAsync(request, cancellationToken);
        if (direct is not null)
        {
            if (direct.Text.Length > 0)
            {
                yield return new StreamEvent(direct.Text, null);
            }
            yield return new StreamEvent(null, direct);
            yield break;
        }
        CallResult result;
        using (response)
        {
            var callId = OpenAi.Header(response!.Headers, OpenAi.CallIdHeader);
            var text = new StringBuilder();
            var (finish, usage) = ("", Usage.Zero);
            await using var body = await response.Content.ReadAsStreamAsync(cancellationToken);
            await foreach (var chunk in OpenAi.ReadSse(body, callId, cancellationToken))
            {
                if (OpenAi.Get(chunk, "error") is { ValueKind: JsonValueKind.Object } error)
                {
                    var code = OpenAi.Str(OpenAi.Get(error, "code"));
                    throw new BobrException(code.Length > 0 ? code : "stream_error", OpenAi.Str(OpenAi.Get(error, "message")), 200, callId: callId);
                }
                var choice = OpenAi.First(OpenAi.Get(chunk, "choices"));
                if (OpenAi.Str(OpenAi.Get(OpenAi.Get(choice, "delta"), "content")) is { Length: > 0 } piece)
                {
                    text.Append(piece);
                    yield return new StreamEvent(piece, null);
                }
                if (OpenAi.Str(OpenAi.Get(choice, "finish_reason")) is { Length: > 0 } reason)
                {
                    finish = reason;
                }
                if (OpenAi.Get(chunk, "usage") is { ValueKind: JsonValueKind.Object } u)
                {
                    usage = OpenAi.ReadUsage(u);
                }
            }
            result = OpenAi.FromHeaders(response.Headers, "gateway") with { Text = text.ToString(), FinishReason = finish, Usage = usage, CostUsd = null };
        }
        await AfterSuccessAsync(request, cancellationToken);
        yield return new StreamEvent(null, result);
    }

    // OpenStreamAsync sends the stream request and returns the open event stream, or the direct call's result
    // when the gateway is down. Any other answer is an error (R3).
    async Task<(HttpResponseMessage? Response, CallResult? Direct)> OpenStreamAsync(CallRequest request, CancellationToken cancellationToken)
    {
        var (response, failure) = await SendAsync(GatewayCall(request, stream: true), cancellationToken);
        if (await DownAsync(response, failure, cancellationToken) is { } down)
        {
            response?.Dispose();
            return (null, await DirectAsync(request, down, cancellationToken));
        }
        if (response!.StatusCode == HttpStatusCode.OK &&
            response.Content.Headers.ContentType?.MediaType?.StartsWith("text/event-stream", StringComparison.OrdinalIgnoreCase) == true)
        {
            return (response, null);
        }
        using (response)
        {
            throw await OpenAi.ErrorFrom(response, cancellationToken);
        }
    }

    /// <summary>
    /// Resolves the config a direct call runs with, and keeps it for the fallback (R7): the named variant, else the
    /// operation's stable one, never a unit's draw.
    /// </summary>
    public async Task<Resolved> ResolveAsync(ResolveQuery query, CancellationToken cancellationToken = default)
    {
        ArgumentNullException.ThrowIfNull(query);
        var resolved = await ResolveAndCacheAsync(query, cancellationToken);
        await PostQuietlyAsync(cancellationToken);
        return resolved;
    }

    async Task<Resolved> ResolveAndCacheAsync(ResolveQuery query, CancellationToken cancellationToken)
    {
        var privacy = Tenancy.PrivacyHeader(query.Privacy);
        var path = new StringBuilder("/admin/v1/resolve?operation=").Append(Uri.EscapeDataString(query.Operation)).Append("&type=chat");
        foreach (var (name, value) in new[] { ("model", query.Model), ("tenant", query.Tenant), ("entity", query.Entity), ("pick", query.Pick), ("privacy", privacy) })
        {
            if (!string.IsNullOrEmpty(value))
            {
                path.Append('&').Append(name).Append('=').Append(Uri.EscapeDataString(value));
            }
        }
        path.Append(string.IsNullOrEmpty(query.Variant) ? "&fallback=true" : "&variant=" + Uri.EscapeDataString(query.Variant));
        var (response, failure) = await SendAsync(ToBobr(HttpMethod.Get, path.ToString(), null), cancellationToken);
        if (response is null)
        {
            throw Unreachable(failure);
        }
        Resolved resolved;
        using (response)
        {
            if (response.StatusCode != HttpStatusCode.OK)
            {
                throw await OpenAi.ErrorFrom(response, cancellationToken);
            }
            resolved = await ReadJsonAsync(response, Resolved.Parse, cancellationToken);
        }
        lock (_lock)
        {
            _cache[CacheKey(query.Operation, query.Tenant, query.Entity, query.Variant, query.Pick, privacy)] = new Cached(resolved, DateTimeOffset.UtcNow);
        }
        await SaveConfigFileAsync();
        return resolved;
    }

    /// <summary>
    /// Asks bobr how its budgets would treat one call of the operation now (R17): the buckets the call would add to,
    /// what each has left, and whether bobr would admit it. It is sent once (R13), never falls back (a check needs
    /// bobr) and posts no queued rows.
    /// </summary>
    /// <exception cref="BobrException">bobr refused the check, or did not answer (R4).</exception>
    public async Task<BudgetCheck> CheckBudgetsAsync(BudgetCheckQuery query, CancellationToken cancellationToken = default)
    {
        ArgumentNullException.ThrowIfNull(query);
        var path = new StringBuilder("/admin/v1/budget-check?operation=").Append(Uri.EscapeDataString(query.Operation));
        foreach (var (name, value) in new[] { ("tenant", query.Tenant), ("entity", query.Entity) })
        {
            if (!string.IsNullOrEmpty(value))
            {
                path.Append('&').Append(name).Append('=').Append(Uri.EscapeDataString(value));
            }
        }
        var (response, failure) = await SendAsync(ToBobr(HttpMethod.Get, path.ToString(), null), cancellationToken);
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
            return await ReadJsonAsync(response, BudgetCheck.Parse, cancellationToken);
        }
    }

    /// <summary>
    /// Posts ledger rows made elsewhere (R11). A row with no id gets a new UUIDv7, and its id as call_id and
    /// external_id when it has none, so sending a row twice stores it once. The rows are changed in place.
    /// </summary>
    public async Task<ReportResult> ReportAsync(IReadOnlyList<JsonObject> rows, CancellationToken cancellationToken = default)
    {
        ArgumentNullException.ThrowIfNull(rows);
        foreach (var row in rows)
        {
            if (StringOf(row["id"]) == "")
            {
                row["id"] = Guid.CreateVersion7().ToString();
            }
            foreach (var name in new[] { "call_id", "external_id" })
            {
                if (StringOf(row[name]) == "")
                {
                    row[name] = StringOf(row["id"]);
                }
            }
        }
        var (response, failure) = await SendAsync(ToBobr(HttpMethod.Post, "/v1/ledger/calls", CallsBody(rows)), cancellationToken);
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
            return await ReadJsonAsync(response, root => new ReportResult(
                (int)OpenAi.Num(OpenAi.Get(root, "inserted")), (int)OpenAi.Num(OpenAi.Get(root, "skipped"))), cancellationToken);
        }
    }

    /// <summary>
    /// Waits for every config refresh in flight, then posts the queued rows of direct calls, and returns how many
    /// are still queued. When it returns, the queue file holds what is left.
    /// </summary>
    public async Task<int> FlushAsync(CancellationToken cancellationToken = default)
    {
        Task[] refreshing;
        lock (_lock)
        {
            refreshing = [.. _refreshing.Values];
        }
        await Task.WhenAll(refreshing).WaitAsync(cancellationToken); // a refresh never fails
        await Prompts.IdleAsync().WaitAsync(cancellationToken); // P2: and every prompt refresh in flight
        await _posting.WaitAsync(cancellationToken);
        try
        {
            await PostQueueAsync(cancellationToken);
        }
        finally
        {
            _posting.Release();
        }
        Task write;
        lock (_lock)
        {
            write = _queueWrite;
        }
        await write.WaitAsync(cancellationToken);
        lock (_lock)
        {
            return _queue.Count;
        }
    }

    public void Dispose()
    {
        if (_ownsHttp)
        {
            _http.Dispose();
        }
    }

    // SendAsync sends one request, once (R13), and disposes it. The timeout bounds the wait for the response
    // headers only (R6). It returns the response, or null and why when there was no HTTP answer.
    internal async Task<(HttpResponseMessage? Response, string Failure)> SendAsync(HttpRequestMessage request, CancellationToken cancellationToken)
    {
        using (request)
        {
            // A fresh connection per request: HttpClient resends a request whose reused connection closed
            // before an answer, and a call sent twice would be billed twice.
            request.Headers.ConnectionClose = true;
            using var timer = CancellationTokenSource.CreateLinkedTokenSource(cancellationToken);
            timer.CancelAfter(_timeout);
            try
            {
                var response = await _http.SendAsync(request, HttpCompletionOption.ResponseHeadersRead, timer.Token);
                timer.CancelAfter(Timeout.InfiniteTimeSpan);
                return (response, "");
            }
            catch (OperationCanceledException) when (!cancellationToken.IsCancellationRequested)
            {
                throw new BobrException("timeout", $"no answer from {request.RequestUri?.GetLeftPart(UriPartial.Authority)} within {_timeout.TotalSeconds:0.###} s", 0);
            }
            catch (HttpRequestException e)
            {
                return (null, e.Message);
            }
        }
    }

    // Down is R5: why the gateway counts as down, or null when it answered. It is down when there was no HTTP
    // answer, or a 502, 503 or 504 without X-Bobr-Call-Id: a proxy answered, or bobr could not check the key.
    internal static string? Down(HttpResponseMessage? response, string failure) => response switch
    {
        null => failure,
        { StatusCode: HttpStatusCode.BadGateway or HttpStatusCode.ServiceUnavailable or HttpStatusCode.GatewayTimeout } r
            when OpenAi.Header(r.Headers, OpenAi.CallIdHeader) == "" => $"it answered {(int)r.StatusCode} without {OpenAi.CallIdHeader}",
        _ => null,
    };

    // DownAsync is Down with bobr's final codes: the body of a 502, 503 or 504 without X-Bobr-Call-Id is read first, and
    // one with a final code is bobr's own error, thrown as R4 reads it, never a fallback. bobr's tenant_key_rejected
    // should carry X-Bobr-Call-Id, but if it does not, a fallback would send the tenant's prompt on the app's vendor key.
    static async Task<string?> DownAsync(HttpResponseMessage? response, string failure, CancellationToken cancellationToken)
    {
        var down = Down(response, failure);
        if (down is null || response is null)
        {
            return down;
        }
        var error = await OpenAi.ErrorFrom(response, cancellationToken);
        if (Tenancy.FinalCodes.Contains(error.Code))
        {
            response.Dispose();
            throw error;
        }
        return down;
    }

    BobrException Unreachable(string failure) => new("gateway_unreachable", $"no answer from bobr at {_url}: {failure}", 0);

    // AdminAsync sends one request to bobr's admin API for the tenancy helpers: once (R13), never to a vendor, never
    // queued, cached or logged. A write (audit set) without a reason is refused before anything is sent. It answers
    // bobr's JSON object, or throws R4's error; no answer is gateway_unreachable.
    internal async Task<JsonElement> AdminAsync(HttpMethod method, string pathAndQuery, JsonNode? body, Audit? audit, CancellationToken cancellationToken)
    {
        if (audit is not null && string.IsNullOrWhiteSpace(audit.Reason))
        {
            throw new BobrException("invalid", "a reason is required", 0);
        }
        var headers = new[] { ("X-Bobr-Reason", audit?.Reason), ("X-Bobr-On-Behalf-Of", audit?.OnBehalfOf) };
        foreach (var (name, value) in headers)
        {
            if (!string.IsNullOrEmpty(value) && !Printable(value))
            {
                throw new BobrException("invalid", $"{name} must be printable ASCII: it travels as a header", 0);
            }
        }
        if (audit is { DryRun: true })
        {
            pathAndQuery += (pathAndQuery.Contains('?') ? "&" : "?") + "dry_run=true";
        }
        var message = ToBobr(method, pathAndQuery, body?.ToJsonString());
        foreach (var (name, value) in headers)
        {
            if (!string.IsNullOrEmpty(value))
            {
                message.Headers.TryAddWithoutValidation(name, value);
            }
        }
        var (response, failure) = await SendAsync(message, cancellationToken);
        if (response is null)
        {
            throw Unreachable(failure);
        }
        using (response)
        {
            if ((int)response.StatusCode is < 200 or > 299)
            {
                throw await OpenAi.ErrorFrom(response, cancellationToken);
            }
            return await ReadJsonAsync(response, root => root.ValueKind == JsonValueKind.Object ? root : throw new JsonException("not a JSON object"), cancellationToken);
        }
    }

    // GatewayCall is R2's request, or R3's when stream is set.
    HttpRequestMessage GatewayCall(CallRequest request, bool stream)
    {
        var privacy = Tenancy.PrivacyHeader(request.Privacy); // a bad region throws before anything is sent
        var body = OpenAi.ChatBody(request, null, request.Model, "max_tokens");
        if (request.Variables is not null)
        {
            body["bobr_variables"] = PromptTemplate.VariablesJson(request.Variables); // P7: for the gateway only, never a vendor
        }
        if (stream)
        {
            body["stream"] = true;
            body["stream_options"] = new JsonObject { ["include_usage"] = true };
        }
        var message = ToBobr(HttpMethod.Post, "/v1/chat/completions", body.ToJsonString());
        if (stream)
        {
            message.Headers.Accept.Clear();
            message.Headers.Accept.ParseAdd("text/event-stream");
        }
        var headers = new[]
        {
            ("X-Bobr-Operation", request.Operation), ("X-Bobr-Tenant", request.Tenant), ("X-Bobr-Entity", request.Entity),
            ("X-Bobr-Unit", request.Unit), ("X-Bobr-Session", request.Session), ("X-Bobr-Run", request.Run),
            ("traceparent", request.TraceParent), ("X-Bobr-Variant", request.Variant),
            ("X-Bobr-Cache-Control", OpenAi.CacheControl(request.Cache)), // "" when nothing is set: not sent
            ("tracestate", string.IsNullOrEmpty(request.TraceParent) ? null : request.TraceState), // never without a traceparent (R15)
            ("X-Bobr-Pick", request.Pick), ("X-Bobr-Privacy", privacy),
            ("X-Bobr-Prompt", request.Prompt is { IsFallback: false } p ? string.Create(CultureInfo.InvariantCulture, $"{p.Name}@{p.Version}") : null), // P7
        };
        return WithHeaders(message, headers, nameof(request));
    }

    // WithHeaders adds each header that is set to the message. A value that is not printable ASCII disposes the
    // message and throws, before anything is sent.
    static HttpRequestMessage WithHeaders(HttpRequestMessage message, IEnumerable<(string Name, string? Value)> headers, string paramName)
    {
        foreach (var (name, value) in headers)
        {
            if (string.IsNullOrEmpty(value))
            {
                continue;
            }
            if (!Printable(value))
            {
                message.Dispose();
                throw new ArgumentException($"{name} must be printable ASCII: it travels as a header", paramName);
            }
            message.Headers.TryAddWithoutValidation(name, value);
        }
        return message;
    }

    // Printable is the check of every value that travels as a header: HttpClient refuses other characters only
    // when it sends, which would read as "gateway down".
    static bool Printable(string value) => value.All(c => c >= ' ' && c < '\x7f');

    internal HttpRequestMessage ToBobr(HttpMethod method, string pathAndQuery, string? json)
    {
        var message = new HttpRequestMessage(method, _url + pathAndQuery);
        message.Headers.TryAddWithoutValidation("Authorization", "Bearer " + _key);
        message.Headers.Accept.ParseAdd("application/json");
        if (json is not null)
        {
            message.Content = OpenAi.JsonContent(json);
        }
        return message;
    }

    // ReadJsonAsync reads a success's JSON body; one that is not the JSON expected is a bad_response. The element read
    // owns its memory (the deserializer pools nothing), so it outlives the response without a Clone.
    static async Task<T> ReadJsonAsync<T>(HttpResponseMessage response, Func<JsonElement, T> read, CancellationToken cancellationToken)
    {
        try
        {
            return read(JsonSerializer.Deserialize<JsonElement>(await response.Content.ReadAsStringAsync(cancellationToken)));
        }
        catch (Exception e) when (e is JsonException or InvalidOperationException or IOException or HttpRequestException)
        {
            throw new BobrException("bad_response", "bobr's answer could not be read: " + e.Message, (int)response.StatusCode,
                callId: OpenAi.Header(response.Headers, OpenAi.CallIdHeader));
        }
    }

    // AfterSuccessAsync runs after a call or stream through the gateway: it starts the refresh of the call's config
    // (R7) without waiting for it, then posts the queue (R11). Neither ever fails the call.
    async Task AfterSuccessAsync(CallRequest request, CancellationToken cancellationToken)
    {
        StartRefresh(request);
        await PostQuietlyAsync(cancellationToken);
    }

    // StartRefresh starts R7's refresh when the call's config is missing or stale and none for its key is in flight:
    // a resolve with the call's model, in the background. It never takes the call's token: the caller may cancel
    // once the call returned. The client's timeout bounds it whole, the read of the answer's body included, so
    // FlushAsync, which waits for it, never waits on a resolve that stalled. A failure keeps the old config.
    void StartRefresh(CallRequest request)
    {
        var key = CacheKey(request.Operation, request.Tenant, request.Entity, request.Variant, request.Pick, Tenancy.PrivacyHeader(request.Privacy));
        var query = new ResolveQuery
        {
            Operation = request.Operation, Model = request.Model, Tenant = request.Tenant, Entity = request.Entity, Variant = request.Variant,
            Pick = request.Pick, Privacy = request.Privacy,
        };
        lock (_lock)
        {
            if (_refreshing.ContainsKey(key) || (_cache.TryGetValue(key, out var c) && DateTimeOffset.UtcNow - c.At <= _ttl))
            {
                return;
            }
            // On the thread pool, so the refresh removes itself only after it was added here.
            _refreshing[key] = Task.Run(async () =>
            {
                try
                {
                    using var timeout = new CancellationTokenSource(_timeout);
                    await ResolveAndCacheAsync(query, timeout.Token);
                }
                catch (Exception)
                {
                    // The old config, if any, stays.
                }
                finally
                {
                    lock (_lock)
                    {
                        _refreshing.Remove(key);
                    }
                }
            });
        }
    }

    // CacheKey is R7's key: the whole operation, tenant, entity and variant, joined by a character none of them holds,
    // then the pick and the privacy requirement's header form only when either is set, so a config file of four-value
    // keys keeps working.
    static string CacheKey(string operation, string? tenant, string? entity, string? variant, string? pick, string? privacy) =>
        string.IsNullOrEmpty(pick) && string.IsNullOrEmpty(privacy)
            ? $"{operation}\0{tenant}\0{entity}\0{variant}"
            : $"{operation}\0{tenant}\0{entity}\0{variant}\0{pick}\0{privacy}";

    Resolved? CachedConfig(string operation, string? tenant, string? entity, string? variant, string? pick, string? privacy)
    {
        lock (_lock)
        {
            return _cache.GetValueOrDefault(CacheKey(operation, tenant, entity, variant, pick, privacy))?.Resolved;
        }
    }

    // EnqueueAsync queues a direct call's row (R11), and returns the write of the queue file that holds it (R12).
    Task EnqueueAsync(JsonObject row)
    {
        lock (_lock)
        {
            _queue.Add(row);
            if (_queue.Count > QueueMax)
            {
                _queue.RemoveRange(0, _queue.Count - QueueMax); // the oldest go first
            }
        }
        return SaveQueueFileAsync();
    }

    // PostQuietlyAsync posts the queue after a success from bobr, unless it is empty or a post is in flight
    // (that one sees the new rows). A failure keeps the rows and never reaches the caller.
    async Task PostQuietlyAsync(CancellationToken cancellationToken)
    {
        lock (_lock)
        {
            if (_queue.Count == 0)
            {
                return;
            }
        }
        if (!_posting.Wait(0))
        {
            return;
        }
        try
        {
            await PostQueueAsync(cancellationToken);
        }
        catch (Exception)
        {
            // The rows stay queued for the next success or flush.
        }
        finally
        {
            _posting.Release();
        }
    }

    // PostQueueAsync posts the queue, up to 100 rows per request, oldest first, until it is empty or a post
    // fails (R11). A 200 removes the request's rows. A 400 removes the one row its message "calls[N]: ..."
    // names, else every row of the request: sending them again cannot succeed. Any other answer, or none,
    // keeps the rows. The caller holds _posting.
    async Task PostQueueAsync(CancellationToken cancellationToken)
    {
        while (true)
        {
            JsonObject[] batch;
            lock (_lock)
            {
                if (_queue.Count == 0)
                {
                    return;
                }
                batch = _queue.Take(PostBatch).ToArray();
            }
            HttpResponseMessage? response;
            try
            {
                (response, _) = await SendAsync(ToBobr(HttpMethod.Post, "/v1/ledger/calls", CallsBody(batch)), cancellationToken);
            }
            catch (BobrException)
            {
                return; // a timeout
            }
            IReadOnlyCollection<JsonObject> done;
            using (response)
            {
                switch (response?.StatusCode)
                {
                    case HttpStatusCode.OK:
                        done = batch;
                        break;
                    case HttpStatusCode.BadRequest:
                        done = BadRow(await BodyOfAsync(response, cancellationToken), batch.Length) is { } n ? [batch[n]] : batch;
                        break;
                    default:
                        return; // a 5xx, a 429, any other answer or none: the rows stay queued
                }
            }
            lock (_lock)
            {
                var sent = new HashSet<object>(done, ReferenceEqualityComparer.Instance);
                _queue.RemoveAll(sent.Contains); // by reference: a full queue may have dropped some meanwhile
            }
            _ = SaveQueueFileAsync(); // not awaited: a row posted twice is stored once
        }
    }

    // BadRow is the row of a batch of count rows that a 400 answer's message "calls[N]: ..." names, or null.
    static int? BadRow(string body, int count)
    {
        var m = BadRowPattern().Match(OpenAi.ErrorMessage(body));
        return m.Success && int.TryParse(m.Groups[1].Value, NumberStyles.None, CultureInfo.InvariantCulture, out var n) && n < count ? n : null;
    }

    [GeneratedRegex(@"^calls\[([0-9]+)\]:")]
    private static partial Regex BadRowPattern();

    // BodyOfAsync is an answer's body as text, or "" when it cannot be read.
    static async Task<string> BodyOfAsync(HttpResponseMessage response, CancellationToken cancellationToken)
    {
        try
        {
            return await response.Content.ReadAsStringAsync(cancellationToken);
        }
        catch (Exception e) when (e is IOException or HttpRequestException or InvalidOperationException)
        {
            return "";
        }
    }

    static string CallsBody(IEnumerable<JsonObject> rows) => "{\"calls\":[" + string.Join(",", rows.Select(r => r.ToJsonString())) + "]}";

    static string StringOf(JsonNode? node) => node is JsonValue v && v.TryGetValue<string>(out var s) ? s : "";

    // OthersMayUse is every group and other permission bit of a file mode.
    internal const UnixFileMode OthersMayUse = UnixFileMode.GroupRead | UnixFileMode.GroupWrite | UnixFileMode.GroupExecute |
        UnixFileMode.OtherRead | UnixFileMode.OtherWrite | UnixFileMode.OtherExecute;

    // LoadConfigFile reads the config cache from the config file (R12). A missing, unreadable or invalid file is ignored.
    // On Unix so is a file with any group or other permission: the SDK writes it 0600, and a file another local user
    // could write may hold a base_url planted to receive the app's vendor key.
    void LoadConfigFile()
    {
        if (_configPath is null)
        {
            return;
        }
        try
        {
            if (!OperatingSystem.IsWindows() && (File.GetUnixFileMode(_configPath) & OthersMayUse) != 0)
            {
                return;
            }
            using var file = JsonDocument.Parse(File.ReadAllBytes(_configPath));
            var loaded = new Dictionary<string, Cached>();
            foreach (var entry in file.RootElement.EnumerateObject())
            {
                // A key of another form (the three values of an older SDK) never matches a lookup: drop it, or it is saved forever.
                if (entry.Name.Count(c => c == '\0') is not (3 or 5))
                {
                    continue;
                }
                var at = DateTimeOffset.FromUnixTimeMilliseconds(entry.Value.GetProperty("at").GetInt64());
                loaded[entry.Name] = new Cached(Resolved.Parse(entry.Value.GetProperty("resolved")), at);
            }
            foreach (var (key, cached) in loaded)
            {
                _cache[key] = cached;
            }
        }
        catch (Exception)
        {
            // Start with an empty cache.
        }
    }

    // SaveConfigFileAsync writes the config cache to the config file (R12): each key with bobr's Resolved JSON and
    // when it was resolved, through a temporary file in the same folder renamed over it, mode 0600. A failed
    // write is ignored. The file holds no key: a resolved config carries none.
    async Task SaveConfigFileAsync()
    {
        if (_configPath is null)
        {
            return;
        }
        await _writing.WaitAsync();
        try
        {
            var file = new JsonObject();
            lock (_lock)
            {
                foreach (var (key, cached) in _cache)
                {
                    file[key] = new JsonObject { ["resolved"] = JsonObject.Create(cached.Resolved.Raw), ["at"] = cached.At.ToUnixTimeMilliseconds() };
                }
            }
            await ReplaceFileAsync(_configPath, file.ToJsonString());
        }
        finally
        {
            _writing.Release();
        }
    }

    // LoadQueueFile reads the queue from the queue file (R12): at most 1000 rows, the newest kept. A missing,
    // unreadable or invalid file is ignored, and on Unix so is one with any group or other permission, as for the
    // config file: another local user could plant rows there that the client would post under its key.
    void LoadQueueFile()
    {
        if (_queuePath is null)
        {
            return;
        }
        try
        {
            if (!OperatingSystem.IsWindows() && (File.GetUnixFileMode(_queuePath) & OthersMayUse) != 0)
            {
                return;
            }
            var rows = JsonSerializer.Deserialize<JsonNode?[]>(File.ReadAllBytes(_queuePath)) ?? [];
            _queue.AddRange(rows.OfType<JsonObject>().TakeLast(QueueMax));
        }
        catch (Exception)
        {
            // Start with an empty queue.
        }
    }

    // SaveQueueFileAsync writes the queue to the queue file (R12) as a JSON array of the rows, as the queue is when the
    // write starts. Each write starts after the one before, on the thread pool; a failed one is ignored. A write that
    // has not started yet already holds every row queued now, so it is returned instead of a new one. The rows hold no key.
    Task SaveQueueFileAsync()
    {
        if (_queuePath is not { } path)
        {
            return Task.CompletedTask;
        }
        lock (_lock)
        {
            if (!_queueWriteWaits)
            {
                _queueWriteWaits = true;
                _queueWrite = _queueWrite.ContinueWith(_ =>
                {
                    string rows;
                    lock (_lock)
                    {
                        _queueWriteWaits = false;
                        rows = "[" + string.Join(",", _queue.Select(r => r.ToJsonString())) + "]";
                    }
                    return ReplaceFileAsync(path, rows);
                }, CancellationToken.None, TaskContinuationOptions.None, TaskScheduler.Default).Unwrap();
            }
            return _queueWrite;
        }
    }

    // ReplaceFileAsync writes text to path through a temporary file in the same folder renamed over it, mode 0600 (R12).
    // A failed write is ignored.
    internal static async Task ReplaceFileAsync(string path, string text)
    {
        var tmp = $"{path}.{Guid.NewGuid():N}.tmp";
        try
        {
            var options = new FileStreamOptions { Mode = FileMode.CreateNew, Access = FileAccess.Write };
            if (!OperatingSystem.IsWindows())
            {
                options.UnixCreateMode = UnixFileMode.UserRead | UnixFileMode.UserWrite;
            }
            await using (var stream = new FileStream(tmp, options))
            {
                await stream.WriteAsync(Encoding.UTF8.GetBytes(text));
            }
            File.Move(tmp, path, overwrite: true);
        }
        catch (Exception)
        {
            try
            {
                File.Delete(tmp);
            }
            catch (Exception)
            {
                // Nothing more to do.
            }
        }
    }
}
