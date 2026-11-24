// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

using System.Net;
using System.Text.Json;
using System.Text.Json.Nodes;
using static Bobr.Tests.FallbackTests;

namespace Bobr.Tests;

// RulesTests covers what the shared cases cannot reach: errors (R4), when the gateway is down (R5), the timeout
// (R6), stream parsing (R3), cost (R9), usage (R10), the queue (R11), the config file (R12) and no retries (R13).
public class RulesTests
{
    static CancellationToken Ct => TestContext.Current.CancellationToken;

    // FakeBobr is a fake bobr at http://bobr.test in front of the vendor at http://vendor.test: resolve answers
    // ResolvedJson, the chat route answers gateway(request), the ledger answers ledger(request), and the
    // vendor answers CompletionJson.
    sealed class FakeBobr
    {
        public Func<HttpRequestMessage, CancellationToken, Task<HttpResponseMessage>> Gateway { get; set; } =
            (_, _) => Task.FromResult(FakeHandler.Json(CompletionJson, BobrHeaders));
        public Func<HttpRequestMessage, HttpResponseMessage> Ledger { get; set; } = _ => FakeHandler.Json("""{"inserted":0,"skipped":0}""");
        public bool Up { get; set; } = true;
        public FakeHandler Handler { get; }

        public FakeBobr() => Handler = new FakeHandler((request, ct) =>
        {
            var url = request.RequestUri!.ToString();
            if (url.StartsWith("http://vendor.test/"))
            {
                return Task.FromResult(FakeHandler.Json(CompletionJson));
            }
            if (!Up)
            {
                throw new HttpRequestException("Connection refused");
            }
            if (url.Contains("/admin/v1/resolve"))
            {
                return Task.FromResult(FakeHandler.Json(ResolvedJson));
            }
            return url.Contains("/v1/ledger/calls") ? Task.FromResult(Ledger(request)) : Gateway(request, ct);
        });

        public BobrClient Client(TimeSpan? timeout = null, string? configPath = null) => new(
            new BobrOptions
            {
                Url = "http://bobr.test", Key = "k", VendorKeys = new Dictionary<string, string> { ["fake-a"] = "sk-a" },
                Timeout = timeout ?? TimeSpan.FromSeconds(60), ConfigPath = configPath,
            },
            new HttpClient(Handler) { Timeout = Timeout.InfiniteTimeSpan });

        public int Count(string prefix) => Handler.Seen.Count(s => s.Url.StartsWith(prefix));
    }

    static Func<HttpRequestMessage, CancellationToken, Task<HttpResponseMessage>> Answer(HttpStatusCode status, string body, string mediaType, params (string, string)[] headers) =>
        (_, _) => Task.FromResult(FakeHandler.Answer(status, body, mediaType, headers));

    [Fact]
    public async Task BobrErrorWithCallIdIsFinal()
    {
        var bobr = new FakeBobr();
        using var client = bobr.Client();
        await client.ResolveAsync(new ResolveQuery { Operation = "support.reply" }, Ct); // a cached config, so a fallback could happen
        bobr.Gateway = Answer(HttpStatusCode.BadGateway, """{"error":{"code":"server_error","message":"m"}}""", "application/json",
            ("X-Bobr-Call-Id", "c9"), ("x-should-retry", "false"));

        var e = await Assert.ThrowsAsync<BobrException>(() => client.CallAsync(Ask, Ct));
        Assert.Equal(("server_error", "m", 502, "c9", false, TimeSpan.Zero), (e.Code, e.Message, e.Status, e.CallId, e.Retryable, e.RetryAfter));
        Assert.Equal(1, bobr.Count("http://bobr.test/v1/chat/completions")); // R13: sent once
        Assert.Equal(0, bobr.Count("http://vendor.test/"));
    }

