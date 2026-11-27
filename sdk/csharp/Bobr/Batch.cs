// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Batch jobs (R19 of sdk/testcases/README.md): the client side of bobr's job routes. A job has no fallback: it needs
// bobr to track its vendor batches, so when bobr is down every method throws gateway_unreachable with status 0,
// nothing is sent to a vendor and no ledger row is queued. Inputs go on the wire in snake_case; a job and a row result
// keep bobr's JSON as Raw, and a state or lane the SDK does not know stays a plain string (R14).
using System.Diagnostics;
using System.Globalization;
using System.Runtime.CompilerServices;
using System.Text;
using System.Text.Json;
using System.Text.Json.Nodes;

namespace Bobr;

/// <summary>A job to submit with its rows, or to plan: the job spec, the rows and how many rows go in one add request.</summary>
public sealed record BatchSubmit
{
    public required string Operation { get; init; }

    /// <summary>How long the job may take from its start, as a Go duration such as "4h". Not with Deadline.</summary>
    public string? Within { get; init; }

    /// <summary>When every row must be answered. Not with Within.</summary>
    public DateTimeOffset? Deadline { get; init; }

    /// <summary>The lanes rows may run on (sync, flex, batch); null means all.</summary>
    public IReadOnlyList<string>? Lanes { get; init; }

    /// <summary>"never" (null means never) or "auto", which needs MaxCostUsd.</summary>
    public string? Escalate { get; init; }

    public double? MaxCostUsd { get; init; }
    public double? Confidence { get; init; }
    public int? MaxConcurrency { get; init; }

    /// <summary>The rows as bobr's BatchRowIn takes them (custom_id, and request or embed), sent as given.</summary>
    public IReadOnlyList<JsonObject> Rows { get; init; } = [];

    /// <summary>Rows per add request: at most 10,000, the default. Each request also stays under 32 MiB of JSON.</summary>
    public int PageRows { get; init; } = 10_000;
}

/// <summary>An open job: it takes rows with AddAsync after its start, until CloseAsync.</summary>
public sealed record BatchOpen
{
    public required string Operation { get; init; }
    public string? Within { get; init; }
    public DateTimeOffset? Deadline { get; init; }
    public IReadOnlyList<string>? Lanes { get; init; }
    public string? Escalate { get; init; }
    public double? MaxCostUsd { get; init; }
    public double? Confidence { get; init; }
    public int? MaxConcurrency { get; init; }

    /// <summary>The rows a chunk waits for; null or 0 means bobr's default.</summary>
    public int? MinChunkRows { get; init; }

    /// <summary>The longest the oldest queued row waits, in seconds; null or 0 means bobr's default.</summary>
    public int? MaxWaitS { get; init; }
}

/// <summary>What bobr did with added rows: Skipped counts rows whose custom_id was already in the job or repeated in the request.</summary>
public sealed record BatchAddResult(int Added, int Skipped);

/// <summary>A job as bobr answered it: its id and state (a plain string, R14), and the whole JSON as Raw.</summary>
public sealed record BatchJob(string Id, string State, JsonElement Raw)
{
    internal static BatchJob Parse(JsonElement root) =>
        new(OpenAi.Str(OpenAi.Get(root, "id")), OpenAi.Str(OpenAi.Get(root, "state")), root.Clone());
}

/// <summary>
/// One row's result: its custom_id, state and lane (plain strings, R14), its cost (null when bobr sent none), and the
/// whole JSON as Raw (response or embedding, error, attempts).
/// </summary>
public sealed record BatchRowResult(string CustomId, string State, string Lane, double? CostUsd, JsonElement Raw)
{
    internal static BatchRowResult Parse(JsonElement root)
    {
        var cost = OpenAi.Get(root, "cost_usd");
        return new(OpenAi.Str(OpenAi.Get(root, "custom_id")), OpenAi.Str(OpenAi.Get(root, "state")), OpenAi.Str(OpenAi.Get(root, "lane")),
            cost.ValueKind == JsonValueKind.Number ? cost.GetDouble() : null, root.Clone());
    }
}

