// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

using System.Diagnostics;
using System.Text;
using System.Text.Json;
using System.Text.Json.Nodes;
using static Bobr.Tests.FallbackTests;

namespace Bobr.Tests;

// TracingTests covers R21: the tracing helpers. Each test that records adds its own listener on the source Bobr,
// standing in for the app's OpenTelemetry SDK, and disposes it in a finally. The tests of one class run one at a time.
public class TracingTests
{
    static CancellationToken Ct => TestContext.Current.CancellationToken;

    // Listen records every activity of the source Bobr that stops, in order.
    static (ActivityListener Listener, List<Activity> Stopped) Listen()
    {
        var stopped = new List<Activity>();
        var listener = new ActivityListener
        {
            ShouldListenTo = source => source.Name == BobrTracing.SourceName,
            Sample = (ref ActivityCreationOptions<ActivityContext> _) => ActivitySamplingResult.AllDataAndRecorded,
            ActivityStopped = a =>
            {
                lock (stopped)
                {
                    stopped.Add(a);
                }
            },
        };
        ActivitySource.AddActivityListener(listener);
        return (listener, stopped);
    }

    static Dictionary<string, object?> Tags(Activity a) => a.TagObjects.ToDictionary(t => t.Key, t => t.Value);

    static readonly string[] TextKeys = ["bobr.input", "bobr.output", "gen_ai.tool.call.arguments", "gen_ai.tool.call.result"];

    [Fact]
    public async Task TraceAndToolRecordTheirSpans()
    {
        var (listener, stopped) = Listen();
        try
        {
            string traceId, spanId;
            using (var t = BobrTracing.Trace("support-bot", session: "sess-sdk", user: "user-sdk", tags: ["beta", "eu"],
                       metadata: new Dictionary<string, string> { ["plan"] = "pro" }, environment: "test", release: "1.2.3",
                       input: "Where is order 1234?"))
            {
                (traceId, spanId) = (t.TraceId, t.SpanId);
                var r = await BobrTracing.Tool("lookup_order", new { order_id = "1234" }, () => Task.FromResult(new { status = "shipped" }));
                Assert.Equal("shipped", r.status);
                t.Output("Order 1234 ships today.");
            }
            Assert.Equal(2, stopped.Count);
            var (tool, root) = (stopped[0], stopped[1]);
            Assert.Equal("support-bot", root.DisplayName);
            Assert.Equal(ActivityKind.Internal, root.Kind);
            Assert.Equal(BobrTracing.SourceName, root.Source.Name);
            Assert.Equal(default, root.ParentSpanId);
            Assert.Equal((root.TraceId.ToHexString(), root.SpanId.ToHexString()), (traceId, spanId));
            var tags = Tags(root);
            Assert.Equal(new[] { "beta", "eu" }, (string[])tags["bobr.tags"]!);
            tags.Remove("bobr.tags");
            Assert.Equal(new Dictionary<string, object?>
            {
                ["bobr.span.type"] = "agent", ["bobr.trace.name"] = "support-bot", ["bobr.session"] = "sess-sdk", ["bobr.user"] = "user-sdk",
                ["bobr.environment"] = "test", ["bobr.release"] = "1.2.3", ["bobr.metadata.plan"] = "pro",
                ["bobr.input"] = "Where is order 1234?", ["bobr.output"] = "Order 1234 ships today.",
            }, tags);
            Assert.Equal("execute_tool lookup_order", tool.DisplayName);
            Assert.Equal(ActivityKind.Internal, tool.Kind);
            Assert.Equal(root.SpanId, tool.ParentSpanId);
            Assert.Equal(root.TraceId, tool.TraceId);
            Assert.Equal(new Dictionary<string, object?>
            {
                ["bobr.span.type"] = "tool", ["gen_ai.operation.name"] = "execute_tool", ["gen_ai.tool.name"] = "lookup_order",
                ["gen_ai.tool.call.arguments"] = """{"order_id":"1234"}""", ["gen_ai.tool.call.result"] = """{"status":"shipped"}""",
            }, Tags(tool));
        }
        finally
        {
            listener.Dispose();
        }
    }

