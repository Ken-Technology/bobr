// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

using System.Diagnostics;
using System.Net;
using System.Text.Json;
using System.Text.Json.Nodes;

namespace Bobr.Tests;

// Batch jobs (R19): the client's batch methods use bobr's job routes and nothing else, and have no fallback.
public class BatchTests
{
    const string Base = "http://bobr.test";

    static string Job(string id, string state) => $$"""{"id":"{{id}}","state":"{{state}}","operation":"support.summarize"}""";

    static (BobrClient Client, FakeHandler Handler) Make(Func<HttpRequestMessage, CancellationToken, Task<HttpResponseMessage>> answer)
    {
        var handler = new FakeHandler(answer);
        return (new BobrClient(new BobrOptions { Url = Base, Key = "k" }, new HttpClient(handler) { Timeout = Timeout.InfiniteTimeSpan }), handler);
    }

    static (BobrClient Client, FakeHandler Handler) Make(Func<HttpRequestMessage, HttpResponseMessage> answer) =>
        Make((request, _) => Task.FromResult(answer(request)));

    // Route is a request's method and path, without the base URL and the query.
    static string Route(HttpRequestMessage request) => $"{request.Method} {request.RequestUri!.AbsolutePath}";

    static string Route((string Url, string? Authorization, JsonNode? Body, HttpRequestMessage Request) seen) => Route(seen.Request);

    static HttpResponseMessage Created(string body) => FakeHandler.Answer(HttpStatusCode.Created, body, "application/json");

    static HttpResponseMessage Error(HttpStatusCode status, string code, params (string, string)[] headers) =>
        FakeHandler.Answer(status, $$$"""{"error":{"code":"{{{code}}}","message":"{{{code}}} happened"}}""", "application/json", headers);

    static List<JsonObject> Rows(int n) =>
        [.. Enumerable.Range(1, n).Select(i => new JsonObject { ["custom_id"] = $"r{i}", ["request"] = new JsonObject { ["messages"] = new JsonArray() } })];

    // Jobs answers the job routes of one job "j1" the way bobr does: an add answers every row as added.
    static async Task<HttpResponseMessage> Jobs(HttpRequestMessage request, CancellationToken ct)
    {
        switch (Route(request))
        {
            case "POST /v1/batch/jobs":
                return Created(Job("j1", "draft"));
            case "POST /v1/batch/jobs/j1/rows":
                var rows = JsonNode.Parse(await request.Content!.ReadAsStringAsync(ct))!["rows"]!.AsArray().Count;
                return FakeHandler.Json($$"""{"added":{{rows}},"skipped":0}""");
            case "POST /v1/batch/jobs/j1/start":
                return FakeHandler.Json(Job("j1", "running"));
            case "POST /v1/batch/jobs/j1/close":
                return FakeHandler.Json(Job("j1", "running"));
            case "POST /v1/batch/jobs/j1/cancel":
                return FakeHandler.Json(Job("j1", "canceled"));
            default:
                return Error(HttpStatusCode.NotFound, "not_found");
        }
    }

    [Fact]
    public async Task SubmitPagesByRows()
    {
        var ct = TestContext.Current.CancellationToken;
        var (client, handler) = Make(Jobs);
        using var _ = client;

        var job = await client.Batch.SubmitAsync(new BatchSubmit { Operation = "support.summarize", Within = "4h", Rows = Rows(20_001) }, ct);

        Assert.Equal(
            ["POST /v1/batch/jobs", "POST /v1/batch/jobs/j1/rows", "POST /v1/batch/jobs/j1/rows", "POST /v1/batch/jobs/j1/rows", "POST /v1/batch/jobs/j1/start"],
            handler.Seen.Select(Route));
        var pages = handler.Seen.Where(s => Route(s).EndsWith("/rows")).Select(s => s.Body!["rows"]!.AsArray()).ToList();
        Assert.Equal([10_000, 10_000, 1], pages.Select(p => p.Count));
        Assert.Equal("r1", (string?)pages[0][0]!["custom_id"]); // in order
        Assert.Equal("r10001", (string?)pages[1][0]!["custom_id"]);
        Assert.Equal("r20001", (string?)pages[2][0]!["custom_id"]);
        Assert.Equal("j1", job.Id);
        Assert.Equal("running", job.Job.State); // the job bobr answered to the start
        Assert.Equal(20_001, job.Added);
        Assert.Equal(0, job.Skipped);
        Assert.All(handler.Seen, s => Assert.Equal("Bearer k", s.Authorization));
    }