    [Theory]
    [InlineData("gateway unavailable", "text/plain")]
    [InlineData("""{"error":{"code":"unavailable","message":"the database is down"}}""", "application/json")]
    public async Task A503WithoutCallIdFallsBack(string body, string mediaType)
    {
        var bobr = new FakeBobr();
        using var client = bobr.Client();
        await client.ResolveAsync(new ResolveQuery { Operation = "support.reply" }, Ct);
        bobr.Gateway = Answer(HttpStatusCode.ServiceUnavailable, body, mediaType, ("Retry-After", "1"));

        var result = await client.CallAsync(Ask, Ct);
        Assert.Equal(("direct", "fake-a", "hi there"), (result.Via, result.Vendor, result.Text));
        Assert.Equal(1, bobr.Count("http://vendor.test/"));
    }

    [Fact]
    public async Task AnErrorWithNoJsonBodyIsHttpStatus()
    {
        var bobr = new FakeBobr { Gateway = Answer(HttpStatusCode.BadRequest, "nope", "text/plain") };
        using var client = bobr.Client();

        var e = await Assert.ThrowsAsync<BobrException>(() => client.CallAsync(Ask, Ct));
        Assert.Equal(("http_400", 400, "", TimeSpan.Zero, false), (e.Code, e.Status, e.CallId, e.RetryAfter, e.Retryable));
        Assert.Equal("400 Bad Request", e.Message);
    }

    [Fact]
    public async Task RetryAfterAndRetryableAreTheAppsToUse()
    {
        var bobr = new FakeBobr
        {
            Gateway = Answer(HttpStatusCode.ServiceUnavailable, """{"error":{"code":"limited","message":"busy"}}""", "application/json",
                ("X-Bobr-Call-Id", "c2"), ("Retry-After", "2"), ("x-should-retry", "true")),
        };
        using var client = bobr.Client();

        var e = await Assert.ThrowsAsync<BobrException>(() => client.CallAsync(Ask, Ct));
        Assert.Equal(("limited", 503, "c2", TimeSpan.FromSeconds(2), true), (e.Code, e.Status, e.CallId, e.RetryAfter, e.Retryable));
        Assert.Equal(1, bobr.Count("http://bobr.test/v1/chat/completions")); // R13: retryable, and still sent once
    }

    [Fact]
    public async Task ATimeoutIsAnErrorNeverAFallback()
    {
        var bobr = new FakeBobr();
        using var client = bobr.Client(TimeSpan.FromMilliseconds(50));
        await client.ResolveAsync(new ResolveQuery { Operation = "support.reply" }, Ct);
        bobr.Gateway = async (_, ct) =>
        {
            await Task.Delay(Timeout.Infinite, ct);
            throw new InvalidOperationException("unreachable");
        };

        var e = await Assert.ThrowsAsync<BobrException>(() => client.CallAsync(Ask, Ct));
        Assert.Equal(("timeout", 0), (e.Code, e.Status));
        Assert.Equal(0, bobr.Count("http://vendor.test/"));
    }

    [Fact]
    public async Task ACancelledCallerTokenThrowsOperationCanceled()
    {
        var bobr = new FakeBobr();
        using var client = bobr.Client(TimeSpan.FromSeconds(30));
        await client.ResolveAsync(new ResolveQuery { Operation = "support.reply" }, Ct);
        bobr.Gateway = async (_, ct) =>
        {
            await Task.Delay(Timeout.Infinite, ct);
            throw new InvalidOperationException("unreachable");
        };
        using var cancel = CancellationTokenSource.CreateLinkedTokenSource(Ct);
        cancel.CancelAfter(50);

        await Assert.ThrowsAnyAsync<OperationCanceledException>(() => client.CallAsync(Ask, cancel.Token));
        Assert.Equal(0, bobr.Count("http://vendor.test/"));
    }