    [Fact]
    public async Task SpanAndRetrievalSetTheirTypes()
    {
        var (listener, stopped) = Listen();
        try
        {
            await BobrTracing.Span("plan", async () =>
            {
                await BobrTracing.Retrieval("shipping policy", () => Task.FromResult(new[] { new { Id = "doc-1", Score = 0.82, Text = "left out" } }), source: "kb");
                return await BobrTracing.Retrieval("returns", () => Task.FromResult("no documents"));
            }, type: SpanType.Chain, input: new { step = 1 });
            var (kb, plain, plan) = (stopped[0], stopped[1], stopped[2]);
            Assert.Equal("plan", plan.DisplayName);
            Assert.Equal(new Dictionary<string, object?> { ["bobr.span.type"] = "chain", ["bobr.input"] = """{"step":1}""" }, Tags(plan));
            Assert.Equal("retrieval kb", kb.DisplayName);
            Assert.Equal(new Dictionary<string, object?>
            {
                ["bobr.span.type"] = "retriever", ["gen_ai.operation.name"] = "retrieval", ["gen_ai.data_source.id"] = "kb",
                ["gen_ai.retrieval.query.text"] = "shipping policy", ["gen_ai.retrieval.documents"] = """[{"id":"doc-1","score":0.82}]""",
            }, Tags(kb));
            Assert.Equal("retrieval", plain.DisplayName);
            Assert.Equal("no documents", plain.GetTagItem("bobr.output"));
            Assert.Null(plain.GetTagItem("gen_ai.retrieval.documents"));
            Assert.Equal(plan.SpanId, plain.ParentSpanId);
        }
        finally
        {
            listener.Dispose();
        }
    }

    [Fact]
    public async Task ErrorIsRecordedAndThrownAgain()
    {
        var (listener, stopped) = Listen();
        try
        {
            var boom = new InvalidOperationException("lookup failed");
            var thrown = await Assert.ThrowsAsync<InvalidOperationException>(() => BobrTracing.Span<int>("step", () => throw boom));
            Assert.Same(boom, thrown);
            var s = Assert.Single(stopped);
            Assert.Equal(ActivityStatusCode.Error, s.Status);
            Assert.Equal("lookup failed", s.StatusDescription);
            var e = Assert.Single(s.Events);
            Assert.Equal("exception", e.Name);
            var tags = e.Tags.ToDictionary(t => t.Key, t => t.Value);
            Assert.Equal("System.InvalidOperationException", tags["exception.type"]);
            Assert.Equal("lookup failed", tags["exception.message"]);
            Assert.Contains("lookup failed", (string)tags["exception.stacktrace"]!);
        }
        finally
        {
            listener.Dispose();
        }
    }

    [Fact]
    public async Task NullTagIsLeftOutAndNothingLeaks()
    {
        var (listener, stopped) = Listen();
        try
        {
            string?[] tags = ["beta", null, "eu"]; // runtime data, whatever the static type says
            var ran = false;
            using (BobrTracing.Trace("bad-tags", session: "sess-leak", tags: tags!, sensitive: true))
            {
                ran = true;
            }
            Assert.True(ran);
            Assert.Null(Activity.Current); // the trace ended and restored the scope it replaced
            Assert.Null(BobrTracing.CurrentSession);
            await BobrTracing.Tool("lookup_order", new { order_id = "1" }, () => Task.FromResult(1));
            Assert.Equal(2, stopped.Count);
            var (root, tool) = (stopped[0], stopped[1]);
            Assert.Equal(new[] { "beta", "eu" }, (string[])Tags(root)["bobr.tags"]!);
            Assert.Equal(default, tool.ParentSpanId); // a root of its own, not a child of the trace
            Assert.Null(tool.GetTagItem("bobr.sensitive"));
            Assert.Equal("""{"order_id":"1"}""", tool.GetTagItem("gen_ai.tool.call.arguments"));
        }
        finally
        {
            listener.Dispose();
        }
    }

    [Fact]
    public async Task LazyResultsAreLeftOut()
    {
        var (listener, stopped) = Listen();
        try
        {
            var runs = 0;
            IEnumerable<object> Docs()
            {
                runs++; // once per enumeration: an EF query would run its SQL again
                yield return new { id = "doc-1", score = 0.82 };
            }
            var found = await BobrTracing.Tool("search", null, () => Task.FromResult(Docs()));
            var docs = await BobrTracing.Retrieval("q", () => Task.FromResult(Docs()));
            var other = await BobrTracing.Retrieval("q", () => Task.FromResult(Docs().Select(d => "x")));
            Assert.Single(found);
            Assert.Single(docs);
            Assert.Single(other);
            Assert.Equal(3, runs); // the app's own enumerations only
            Assert.Equal(3, stopped.Count);
            Assert.All(stopped, a =>
            {
                Assert.Null(a.GetTagItem("gen_ai.tool.call.result"));
                Assert.Null(a.GetTagItem("gen_ai.retrieval.documents"));
                Assert.Null(a.GetTagItem("bobr.output"));
            });
            await BobrTracing.Tool("search", null, () => Task.FromResult(new HashSet<string> { "kept" })); // held in memory
            Assert.Equal("""["kept"]""", stopped[3].GetTagItem("gen_ai.tool.call.result"));
        }
        finally
        {
            listener.Dispose();
        }
    }