    [Fact]
    public async Task SubmitPagesByBytes()
    {
        var ct = TestContext.Current.CancellationToken;
        var (client, handler) = Make(Jobs);
        using var _ = client;
        var big = new string('a', 12 << 20);
        var rows = Enumerable.Range(1, 3).Select(i => new JsonObject { ["custom_id"] = $"r{i}", ["request"] = new JsonObject { ["text"] = big } }).ToList();

        var job = await client.Batch.SubmitAsync(new BatchSubmit { Operation = "support.summarize", Within = "4h", Rows = rows }, ct);

        var pages = handler.Seen.Where(s => Route(s).EndsWith("/rows")).ToList();
        Assert.Equal([2, 1], pages.Select(p => p.Body!["rows"]!.AsArray().Count));
        Assert.All(pages, p => Assert.True(p.Request.Content!.Headers.ContentLength <= 32 << 20));
        Assert.Equal(3, job.Added);
        Assert.Equal("POST /v1/batch/jobs/j1/start", Route(handler.Seen[^1]));
    }

    [Fact]
    public async Task SubmitSendsNoRowsOnCreateAndSnakeCase()
    {
        var ct = TestContext.Current.CancellationToken;
        var (client, handler) = Make(Jobs);
        using var _ = client;

        await client.Batch.SubmitAsync(new BatchSubmit
        {
            Operation = "support.summarize", Within = "4h", Lanes = ["sync", "batch"], Escalate = "auto", MaxCostUsd = 2.5,
            Confidence = 0.9, MaxConcurrency = 4, Rows = Rows(2),
        }, ct);

        var create = handler.Seen[0];
        Assert.Equal("POST /v1/batch/jobs", Route(create));
        Assert.Equal("application/json", create.Request.Content!.Headers.ContentType!.MediaType);
        var body = create.Body!.AsObject();
        Assert.Equal(["spec"], body.Select(kv => kv.Key)); // no rows on the create
        var spec = body["spec"]!.AsObject();
        Assert.Equal(["operation", "within", "lanes", "escalate", "max_cost_usd", "confidence", "max_concurrency"], spec.Select(kv => kv.Key)); // null is absent
        Assert.Equal("support.summarize", (string?)spec["operation"]);
        Assert.Equal("4h", (string?)spec["within"]);
        Assert.Equal(["sync", "batch"], spec["lanes"]!.AsArray().Select(l => (string?)l));
        Assert.Equal("auto", (string?)spec["escalate"]);
        Assert.Equal(2.5, (double?)spec["max_cost_usd"]);
        Assert.Equal(0.9, (double?)spec["confidence"]);
        Assert.Equal(4, (int?)spec["max_concurrency"]);
        Assert.Null(handler.Seen[^1].Body); // the start has no body
    }

    [Theory]
    [InlineData("cancel answers")]
    [InlineData("cancel fails")]
    [InlineData("cancel gets no answer")]
    public async Task SubmitCancelsDraftWhenAddFails(string mode)
    {
        var ct = TestContext.Current.CancellationToken;
        var adds = 0;
        var (client, handler) = Make(async (request, token) =>
        {
            switch (Route(request))
            {
                case "POST /v1/batch/jobs/j1/rows" when ++adds == 2:
                    return Error(HttpStatusCode.Conflict, "conflict");
                case "POST /v1/batch/jobs/j1/cancel" when mode == "cancel fails":
                    return Error(HttpStatusCode.InternalServerError, "server_error");
                case "POST /v1/batch/jobs/j1/cancel" when mode == "cancel gets no answer":
                    throw new HttpRequestException("Connection refused");
                default:
                    return await Jobs(request, token);
            }
        });
        using var _ = client;

        var e = await Assert.ThrowsAsync<BobrException>(() =>
            client.Batch.SubmitAsync(new BatchSubmit { Operation = "support.summarize", Within = "4h", Rows = Rows(3), PageRows = 1 }, ct));

        Assert.Equal("conflict", e.Code);
        Assert.Equal(409, e.Status);
        Assert.Equal(["POST /v1/batch/jobs", "POST /v1/batch/jobs/j1/rows", "POST /v1/batch/jobs/j1/rows", "POST /v1/batch/jobs/j1/cancel"], handler.Seen.Select(Route));
        Assert.Equal("""{"reason":"submit failed"}""", handler.Seen[^1].Body!.ToJsonString());
    }

