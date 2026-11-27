// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

using System.Diagnostics;
using System.Net;
using System.Text;
using static Bobr.Tests.FallbackTests;

namespace Bobr.Tests;

// TraceContextTests covers R15: a call whose caller set no traceparent takes it, and tracestate, from the activity
// current when the call starts. Each test starts its own activity and stops it in a finally.
public class TraceContextTests
{
    static CancellationToken Ct => TestContext.Current.CancellationToken;

    const string Parent = "00-4bf92f3577b34da6a3ce929d0e0e4736-00f067aa0ba902b7-01";
    const string TraceId = "4bf92f3577b34da6a3ce929d0e0e4736";

    const string StreamBody = "data: {\"choices\":[{\"delta\":{\"content\":\"hi\"}}]}\n\ndata: [DONE]\n\n";

    // Fake is a fake bobr at http://bobr.test in front of the vendor at https://vendor.test. Its chat route answers a
    // completion, or a stream when one is asked for, with the bobr headers and X-Bobr-Trace-Id when traceId is set.
    static (BobrClient Client, FakeHandler Handler) Fake(string? traceId = null, Func<bool>? up = null)
    {
        (string, string)[] headers = traceId is null ? BobrHeaders : [.. BobrHeaders, ("X-Bobr-Trace-Id", traceId)];
        var handler = new FakeHandler(request =>
        {
            var url = request.RequestUri!.ToString();
            if (url.StartsWith("https://vendor.test/"))
            {
                return FakeHandler.Json(CompletionJson);
            }
            if (up is not null && !up())
            {
                throw new HttpRequestException("Connection refused");
            }
            if (url.Contains("/admin/v1/resolve"))
            {
                return FakeHandler.Json(ResolvedJson);
            }
            if (url.Contains("/v1/ledger/calls"))
            {
                return FakeHandler.Json("""{"inserted":0,"skipped":0}""");
            }
            return request.Headers.Accept.Any(a => a.MediaType == "text/event-stream")
                ? FakeHandler.Answer(System.Net.HttpStatusCode.OK, StreamBody, "text/event-stream", headers)
                : FakeHandler.Json(CompletionJson, headers);
        });
        var client = new BobrClient(
            new BobrOptions { Url = "http://bobr.test", Key = "k", VendorKeys = new Dictionary<string, string> { ["fake-a"] = "sk-a" } },
            new HttpClient(handler) { Timeout = Timeout.InfiniteTimeSpan });
        return (client, handler);
    }

    // Span starts a W3C activity that is a child of parent, with parent's flags and the given trace state.
    static Activity Span(string parent = Parent, string? traceState = "vendor1=abc")
    {
        var span = new Activity("test");
        span.SetIdFormat(ActivityIdFormat.W3C);
        span.SetParentId(parent);
        span.ActivityTraceFlags = parent.EndsWith("-01") ? ActivityTraceFlags.Recorded : ActivityTraceFlags.None;
        span.TraceStateString = traceState;
        return span.Start();
    }

    static List<HttpRequestMessage> Chats(FakeHandler handler) =>
        handler.Seen.Where(s => s.Url == "http://bobr.test/v1/chat/completions").Select(s => s.Request).ToList();

    static string? Header(HttpRequestMessage request, string name) =>
        request.Headers.TryGetValues(name, out var values) ? values.Single() : null;

    [Fact]
    public async Task ActiveActivityFillsTraceParentAndTraceState()
    {
        var (client, handler) = Fake();
        using var _ = client;
        var span = Span();
        try
        {
            await client.CallAsync(Ask, Ct);
            var sent = Chats(handler).Single();
            Assert.Equal($"00-{TraceId}-{span.SpanId.ToHexString()}-01", Header(sent, "traceparent"));
            Assert.Equal("vendor1=abc", Header(sent, "tracestate"));
        }
        finally
        {
            span.Stop();
        }
    }