    const string StreamBody = """
        : a comment
        event: message
        data: {"choices":[{"index":0,"delta":{"role":"assistant","content":""}}]}

        data: {"choices":[{"index":0,"delta":{"content":"Hel"}}]}

        data:{"choices":[{"index":0,"delta":{"content":"lo "}}]}
        id: 7
        retry: 100
        data: {"choices":[{"index":0,"delta":{"content":"there"}}]}

        data: {"choices":[{"index":0,"delta":{},"finish_reason":"stop"}]}

        data: {"choices":[],"usage":{"prompt_tokens":12,"completion_tokens":5,"completion_tokens_details":{"reasoning_tokens":2}}}

        data: [DONE]

        """;

    static async Task<List<StreamEvent>> Collect(IAsyncEnumerable<StreamEvent> stream)
    {
        var events = new List<StreamEvent>();
        await foreach (var ev in stream)
        {
            events.Add(ev);
        }
        return events;
    }

    [Fact]
    public async Task AStreamYieldsTextEventsThenTheResult()
    {
        var bobr = new FakeBobr { Gateway = Answer(HttpStatusCode.OK, StreamBody.Replace("\n", "\r\n"), "text/event-stream", BobrHeaders) };
        using var client = bobr.Client();

        var events = await Collect(client.StreamAsync(Ask, Ct));
        Assert.Equal(["Hel", "lo ", "there"], events.Take(3).Select(e => e.Text));
        Assert.Equal(4, events.Count);
        var result = events[3].Result!;
        Assert.Null(events[3].Text);
        Assert.Equal(("Hello there", "stop", "c1", "fake-a", "gateway"), (result.Text, result.FinishReason, result.CallId, result.Vendor, result.Via));
        Assert.Equal(new Usage(12, 0, 0, 0, 2, 3), result.Usage);
        Assert.Null(result.CostUsd); // X-Bobr-Cost is ignored on a stream

        var sent = bobr.Handler.Seen.First(s => s.Url == "http://bobr.test/v1/chat/completions");
        Assert.Equal("text/event-stream", sent.Request.Headers.Accept.Single().MediaType);
        Assert.True((bool)sent.Body!["stream"]!);
        Assert.True((bool)sent.Body!["stream_options"]!["include_usage"]!);
    }

    [Fact]
    public async Task AStreamThatEndsBeforeDoneIsAStreamError()
    {
        var cut = StreamBody[..StreamBody.IndexOf("data: [DONE]", StringComparison.Ordinal)];
        var bobr = new FakeBobr { Gateway = Answer(HttpStatusCode.OK, cut, "text/event-stream", BobrHeaders) };
        using var client = bobr.Client();

        var e = await Assert.ThrowsAsync<BobrException>(() => Collect(client.StreamAsync(Ask, Ct)));
        Assert.Equal(("stream_error", 200, "c1"), (e.Code, e.Status, e.CallId));
    }

    [Fact]
    public async Task AnErrorEventEndsTheStream()
    {
        var body = """
            data: {"choices":[{"index":0,"delta":{"content":"Hel"}}]}

            data: {"error":{"message":"the vendor broke off","type":"server_error","code":"server_error"}}

            """;
        var bobr = new FakeBobr { Gateway = Answer(HttpStatusCode.OK, body, "text/event-stream", BobrHeaders) };
        using var client = bobr.Client();

        var e = await Assert.ThrowsAsync<BobrException>(() => Collect(client.StreamAsync(Ask, Ct)));
        Assert.Equal(("server_error", "the vendor broke off", 200, "c1"), (e.Code, e.Message, e.Status, e.CallId));
    }

    [Fact]
    public async Task AStreamWithTheGatewayDownIsOneDirectTextEvent()
    {
        var bobr = new FakeBobr();
        using var client = bobr.Client();
        await client.ResolveAsync(new ResolveQuery { Operation = "support.reply" }, Ct);
        bobr.Up = false;

        var events = await Collect(client.StreamAsync(Ask, Ct));
        Assert.Equal(2, events.Count);
        Assert.Equal(("hi there", null), (events[0].Text, events[0].Result));
        Assert.Equal("direct", events[1].Result!.Via);
        Assert.False(bobr.Handler.Seen[^1].Body!.AsObject().ContainsKey("stream"));
    }