/// <summary>
/// Batch jobs (R19): submit, open, plan and get. Each request goes to bobr once (R13). There is no fallback: when bobr
/// is down every method throws gateway_unreachable with status 0, and nothing goes to a vendor.
/// </summary>
public sealed class BatchClient
{
    readonly BobrClient _client;

    internal BatchClient(BobrClient client) => _client = client;

    /// <summary>
    /// Creates the job with no rows, adds the rows in pages (PageRows, and 32 MiB of JSON each), in order, and starts
    /// it. When an add or the start fails, or the caller cancels, it cancels the job once with the reason "submit
    /// failed", ignores how that ends, and throws the first error.
    /// </summary>
    /// <exception cref="BobrException">bobr refused a step, or is down (gateway_unreachable).</exception>
    public async Task<BatchJobHandle> SubmitAsync(BatchSubmit submit, CancellationToken cancellationToken = default)
    {
        ArgumentNullException.ThrowIfNull(submit);
        var rows = Checked(submit.Rows);
        var spec = Spec(submit.Operation, submit.Within, submit.Deadline, submit.Lanes, submit.Escalate, submit.MaxCostUsd, submit.Confidence, submit.MaxConcurrency);
        var id = await CreateAsync(spec, cancellationToken);
        BatchAddResult sum;
        BatchJob job;
        try
        {
            sum = await AddPagesAsync(_client, id, rows, submit.PageRows, cancellationToken);
            job = BatchJob.Parse(await _client.SendBatchAsync(HttpMethod.Post, JobPath(id, "start"), null, cancellationToken));
        }
        catch (Exception)
        {
            await CancelQuietlyAsync(id, "submit failed");
            throw;
        }
        return new BatchJobHandle(_client, id, job, sum.Added, sum.Skipped);
    }

    /// <summary>
    /// Creates an open job and starts it: rows go in with AddAsync until CloseAsync. When the start fails, or the caller
    /// cancels it, it cancels the job once with the reason "open failed", ignores how that ends, and throws the start's
    /// error.
    /// </summary>
    /// <exception cref="BobrException">bobr refused a step, or is down (gateway_unreachable).</exception>
    public async Task<BatchJobHandle> OpenAsync(BatchOpen open, CancellationToken cancellationToken = default)
    {
        ArgumentNullException.ThrowIfNull(open);
        var spec = Spec(open.Operation, open.Within, open.Deadline, open.Lanes, open.Escalate, open.MaxCostUsd, open.Confidence, open.MaxConcurrency);
        spec["open"] = true;
        if (open.MinChunkRows is { } minChunkRows)
        {
            spec["min_chunk_rows"] = minChunkRows;
        }
        if (open.MaxWaitS is { } maxWaitS)
        {
            spec["max_wait_s"] = maxWaitS;
        }
        var id = await CreateAsync(spec, cancellationToken);
        BatchJob job;
        try
        {
            job = BatchJob.Parse(await _client.SendBatchAsync(HttpMethod.Post, JobPath(id, "start"), null, cancellationToken));
        }
        catch (Exception)
        {
            await CancelQuietlyAsync(id, "open failed");
            throw;
        }
        return new BatchJobHandle(_client, id, job);
    }

    /// <summary>Asks bobr which lane and vendor would run each row, at what estimated cost, and returns its answer as it came. It stores nothing.</summary>
    /// <exception cref="BobrException">bobr refused the plan, or is down (gateway_unreachable).</exception>
    public Task<JsonElement> PlanAsync(BatchSubmit plan, CancellationToken cancellationToken = default)
    {
        ArgumentNullException.ThrowIfNull(plan);
        var spec = Spec(plan.Operation, plan.Within, plan.Deadline, plan.Lanes, plan.Escalate, plan.MaxCostUsd, plan.Confidence, plan.MaxConcurrency);
        var body = "{\"spec\":" + spec.ToJsonString() + ",\"rows\":[" + string.Join(",", Checked(plan.Rows).Select(r => r.ToJsonString())) + "]}";
        return _client.SendBatchAsync(HttpMethod.Post, "/v1/batch/plan", body, cancellationToken);
    }