    [Fact]
    public async Task SubmitCancelsDraftWhenStartFails()
    {
        var ct = TestContext.Current.CancellationToken;
        var (client, handler) = Make(async (request, token) => Route(request) == "POST /v1/batch/jobs/j1/start"
            ? Error(HttpStatusCode.Conflict, "budget_exceeded")
            : await Jobs(request, token));
        using var _ = client;

        var e = await Assert.ThrowsAsync<BobrException>(() =>
            client.Batch.SubmitAsync(new BatchSubmit { Operation = "support.summarize", Within = "4h", Rows = Rows(1) }, ct));

        Assert.Equal("budget_exceeded", e.Code);
        Assert.Equal(["POST /v1/batch/jobs", "POST /v1/batch/jobs/j1/rows", "POST /v1/batch/jobs/j1/start", "POST /v1/batch/jobs/j1/cancel"], handler.Seen.Select(Route));
        Assert.Equal("""{"reason":"submit failed"}""", handler.Seen[^1].Body!.ToJsonString());
    }

    // A caller who cancels a submit or an open mid-way still leaves no job behind: the cleanup cancel goes out on a
    // token of its own, as the TypeScript SDK sends it, and the caller's cancellation is what is thrown.
    [Theory]
    [InlineData("submit")]
    [InlineData("open")]
    public async Task CallerCancelStillCancelsDraft(string method)
    {
        using var caller = CancellationTokenSource.CreateLinkedTokenSource(TestContext.Current.CancellationToken);
        var cancelToken = (bool?)null;
        var (client, handler) = Make(async (request, token) =>
        {
            switch (Route(request))
            {
                case "POST /v1/batch/jobs/j1/rows" or "POST /v1/batch/jobs/j1/start":
                    await caller.CancelAsync(); // the caller gives up while bobr is answering
                    await Task.Delay(Timeout.Infinite, token);
                    throw new UnreachableException();
                case "POST /v1/batch/jobs/j1/cancel":
                    cancelToken = token.IsCancellationRequested;
                    return await Jobs(request, token);
                default:
                    return await Jobs(request, token);
            }
        });
        using var _ = client;

        await Assert.ThrowsAnyAsync<OperationCanceledException>(() => method == "submit"
            ? client.Batch.SubmitAsync(new BatchSubmit { Operation = "support.summarize", Within = "4h", Rows = Rows(1) }, caller.Token)
            : client.Batch.OpenAsync(new BatchOpen { Operation = "support.summarize", Within = "1h" }, caller.Token));

        var step = method == "submit" ? "POST /v1/batch/jobs/j1/rows" : "POST /v1/batch/jobs/j1/start";
        Assert.Equal(["POST /v1/batch/jobs", step, "POST /v1/batch/jobs/j1/cancel"], handler.Seen.Select(Route));
        Assert.Equal($$"""{"reason":"{{method}} failed"}""", handler.Seen[^1].Body!.ToJsonString());
        Assert.False(cancelToken); // not sent on the caller's cancelled token
    }

    [Fact]
    public async Task WaitPollsUntilEnded()
    {
        var ct = TestContext.Current.CancellationToken;
        var states = new Queue<string>(["running", "running", "running", "completed"]); // the get, then the wait's three reads
        var clock = Stopwatch.StartNew();
        var reads = new List<TimeSpan>();
        var (client, handler) = Make(request =>
        {
            Assert.Equal("GET /v1/batch/jobs/j1", Route(request));
            lock (reads)
            {
                reads.Add(clock.Elapsed);
                return FakeHandler.Json(Job("j1", states.Dequeue()));
            }
        });
        using var _ = client;
        var job = await client.Batch.GetAsync("j1", ct);
        Assert.Equal("running", job.Job.State);

        var first = TimeSpan.FromMilliseconds(25);
        var done = await job.WaitAsync(first, TimeSpan.FromSeconds(5), ct);

        Assert.Equal("completed", done.State);
        Assert.Equal("completed", job.Job.State); // the last job bobr answered
        Assert.Equal(4, handler.Seen.Count);
        Assert.Empty(states);
        // Each delay doubles: 25, 50 and 100 ms. The timer may end a delay up to a tick early, hence the 5 ms of slack;
        // a wait that did not double would show gaps near 25 ms and fail the second check.
        var slack = TimeSpan.FromMilliseconds(5);
        Assert.True(reads[1] - reads[0] >= first - slack, $"first delay {reads[1] - reads[0]}");
        Assert.True(reads[2] - reads[1] >= first * 2 - slack, $"second delay {reads[2] - reads[1]}");
        Assert.True(reads[3] - reads[2] >= first * 4 - slack, $"third delay {reads[3] - reads[2]}");
    }