    [Fact]
    public void ReasoningWithNoPriceBillsAtOutputRoundedToNinePlaces()
    {
        var (usd, source) = Direct.Cost(new Usage(1, 0, 0, 0, 3, 1), new Price { Input = 0.3, Output = 1.7 });
        Assert.Equal(0.000007100, usd, 15); // (1*0.3 + 3*1.7 + 1*1.7) / 1e6 = 7.1e-6
        Assert.Equal("price_table", source);

        (usd, _) = Direct.Cost(new Usage(1, 0, 0, 0, 0, 0), new Price { Input = 0.0015 }); // 1.5e-9 rounds away from zero
        Assert.Equal(0.000000002, usd, 15);
    }

    [Fact]
    public void LongCacheWritesWithNoPriceBillAtTheCacheWriteRateAsAnEstimate()
    {
        var (usd, source) = Direct.Cost(new Usage(10, 0, 20, 30, 0, 5), new Price { Input = 1, CacheWrite = 1.25, Output = 2 });
        Assert.Equal((10 * 1 + 20 * 1.25 + 30 * 1.25 + 5 * 2) / 1e6, usd, 15);
        Assert.Equal("estimate", source);
    }

    [Fact]
    public void APerUnitPriceIsAZeroEstimateAndNoPriceIsNone()
    {
        Assert.Equal((0.0, "estimate"), Direct.Cost(new Usage(10, 0, 0, 0, 0, 5), new Price { PerUnit = 0.5 }));
        Assert.Equal((0.0, "none"), Direct.Cost(new Usage(10, 0, 0, 0, 0, 5), null));
        Assert.Equal((0.0, "none"), Direct.Cost(Usage.Zero, new Price { Input = 1 }));
    }

    [Fact]
    public void UsageSplitsCacheReadsAndWritesOutOfTheInput()
    {
        var usage = JsonSerializer.Deserialize<JsonElement>("""{"prompt_tokens":100,"completion_tokens":7,"prompt_tokens_details":{"cached_tokens":40,"cache_write_tokens":30}}""");
        Assert.Equal(new Usage(30, 40, 30, 0, 0, 7), OpenAi.ReadUsage(usage));
        Assert.Equal(Usage.Zero, OpenAi.ReadUsage(default));
    }

    [Fact]
    public async Task TheConfigFileKeepsTheConfigAcrossARestart()
    {
        var dir = Directory.CreateTempSubdirectory("bobr-sdk-test-");
        try
        {
            var path = Path.Combine(dir.FullName, "bobr-config.json");
            var bobr = new FakeBobr();
            using (var client = bobr.Client(configPath: path))
            {
                await client.ResolveAsync(new ResolveQuery { Operation = "support.reply", Tenant = "t1" }, Ct);
            }
            Assert.True(File.Exists(path));
            if (!OperatingSystem.IsWindows())
            {
                Assert.Equal(UnixFileMode.UserRead | UnixFileMode.UserWrite, File.GetUnixFileMode(path));
            }
            var text = await File.ReadAllTextAsync(path, Ct);
            Assert.DoesNotContain("sk-a", text); // the file holds no key
            Assert.Single(Directory.GetFiles(dir.FullName)); // no temporary file left

            bobr.Up = false;
            var resolves = bobr.Count("http://bobr.test/admin/v1/resolve");
            using var restarted = bobr.Client(configPath: path);
            var result = await restarted.CallAsync(Ask with { Tenant = "t1" }, Ct);
            Assert.Equal(("direct", "fake-a"), (result.Via, result.Vendor));
            Assert.Equal(resolves, bobr.Count("http://bobr.test/admin/v1/resolve"));
        }
        finally
        {
            dir.Delete(recursive: true);
        }
    }