    [Fact]
    public async Task CallerTraceParentWins()
    {
        var (client, handler) = Fake();
        using var _ = client;
        const string own = "00-0af7651916cd43dd8448eb211c80319c-b7ad6b7169203331-01";
        var span = Span();
        try
        {
            await client.CallAsync(Ask with { TraceParent = own }, Ct);
            await client.CallAsync(Ask with { TraceParent = own, TraceState = "mine=1" }, Ct);
            var sent = Chats(handler);
            Assert.Equal((own, null), (Header(sent[0], "traceparent"), Header(sent[0], "tracestate")));
            Assert.Equal((own, "mine=1"), (Header(sent[1], "traceparent"), Header(sent[1], "tracestate")));
        }
        finally
        {
            span.Stop();
        }
    }

    [Fact]
    public async Task NoActivitySendsNothing()
    {
        var (client, handler) = Fake();
        using var _ = client;
        Activity.Current = null; // no span is active
        await client.CallAsync(Ask, Ct);
        await client.CallAsync(Ask with { TraceState = "mine=1" }, Ct); // a tracestate never goes alone
        foreach (var sent in Chats(handler))
        {
            Assert.Equal((null, null), (Header(sent, "traceparent"), Header(sent, "tracestate")));
        }
    }

    [Fact]
    public async Task HierarchicalActivityIsIgnored()
    {
        var (client, handler) = Fake();
        using var _ = client;
        var span = new Activity("test");
        span.SetIdFormat(ActivityIdFormat.Hierarchical);
        span.Start();
        try
        {
            await client.CallAsync(Ask with { TraceState = "mine=1" }, Ct);
            var sent = Chats(handler).Single();
            Assert.Equal((null, null), (Header(sent, "traceparent"), Header(sent, "tracestate")));
        }
        finally
        {
            span.Stop();
        }
    }

    [Fact]
    public async Task UnrecordedFlagsAreZero()
    {
        var (client, handler) = Fake();
        using var _ = client;
        var span = Span("00-4bf92f3577b34da6a3ce929d0e0e4736-00f067aa0ba902b7-00", traceState: null);
        try
        {
            await client.CallAsync(Ask with { TraceState = "mine=1" }, Ct);
            var sent = Chats(handler).Single();
            Assert.Equal($"00-{TraceId}-{span.SpanId.ToHexString()}-00", Header(sent, "traceparent"));
            Assert.Null(Header(sent, "tracestate")); // the span's own trace state goes, not the caller's
        }
        finally
        {
            span.Stop();
        }
    }

    [Fact]
    public async Task LongTraceStateIsDropped()
    {
        var (client, handler) = Fake();
        using var _ = client;
        foreach (var (state, sent) in new[] { ("a=" + new string('x', 510), true), ("a=" + new string('x', 511), false), ("a=é", false), ("a=1\nb=2", false) })
        {
            var span = Span(traceState: state);
            try
            {
                await client.CallAsync(Ask, Ct); // never throws
                var request = Chats(handler)[^1];
                Assert.Equal($"00-{TraceId}-{span.SpanId.ToHexString()}-01", Header(request, "traceparent"));
                Assert.Equal(sent ? state : null, Header(request, "tracestate"));
            }
            finally
            {
                span.Stop();
            }
        }
    }

    [Fact]
    public async Task StreamReadsTheActivity()
    {
        var (client, handler) = Fake(traceId: TraceId);
        using var _ = client;
        var span = Span();
        try
        {
            CallResult? result = null;
            await foreach (var ev in client.StreamAsync(Ask, Ct))
            {
                result = ev.Result ?? result;
            }
            var sent = Chats(handler).Single();
            Assert.Equal($"00-{TraceId}-{span.SpanId.ToHexString()}-01", Header(sent, "traceparent"));
            Assert.Equal("vendor1=abc", Header(sent, "tracestate"));
            Assert.Equal(TraceId, result!.TraceId);
        }
        finally
        {
            span.Stop();
        }
    }