    /// <summary>Reads a job.</summary>
    /// <exception cref="BobrException">bobr refused the read (not_found for a job this key cannot see), or is down.</exception>
    public async Task<BatchJobHandle> GetAsync(string id, CancellationToken cancellationToken = default)
    {
        ArgumentException.ThrowIfNullOrEmpty(id);
        var job = BatchJob.Parse(await _client.SendBatchAsync(HttpMethod.Get, JobPath(id, ""), null, cancellationToken));
        return new BatchJobHandle(_client, id, job);
    }

    // CreateAsync creates a draft job with no rows and returns its id. An answer without one is a bad_response: no
    // later request could name the job.
    async Task<string> CreateAsync(JsonObject spec, CancellationToken cancellationToken)
    {
        var body = new JsonObject { ["spec"] = spec }.ToJsonString();
        var draft = BatchJob.Parse(await _client.SendBatchAsync(HttpMethod.Post, "/v1/batch/jobs", body, cancellationToken));
        return draft.Id.Length > 0 ? draft.Id : throw new BobrException("bad_response", "bobr's answer to the job create has no id", 200);
    }

    // CancelQuietlyAsync cancels a job that failed to submit or open, once, and ignores how that ends. It never takes the
    // caller's token, which may be why the submit failed: the client's timeout bounds it whole, the body included.
    async Task CancelQuietlyAsync(string id, string reason)
    {
        try
        {
            using var timeout = new CancellationTokenSource(_client.RequestTimeout);
            await _client.SendBatchAsync(HttpMethod.Post, JobPath(id, "cancel"), new JsonObject { ["reason"] = reason }.ToJsonString(), timeout.Token);
        }
        catch (Exception)
        {
            // The first error is the one thrown.
        }
    }

    // Spec is the job spec on the wire: each field that is set, in snake_case.
    static JsonObject Spec(string operation, string? within, DateTimeOffset? deadline, IReadOnlyList<string>? lanes, string? escalate,
        double? maxCostUsd, double? confidence, int? maxConcurrency)
    {
        ArgumentException.ThrowIfNullOrEmpty(operation);
        var spec = new JsonObject { ["operation"] = operation };
        if (within is not null)
        {
            spec["within"] = within;
        }
        if (deadline is { } d)
        {
            spec["deadline"] = d.UtcDateTime.ToString("yyyy-MM-dd'T'HH:mm:ss.FFFFFFF'Z'", CultureInfo.InvariantCulture); // RFC 3339
        }
        if (lanes is not null)
        {
            spec["lanes"] = new JsonArray([.. lanes.Select(l => (JsonNode?)l)]);
        }
        if (escalate is not null)
        {
            spec["escalate"] = escalate;
        }
        if (maxCostUsd is { } cost)
        {
            spec["max_cost_usd"] = cost;
        }
        if (confidence is { } c)
        {
            spec["confidence"] = c;
        }
        if (maxConcurrency is { } n)
        {
            spec["max_concurrency"] = n;
        }
        return spec;
    }

    // Checked is the caller's rows, or a throw before anything is sent when a row is null.
    internal static IReadOnlyList<JsonObject> Checked(IReadOnlyList<JsonObject>? rows)
    {
        rows ??= [];
        return rows.Any(r => r is null) ? throw new ArgumentException("a row is null", nameof(rows)) : rows;
    }

    // JobPath is a job's route. An id of "." or ".." is refused before anything is sent: escaping leaves it as it is,
    // and the URI would then drop it as a dot segment and name another route.
    internal static string JobPath(string id, string action) =>
        id is "." or ".." ? throw new ArgumentException($"the job id \"{id}\" is not a job id", nameof(id))
            : "/v1/batch/jobs/" + Uri.EscapeDataString(id) + (action.Length > 0 ? "/" + action : "");

