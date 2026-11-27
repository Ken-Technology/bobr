// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

using System.Diagnostics;
using System.Net;
using System.Text;
using System.Text.Json;
using System.Text.Json.Nodes;
using static Bobr.Tests.FallbackTests;

namespace Bobr.Tests;

// RulesTests covers what the shared cases cannot reach: errors (R4), when the gateway is down (R5), the timeout
// (R6), stream parsing (R3), cost (R9), usage (R10), the queue (R11), the config file (R12) and no retries (R13).
[Collection(TraceWarningsCollection.Name)]
public class RulesTests
{
    static CancellationToken Ct => TestContext.Current.CancellationToken;

    // FakeBobr is a fake bobr at http://bobr.test in front of the vendor at https://vendor.test: resolve answers
    // ResolvedBody (ResolvedJson unless a test sets it) after ResolveDelay, with its variant set to the query's variant
    // when it names one, as bobr answers; the chat route answers gateway(request), the ledger answers ledger(request),
    // and the vendor answers vendor(request), CompletionJson unless a test sets it.
    sealed class FakeBobr
    {
        public Func<HttpRequestMessage, CancellationToken, Task<HttpResponseMessage>> Gateway { get; set; } =
            (_, _) => Task.FromResult(FakeHandler.Json(CompletionJson, BobrHeaders));
        public Func<HttpRequestMessage, HttpResponseMessage> Ledger { get; set; } = _ => FakeHandler.Json("""{"inserted":0,"skipped":0}""");
        public Func<HttpRequestMessage, HttpResponseMessage> Vendor { get; set; } = _ => FakeHandler.Json(CompletionJson);
        public bool Up { get; set; } = true;
        public string ResolvedBody { get; set; } = ResolvedJson;
        public TimeSpan ResolveDelay { get; set; }
        public FakeHandler Handler { get; }