    // Security rule: a sensitive trace sends no text, on its own span and on every span under it.
    [Fact]
    public async Task SensitiveRecordsNoText()
    {
        var (listener, stopped) = Listen();
        try
        {
            using (var t = BobrTracing.Trace("support-bot", session: "sess-sdk", tags: ["beta"], input: "secret 7731", sensitive: true))
            {
                t.Output("answer 7731");
                var boom = new InvalidOperationException("order 7731 is held");
                var thrown = await Assert.ThrowsAsync<InvalidOperationException>(() =>
                    BobrTracing.Tool<int>("lookup_order", new { order_id = "7731" }, () => throw boom));
                Assert.Same(boom, thrown);
                t.Fail(thrown);
            }
            Assert.Equal(2, stopped.Count);
            foreach (var s in stopped)
            {
                var tags = Tags(s);
                foreach (var k in TextKeys)
                {
                    Assert.False(tags.ContainsKey(k), $"{s.DisplayName} holds {k}");
                }
                Assert.True((bool)tags["bobr.sensitive"]!);
                Assert.Equal(ActivityStatusCode.Error, s.Status);
                Assert.Null(s.StatusDescription);
                var e = Assert.Single(s.Events);
                Assert.Equal(new[] { "exception.type" }, e.Tags.Select(x => x.Key));
                var all = JsonSerializer.Serialize(new { tags = tags.ToDictionary(x => x.Key, x => x.Value?.ToString()), events = e.Tags.ToDictionary(x => x.Key, x => x.Value?.ToString()), s.StatusDescription });
                Assert.DoesNotContain("7731", all);
            }
            Assert.Equal("lookup_order", stopped[0].GetTagItem("gen_ai.tool.name"));
            Assert.Equal("sess-sdk", stopped[1].GetTagItem("bobr.session"));
        }
        finally
        {
            listener.Dispose();
        }
    }

    [Fact]
    public async Task ValuesAreCutAt1MiB()
    {
        var (listener, stopped) = Listen();
        try
        {
            var input = new string('a', 1_048_575) + "\U0001F600"; // 1,048,575 bytes, then 4
            await BobrTracing.Span("big", () => Task.FromResult(0), input: input);
            var v = (string)Assert.Single(stopped).GetTagItem("bobr.input")!;
            var bytes = Encoding.UTF8.GetBytes(v);
            Assert.True(bytes.Length <= 1_048_576, $"{bytes.Length} bytes");
            Assert.Equal(1_048_575, bytes.Length);
            Assert.Equal(v, new UTF8Encoding(false, throwOnInvalidBytes: true).GetString(bytes));
        }
        finally
        {
            listener.Dispose();
        }
    }

    [Fact]
    public async Task CallInsideATraceSendsItsSession()
    {
        var (listener, _) = Listen();
        try
        {
            var handler = new FakeHandler(request =>
                request.RequestUri!.AbsolutePath == "/v1/chat/completions"
                    ? request.Headers.Accept.Any(a => a.MediaType == "text/event-stream")
                        ? FakeHandler.Answer(System.Net.HttpStatusCode.OK, "data: {\"choices\":[{\"delta\":{\"content\":\"hi\"}}]}\n\ndata: [DONE]\n\n", "text/event-stream", BobrHeaders)
                        : FakeHandler.Json(CompletionJson, BobrHeaders)
                    : FakeHandler.Json(ResolvedJson));
            using var client = new BobrClient(new BobrOptions { Url = "http://bobr.test", Key = "k" }, new HttpClient(handler) { Timeout = Timeout.InfiniteTimeSpan });
            string traceId, spanId;
            using (var t = BobrTracing.Trace("support-bot", session: "sess-42"))
            {
                (traceId, spanId) = (t.TraceId, t.SpanId);
                await BobrTracing.Span("inner", () => client.CallAsync(Ask, Ct)); // the nearest trace with a session, through a span
                await client.CallAsync(Ask with { Session = "mine" }, Ct);
                await foreach (var _ in client.StreamAsync(Ask, Ct))
                {
                }
            }
            await client.CallAsync(Ask, Ct);
            var chats = handler.Seen.Where(s => s.Request.RequestUri!.AbsolutePath == "/v1/chat/completions").Select(s => s.Request).ToList();
            Assert.Equal(4, chats.Count);
            static string? Header(HttpRequestMessage r, string name) => r.Headers.TryGetValues(name, out var v) ? string.Join(",", v) : null;
            Assert.Equal("sess-42", Header(chats[0], "X-Bobr-Session"));
            Assert.Matches($"^00-{traceId}-[0-9a-f]{{16}}-01$", Header(chats[0], "traceparent")!);
            Assert.Equal("mine", Header(chats[1], "X-Bobr-Session"));
            Assert.Equal($"00-{traceId}-{spanId}-01", Header(chats[1], "traceparent"));
            Assert.Equal("sess-42", Header(chats[2], "X-Bobr-Session"));
            Assert.Null(Header(chats[3], "X-Bobr-Session"));
            Assert.Null(Header(chats[3], "traceparent"));
        }
        finally
        {
            listener.Dispose();
        }
    }