    internal const int MaxPageRows = 10_000; // rows per add request
    const long MaxPageBytes = (32 << 20) - 64; // JSON bytes of an add request's rows: 32 MiB, less the envelope

    // AddPagesAsync sends the rows to the job's rows route in pages, in order, and sums what bobr answered. The first
    // failure throws.
    internal static async Task<BatchAddResult> AddPagesAsync(BobrClient client, string id, IReadOnlyList<JsonObject> rows, int pageRows, CancellationToken cancellationToken)
    {
        var (added, skipped) = (0, 0);
        foreach (var body in Pages(rows, pageRows))
        {
            var answer = await client.SendBatchAsync(HttpMethod.Post, JobPath(id, "rows"), body, cancellationToken);
            added += (int)OpenAi.Num(OpenAi.Get(answer, "added"));
            skipped += (int)OpenAi.Num(OpenAi.Get(answer, "skipped"));
        }
        return new BatchAddResult(added, skipped);
    }

    // Pages cuts rows into add request bodies, in order, one at a time: at most pageRows rows (10,000 when it is not
    // 1 to 10,000) and 32 MiB of JSON each. Each row is serialized once and counts its UTF-8 bytes plus one for the
    // comma. A row bigger than a page goes alone, and bobr answers it 413.
    static IEnumerable<string> Pages(IReadOnlyList<JsonObject> rows, int pageRows)
    {
        var limit = pageRows is > 0 and < MaxPageRows ? pageRows : MaxPageRows;
        var page = new StringBuilder();
        var (count, bytes) = (0, 0L);
        foreach (var row in rows)
        {
            var json = row.ToJsonString();
            var n = Encoding.UTF8.GetByteCount(json) + 1L;
            if (count > 0 && (count >= limit || bytes + n > MaxPageBytes))
            {
                yield return "{\"rows\":[" + page + "]}";
                page.Clear();
                (count, bytes) = (0, 0L);
            }
            if (count > 0)
            {
                page.Append(',');
            }
            page.Append(json);
            count++;
            bytes += n;
        }
        if (count > 0)
        {
            yield return "{\"rows\":[" + page + "]}";
        }
    }
}

/// <summary>One job: its id, the last job bobr answered, and the methods on it. Each request goes to bobr once (R13).</summary>
public sealed class BatchJobHandle
{
    const int MaxResults = 1_000; // results per page

    readonly BobrClient _client;

    internal BatchJobHandle(BobrClient client, string id, BatchJob job, int added = 0, int skipped = 0)
    {
        _client = client;
        Id = id;
        Job = job;
        Added = added;
        Skipped = skipped;
    }

    public string Id { get; }

    /// <summary>The last job bobr answered.</summary>
    public BatchJob Job { get; private set; }

    /// <summary>The rows SubmitAsync added, summed over its pages; 0 for OpenAsync and GetAsync.</summary>
    public int Added { get; }

    /// <summary>The rows SubmitAsync's pages skipped (a custom_id already in the job); 0 for OpenAsync and GetAsync.</summary>
    public int Skipped { get; }

    /// <summary>Adds rows to an open job in pages, as SubmitAsync does, and returns the sums. The first failure throws.</summary>
    public Task<BatchAddResult> AddAsync(IReadOnlyList<JsonObject> rows, CancellationToken cancellationToken = default) =>
        BatchClient.AddPagesAsync(_client, Id, BatchClient.Checked(rows), BatchClient.MaxPageRows, cancellationToken);

    /// <summary>Stops an open job from taking rows; it runs the rows it has.</summary>
    public Task<BatchJob> CloseAsync(CancellationToken cancellationToken = default) => MoveAsync(HttpMethod.Post, "close", null, cancellationToken);