        public FakeBobr() => Handler = new FakeHandler((request, ct) =>
        {
            var url = request.RequestUri!.ToString();
            if (url.StartsWith("https://vendor.test/"))
            {
                return Task.FromResult(Vendor(request));
            }
            if (!Up)
            {
                throw new HttpRequestException("Connection refused");
            }
            if (url.Contains("/admin/v1/resolve"))
            {
                var variant = request.RequestUri!.Query.TrimStart('?').Split('&').Where(p => p.StartsWith("variant="))
                    .Select(p => Uri.UnescapeDataString(p["variant=".Length..])).FirstOrDefault();
                var body = ResolvedBody;
                if (variant is not null)
                {
                    var config = JsonNode.Parse(body)!.AsObject();
                    config["variant"] = variant;
                    body = config.ToJsonString();
                }
                return Task.Delay(ResolveDelay, ct).ContinueWith(_ => FakeHandler.Json(body), ct, TaskContinuationOptions.OnlyOnRanToCompletion, TaskScheduler.Default);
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
        Assert.Equal(0, bobr.Count("https://vendor.test/"));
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
        Assert.Equal(1, bobr.Count("https://vendor.test/"));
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
        Assert.Equal(0, bobr.Count("https://vendor.test/"));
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
        Assert.Equal(0, bobr.Count("https://vendor.test/"));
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
        Assert.Equal(("stream_error", "the stream ended before data: [DONE]", 200, "c1"), (e.Code, e.Message, e.Status, e.CallId));
    }

    [Fact]
    public async Task AStreamWhoseConnectionBreaksSaysWhy()
    {
        var cut = StreamBody[..StreamBody.IndexOf("data: [DONE]", StringComparison.Ordinal)];
        var bobr = new FakeBobr
        {
            Gateway = (_, _) =>
            {
                var response = new HttpResponseMessage(HttpStatusCode.OK) { Content = new StreamContent(new BreakingStream(Encoding.UTF8.GetBytes(cut))) };
                response.Content.Headers.ContentType = new("text/event-stream");
                foreach (var (name, value) in BobrHeaders)
                {
                    response.Headers.TryAddWithoutValidation(name, value);
                }
                return Task.FromResult(response);
            },
        };
        using var client = bobr.Client();

        var texts = new List<string>();
        var e = await Assert.ThrowsAsync<BobrException>(async () =>
        {
            await foreach (var ev in client.StreamAsync(Ask, Ct))
            {
                texts.Add(ev.Text!);
            }
        });
        Assert.Equal(("stream_error", "the stream broke before data: [DONE]: IOException: Connection reset by peer", 200, "c1"),
            (e.Code, e.Message, e.Status, e.CallId));
        Assert.Equal(["Hel", "lo ", "there"], texts);
    }

    [Fact]
    public async Task AStreamLineOver16MiBIsAStreamError()
    {
        var body = $"data: {new string('a', OpenAi.MaxLine)}\n\n" + StreamBody;
        var bobr = new FakeBobr { Gateway = Answer(HttpStatusCode.OK, body, "text/event-stream", BobrHeaders) };
        using var client = bobr.Client();

        var e = await Assert.ThrowsAsync<BobrException>(() => Collect(client.StreamAsync(Ask, Ct)));
        Assert.Equal(("stream_error", "a stream line is longer than 16 MiB", 200, "c1"), (e.Code, e.Message, e.Status, e.CallId));
    }

    [Fact]
    public async Task AStreamLineEndsAtLfCrLfOrCrInAnyRead()
    {
        // A line longer than one read, and with TrickleStream one byte per read, so every \r\n is split across two reads.
        var bytes = Encoding.UTF8.GetBytes("data: {\"n\":1}\r\ndata: {\"n\":2}\rdata: {\"n\":3}\n\r\n" +
            $"data: {{\"n\":\"{new string('b', 70_000)}\"}}\r\ndata: [DONE]\r\n");
        foreach (var body in new[] { new MemoryStream(bytes), new TrickleStream(bytes) })
        {
            var chunks = new List<JsonElement>();
            await foreach (var chunk in OpenAi.ReadSse(body, "c1", Ct))
            {
                chunks.Add(chunk);
            }
            Assert.Equal(["1", "2", "3", new string('b', 70_000)], chunks.Select(c => c.GetProperty("n").ToString()));
        }
    }

    // TrickleStream gives its bytes one at a time.
    sealed class TrickleStream(byte[] bytes) : MemoryStream(bytes)
    {
        public override int Read(byte[] buffer, int offset, int count) => base.Read(buffer, offset, Math.Min(count, 1));

        public override ValueTask<int> ReadAsync(Memory<byte> buffer, CancellationToken cancellationToken = default) =>
            base.ReadAsync(buffer[..Math.Min(buffer.Length, 1)], cancellationToken);
    }

    // BreakingStream gives its bytes, then throws the IOException of a connection that broke.
    sealed class BreakingStream(byte[] bytes) : MemoryStream(bytes)
    {
        public override int Read(byte[] buffer, int offset, int count)
        {
            var n = base.Read(buffer, offset, count);
            return n > 0 || count == 0 ? n : throw new IOException("Connection reset by peer");
        }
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
    public async Task TheRefreshAfterACallRunsInTheBackgroundWithTheCallsModel()
    {
        var bobr = new FakeBobr { ResolveDelay = TimeSpan.FromMilliseconds(500) };
        using var client = bobr.Client();
        await client.CallAsync(Ask with { Operation = "warm.up" }, Ct); // so the timed call below runs code already compiled
        await client.FlushAsync(Ct);

        var clock = Stopwatch.StartNew();
        Assert.Equal("gateway", (await client.CallAsync(Ask with { Model = "small-2" }, Ct)).Via);
        Assert.True(clock.ElapsedMilliseconds < 300, $"the call took {clock.ElapsedMilliseconds} ms: it waited for the refresh");
        Assert.Equal("gateway", (await client.CallAsync(Ask with { Model = "small-2" }, Ct)).Via);
        Assert.Equal(0, await client.FlushAsync(Ct));
        var resolves = bobr.Handler.Seen.Where(s => s.Url.StartsWith("http://bobr.test/admin/v1/resolve?operation=support.reply")).Select(s => s.Url);
        Assert.Equal(["http://bobr.test/admin/v1/resolve?operation=support.reply&type=chat&model=small-2&fallback=true"], resolves);

        bobr.Up = false; // after the flush the config is cached
        Assert.Equal("direct", (await client.CallAsync(Ask, Ct)).Via);
    }

    [Fact]
    public async Task TheRefreshAfterAStreamRunsInTheBackgroundWithTheCallsModel()
    {
        var bobr = new FakeBobr
        {
            Gateway = Answer(HttpStatusCode.OK, "data: {\"choices\":[{\"delta\":{\"content\":\"hi\"},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n", "text/event-stream", BobrHeaders),
        };
        using var client = bobr.Client();
        await foreach (var _ in client.StreamAsync(Ask with { Model = "small-2" }, Ct))
        {
        }
        Assert.Equal(0, await client.FlushAsync(Ct));
        Assert.Contains(bobr.Handler.Seen, s => s.Url == "http://bobr.test/admin/v1/resolve?operation=support.reply&type=chat&model=small-2&fallback=true");
        bobr.Up = false;
        Assert.Equal("direct", (await client.CallAsync(Ask, Ct)).Via);
    }

    // StalledContent is a body that sends nothing and never ends: a read of it ends only when its token is cancelled.
    sealed class StalledContent : HttpContent
    {
        protected override Task SerializeToStreamAsync(Stream stream, TransportContext? context) => Task.Delay(Timeout.Infinite);

        protected override Task SerializeToStreamAsync(Stream stream, TransportContext? context, CancellationToken cancellationToken) =>
            Task.Delay(Timeout.Infinite, cancellationToken);

        protected override bool TryComputeLength(out long length)
        {
            length = 0;
            return false;
        }
    }

    [Fact]
    public async Task TheClientsTimeoutBoundsTheWholeRefreshItsBodyReadIncluded()
    {
        var resolves = 0;
        var handler = new FakeHandler(request =>
        {
            if (request.RequestUri!.AbsolutePath == "/admin/v1/resolve")
            {
                Interlocked.Increment(ref resolves);
                return new HttpResponseMessage(HttpStatusCode.OK) { Content = new StalledContent() }; // the headers, then a body that never ends
            }
            return FakeHandler.Json(CompletionJson, BobrHeaders);
        });
        using var client = new BobrClient(new BobrOptions { Url = "http://bobr.test", Key = "k", Timeout = TimeSpan.FromMilliseconds(200) },
            new HttpClient(handler) { Timeout = Timeout.InfiniteTimeSpan });
        Assert.Equal("gateway", (await client.CallAsync(Ask, Ct)).Via);
        var flush = client.FlushAsync(Ct);
        Assert.True(await Task.WhenAny(flush, Task.Delay(TimeSpan.FromSeconds(2), Ct)) == flush, "flush still waits for the refresh after 2 s");
        Assert.Equal("gateway", (await client.CallAsync(Ask, Ct)).Via);
        await client.FlushAsync(Ct);
        Assert.Equal(2, resolves); // the stalled refresh no longer blocks the next one for its key
    }

    [Fact]
    public async Task TheRefreshTakesNoCancellationOfTheCalls()
    {
        var bobr = new FakeBobr { ResolveDelay = TimeSpan.FromMilliseconds(200) };
        using var client = bobr.Client();
        using var call = CancellationTokenSource.CreateLinkedTokenSource(Ct);
        Assert.Equal("gateway", (await client.CallAsync(Ask, call.Token)).Via);
        await call.CancelAsync(); // the caller gives up once the call returned
        Assert.Equal(0, await client.FlushAsync(Ct));
        bobr.Up = false; // the refresh still cached the config
        Assert.Equal("direct", (await client.CallAsync(Ask, Ct)).Via);
    }

    [Fact]
    public async Task ADirectCallsRowIsInTheQueueFileBeforeTheCallReturns()
    {
        var dir = Directory.CreateTempSubdirectory("bobr-sdk-test-");
        try
        {
            var path = Path.Combine(dir.FullName, "bobr-config.json");
            var bobr = new FakeBobr();
            using var client = bobr.Client(configPath: path);
            await client.ResolveAsync(new ResolveQuery { Operation = "support.reply" }, Ct);
            bobr.Up = false;
            var callId = (await client.CallAsync(Ask, Ct)).CallId;

            var text = await File.ReadAllTextAsync(path + ".queue", Ct);
            var rows = JsonNode.Parse(text)!.AsArray();
            Assert.Equal([callId], rows.Select(r => (string?)r!["id"]));
            Assert.Equal("ingest", (string?)rows[0]!["source"]);
            Assert.DoesNotContain("sk-a", text); // the file holds no key
            if (!OperatingSystem.IsWindows())
            {
                Assert.Equal(UnixFileMode.UserRead | UnixFileMode.UserWrite, File.GetUnixFileMode(path + ".queue"));
            }

            bobr.Up = true;
            Assert.Equal(0, await client.FlushAsync(Ct));
            Assert.Equal("[]", await File.ReadAllTextAsync(path + ".queue", Ct)); // the posted row left the file
            Assert.Equal(["bobr-config.json", "bobr-config.json.queue"], Directory.GetFiles(dir.FullName).Select(Path.GetFileName).Order()); // no temporary file left
        }
        finally
        {
            dir.Delete(recursive: true);
        }
    }

    [Fact]
    public async Task OfTwentyDirectCallsAtOnceEachOnesRowIsInTheQueueFileWhenItReturns()
    {
        var dir = Directory.CreateTempSubdirectory("bobr-sdk-test-");
        try
        {
            var path = Path.Combine(dir.FullName, "bobr-config.json");
            var bobr = new FakeBobr();
            using var client = bobr.Client(configPath: path);
            await client.ResolveAsync(new ResolveQuery { Operation = "support.reply" }, Ct);
            bobr.Up = false;
            var ids = await Task.WhenAll(Enumerable.Range(0, 20).Select(_ => Task.Run(async () =>
            {
                var callId = (await client.CallAsync(Ask, Ct)).CallId;
                var rows = JsonNode.Parse(await File.ReadAllTextAsync(path + ".queue", Ct))!.AsArray();
                Assert.Contains(callId, rows.Select(r => (string?)r!["id"]));
                return callId;
            }, Ct)));
            Assert.Equal(20, ids.Distinct().Count());
        }
        finally
        {
            dir.Delete(recursive: true);
        }
    }

    [Fact]
    public async Task AClientBuiltOnAQueueFileOfTwoRowsHasThemPending()
    {
        var dir = Directory.CreateTempSubdirectory("bobr-sdk-test-");
        try
        {
            var path = Path.Combine(dir.FullName, "bobr-config.json");
            await WriteQueueFile(path + ".queue", """[{"id":"r1","source":"ingest"},{"id":"r2","source":"ingest"}]""");
            var bobr = new FakeBobr { Up = false };
            using var client = bobr.Client(configPath: path);
            Assert.Equal(2, await client.FlushAsync(Ct));

            bobr.Up = true;
            Assert.Equal(0, await client.FlushAsync(Ct));
            Assert.Equal(["r1", "r2"], bobr.Handler.Seen[^1].Body!["calls"]!.AsArray().Select(r => (string?)r!["id"]));
            Assert.Equal("[]", await File.ReadAllTextAsync(path + ".queue", Ct));
        }
        finally
        {
            dir.Delete(recursive: true);
        }
    }

    [Fact]
    public async Task AQueueFileThatIsNotAnArrayIsIgnoredAndOneOf1001RowsKeepsTheNewest1000()
    {
        var dir = Directory.CreateTempSubdirectory("bobr-sdk-test-");
        try
        {
            var path = Path.Combine(dir.FullName, "bobr-config.json");
            foreach (var bad in new[] { "not json", """{"id":"r1"}""", "null" })
            {
                await WriteQueueFile(path + ".queue", bad);
                using var client = new FakeBobr { Up = false }.Client(configPath: path);
                Assert.Equal(0, await client.FlushAsync(Ct));
            }
            if (!OperatingSystem.IsWindows())
            {
                await WriteQueueFile(path + ".queue", """[{"id":"r1"}]""");
                File.SetUnixFileMode(path + ".queue", UnixFileMode.UserRead | UnixFileMode.UserWrite | UnixFileMode.OtherWrite); // 0602
                using var client = new FakeBobr { Up = false }.Client(configPath: path);
                Assert.Equal(0, await client.FlushAsync(Ct)); // a file other users may write is ignored
            }

            await WriteQueueFile(path + ".queue", "[" + string.Join(",", Enumerable.Range(0, 1001).Select(i => $$"""{"id":"r{{i}}"}""")) + "]");
            var bobr = new FakeBobr();
            var posted = new List<string>();
            bobr.Ledger = _ =>
            {
                posted.AddRange(bobr.Handler.Seen[^1].Body!["calls"]!.AsArray().Select(r => (string)r!["id"]!));
                return FakeHandler.Json("""{"inserted":100,"skipped":0}""");
            };
            using var restarted = bobr.Client(configPath: path);
            Assert.Equal(0, await restarted.FlushAsync(Ct));
            Assert.Equal(1000, posted.Count);
            Assert.Equal("r1", posted[0]); // the oldest was dropped
        }
        finally
        {
            dir.Delete(recursive: true);
        }
    }

    // WriteQueueFile writes a queue file as the SDK does, mode 0600.
    static async Task WriteQueueFile(string path, string text)
    {
        await File.WriteAllTextAsync(path, text, Ct);
        if (!OperatingSystem.IsWindows())
        {
            File.SetUnixFileMode(path, UnixFileMode.UserRead | UnixFileMode.UserWrite);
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
        // The SDKs price chat only: unit, modality and counted cases are the gateway's.
        string[] skipKeys = ["audio_input_tokens", "image_input_tokens", "audio_output_tokens", "image_output_tokens", "units_counted"];
        foreach (var c in file.GetProperty("cases").EnumerateArray())
        {
            var u = c.GetProperty("usage");
            if (u.TryGetProperty("units", out _) || u.TryGetProperty("vendor_cost_usd", out var vc) && vc.ValueKind != JsonValueKind.Null ||
                skipKeys.Any(k => u.TryGetProperty(k, out var v) && v.ValueKind != JsonValueKind.Null))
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
        await client.FlushAsync(Ct); // waits for the refresh the call started
        Assert.Contains(bobr.Handler.Seen, s => s.Url == "http://bobr.test/admin/v1/resolve?operation=support.reply&type=chat&tenant=t1&entity=e1&fallback=true");
    }

    [Fact]
    public async Task ResolveAsksForTheNamedVariantElseTheStableOne()
    {
        var bobr = new FakeBobr();
        using var client = bobr.Client();
        await client.CallAsync(Ask with { Unit = "u1" }, Ct);
        await client.FlushAsync(Ct); // waits for the refresh the call started
        await client.CallAsync(Ask with { Unit = "u1", Variant = "cand" }, Ct);
        await client.FlushAsync(Ct);

        // A resolve never sends the unit; a named variant has its own cache entry, so it is resolved too.
        var resolves = bobr.Handler.Seen.Where(s => s.Url.StartsWith("http://bobr.test/admin/v1/resolve")).Select(s => s.Url).ToList();
        Assert.Equal(
            ["http://bobr.test/admin/v1/resolve?operation=support.reply&type=chat&fallback=true",
             "http://bobr.test/admin/v1/resolve?operation=support.reply&type=chat&variant=cand"],
            resolves);
        var calls = bobr.Handler.Seen.Where(s => s.Url == "http://bobr.test/v1/chat/completions").Select(s => s.Request).ToList();
        Assert.False(calls[0].Headers.Contains("X-Bobr-Variant"));
        Assert.Equal("cand", calls[1].Headers.GetValues("X-Bobr-Variant").Single());

        bobr.Up = false;
        var cand = await client.CallAsync(Ask with { Unit = "u1", Variant = "cand" }, Ct);
        Assert.Equal(("direct", "cand"), (cand.Via, cand.Variant));
        var stable = await client.CallAsync(Ask with { Unit = "u1" }, Ct);
        Assert.Equal(("direct", "default"), (stable.Via, stable.Variant));
        var e = await Assert.ThrowsAsync<BobrException>(() => client.CallAsync(Ask with { Variant = "b" }, Ct));
        Assert.Equal(("gateway_unreachable", 0), (e.Code, e.Status));
        Assert.EndsWith("no config is cached for operation support.reply (variant \"b\")", e.Message); // not the stable config's miss
        Assert.Equal(2, bobr.Count("https://vendor.test/"));

        // Variant goes through the printable-ASCII check of the other scope headers, before anything is sent.
        await Assert.ThrowsAsync<ArgumentException>(() => client.CallAsync(Ask with { Variant = "c\nand" }, Ct));
        Assert.Equal(2, bobr.Count("https://vendor.test/"));
    }

    [Fact]
    public async Task NoDirectFallbackIsNeverCalledDirectly()
    {
        var config = JsonNode.Parse(ResolvedJson)!.AsObject();
        config["no_direct_fallback"] = true;
        var bobr = new FakeBobr { ResolvedBody = config.ToJsonString() };
        using var client = bobr.Client();
        Assert.True((await client.ResolveAsync(new ResolveQuery { Operation = "support.reply" }, Ct)).NoDirectFallback);
        bobr.Up = false;

        var e = await Assert.ThrowsAsync<BobrException>(() => client.CallAsync(Ask, Ct));
        Assert.Equal(("gateway_unreachable", 0), (e.Code, e.Status));
        Assert.Contains("says no_direct_fallback", e.Message);
        e = await Assert.ThrowsAsync<BobrException>(() => Collect(client.StreamAsync(Ask, Ct)));
        Assert.Equal(("gateway_unreachable", 0), (e.Code, e.Status));
        Assert.Contains("says no_direct_fallback", e.Message);
        Assert.Equal(0, bobr.Count("https://vendor.test/"));

        bobr.Up = true;
        Assert.Equal(0, await client.FlushAsync(Ct));
        Assert.Equal(0, bobr.Count("http://bobr.test/v1/ledger/calls")); // no row was queued
    }

    const string TraceParent = "00-4bf92f3577b34da6a3ce929d0e0e4736-00f067aa0ba902b7-01";

    [Fact]
    public async Task ACallSendsTheRunAndTraceParent()
    {
        var bobr = new FakeBobr();
        using var client = bobr.Client();
        await client.CallAsync(Ask with { Run = "r1", TraceParent = TraceParent }, Ct);
        await client.CallAsync(Ask, Ct);

        var calls = bobr.Handler.Seen.Where(s => s.Url == "http://bobr.test/v1/chat/completions").Select(s => s.Request).ToList();
        Assert.Equal(2, calls.Count);
        Assert.Equal("r1", calls[0].Headers.GetValues("X-Bobr-Run").Single());
        Assert.Equal(TraceParent, calls[0].Headers.GetValues("traceparent").Single());
        Assert.False(calls[1].Headers.Contains("X-Bobr-Run"));
        Assert.False(calls[1].Headers.Contains("traceparent"));

        // Both go through the printable-ASCII check of the other scope headers, before anything is sent.
        await Assert.ThrowsAsync<ArgumentException>(() => client.CallAsync(Ask with { Run = "r\n1" }, Ct));
        await Assert.ThrowsAsync<ArgumentException>(() => client.CallAsync(Ask with { TraceParent = "00-é" }, Ct));
        Assert.Equal(2, bobr.Count("http://bobr.test/v1/chat/completions"));
    }

    [Theory]
    [InlineData("http://vendor.test/v1", "http://vendor.test")]
    [InlineData("http://10.0.0.5/v1", "http://10.0.0.5")]
    [InlineData("http://[::2]/v1", "http://[::2]")]
    public async Task AVendorKeyGoesOnlyOverHttpsOrToALoopbackAddress(string baseUrl, string origin)
    {
        var bobr = new FakeBobr { ResolvedBody = ResolvedJson.Replace("https://vendor.test/v1/", baseUrl) };
        using var client = bobr.Client();
        await client.ResolveAsync(new ResolveQuery { Operation = "support.reply" }, Ct);
        bobr.Up = false;

        var e = await Assert.ThrowsAsync<BobrException>(() => client.CallAsync(Ask, Ct));
        Assert.Equal(("gateway_unreachable", 0), (e.Code, e.Status));
        Assert.EndsWith($"the SDK sends a vendor key only over https or to a loopback address, and the endpoint of vendor fake-a is {origin}", e.Message);
        Assert.DoesNotContain(bobr.Handler.Seen, s => !s.Url.StartsWith("http://bobr.test/")); // the key went nowhere

        bobr.Up = true;
        Assert.Equal(0, await client.FlushAsync(Ct));
        Assert.Equal(0, bobr.Count("http://bobr.test/v1/ledger/calls")); // no row was queued
    }

    [Theory]
    [InlineData("https://vendor.test/v1")]
    [InlineData("http://localhost:9/v1")]
    [InlineData("http://127.0.0.2:9/v1")]
    [InlineData("http://[::1]:9/v1")]
    public void AVendorKeyMayGoOverHttpsOrToALoopbackAddress(string baseUrl)
    {
        var config = Resolved.Parse(JsonSerializer.Deserialize<JsonElement>(ResolvedJson.Replace("https://vendor.test/v1/", baseUrl)));
        var target = Direct.Plan(config, new Dictionary<string, string> { ["fake-a"] = "sk-a" }, Ask, "down");
        Assert.Equal(("fake-a", baseUrl), (target.Vendor, target.Endpoint.BaseUrl));
    }

    [Fact]
    public void NoCachedConfigNamesTheScopeItWasLookedUpFor()
    {
        var keys = new Dictionary<string, string> { ["fake-a"] = "sk-a" };
        var e = Assert.Throws<BobrException>(() => Direct.Plan(null, keys, Ask, "down"));
        Assert.Equal(("gateway_unreachable", "the gateway is down (down) and no config is cached for operation support.reply"), (e.Code, e.Message));

        var scoped = Ask with { Tenant = "t1", Entity = "e1", Variant = "cand", Pick = "alt-1", Privacy = new PrivacyNeed { Zdr = true } };
        e = Assert.Throws<BobrException>(() => Direct.Plan(null, keys, scoped, "down"));
        Assert.EndsWith("no config is cached for operation support.reply (tenant \"t1\", entity \"e1\", variant \"cand\", pick \"alt-1\", privacy \"zdr\")", e.Message);
    }

    [Theory]
    [InlineData("not a url")]
    [InlineData("ftp://vendor.test/v1")]
    [InlineData("/v1")] // an absolute file URI to .NET on Unix
    [InlineData("https://u:p@vendor.test/v1")] // a user name and password, which the message must not print
    public void ABaseUrlThatIsNotAnHttpUrlIsGatewayUnreachable(string baseUrl)
    {
        var config = Resolved.Parse(JsonSerializer.Deserialize<JsonElement>(ResolvedJson.Replace("https://vendor.test/v1/", baseUrl)));
        var e = Assert.Throws<BobrException>(() => Direct.Plan(config, new Dictionary<string, string> { ["fake-a"] = "sk-a" }, Ask, "down"));
        Assert.Equal(("gateway_unreachable", 0), (e.Code, e.Status));
        Assert.EndsWith("the cached config's endpoint for vendor fake-a is not a valid http or https URL", e.Message);
        Assert.DoesNotContain("p@", e.Message);
    }

    [Fact]
    public async Task TheDirectRowCarriesRunAndTraceId()
    {
        var bobr = new FakeBobr();
        using var client = bobr.Client();
        await client.ResolveAsync(new ResolveQuery { Operation = "support.reply" }, Ct);
        bobr.Up = false;
        var tagged = await client.CallAsync(Ask with { Run = "r1", TraceParent = TraceParent }, Ct);
        var zeroTrace = await client.CallAsync(Ask with { TraceParent = "00-00000000000000000000000000000000-00f067aa0ba902b7-01" }, Ct);
        bobr.Up = true;
        Assert.Equal(0, await client.FlushAsync(Ct));

        var rows = bobr.Handler.Seen.Where(s => s.Url == "http://bobr.test/v1/ledger/calls").SelectMany(s => s.Body!["calls"]!.AsArray()).ToList();
        Assert.Equal(2, rows.Count);
        Assert.Equal((tagged.CallId, "r1", "4bf92f3577b34da6a3ce929d0e0e4736"), ((string?)rows[0]!["id"], (string?)rows[0]!["run"], (string?)rows[0]!["trace_id"]));
        Assert.Equal(zeroTrace.CallId, (string?)rows[1]!["id"]);
        Assert.False(rows[1]!.AsObject().ContainsKey("run"));
        Assert.Equal(zeroTrace.CallId.Replace("-", ""), (string?)rows[1]!["trace_id"]);
    }

    [Fact]
    public async Task ADirectCallNamingAVariantHasVariantForced()
    {
        var bobr = new FakeBobr();
        using var client = bobr.Client();
        await client.ResolveAsync(new ResolveQuery { Operation = "support.reply", Variant = "cand" }, Ct);
        await client.ResolveAsync(new ResolveQuery { Operation = "support.reply" }, Ct);
        bobr.Up = false;
        var named = await client.CallAsync(Ask with { Variant = "cand" }, Ct);
        var drawn = await client.CallAsync(Ask, Ct);
        bobr.Up = true;
        Assert.Equal(0, await client.FlushAsync(Ct));

        var rows = bobr.Handler.Seen.Where(s => s.Url == "http://bobr.test/v1/ledger/calls").SelectMany(s => s.Body!["calls"]!.AsArray()).ToList();
        Assert.Equal(2, rows.Count);
        Assert.Equal((named.CallId, "cand", true), ((string?)rows[0]!["id"], (string?)rows[0]!["variant"], (bool?)rows[0]!["variant_forced"]));
        Assert.Equal((drawn.CallId, "default"), ((string?)rows[1]!["id"], (string?)rows[1]!["variant"]));
        Assert.False(rows[1]!.AsObject().ContainsKey("variant_forced"));
    }

    const string CallIdHex = "0190a0b1c2d37e4f8a9b0c1d2e3f4a5b";

    [Theory]
    [InlineData(TraceParent, "4bf92f3577b34da6a3ce929d0e0e4736")]
    [InlineData("00-4BF92F3577B34DA6A3CE929D0E0E4736-00F067AA0BA902B7-01", CallIdHex)] // uppercase hex
    [InlineData("01-4bf92f3577b34da6a3ce929d0e0e4736-00f067aa0ba902b7-01", CallIdHex)] // version 01
    [InlineData("00-00000000000000000000000000000000-00f067aa0ba902b7-01", CallIdHex)] // an all-zero trace id
    [InlineData("00-4bf92f3577b34da6a3ce929d0e0e4736-0000000000000000-01", CallIdHex)] // an all-zero parent id
    [InlineData("00-4bf92f3577b34da6a3ce929d0e0e4736-00f067aa0ba902b7-0", CallIdHex)] // 54 characters
    [InlineData(null, CallIdHex)]
    [InlineData(TraceParent + "\n", CallIdHex)] // $ would match before the newline; \z does not
    public void TheTraceIdComesFromAValidTraceParentElseTheCallId(string? traceparent, string want) =>
        Assert.Equal(want, Direct.TraceId(traceparent, "0190a0b1-c2d3-7e4f-8a9b-0c1d2e3f4a5b"));

    [Fact]
    public async Task UnknownValuesAreReadAsStrings()
    {
        var config = JsonNode.Parse(ResolvedJson)!.AsObject();
        config["experiment"] = "e1";
        config["model"]!["route"]![0]!["vendors"]![0]!["lane"] = "flex";
        config["model"]!["price"]!["unit_kind"] = "page";
        config["vendors"]!["fake-z"] = new JsonObject { ["adapter"] = "gemini", ["base_url"] = "https://vendor-z.test/v1" };
        var bobr = new FakeBobr { ResolvedBody = config.ToJsonString() };
        using var client = bobr.Client();

        var resolved = await client.ResolveAsync(new ResolveQuery { Operation = "support.reply" }, Ct);
        Assert.Equal("e1", resolved.Raw.GetProperty("experiment").GetString());
        Assert.Equal("flex", resolved.Raw.GetProperty("model").GetProperty("route")[0].GetProperty("vendors")[0].GetProperty("lane").GetString());
        Assert.Equal("page", resolved.Raw.GetProperty("model").GetProperty("price").GetProperty("unit_kind").GetString());
        Assert.Equal("gemini", resolved.Vendors["fake-z"].Adapter);
        Assert.Equal(("fake-a", 1.0, 2.0), (resolved.Model.Route[0].Vendors[0].Vendor, resolved.Model.Price!.Input, resolved.Model.Price.Output));

        bobr.Up = false;
        var result = await client.CallAsync(Ask, Ct);
        Assert.Equal(("direct", "fake-a"), (result.Via, result.Vendor));
        Assert.Equal(1, bobr.Count("https://vendor.test/"));

        bobr.Up = true;
        bobr.Gateway = Answer(HttpStatusCode.BadRequest, """{"error":{"code":"some_new_kind","message":"new"}}""", "application/json", ("X-Bobr-Call-Id", "c9"));
        var e = await Assert.ThrowsAsync<BobrException>(() => client.CallAsync(Ask, Ct));
        Assert.Equal(("some_new_kind", "new", 400, "c9"), (e.Code, e.Message, e.Status, e.CallId));
    }

    // Posted is every row the client posted to the ledger, in order.
    static List<JsonNode> Posted(FakeBobr bobr) =>
        bobr.Handler.Seen.Where(s => s.Url == "http://bobr.test/v1/ledger/calls").SelectMany(s => s.Body!["calls"]!.AsArray()).Select(r => r!).ToList();

    // UnknownCharset is an error answer whose Content-Type names a charset .NET does not know, as a proxy may send.
    static HttpResponseMessage UnknownCharset(HttpStatusCode status, params (string, string)[] headers)
    {
        var response = FakeHandler.Answer(status, """{"error":{"code":"limited","message":"busy"}}""", "application/json", headers);
        response.Content.Headers.Remove("Content-Type");
        response.Content.Headers.TryAddWithoutValidation("Content-Type", "application/json; charset=nope");
        return response;
    }

    [Fact]
    public async Task AnErrorInAnUnknownCharsetIsABobrException()
    {
        var bobr = new FakeBobr { Gateway = (_, _) => Task.FromResult(UnknownCharset(HttpStatusCode.BadRequest, ("X-Bobr-Call-Id", "c9"))) };
        using var client = bobr.Client();
        var e = await Assert.ThrowsAsync<BobrException>(() => client.CallAsync(Ask, Ct));
        Assert.Equal(("http_400", 400, "c9"), (e.Code, e.Status, e.CallId));

        // From a vendor called directly, the same answer is a vendor_error, and its row is queued.
        await client.ResolveAsync(new ResolveQuery { Operation = "support.reply" }, Ct);
        bobr.Up = false;
        bobr.Vendor = _ => UnknownCharset(HttpStatusCode.TooManyRequests);
        e = await Assert.ThrowsAsync<BobrException>(() => client.CallAsync(Ask, Ct));
        Assert.Equal(("vendor_error", 429), (e.Code, e.Status));
        Assert.Equal(1, await client.FlushAsync(Ct));
    }

    [Fact]
    public void AKeyThatIsNotPrintableAsciiThrowsWhenTheClientIsBuilt()
    {
        // .NET would refuse it only when it sends, which the client would read as the gateway being down.
        var e = Assert.Throws<ArgumentException>(() => new BobrClient(new BobrOptions { Url = "http://bobr.test", Key = "bobr_ké" }));
        Assert.Contains("printable ASCII", e.Message);
    }

    [Theory]
    [InlineData("[]")]
    [InlineData("\"x\"")]
    [InlineData("null")]
    public async Task A200ThatIsNotAJsonObjectIsBadResponse(string body)
    {
        var bobr = new FakeBobr { Gateway = Answer(HttpStatusCode.OK, body, "application/json", BobrHeaders) };
        using var client = bobr.Client();
        var e = await Assert.ThrowsAsync<BobrException>(() => client.CallAsync(Ask, Ct));
        Assert.Equal(("bad_response", 200, "c1"), (e.Code, e.Status, e.CallId));

        // From a vendor called directly, it is a vendor_error, and the queued row is an error, not ok at 0 USD.
        await client.ResolveAsync(new ResolveQuery { Operation = "support.reply" }, Ct);
        bobr.Up = false;
        bobr.Vendor = _ => FakeHandler.Json(body);
        e = await Assert.ThrowsAsync<BobrException>(() => client.CallAsync(Ask, Ct));
        Assert.Equal(("vendor_error", 200), (e.Code, e.Status));
        bobr.Up = true;
        Assert.Equal(0, await client.FlushAsync(Ct));
        var row = Posted(bobr).Single();
        Assert.Equal(("error", "server_error", 200), ((string?)row["status"], (string?)row["error_kind"], (int?)row["http_status"]));
    }

    static int FreePort()
    {
        var probe = new System.Net.Sockets.TcpListener(IPAddress.Loopback, 0);
        probe.Start();
        var port = ((IPEndPoint)probe.LocalEndpoint).Port;
        probe.Stop();
        return port;
    }

    [Fact]
    public async Task TheClientsOwnHttpClientNeverFollowsARedirect()
    {
        var root = $"http://127.0.0.1:{FreePort()}/";
        using var listener = new HttpListener();
        listener.Prefixes.Add(root);
        listener.Start();
        var seen = new List<string>();
        var serving = Task.Run(async () =>
        {
            while (true)
            {
                HttpListenerContext context;
                try
                {
                    context = await listener.GetContextAsync();
                }
                catch (Exception)
                {
                    return; // the listener stopped
                }
                lock (seen)
                {
                    seen.Add($"{context.Request.HttpMethod} {context.Request.Url!.AbsolutePath}");
                }
                await context.Request.InputStream.CopyToAsync(Stream.Null, Ct);
                context.Response.StatusCode = 307;
                context.Response.RedirectLocation = root + "elsewhere";
                context.Response.Close();
            }
        }, Ct);

        using (var client = new BobrClient(new BobrOptions { Url = root, Key = "k", Timeout = TimeSpan.FromSeconds(10) }))
        {
            var e = await Assert.ThrowsAsync<BobrException>(() => client.CallAsync(Ask, Ct));
            Assert.Equal(("http_307", 307), (e.Code, e.Status));
        }
        listener.Stop();
        await serving;
        lock (seen)
        {
            Assert.Equal(["POST /v1/chat/completions"], seen); // R13: sent once, and nothing went to the new location
        }
    }

    [Fact]
    public async Task AConfigFileKeyOfAnOlderFormIsDropped()
    {
        var dir = Directory.CreateTempSubdirectory("bobr-sdk-test-");
        try
        {
            var path = Path.Combine(dir.FullName, "bobr-config.json");
            var at = DateTimeOffset.UtcNow.ToUnixTimeMilliseconds();
            var file = new JsonObject();
            foreach (var key in new[] { "support.reply\0\0", "support.other\0\0\0", "support.other\0\0\0\0alt-1\0zdr" })
            {
                file[key] = new JsonObject { ["resolved"] = JsonNode.Parse(ResolvedJson), ["at"] = at };
            }
            File.WriteAllText(path, file.ToJsonString());
            if (!OperatingSystem.IsWindows())
            {
                File.SetUnixFileMode(path, UnixFileMode.UserRead | UnixFileMode.UserWrite);
            }

            var bobr = new FakeBobr();
            using (var client = bobr.Client(configPath: path))
            {
                await client.ResolveAsync(new ResolveQuery { Operation = "support.reply" }, Ct); // writes the file again
            }

            // The three-value key of an older SDK never matches a lookup, so it is not kept; four and six values are.
            var keys = JsonNode.Parse(File.ReadAllText(path))!.AsObject().Select(p => p.Key).Order(StringComparer.Ordinal);
            Assert.Equal(["support.other\0\0\0", "support.other\0\0\0\0alt-1\0zdr", "support.reply\0\0\0"], keys);
        }
        finally
        {
            dir.Delete(recursive: true);
        }
    }

    [Fact]
    public async Task AConfigFileOthersMayUseIsIgnored()
    {
        if (OperatingSystem.IsWindows())
        {
            Assert.Skip("file modes are Unix only");
            return;
        }
        var dir = Directory.CreateTempSubdirectory("bobr-sdk-test-");
        try
        {
            var path = Path.Combine(dir.FullName, "bobr-config.json");
            var bobr = new FakeBobr();
            using (var client = bobr.Client(configPath: path))
            {
                await client.ResolveAsync(new ResolveQuery { Operation = "support.reply" }, Ct);
            }
            File.SetUnixFileMode(path, UnixFileMode.UserRead | UnixFileMode.UserWrite | UnixFileMode.GroupRead | UnixFileMode.OtherRead); // 0644

            bobr.Up = false;
            using var restarted = bobr.Client(configPath: path);
            var e = await Assert.ThrowsAsync<BobrException>(() => restarted.CallAsync(Ask, Ct));
            Assert.Equal("gateway_unreachable", e.Code);
            Assert.Contains("no config is cached", e.Message);
            Assert.Equal(0, bobr.Count("https://vendor.test/"));
        }
        finally
        {
            dir.Delete(recursive: true);
        }
    }

    [Fact]
    public async Task AMaxTokensOf0IsNotSent()
    {
        var bobr = new FakeBobr();
        using var client = bobr.Client();
        await client.CallAsync(Ask with { MaxTokens = 0 }, Ct);
        var body = bobr.Handler.Seen.First(s => s.Url == "http://bobr.test/v1/chat/completions").Body!.AsObject();
        Assert.False(body.ContainsKey("max_tokens"));
    }

    [Fact]
    public async Task TheDirectCallUsesTheKeyHeaderTheMaxTokensFieldAndTheRegistrysTemperature()
    {
        var config = JsonNode.Parse(ResolvedJson)!.AsObject();
        config["settings"]!["temperature"] = 0.3;
        config["vendors"]!["fake-a"]!["key_header"] = "x-api-key";
        config["vendors"]!["fake-a"]!["max_tokens_field"] = "max_completion_tokens";
        var bobr = new FakeBobr { ResolvedBody = config.ToJsonString() };
        using var client = bobr.Client();
        await client.ResolveAsync(new ResolveQuery { Operation = "support.reply" }, Ct);
        bobr.Up = false;

        Assert.Equal("direct", (await client.CallAsync(Ask with { Temperature = 0.9, MaxTokens = 9 }, Ct)).Via);
        var (url, auth, body, request) = bobr.Handler.Seen[^1];
        Assert.Equal("https://vendor.test/v1/chat/completions", url);
        Assert.Null(auth); // R8 step 5: the key goes under key_header only
        Assert.Equal("sk-a", request.Headers.GetValues("x-api-key").Single());
        Assert.Equal((512, 0.3), ((int?)body!["max_completion_tokens"], (double?)body["temperature"])); // the registry wins
        Assert.False(body.AsObject().ContainsKey("max_tokens"));
    }

    [Fact]
    public async Task AFirstVendorWhoseAdapterIsNotOpenAiIsGatewayUnreachable()
    {
        var bobr = new FakeBobr { ResolvedBody = ResolvedJson.Replace("\"adapter\":\"openai\"", "\"adapter\":\"anthropic\"") };
        using var client = bobr.Client();
        await client.ResolveAsync(new ResolveQuery { Operation = "support.reply" }, Ct);
        bobr.Up = false;

        var e = await Assert.ThrowsAsync<BobrException>(() => client.CallAsync(Ask, Ct));
        Assert.Equal(("gateway_unreachable", 0), (e.Code, e.Status));
        Assert.Contains("cannot call the anthropic adapter of vendor fake-a directly", e.Message);
        Assert.Equal(0, bobr.Count("https://vendor.test/"));
        bobr.Up = true;
        Assert.Equal(0, await client.FlushAsync(Ct));
        Assert.Equal(0, bobr.Count("http://bobr.test/v1/ledger/calls")); // no row was queued
    }

    [Fact]
    public async Task TheRouteVendorsPriceReplacesTheModelsOnTheQueuedRow()
    {
        var config = JsonNode.Parse(ResolvedJson)!.AsObject();
        config["model"]!["route"]![0]!["vendors"]![0]!["price"] = new JsonObject { ["input"] = 3, ["cache_read"] = 1, ["output"] = 4 };
        var bobr = new FakeBobr { ResolvedBody = config.ToJsonString() };
        using var client = bobr.Client();
        await client.ResolveAsync(new ResolveQuery { Operation = "support.reply" }, Ct);
        bobr.Up = false;

        var result = await client.CallAsync(Ask, Ct);
        Assert.Equal(0.000052, result.CostUsd!.Value, 12); // (10*3 + 2*1 + 5*4) / 1e6, not the model's 0.000022
        bobr.Up = true;
        Assert.Equal(0, await client.FlushAsync(Ct));
        var row = Posted(bobr).Single();
        Assert.Equal((0.000052, "price_table"), ((double)row["cost_usd"]!, (string?)row["cost_source"]));
    }

    [Theory]
    [InlineData(429, "", "rate_limit")]
    [InlineData(401, "", "auth")]
    [InlineData(403, "", "auth")]
    [InlineData(404, "", "unavailable")]
    [InlineData(400, """{"error":{"code":"context_length_exceeded","message":"too long"}}""", "context_length")]
    [InlineData(400, """{"error":{"code":"invalid_value","message":"bad"}}""", "bad_request")]
    [InlineData(422, "", "bad_request")]
    [InlineData(500, "", "server_error")]
    [InlineData(503, "", "server_error")]
    public async Task AVendorErrorIsQueuedWithItsKindAndStatus(int status, string body, string kind)
    {
        Assert.Equal(kind, Direct.ErrorKind(status, body));
        var bobr = new FakeBobr { Vendor = _ => FakeHandler.Answer((HttpStatusCode)status, body, "application/json") };
        using var client = bobr.Client();
        await client.ResolveAsync(new ResolveQuery { Operation = "support.reply" }, Ct);
        bobr.Up = false;

        var e = await Assert.ThrowsAsync<BobrException>(() => client.CallAsync(Ask, Ct));
        Assert.Equal(("vendor_error", status), (e.Code, e.Status));
        bobr.Up = true;
        Assert.Equal(0, await client.FlushAsync(Ct));
        var row = Posted(bobr).Single();
        Assert.Equal(("error", kind, status, "none"), ((string?)row["status"], (string?)row["error_kind"], (int?)row["http_status"], (string?)row["cost_source"]));
    }

    [Fact]
    public async Task ARowTheLedgerRefusesIsDroppedAndTheRestPostedAgain()
    {
        var bobr = new FakeBobr();
        using var client = bobr.Client();
        await client.ResolveAsync(new ResolveQuery { Operation = "support.reply" }, Ct);
        bobr.Up = false;
        var ids = new List<string>();
        for (var i = 0; i < 3; i++)
        {
            ids.Add((await client.CallAsync(Ask, Ct)).CallId);
        }

        bobr.Up = true;
        var batches = new List<List<string>>();
        bobr.Ledger = _ =>
        {
            var sent = bobr.Handler.Seen[^1].Body!["calls"]!.AsArray().Select(r => (string)r!["id"]!).ToList();
            batches.Add(sent);
            var bad = sent.IndexOf(ids[1]);
            return bad < 0
                ? FakeHandler.Json("""{"inserted":2,"skipped":0}""")
                : FakeHandler.Answer(HttpStatusCode.BadRequest, $$$"""{"error":{"code":"invalid","message":"calls[{{{bad}}}]: unit_key is longer than 256 bytes"}}""", "application/json");
        };
        Assert.Equal(0, await client.FlushAsync(Ct));
        Assert.Equal(2, batches.Count);
        Assert.Equal(ids, batches[0]);
        Assert.Equal([ids[0], ids[2]], batches[1]); // only row 1 was dropped
    }

    [Fact]
    public async Task AnyOther400DropsThatRequestsRowsAndA5xxOrA429KeepsThem()
    {
        var bobr = new FakeBobr();
        using var client = bobr.Client();
        await client.ResolveAsync(new ResolveQuery { Operation = "support.reply" }, Ct);
        bobr.Up = false;
        for (var i = 0; i < 101; i++)
        {
            await client.CallAsync(Ask, Ct);
        }

        bobr.Up = true;
        foreach (var status in new[] { HttpStatusCode.InternalServerError, HttpStatusCode.TooManyRequests })
        {
            bobr.Ledger = _ => FakeHandler.Answer(status, """{"error":{"code":"x","message":"calls[0]: x"}}""", "application/json");
            Assert.Equal(101, await client.FlushAsync(Ct));
        }

        var batches = new List<int>();
        bobr.Ledger = _ =>
        {
            batches.Add(bobr.Handler.Seen[^1].Body!["calls"]!.AsArray().Count);
            return batches.Count == 1
                ? FakeHandler.Answer(HttpStatusCode.BadRequest, """{"error":{"code":"invalid","message":"the body is not valid JSON"}}""", "application/json")
                : FakeHandler.Json("""{"inserted":1,"skipped":0}""");
        };
        Assert.Equal(0, await client.FlushAsync(Ct));
        Assert.Equal([100, 1], batches); // the first request's 100 rows were dropped, the last one posted
    }

    // ScoreWarnings records the score warning lines Trace writes while it listens. The class runs in the trace
    // warnings collection, so no other test writes a warning while it listens.
    sealed class ScoreWarnings : TraceListener
    {
        readonly List<string> _lines = [];

        public ScoreWarnings() => Trace.Listeners.Add(this);

        public List<string> Lines
        {
            get
            {
                lock (_lines)
                {
                    return [.. _lines];
                }
            }
        }

        public override void TraceEvent(TraceEventCache? eventCache, string source, TraceEventType eventType, int id, string? format, params object?[]? args)
        {
            var line = args is null || format is null ? format : string.Format(System.Globalization.CultureInfo.InvariantCulture, format, args);
            if (eventType == TraceEventType.Warning && line is not null && line.StartsWith("bobr: score", StringComparison.Ordinal))
            {
                lock (_lines)
                {
                    _lines.Add(line);
                }
            }
        }

        public override void Write(string? message)
        {
        }

        public override void WriteLine(string? message)
        {
        }

        protected override void Dispose(bool disposing)
        {
            Trace.Listeners.Remove(this);
            base.Dispose(disposing);
        }
    }

    [Fact]
    public async Task ScorePostsTheBodyOfR20()
    {
        const string stored = """{"id":"s1","call_id":"c","name":"n","value":1,"state":"scored","source":"feedback","external_id":"e","created_at":"2026-11-24T10:03:00Z","rubric":"later"}""";
        var bobr = new FakeBobr { Gateway = (_, _) => Task.FromResult(FakeHandler.Json($$"""{"scores":[{{stored}}]}""")) };
        using var client = bobr.Client();
        var result = await client.ScoreAsync("c", new ScoreInput("n", Value: 1, ExternalId: "e"), Ct);
        Assert.True(result.Ok);
        Assert.Null(result.Error);
        Assert.True(JsonNode.DeepEquals(JsonNode.Parse(stored), result.Score), $"the score as bobr sent it: {result.Score}");
        var seen = Assert.Single(bobr.Handler.Seen);
        Assert.EndsWith("/v1/scores", seen.Url);
        Assert.Equal("Bearer k", seen.Authorization);
        Assert.Equal("application/json", seen.Request.Content!.Headers.ContentType!.MediaType);
        Assert.True(JsonNode.DeepEquals(JsonNode.Parse("""{"scores":[{"call_id":"c","name":"n","value":1,"external_id":"e"}]}"""), seen.Body),
            $"body {seen.Body}");
        Assert.False(seen.Body!["scores"]![0]!.AsObject().ContainsKey("comment"));
    }

    [Fact]
    public async Task ScoreReturnsAndNeverThrowsWhenBobrCannotBeReached()
    {
        using var warnings = new ScoreWarnings();
        var bobr = new FakeBobr { Up = false };
        using var client = bobr.Client();
        var result = await client.ScoreAsync("c", new ScoreInput("n", Value: 0, Comment: "private words"), Ct);
        Assert.False(result.Ok);
        Assert.Null(result.Score);
        Assert.Equal(("gateway_unreachable", 0), (result.Error!.Code, result.Error.Status));
        Assert.Equal(1, bobr.Count("http://bobr.test/v1/scores")); // sent once
        var line = Assert.Single(warnings.Lines);
        Assert.Equal("bobr: score failed: gateway_unreachable (0)", line);
        Assert.DoesNotContain("private words", line);

        bobr.Up = true;
        bobr.Gateway = Answer(HttpStatusCode.BadRequest, """{"error":{"code":"invalid","message":"scores[0]: set value or choice"}}""", "application/json");
        result = await client.ScoreAsync("c", new ScoreInput("n"), Ct);
        Assert.Equal(("invalid", 400), (result.Error!.Code, result.Error.Status));

        using var cancelled = new CancellationTokenSource();
        await cancelled.CancelAsync();
        await Assert.ThrowsAnyAsync<OperationCanceledException>(() => client.ScoreAsync("c", new ScoreInput("n", Value: 1), cancelled.Token));
    }
}