    // The wait's delays double from the first delay and stop growing at the cap: 30 seconds unless maxDelay is given.
    [Fact]
    public void WaitDelaysDoubleUpToTheCap()
    {
        static double[] Seconds(TimeSpan? first, TimeSpan? max, int n) => [.. BatchJobHandle.Delays(first, max).Take(n).Select(d => d.TotalSeconds)];

        Assert.Equal([1, 2, 4, 8, 16, 30, 30, 30], Seconds(null, null, 8)); // the defaults: 1 second, capped at 30
        Assert.Equal([3, 6, 12, 24, 30, 30], Seconds(TimeSpan.FromSeconds(3), null, 6));
        Assert.Equal([1, 2, 4, 5, 5], Seconds(null, TimeSpan.FromSeconds(5), 5));
        Assert.Equal([5, 5], Seconds(TimeSpan.FromSeconds(10), TimeSpan.FromSeconds(5), 2)); // a first delay over the cap waits the cap
        Assert.Equal([1, 2, 4, 8, 16, 30], Seconds(TimeSpan.FromTicks(1), TimeSpan.Zero, 6)); // under 1 ms is the default
    }

    [Fact]
    public async Task WaitStopsAtCanceledAndThrowsAFailedRead()
    {
        var ct = TestContext.Current.CancellationToken;
        var answers = new Queue<HttpResponseMessage>([FakeHandler.Json(Job("j1", "running")), FakeHandler.Json(Job("j1", "canceled"))]);
        var (client, handler) = Make(_ => answers.Dequeue());
        using var _ = client;
        var job = await client.Batch.GetAsync("j1", ct);
        Assert.Equal("canceled", (await job.WaitAsync(TimeSpan.FromMilliseconds(1), cancellationToken: ct)).State);

        answers.Enqueue(Error(HttpStatusCode.TooManyRequests, "rate_limited", ("X-Bobr-Call-Id", "c9")));
        var e = await Assert.ThrowsAsync<BobrException>(() => job.WaitAsync(TimeSpan.FromMilliseconds(1), cancellationToken: ct));
        Assert.Equal("rate_limited", e.Code);
        Assert.Equal(3, handler.Seen.Count); // not retried (R13)
    }

    [Fact]
    public async Task ResultsFollowCursor()
    {
        var ct = TestContext.Current.CancellationToken;
        var (client, handler) = Make(request =>
        {
            if (Route(request) == "GET /v1/batch/jobs/j1")
            {
                return FakeHandler.Json(Job("j1", "completed"));
            }
            Assert.Equal("GET /v1/batch/jobs/j1/results", Route(request));
            return request.RequestUri!.Query.Contains("after=")
                ? FakeHandler.Json("""{"results":[{"custom_id":"r3","state":"failed","lane":"batch","error":{"kind":"expired","message":"late"},"cost_usd":0}]}""")
                : FakeHandler.Json("""
                    {"results":[{"custom_id":"r1","state":"succeeded","lane":"sync","cost_usd":0.0012,"response":{"choices":[]},"attempts":[]},
                                {"custom_id":"r2","state":"succeeded","lane":"flex","cost_usd":0.0005,"attempts":[]}],
                     "next_cursor":"c+2/x"}
                    """);
        });
        using var _ = client;
        var job = await client.Batch.GetAsync("j1", ct);

        var results = new List<BatchRowResult>();
        await foreach (var r in job.ResultsAsync(cancellationToken: ct))
        {
            results.Add(r);
        }

        Assert.Equal(["r1", "r2", "r3"], results.Select(r => r.CustomId));
        Assert.Equal(["succeeded", "succeeded", "failed"], results.Select(r => r.State));
        Assert.Equal(["sync", "flex", "batch"], results.Select(r => r.Lane));
        Assert.Equal([0.0012, 0.0005, 0], results.Select(r => r.CostUsd));
        Assert.Equal("expired", results[2].Raw.GetProperty("error").GetProperty("kind").GetString()); // Raw outlives the answer
        var reads = handler.Seen.Skip(1).Select(s => s.Request.RequestUri!.Query).ToList();
        Assert.Equal(["?limit=1000", "?limit=1000&after=c%2B2%2Fx"], reads);
    }

