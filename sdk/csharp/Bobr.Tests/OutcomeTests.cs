// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

using System.Diagnostics;
using System.Globalization;
using System.Net;
using System.Text.Json.Nodes;

namespace Bobr.Tests;

// OutcomeTests covers OutcomeAsync: one outcome posted to POST /v1/outcomes, once, that never throws into the app
// but for the caller's own cancellation.
[Collection(TraceWarningsCollection.Name)]
public class OutcomeTests
{
    static CancellationToken Ct => TestContext.Current.CancellationToken;

    const string Unavailable = """{"error":{"code":"unavailable","message":"bobr cannot store outcomes right now; try again"}}""";

    static (BobrClient Client, FakeHandler Handler) Rig(Func<HttpRequestMessage, CancellationToken, Task<HttpResponseMessage>> answer, TimeSpan? timeout = null)
    {
        var handler = new FakeHandler(answer);
        var client = new BobrClient(
            new BobrOptions { Url = "http://bobr.test", Key = "k", Timeout = timeout ?? TimeSpan.FromSeconds(60) },
            new HttpClient(handler) { Timeout = Timeout.InfiniteTimeSpan });
        return (client, handler);
    }

    static (BobrClient Client, FakeHandler Handler) Rig(Func<HttpRequestMessage, HttpResponseMessage> answer) =>
        Rig((request, _) => Task.FromResult(answer(request)));

    // Warnings records the warning lines Trace writes while it listens. The class runs in the trace warnings
    // collection, so no other test writes a warning while it listens.
    sealed class Warnings : TraceListener
    {
        readonly List<string> _lines = [];