    [Fact]
    public async Task AConfigFileThatIsNotJsonIsIgnored()
    {
        var dir = Directory.CreateTempSubdirectory("bobr-sdk-test-");
        try
        {
            var path = Path.Combine(dir.FullName, "bobr-config.json");
            await File.WriteAllTextAsync(path, "not json", Ct);
            var bobr = new FakeBobr { Up = false };
            using var client = bobr.Client(configPath: path);

            var e = await Assert.ThrowsAsync<BobrException>(() => client.CallAsync(Ask, Ct));
            Assert.Equal("gateway_unreachable", e.Code);
        }
        finally
        {
            dir.Delete(recursive: true);
        }
    }

    [Fact]
    public void TheSharedCostCasesPriceTheSame()
    {
        var dir = new DirectoryInfo(AppContext.BaseDirectory);
        while (dir is not null && !File.Exists(Path.Combine(dir.FullName, "go.mod")))
        {
            dir = dir.Parent;
        }
        var path = dir is null ? null : Path.Combine(dir.FullName, "testdata", "cost-cases.json");
        if (path is null || !File.Exists(path))
        {
            Assert.Skip("testdata/cost-cases.json does not exist yet; the pricer's task writes it");
        }
        var file = JsonSerializer.Deserialize<JsonElement>(File.ReadAllText(path));
        var tolerance = file.GetProperty("tolerance_usd").GetDouble();
        var ran = 0;
        foreach (var c in file.GetProperty("cases").EnumerateArray())
        {
            var u = c.GetProperty("usage");
            if (u.TryGetProperty("units", out _) || u.TryGetProperty("vendor_cost_usd", out var vc) && vc.ValueKind != JsonValueKind.Null)
            {
                continue;
            }
            long N(string name) => u.TryGetProperty(name, out var v) ? v.GetInt64() : 0;
            var usage = new Usage(N("input_tokens"), N("cache_read_tokens"), N("cache_write_tokens"), N("cache_write_long_tokens"), N("reasoning_tokens"), N("output_tokens"));
            var price = c.TryGetProperty("vendor_price", out var vp) && vp.ValueKind == JsonValueKind.Object ? vp : c.GetProperty("price");
            var (usd, source) = Direct.Cost(usage, price.Deserialize<Price>(Wire.Options));
            var name = c.GetProperty("name").GetString();
            Assert.True(Math.Abs(usd - c.GetProperty("cost_usd").GetDouble()) <= tolerance, $"{name}: cost {usd}");
            Assert.True(source == c.GetProperty("cost_source").GetString(), $"{name}: source {source}");
            ran++;
        }
        Assert.True(ran > 0);
    }

    [Fact]
    public async Task TheQueueKeepsTheNewest1000Rows()
    {
        var bobr = new FakeBobr();
        using var client = bobr.Client();
        await client.ResolveAsync(new ResolveQuery { Operation = "support.reply" }, Ct);
        bobr.Up = false;
        var ids = new List<string>();
        for (var i = 0; i < 1001; i++)
        {
            ids.Add((await client.CallAsync(Ask, Ct)).CallId);
        }
        Assert.Equal(1000, await client.FlushAsync(Ct));

        bobr.Up = true;
        var posted = new List<string>();
        bobr.Ledger = request =>
        {
            posted.AddRange(bobr.Handler.Seen[^1].Body!["calls"]!.AsArray().Select(r => (string)r!["id"]!));
            return FakeHandler.Json("""{"inserted":100,"skipped":0}""");
        };
        Assert.Equal(0, await client.FlushAsync(Ct));
        Assert.Equal(ids.Skip(1), posted); // the oldest was dropped, the rest posted oldest first
    }