    [Fact]
    public async Task ResultsSendStateAndClampLimit()
    {
        var ct = TestContext.Current.CancellationToken;
        var (client, handler) = Make(request => Route(request) == "GET /v1/batch/jobs/j1"
            ? FakeHandler.Json(Job("j1", "running"))
            : FakeHandler.Json("""{"results":[],"next_cursor":""}"""));
        using var _ = client;
        var job = await client.Batch.GetAsync("j1", ct);

        await foreach (var r in job.ResultsAsync("failed", 5000, ct))
        {
            Assert.Fail("no result expected");
        }
        await foreach (var r in job.ResultsAsync(limit: 0, cancellationToken: ct))
        {
            Assert.Fail("no result expected");
        }

        // An empty next_cursor ends the read.
        Assert.Equal(["?limit=1000&state=failed", "?limit=1"], handler.Seen.Skip(1).Select(s => s.Request.RequestUri!.Query));
    }

    [Fact]
    public async Task GatewayDownThrowsUnreachable()
    {
        var ct = TestContext.Current.CancellationToken;
        Func<HttpRequestMessage, HttpResponseMessage>[] downs =
        [
            _ => throw new HttpRequestException("Connection refused"),
            _ => FakeHandler.Answer(HttpStatusCode.ServiceUnavailable, "<html>bad gateway</html>", "text/html"),
        ];
        foreach (var down in downs)
        {
            var (client, handler) = Make(down);
            using var _ = client;

            var e = await Assert.ThrowsAsync<BobrException>(() =>
                client.Batch.SubmitAsync(new BatchSubmit { Operation = "support.summarize", Within = "4h", Rows = Rows(1) }, ct));

            Assert.Equal("gateway_unreachable", e.Code);
            Assert.Equal(0, e.Status);
            Assert.False(e.Retryable);
            // No fallback: the create is the only request, to bobr, and nothing is queued.
            Assert.Equal(["POST /v1/batch/jobs"], handler.Seen.Select(Route));
            Assert.All(handler.Seen, s => Assert.StartsWith(Base, s.Url));
            Assert.Equal(0, await client.FlushAsync(ct));
            Assert.Single(handler.Seen);
        }
    }

    [Fact]
    public async Task GatewayDownOnEveryMethod()
    {
        var ct = TestContext.Current.CancellationToken;
        var up = true;
        var (client, handler) = Make(request => up
            ? FakeHandler.Json(Job("j1", "running"))
            : FakeHandler.Answer(HttpStatusCode.BadGateway, "", "text/plain"));
        using var _ = client;
        var job = await client.Batch.GetAsync("j1", ct);
        up = false;

        Func<Task>[] methods =
        [
            () => client.Batch.OpenAsync(new BatchOpen { Operation = "support.summarize", Within = "1h" }, ct),
            () => client.Batch.PlanAsync(new BatchSubmit { Operation = "support.summarize", Within = "1h", Rows = Rows(1) }, ct),
            () => client.Batch.GetAsync("j1", ct),
            () => job.AddAsync(Rows(1), ct),
            () => job.CloseAsync(ct),
            () => job.CancelAsync(null, ct),
            () => job.RefreshAsync(ct),
            () => job.WaitAsync(TimeSpan.FromMilliseconds(1), cancellationToken: ct),
            async () => { await foreach (var r in job.ResultsAsync(cancellationToken: ct)) { } },
        ];
        foreach (var method in methods)
        {
            var before = handler.Seen.Count;
            var e = await Assert.ThrowsAsync<BobrException>(method);
            Assert.Equal("gateway_unreachable", e.Code);
            Assert.Equal(0, e.Status);
            Assert.Equal(before + 1, handler.Seen.Count); // one request, never retried
        }
    }

    [Fact]
    public async Task BobrErrorWithCallIdIsNotDown()
    {
        var ct = TestContext.Current.CancellationToken;
        var (client, handler) = Make(_ => Error(HttpStatusCode.ServiceUnavailable, "unavailable", ("X-Bobr-Call-Id", "c1"), ("x-should-retry", "true")));
        using var _ = client;

        var e = await Assert.ThrowsAsync<BobrException>(() => client.Batch.GetAsync("j1", ct));

        Assert.Equal("unavailable", e.Code);
        Assert.Equal(503, e.Status);
        Assert.Equal("c1", e.CallId);
        Assert.True(e.Retryable);
        Assert.Single(handler.Seen);
    }

