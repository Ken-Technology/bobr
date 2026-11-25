// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

using System.Net;
using static Bobr.Tests.FallbackTests;

namespace Bobr.Tests;

// CacheTests covers the response cache surface of R2: the per-call Cache option sent as X-Bobr-Cache-Control, and the
// Cache result read from X-Bobr-Cache, X-Bobr-Cache-Reason and X-Bobr-Cache-Age, off on a direct call (R8).
public class CacheTests
{
    static CancellationToken Ct => TestContext.Current.CancellationToken;

    const string StreamBody = "data: {\"choices\":[{\"delta\":{\"content\":\"hi\"},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n";

    // Fake is a fake bobr at http://bobr.test in front of the vendor at https://vendor.test. Its chat route answers a
    // completion, or a stream when one is asked for, with the bobr headers and the extra headers given.
    static (BobrClient Client, FakeHandler Handler) Fake(Func<bool>? up = null, params (string, string)[] extra)
    {
        (string, string)[] headers = [.. BobrHeaders, .. extra];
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
                ? FakeHandler.Answer(HttpStatusCode.OK, StreamBody, "text/event-stream", headers)
                : FakeHandler.Json(CompletionJson, headers);
        });
        var client = new BobrClient(
            new BobrOptions { Url = "http://bobr.test", Key = "k", VendorKeys = new Dictionary<string, string> { ["fake-a"] = "sk-a" } },
            new HttpClient(handler) { Timeout = Timeout.InfiniteTimeSpan });
        return (client, handler);
    }

    static string? Header(HttpRequestMessage request, string name) =>
        request.Headers.TryGetValues(name, out var values) ? values.Single() : null;

    static async Task<CallResult> Last(IAsyncEnumerable<StreamEvent> stream)
    {
        CallResult? result = null;
        await foreach (var ev in stream)
        {
            result = ev.Result ?? result;
        }
        return result!;
    }

    [Fact]
    public void CacheControlJoinsInOrder()
    {
        Assert.Equal("no-cache, no-store, max-age=60", OpenAi.CacheControl(new CacheOptions { NoCache = true, NoStore = true, MaxAgeSeconds = 60 }));
        Assert.Equal("no-store", OpenAi.CacheControl(new CacheOptions { NoStore = true }));
        Assert.Equal("max-age=0", OpenAi.CacheControl(new CacheOptions { MaxAgeSeconds = 0 }));
        Assert.Equal("max-age=31536000", OpenAi.CacheControl(new CacheOptions { MaxAgeSeconds = 31536000 }));
        foreach (var maxAge in new[] { -1, 31536001, int.MinValue, int.MaxValue })
        {
            Assert.Equal("", OpenAi.CacheControl(new CacheOptions { MaxAgeSeconds = maxAge }));
        }
        Assert.Equal("no-cache", OpenAi.CacheControl(new CacheOptions { NoCache = true, MaxAgeSeconds = -1 }));
        Assert.Equal("", OpenAi.CacheControl(new CacheOptions()));
        Assert.Equal("", OpenAi.CacheControl(null));
    }

    [Fact]
    public async Task CallSendsCacheControl()
    {
        var (client, handler) = Fake();
        using var _ = client;
        await client.CallAsync(Ask with { Cache = new CacheOptions { NoCache = true } }, Ct);
        await client.CallAsync(Ask, Ct);
        await client.CallAsync(Ask with { Cache = new CacheOptions() }, Ct);
        await Last(client.StreamAsync(Ask with { Cache = new CacheOptions { NoStore = true, MaxAgeSeconds = 30 } }, Ct));

        var chats = handler.Seen.Where(s => s.Url == "http://bobr.test/v1/chat/completions").Select(s => s.Request).ToList();
        Assert.Equal(4, chats.Count);
        Assert.Equal("no-cache", Header(chats[0], "X-Bobr-Cache-Control"));
        Assert.Null(Header(chats[1], "X-Bobr-Cache-Control"));
        Assert.Null(Header(chats[2], "X-Bobr-Cache-Control"));
        Assert.Equal("no-store, max-age=30", Header(chats[3], "X-Bobr-Cache-Control"));
    }

    [Fact]
    public async Task ResultReadsCacheHeaders()
    {
        async Task<CacheResult> Read(params (string, string)[] headers)
        {
            var (client, _) = Fake(null, headers);
            using (client)
            {
                return (await client.CallAsync(Ask, Ct)).Cache;
            }
        }

        Assert.Equal(new CacheResult("hit", "", 3), await Read(("X-Bobr-Cache", "hit"), ("X-Bobr-Cache-Age", "3")));
        Assert.Equal(new CacheResult("miss", "too_old", 0), await Read(("X-Bobr-Cache", "miss"), ("X-Bobr-Cache-Reason", "too_old")));
        Assert.Equal(CacheResult.Off, await Read());
        Assert.Equal(CacheResult.Off, await Read(("X-Bobr-Cache", " ")));
        Assert.Equal(new CacheResult("hit", "", 0), await Read(("X-Bobr-Cache", "hit"), ("X-Bobr-Cache-Age", "soon")));
        Assert.Equal(new CacheResult("hit", "", 0), await Read(("X-Bobr-Cache", "hit"), ("X-Bobr-Cache-Age", "-2")));
        Assert.Equal(new CacheResult("hit", "", 0), await Read(("X-Bobr-Cache", "hit"), ("X-Bobr-Cache-Age", "99999999999")));
        Assert.Equal(new CacheResult("someday", "", 0), await Read(("X-Bobr-Cache", "someday")));

        var (streaming, _) = Fake(null, ("X-Bobr-Cache", "hit"), ("X-Bobr-Cache-Age", "7"));
        using (streaming)
        {
            Assert.Equal(new CacheResult("hit", "", 7), (await Last(streaming.StreamAsync(Ask, Ct))).Cache);
        }
    }

    [Fact]
    public async Task DirectResultIsOff()
    {
        var up = true;
        var (client, handler) = Fake(() => up, ("X-Bobr-Cache", "miss"), ("X-Bobr-Cache-Reason", "not_found"));
        using var _ = client;
        Assert.Equal(new CacheResult("miss", "not_found", 0), (await client.CallAsync(Ask, Ct)).Cache);
        Assert.Equal(0, await client.FlushAsync(Ct)); // waits for the refresh the call started

        up = false;
        var direct = await client.CallAsync(Ask with { Cache = new CacheOptions { NoCache = true, MaxAgeSeconds = 60 } }, Ct);
        Assert.Equal("direct", direct.Via);
        Assert.Equal(CacheResult.Off, direct.Cache);
        var vendor = handler.Seen.Where(s => s.Url.StartsWith("https://vendor.test/")).Select(s => s.Request).ToList();
        Assert.Single(vendor);
        Assert.Null(Header(vendor[0], "X-Bobr-Cache-Control"));

        var streamed = await Last(client.StreamAsync(Ask with { Cache = new CacheOptions { NoStore = true } }, Ct));
        Assert.Equal("direct", streamed.Via);
        Assert.Equal(CacheResult.Off, streamed.Cache);
    }
}