    /// <summary>Cancels the job, with the reason when one is given.</summary>
    public Task<BatchJob> CancelAsync(string? reason = null, CancellationToken cancellationToken = default) =>
        MoveAsync(HttpMethod.Post, "cancel", reason is null ? "{}" : new JsonObject { ["reason"] = reason }.ToJsonString(), cancellationToken);

    /// <summary>Reads the job again.</summary>
    public Task<BatchJob> RefreshAsync(CancellationToken cancellationToken = default) => MoveAsync(HttpMethod.Get, "", null, cancellationToken);

    /// <summary>
    /// Reads the job after firstDelay (1 second), then after each delay doubled up to maxDelay (30 seconds), until it
    /// is completed or canceled, and returns it. A delay under 1 ms is its default, so a wait always backs off. A
    /// failed read throws and is not retried (R13).
    /// </summary>
    public async Task<BatchJob> WaitAsync(TimeSpan? firstDelay = null, TimeSpan? maxDelay = null, CancellationToken cancellationToken = default)
    {
        foreach (var delay in Delays(firstDelay, maxDelay))
        {
            await Task.Delay(delay, cancellationToken);
            var job = await RefreshAsync(cancellationToken);
            if (job.State is "completed" or "canceled")
            {
                return job;
            }
        }
        throw new UnreachableException("Delays never ends");
    }

    // Delays is a wait's delays, without end: firstDelay (1 second), then each doubled up to maxDelay (30 seconds).
    internal static IEnumerable<TimeSpan> Delays(TimeSpan? firstDelay, TimeSpan? maxDelay)
    {
        var max = Delay(maxDelay, TimeSpan.FromSeconds(30));
        var delay = Delay(firstDelay, TimeSpan.FromSeconds(1));
        delay = delay > max ? max : delay;
        while (true)
        {
            yield return delay;
            delay = delay > max / 2 ? max : delay * 2;
        }
    }

    // Delay is a wait's delay: the one given when it is 1 ms to Task.Delay's longest, else the default.
    static TimeSpan Delay(TimeSpan? given, TimeSpan fallback) =>
        given is { } d && d >= TimeSpan.FromMilliseconds(1) && d <= TimeSpan.FromMilliseconds(int.MaxValue - 1) ? d : fallback;

    /// <summary>
    /// Yields every row result in the order bobr sent them, page by page (limit, 1 to 1,000), following next_cursor until
    /// a page has none. Without state, bobr sends only finished rows.
    /// </summary>
    public async IAsyncEnumerable<BatchRowResult> ResultsAsync(string? state = null, int limit = MaxResults, [EnumeratorCancellation] CancellationToken cancellationToken = default)
    {
        var query = "?limit=" + Math.Clamp(limit, 1, MaxResults).ToString(CultureInfo.InvariantCulture);
        if (!string.IsNullOrEmpty(state))
        {
            query += "&state=" + Uri.EscapeDataString(state);
        }
        var after = "";
        while (true)
        {
            var path = BatchClient.JobPath(Id, "results") + query + (after.Length > 0 ? "&after=" + Uri.EscapeDataString(after) : "");
            var page = await _client.SendBatchAsync(HttpMethod.Get, path, null, cancellationToken);
            if (OpenAi.Get(page, "results") is { ValueKind: JsonValueKind.Array } results)
            {
                foreach (var result in results.EnumerateArray())
                {
                    if (result.ValueKind == JsonValueKind.Object)
                    {
                        yield return BatchRowResult.Parse(result);
                    }
                }
            }
            after = OpenAi.Str(OpenAi.Get(page, "next_cursor"));
            if (after.Length == 0)
            {
                yield break;
            }
        }
    }

    // MoveAsync sends one request to the job's route and keeps the job bobr answered.
    async Task<BatchJob> MoveAsync(HttpMethod method, string action, string? json, CancellationToken cancellationToken)
    {
        var job = BatchJob.Parse(await _client.SendBatchAsync(method, BatchClient.JobPath(Id, action), json, cancellationToken));
        Job = job;
        return job;
    }
}