    [Fact]
    public async Task TheQueueIsPostedInBatchesOf100AfterTheNextSuccess()
    {
        var bobr = new FakeBobr();
        using var client = bobr.Client();
        await client.ResolveAsync(new ResolveQuery { Operation = "support.reply" }, Ct);
        bobr.Up = false;
        for (var i = 0; i < 250; i++)
        {
            await client.CallAsync(Ask, Ct);
        }

        bobr.Up = true;
        var batches = new List<int>();
        bobr.Ledger = _ =>
        {
            var row = bobr.Handler.Seen[^1].Body!["calls"]!.AsArray();
            batches.Add(row.Count);
            Assert.Equal(("ingest", false, "ok", 1), ((string?)row[0]!["source"], (bool?)row[0]!["trusted"], (string?)row[0]!["status"], (int?)row[0]!["attempt"]));
            return FakeHandler.Json("""{"inserted":100,"skipped":0}""");
        };
        await client.CallAsync(Ask, Ct);
        Assert.Equal([100, 100, 50], batches);
        Assert.Equal(0, await client.FlushAsync(Ct));
        Assert.Equal(3, batches.Count); // nothing left to post
    }

    [Fact]
    public async Task AFailedPostKeepsTheRowsAndNeverFailsTheCall()
    {
        var bobr = new FakeBobr();
        using var client = bobr.Client();
        await client.ResolveAsync(new ResolveQuery { Operation = "support.reply" }, Ct);
        bobr.Up = false;
        await client.CallAsync(Ask, Ct);
        bobr.Up = true;
        bobr.Ledger = _ => FakeHandler.Answer(HttpStatusCode.NotFound, """{"error":{"code":"not_found","message":"not built yet"}}""", "application/json");

        Assert.Equal("gateway", (await client.CallAsync(Ask, Ct)).Via);
        Assert.Equal(1, await client.FlushAsync(Ct));
    }

    [Fact]
    public async Task ReportGivesRowsTheirIds()
    {
        var bobr = new FakeBobr { Ledger = _ => FakeHandler.Json("""{"inserted":2,"skipped":0}""") };
        using var client = bobr.Client();
        var rows = new List<JsonObject> { new() { ["operation"] = "support.import" }, new() { ["id"] = "r2", ["external_id"] = "ext-2" } };

        Assert.Equal(new ReportResult(2, 0), await client.ReportAsync(rows, Ct));
        var sent = bobr.Handler.Seen[^1].Body!["calls"]!.AsArray();
        var id = (string)sent[0]!["id"]!;
        Assert.Matches("^[0-9a-f]{8}-[0-9a-f]{4}-7", id);
        Assert.Equal((id, id), ((string?)sent[0]!["call_id"], (string?)sent[0]!["external_id"]));
        Assert.Equal(("r2", "r2", "ext-2"), ((string?)sent[1]!["id"], (string?)sent[1]!["call_id"], (string?)sent[1]!["external_id"]));
    }

    [Fact]
    public async Task ACallSendsTheScopeAsHeaders()
    {
        var bobr = new FakeBobr();
        using var client = bobr.Client();
        await client.CallAsync(Ask with { Tenant = "t1", Entity = "e1", Unit = "u1", Session = "s1", Thinking = "max", Temperature = 0.2 }, Ct);

        var (_, auth, body, request) = bobr.Handler.Seen.First(s => s.Url == "http://bobr.test/v1/chat/completions");
        Assert.Equal("Bearer k", auth);
        foreach (var (name, value) in new[] { ("X-Bobr-Operation", "support.reply"), ("X-Bobr-Tenant", "t1"), ("X-Bobr-Entity", "e1"), ("X-Bobr-Unit", "u1"), ("X-Bobr-Session", "s1") })
        {
            Assert.Equal(value, request.Headers.GetValues(name).Single());
        }
        Assert.Equal("application/json", request.Content!.Headers.ContentType!.ToString());
        Assert.Equal(("xhigh", 0.2), ((string?)body!["reasoning_effort"], (double?)body["temperature"]));
        Assert.False(body.AsObject().ContainsKey("max_tokens"));
        Assert.Contains(bobr.Handler.Seen, s => s.Url == "http://bobr.test/admin/v1/resolve?operation=support.reply&type=chat&tenant=t1&entity=e1&unit=u1");
    }
}