    // A 502, 503 or 504 without X-Bobr-Call-Id whose body carries one of bobr's final codes is bobr's own answer, thrown
    // as R4 reads it (retryable false), never gateway_unreachable: the batch routes read the body before calling bobr down.
    [Theory]
    [InlineData("privacy_unmet")]
    [InlineData("pick_not_allowed")]
    [InlineData("tenant_key_required")]
    [InlineData("tenant_key_rejected")]
    public async Task FinalCodeWithoutCallIdIsNotDown(string code)
    {
        var ct = TestContext.Current.CancellationToken;
        var (client, handler) = Make(_ => Error(HttpStatusCode.ServiceUnavailable, code, ("x-should-retry", "true")));
        using var _ = client;

        var e = await Assert.ThrowsAsync<BobrException>(() =>
            client.Batch.SubmitAsync(new BatchSubmit { Operation = "support.summarize", Within = "4h", Rows = Rows(1) }, ct));

        Assert.Equal((code, 503, false), (e.Code, e.Status, e.Retryable));
        Assert.Equal(["POST /v1/batch/jobs"], handler.Seen.Select(Route)); // one request, no fallback
    }

    // An id of "." or ".." would be dropped from the URI as a dot segment and name another route, so it is refused
    // before anything is sent.
    [Theory]
    [InlineData(".")]
    [InlineData("..")]
    public async Task DotIdIsRefused(string id)
    {
        var ct = TestContext.Current.CancellationToken;
        var (client, handler) = Make(_ => FakeHandler.Json(Job(id, "running")));
        using var _ = client;

        await Assert.ThrowsAsync<ArgumentException>(() => client.Batch.GetAsync(id, ct));

        Assert.Empty(handler.Seen);
    }

    [Fact]
    public async Task NotFoundIsTheR4Error()
    {
        var ct = TestContext.Current.CancellationToken;
        var (client, _) = Make(_ => Error(HttpStatusCode.NotFound, "not_found"));
        using var c = client;

        var e = await Assert.ThrowsAsync<BobrException>(() => client.Batch.GetAsync("someone-elses-job", ct));

        Assert.Equal("not_found", e.Code);
        Assert.Equal(404, e.Status);
    }

    [Fact]
    public async Task UnknownStateIsKept()
    {
        var ct = TestContext.Current.CancellationToken;
        var (client, _) = Make(request => Route(request) == "GET /v1/batch/jobs/j1"
            ? FakeHandler.Json("""{"id":"j1","state":"paused","new_field":{"x":1}}""")
            : FakeHandler.Json("""{"results":[{"custom_id":"r1","state":"deferred","lane":"priority","cost_usd":0.5},{"custom_id":"r2"}]}"""));
        using var _ = client;

        var job = await client.Batch.GetAsync("j1", ct);
        var results = new List<BatchRowResult>();
        await foreach (var r in job.ResultsAsync(cancellationToken: ct))
        {
            results.Add(r);
        }

        Assert.Equal("paused", job.Job.State);
        Assert.Equal(1, job.Job.Raw.GetProperty("new_field").GetProperty("x").GetInt32());
        Assert.Equal(("deferred", "priority", 0.5), (results[0].State, results[0].Lane, results[0].CostUsd));
        Assert.Equal(("r2", "", "", (double?)null), (results[1].CustomId, results[1].State, results[1].Lane, results[1].CostUsd)); // missing reads as "" and null
    }

    [Fact]
    public async Task OpenCreatesOpenJobAndStarts()
    {
        var ct = TestContext.Current.CancellationToken;
        var (client, handler) = Make(Jobs);
        using var _ = client;

        var job = await client.Batch.OpenAsync(new BatchOpen { Operation = "support.summarize", Within = "1h", MinChunkRows = 1000, MaxWaitS = 60 }, ct);

        Assert.Equal(["POST /v1/batch/jobs", "POST /v1/batch/jobs/j1/start"], handler.Seen.Select(Route));
        var body = handler.Seen[0].Body!.AsObject();
        Assert.Equal(["spec"], body.Select(kv => kv.Key));
        Assert.Equal("""{"operation":"support.summarize","within":"1h","open":true,"min_chunk_rows":1000,"max_wait_s":60}""", body["spec"]!.ToJsonString());
        Assert.Equal(("j1", "running", 0, 0), (job.Id, job.Job.State, job.Added, job.Skipped));

        var added = await job.AddAsync(Rows(3), ct);
        Assert.Equal(new BatchAddResult(3, 0), added);
        Assert.Equal(3, handler.Seen[^1].Body!["rows"]!.AsArray().Count);

        var closed = await job.CloseAsync(ct);
        Assert.Equal("POST /v1/batch/jobs/j1/close", Route(handler.Seen[^1]));
        Assert.Null(handler.Seen[^1].Body);
        Assert.Equal("running", closed.State);
    }