    [Fact]
    public async Task ResultCarriesTraceId()
    {
        var (traced, _) = Fake(traceId: TraceId);
        var (plain, _) = Fake();
        using (traced)
        using (plain)
        {
            Assert.Equal(TraceId, (await traced.CallAsync(Ask, Ct)).TraceId);
            Assert.Equal("", (await plain.CallAsync(Ask, Ct)).TraceId);
        }
    }

    [Fact]
    public async Task DirectCallAnswersTheRowsTraceIdWithTheSpanAsParentAndTheSession()
    {
        var gatewayUp = true;
        var (client, handler) = Fake(up: () => gatewayUp);
        using var _ = client;
        await client.ResolveAsync(new ResolveQuery { Operation = "support.reply" }, Ct);
        gatewayUp = false;
        CallResult traced;
        var span = Span();
        try
        {
            traced = await client.CallAsync(Ask with { Session = "s1" }, Ct);
        }
        finally
        {
            span.Stop();
        }
        var plain = await client.CallAsync(Ask, Ct);
        gatewayUp = true;
        Assert.Equal(0, await client.FlushAsync(Ct));

        var rows = handler.Seen.Where(s => s.Url == "http://bobr.test/v1/ledger/calls").SelectMany(s => s.Body!["calls"]!.AsArray()).ToList();
        Assert.Equal(2, rows.Count);
        var (a, b) = (rows[0]!.AsObject(), rows[1]!.AsObject());
        Assert.Equal(TraceId, traced.TraceId);
        Assert.Equal((TraceId, span.SpanId.ToHexString(), "s1"), ((string?)a["trace_id"], (string?)a["parent_span_id"], (string?)a["session_id"]));
        Assert.Equal(plain.CallId.Replace("-", ""), plain.TraceId);
        Assert.Equal(plain.TraceId, (string?)b["trace_id"]);
        Assert.False(b.ContainsKey("parent_span_id"));
        Assert.False(b.ContainsKey("session_id"));
    }

    // OwnedClientAddsNoTraceHeaders covers the client's own HttpClient, which a fake handler never reaches: .NET's
    // handler adds each trace header the request lacks from the current activity, so with the caller's traceparent it
    // would add the activity's tracestate, from another trace. The client turns that off, and sends exactly R15's pair.
    [Fact]
    public async Task OwnedClientAddsNoTraceHeaders()
    {
        var probe = new System.Net.Sockets.TcpListener(IPAddress.Loopback, 0);
        probe.Start();
        var root = $"http://127.0.0.1:{((IPEndPoint)probe.LocalEndpoint).Port}/";
        probe.Stop();
        using var listener = new HttpListener();
        listener.Prefixes.Add(root);
        listener.Start();
        var seen = new List<(string, string?, string?)>();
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
                    seen.Add((context.Request.Url!.AbsolutePath, context.Request.Headers["traceparent"], context.Request.Headers["tracestate"]));
                }
                await context.Request.InputStream.CopyToAsync(Stream.Null, Ct);
                foreach (var (name, value) in BobrHeaders)
                {
                    context.Response.AddHeader(name, value);
                }
                context.Response.ContentType = "application/json";
                await context.Response.OutputStream.WriteAsync(Encoding.UTF8.GetBytes(CompletionJson), Ct);
                context.Response.Close();
            }
        }, Ct);

        const string own = "00-0af7651916cd43dd8448eb211c80319c-b7ad6b7169203331-01";
        var span = Span();
        try
        {
            using var client = new BobrClient(new BobrOptions { Url = root, Key = "k", Timeout = TimeSpan.FromSeconds(10) });
            await client.CallAsync(Ask with { TraceParent = own }, Ct);
            await client.CallAsync(Ask, Ct);
        }
        finally
        {
            span.Stop();
            listener.Stop();
            await serving;
        }
        (string?, string?)[] want = [(own, null), ($"00-{TraceId}-{span.SpanId.ToHexString()}-01", "vendor1=abc")];
        lock (seen)
        {
            Assert.Equal(want, seen.Where(s => s.Item1 == "/v1/chat/completions").Select(s => (s.Item2, s.Item3)));
        }
    }
}