        public Warnings() => Trace.Listeners.Add(this);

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
            if (eventType == TraceEventType.Warning && format is not null)
            {
                lock (_lines)
                {
                    _lines.Add(args is null ? format : string.Format(CultureInfo.InvariantCulture, format, args));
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
    public async Task PostsOneOutcomeInSnakeCase()
    {
        var (client, handler) = Rig(_ => FakeHandler.Json("""{"inserted":1,"duplicates":0}"""));
        using (client)
        {
            var result = await client.OutcomeAsync(new Outcome("reply")
            {
                Unit = "u0042", Value = 0, At = new DateTimeOffset(2026, 11, 24, 10, 3, 0, TimeSpan.Zero), ExternalId = "reply-8812",
            }, Ct);
            Assert.Equal(new OutcomeResult(1, 0), result);
        }
        var sent = Assert.Single(handler.Seen);
        Assert.Equal("http://bobr.test/v1/outcomes", sent.Url);
        Assert.Equal(HttpMethod.Post, sent.Request.Method);
        Assert.Equal("Bearer k", sent.Authorization);
        var want = """{"outcomes":[{"name":"reply","unit":"u0042","value":0,"at":"2026-11-24T10:03:00.0000000+00:00","external_id":"reply-8812"}]}""";
        Assert.True(JsonNode.DeepEquals(JsonNode.Parse(want), sent.Body), sent.Body!.ToJsonString());
    }

    [Fact]
    public async Task LeavesOutEmptyFields()
    {
        var (client, handler) = Rig(_ => FakeHandler.Json("""{"inserted":1,"duplicates":0}"""));
        using (client)
        {
            await client.OutcomeAsync(new Outcome("reply") { CallId = "c1", Tenant = "" }, Ct);
        }
        var sent = Assert.Single(handler.Seen).Body;
        Assert.True(JsonNode.DeepEquals(JsonNode.Parse("""{"outcomes":[{"name":"reply","call_id":"c1"}]}"""), sent), sent!.ToJsonString());
    }

    [Fact]
    public async Task ReturnsWhenUnreachable()
    {
        using var warnings = new Warnings();
        var (client, _) = Rig(_ => throw new HttpRequestException("Connection refused"));
        using (client)
        {
            var result = await client.OutcomeAsync(new Outcome("reply") { Unit = "u0042", ExternalId = "reply-8812" }, Ct);
            Assert.Equal((0, 0), (result.Inserted, result.Duplicates));
            Assert.Equal(("gateway_unreachable", 0), (result.Error?.Code, result.Error?.Status));
        }
        var line = Assert.Single(warnings.Lines);
        Assert.Equal("bobr: outcome not stored: gateway_unreachable (status 0)", line);
        Assert.DoesNotContain("u0042", line);
        Assert.DoesNotContain("reply", line);
    }

    [Fact]
    public async Task ReturnsBobrError()
    {
        using var warnings = new Warnings();
        var (client, _) = Rig(_ => FakeHandler.Answer(HttpStatusCode.ServiceUnavailable, Unavailable, "application/json"));
        using (client)
        {
            var result = await client.OutcomeAsync(new Outcome("reply") { Unit = "u0042" }, Ct);
            Assert.Equal((0, 0), (result.Inserted, result.Duplicates));
            Assert.Equal(("unavailable", 503), (result.Error?.Code, result.Error?.Status));
        }
        Assert.Equal(["bobr: outcome not stored: unavailable (status 503)"], warnings.Lines);
    }

    [Fact]
    public async Task SendsOnce()
    {
        using var warnings = new Warnings();
        var (client, handler) = Rig(_ => FakeHandler.Answer(HttpStatusCode.ServiceUnavailable, Unavailable, "application/json"));
        using (client)
        {
            await client.OutcomeAsync(new Outcome("reply") { Unit = "u0042", ExternalId = "reply-8812" }, Ct);
        }
        Assert.Single(handler.Seen);
    }

    [Fact]
    public async Task ThrowsWhenTheCallerCancels()
    {
        using var warnings = new Warnings();
        var (client, handler) = Rig(_ => FakeHandler.Json("""{"inserted":1,"duplicates":0}"""));
        using var cancelled = new CancellationTokenSource();
        await cancelled.CancelAsync();
        using (client)
        {
            await Assert.ThrowsAnyAsync<OperationCanceledException>(() => client.OutcomeAsync(new Outcome("reply") { Unit = "u0042" }, cancelled.Token));
        }
        Assert.Empty(handler.Seen);
        Assert.Empty(warnings.Lines);
    }

    [Fact]
    public async Task ThrowsOnANullOutcome()
    {
        using var warnings = new Warnings();
        var (client, handler) = Rig(_ => FakeHandler.Json("""{"inserted":1,"duplicates":0}"""));
        using (client)
        {
            await Assert.ThrowsAsync<ArgumentNullException>(() => client.OutcomeAsync(null!, Ct));
        }
        Assert.Empty(handler.Seen);
        Assert.Empty(warnings.Lines);
    }

    [Fact]
    public async Task ReadsAnEmptyObjectAsZeroCountsAndAnAnswerThatIsNotAnObjectAsBadResponse()
    {
        using var warnings = new Warnings();
        var (empty, _) = Rig(_ => FakeHandler.Json("{}"));
        using (empty)
        {
            Assert.Equal(new OutcomeResult(0, 0), await empty.OutcomeAsync(new Outcome("reply") { Unit = "u0042" }, Ct));
        }
        foreach (var answer in new Func<HttpResponseMessage>[]
        {
            () => FakeHandler.Json("[1,2]"),
            () => FakeHandler.Answer(HttpStatusCode.OK, "<html>not bobr</html>", "text/html"),
        })
        {
            var (client, _) = Rig(_ => answer());
            using (client)
            {
                var result = await client.OutcomeAsync(new Outcome("reply") { Unit = "u0042" }, Ct);
                Assert.Equal((0, 0, "bad_response", 200), (result.Inserted, result.Duplicates, result.Error?.Code, result.Error?.Status));
            }
        }
        Assert.Equal(["bobr: outcome not stored: bad_response (status 200)", "bobr: outcome not stored: bad_response (status 200)"], warnings.Lines);
    }

    [Fact]
    public async Task OutcomeAndScoreLogACodeThatIsNotBobrsAsHttpStatus()
    {
        using var warnings = new Warnings();
        var (client, _) = Rig(_ => FakeHandler.Answer(HttpStatusCode.BadRequest,
            """{"error":{"code":"x\nbobr: forged line","message":"no"}}""", "application/json"));
        using (client)
        {
            var outcome = await client.OutcomeAsync(new Outcome("reply") { Unit = "u0042" }, Ct);
            var score = await client.ScoreAsync("c", new ScoreInput("n", Value: 1), Ct);
            Assert.Equal("x\nbobr: forged line", outcome.Error?.Code); // the error keeps the code as sent
            Assert.Equal("x\nbobr: forged line", score.Error?.Code);
        }
        Assert.Equal(["bobr: outcome not stored: http_400 (status 400)", "bobr: score failed: http_400 (400)"], warnings.Lines);
    }

    [Fact]
    public async Task ReturnsATimeoutAsTimeoutAndAnyOtherFailureAsClientError()
    {
        using var warnings = new Warnings();
        var (slow, _) = Rig(async (_, ct) =>
        {
            await Task.Delay(Timeout.Infinite, ct);
            throw new InvalidOperationException("never");
        }, TimeSpan.FromMilliseconds(50));
        using (slow)
        {
            var late = await slow.OutcomeAsync(new Outcome("reply") { Unit = "u0042" }, Ct);
            Assert.Equal((0, 0, "timeout", 0), (late.Inserted, late.Duplicates, late.Error?.Code, late.Error?.Status));
        }
        var (client, handler) = Rig(_ => FakeHandler.Json("""{"inserted":1,"duplicates":0}"""));
        using (client)
        {
            var failed = await client.OutcomeAsync(new Outcome("reply") { Unit = "u0042", Value = double.NaN }, Ct); // JSON has no NaN
            Assert.Equal((0, 0, "client_error", 0), (failed.Inserted, failed.Duplicates, failed.Error?.Code, failed.Error?.Status));
        }
        Assert.Empty(handler.Seen);
        Assert.Equal(["bobr: outcome not stored: timeout (status 0)", "bobr: outcome not stored: client_error (status 0)"], warnings.Lines);
    }

    [Fact]
    public async Task DeleteScoreWithdrawsByIdOrExternalIdAndNeverThrows()
    {
        using var warnings = new Warnings();
        var (client, handler) = Rig(r => r.RequestUri!.Query.EndsWith("=gone", StringComparison.Ordinal)
            ? FakeHandler.Answer(HttpStatusCode.NotFound, """{"error":{"code":"not_found","message":"no such score"}}""", "application/json")
            : new HttpResponseMessage(HttpStatusCode.NoContent));
        using (client)
        {
            Assert.Equal(new ScoreResult(true, null, null), await client.DeleteScoreAsync("s 1", cancellationToken: Ct));
            Assert.True((await client.DeleteScoreAsync(externalId: "fb 1&x", cancellationToken: Ct)).Ok);
            var gone = await client.DeleteScoreAsync(externalId: "gone", cancellationToken: Ct);
            Assert.Equal((false, "not_found", 404), (gone.Ok, gone.Error?.Code, gone.Error?.Status));
        }
        Assert.Equal(["http://bobr.test/v1/scores/s%201", "http://bobr.test/v1/scores?external_id=fb%201%26x", "http://bobr.test/v1/scores?external_id=gone"],
            handler.Seen.Select(s => s.Request.RequestUri!.AbsoluteUri));
        Assert.All(handler.Seen, s => Assert.Equal((HttpMethod.Delete, "Bearer k", (JsonNode?)null), (s.Request.Method, s.Authorization, s.Body)));
        var (down, _) = Rig(_ => throw new HttpRequestException("Connection refused"));
        using (down)
        {
            var result = await down.DeleteScoreAsync("s1", cancellationToken: Ct);
            Assert.Equal((false, "gateway_unreachable", 0), (result.Ok, result.Error?.Code, result.Error?.Status));
        }
        Assert.Equal(["bobr: score failed: not_found (404)", "bobr: score failed: gateway_unreachable (0)"], warnings.Lines);
    }
}