    [Fact]
    public async Task NoListenerRunsTheFunction()
    {
        using (var t = BobrTracing.Trace("support-bot", session: "s", input: "x"))
        {
            Assert.Equal(("", ""), (t.TraceId, t.SpanId));
            t.Output("y");
            t.Fail(new InvalidOperationException("ignored"));
            var sum = await BobrTracing.Tool("lookup_order", null, () => Task.FromResult(1))
                + await BobrTracing.Retrieval("q", () => Task.FromResult(2))
                + await BobrTracing.Span("s", () => Task.FromResult(3));
            Assert.Equal(6, sum);
        }
        var boom = new InvalidOperationException("kept");
        Assert.Same(boom, await Assert.ThrowsAsync<InvalidOperationException>(() => BobrTracing.Span<int>("s", () => throw boom)));
        Assert.Null(Activity.Current);
    }

    [Fact]
    public void OtlpNamesTheEndpointAndKey()
    {
        using var client = new BobrClient(new BobrOptions { Url = "http://bobr.test/", Key = "bobr_k1" });
        var otlp = BobrTracing.Otlp(client);
        Assert.Equal(new Uri("http://bobr.test/otlp/v1/traces"), otlp.Endpoint);
        Assert.Equal(new Dictionary<string, string> { ["Authorization"] = "Bearer bobr_k1" }, otlp.Headers);
    }

    [Fact]
    public async Task ScoreTakesATraceTarget()
    {
        const string score = """{"scores":[{"id":"s1","name":"n","value":1,"state":"scored","source":"feedback","created_at":"2026-11-26T00:00:00Z"}]}""";
        var handler = new FakeHandler(_ => FakeHandler.Json(score));
        using var client = new BobrClient(new BobrOptions { Url = "http://bobr.test", Key = "k" }, new HttpClient(handler));
        const string traceId = "4bf92f3577b34da6a3ce929d0e0e4736", spanId = "00f067aa0ba902b7";
        var r = await client.ScoreAsync(new ScoreTarget(TraceId: traceId, SpanId: spanId), new ScoreInput("n", 1), Ct);
        Assert.True(r.Ok);
        Assert.Equal("s1", (string?)r.Score!["id"]);
        await client.ScoreAsync(new ScoreTarget(SessionId: "sess-1"), new ScoreInput("n", 1), Ct);
        await client.ScoreAsync(new ScoreTarget(CallId: "c1"), new ScoreInput("n", 1), Ct);
        await client.ScoreAsync("c2", new ScoreInput("n", 1), Ct);
        await client.ScoreAsync(new ScoreTarget(CallId: "", SessionId: "sess-2"), new ScoreInput("n", 1), Ct); // "" is not set
        await client.ScoreAsync("", new ScoreInput("n", 1), Ct); // a call id given as a string is always sent
        Assert.All(handler.Seen, s => Assert.Equal("http://bobr.test/v1/scores", s.Url));
        string[] want =
        [
            $$"""{"scores":[{"trace_id":"{{traceId}}","span_id":"{{spanId}}","name":"n","value":1}]}""",
            """{"scores":[{"session_id":"sess-1","name":"n","value":1}]}""",
            """{"scores":[{"call_id":"c1","name":"n","value":1}]}""",
            """{"scores":[{"call_id":"c2","name":"n","value":1}]}""",
            """{"scores":[{"session_id":"sess-2","name":"n","value":1}]}""",
            """{"scores":[{"call_id":"","name":"n","value":1}]}""",
        ];
        Assert.Equal(want.Length, handler.Seen.Count);
        for (var i = 0; i < want.Length; i++)
        {
            Assert.True(JsonNode.DeepEquals(JsonNode.Parse(want[i]), handler.Seen[i].Body), $"body {i}: {handler.Seen[i].Body?.ToJsonString()}");
        }
    }
}