    [Fact]
    public async Task OpenCancelsDraftWhenStartFails()
    {
        var ct = TestContext.Current.CancellationToken;
        var (client, handler) = Make(async (request, token) => Route(request) == "POST /v1/batch/jobs/j1/start"
            ? Error(HttpStatusCode.Conflict, "conflict")
            : await Jobs(request, token));
        using var _ = client;

        var e = await Assert.ThrowsAsync<BobrException>(() => client.Batch.OpenAsync(new BatchOpen { Operation = "support.summarize", Within = "1h" }, ct));

        Assert.Equal(("conflict", 409), (e.Code, e.Status));
        Assert.Equal(["POST /v1/batch/jobs", "POST /v1/batch/jobs/j1/start", "POST /v1/batch/jobs/j1/cancel"], handler.Seen.Select(Route));
        Assert.Equal("""{"reason":"open failed"}""", handler.Seen[^1].Body!.ToJsonString());
    }

    [Fact]
    public async Task CancelSendsReason()
    {
        var ct = TestContext.Current.CancellationToken;
        var (client, handler) = Make(request => Route(request) == "GET /v1/batch/jobs/j%2F1"
            ? FakeHandler.Json(Job("j/1", "running"))
            : FakeHandler.Json(Job("j/1", "canceled")));
        using var _ = client;
        var job = await client.Batch.GetAsync("j/1", ct); // the id is escaped in the path

        var canceled = await job.CancelAsync("not needed", ct);
        await job.CancelAsync(cancellationToken: ct);

        Assert.Equal("canceled", canceled.State);
        Assert.Equal("canceled", job.Job.State);
        Assert.Equal(["GET /v1/batch/jobs/j%2F1", "POST /v1/batch/jobs/j%2F1/cancel", "POST /v1/batch/jobs/j%2F1/cancel"], handler.Seen.Select(Route));
        Assert.Equal("""{"reason":"not needed"}""", handler.Seen[1].Body!.ToJsonString());
        Assert.Equal("{}", handler.Seen[2].Body!.ToJsonString());
    }

    [Fact]
    public async Task PlanReturnsAnswer()
    {
        var ct = TestContext.Current.CancellationToken;
        const string plan = """{"assignments":[{"lane":"batch","rows":2}],"targets":[],"rows":2,"at_risk":0,"est_usd":0.25,"sync_equivalent_usd":0.5,"stats_source":"defaults"}""";
        var (client, handler) = Make(_ => FakeHandler.Json(plan));
        using var _ = client;
        var rows = Rows(2);
        rows[1]["metadata"] = new JsonObject { ["tag"] = "é<>" };

        var answer = await client.Batch.PlanAsync(new BatchSubmit
        {
            Operation = "support.summarize", Deadline = new DateTimeOffset(2026, 12, 1, 10, 30, 0, TimeSpan.FromHours(2)), Rows = rows,
        }, ct);

        Assert.Equal(["POST /v1/batch/plan"], handler.Seen.Select(Route));
        var body = handler.Seen[0].Body!.AsObject();
        Assert.Equal(["spec", "rows"], body.Select(kv => kv.Key));
        Assert.Equal("""{"operation":"support.summarize","deadline":"2026-12-01T08:30:00Z"}""", body["spec"]!.ToJsonString());
        Assert.True(JsonNode.DeepEquals(new JsonArray([.. rows.Select(r => r.DeepClone())]), body["rows"])); // the rows as given
        Assert.Equal(plan, answer.GetRawText()); // bobr's answer as it came
        Assert.Equal(0.25, answer.GetProperty("est_usd").GetDouble());
        Assert.Null(rows[0].Parent); // the caller's rows are not taken over
    }
}
