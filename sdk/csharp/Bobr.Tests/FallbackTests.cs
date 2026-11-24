// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

namespace Bobr.Tests;

public class FallbackTests
{
    internal const string ResolvedJson = """
        {"operation":"support.reply","group":"support","variant":"default","type":"chat","sensitive":false,
         "settings":{"model":"small-1","thinking":"low","max_tokens":512},
         "model_name":"small-1","model_version":1,
         "model":{"types":["chat"],"price":{"input":1,"output":2},"route":[{"vendors":[{"vendor":"fake-a","vendor_model":"small-1"}]}]},
         "config_hash":"","vendors":{"fake-a":{"adapter":"openai","base_url":"https://vendor.test/v1/"}}}
        """;

    internal const string CompletionJson = """
        {"choices":[{"message":{"role":"assistant","content":"hi there"},"finish_reason":"stop"}],
         "usage":{"prompt_tokens":12,"completion_tokens":5,"prompt_tokens_details":{"cached_tokens":2}}}
        """;

    internal static readonly (string, string)[] BobrHeaders =
        [("X-Bobr-Call-Id", "c1"), ("X-Bobr-Vendor", "fake-a"), ("X-Bobr-Model", "small-1"), ("X-Bobr-Variant", "default"), ("X-Bobr-Cost", "0.00002")];

    internal static readonly CallRequest Ask = new() { Operation = "support.reply", Messages = [new Message("user", "hi")] };

    [Fact]
    public async Task CallFallsBackToTheFirstVendorWhenTheGatewayGetsNoAnswer()
    {
        var ct = TestContext.Current.CancellationToken;
        var gatewayUp = true;
        var handler = new FakeHandler(request =>
        {
            var url = request.RequestUri!.ToString();
            if (!url.StartsWith("http://bobr.test"))
            {
                return FakeHandler.Json(CompletionJson);
            }
            if (!gatewayUp)
            {
                throw new HttpRequestException("Connection refused");
            }
            return url.Contains("/admin/v1/resolve") ? FakeHandler.Json(ResolvedJson) : FakeHandler.Json(CompletionJson, BobrHeaders);
        });
        using var client = new BobrClient(
            new BobrOptions { Url = "http://bobr.test", Key = "k", VendorKeys = new Dictionary<string, string> { ["fake-a"] = "sk-a" } },
            new HttpClient(handler) { Timeout = Timeout.InfiniteTimeSpan });

        var first = await client.CallAsync(Ask, ct);
        Assert.Equal("gateway", first.Via);
        Assert.Equal(0.00002, first.CostUsd);
        Assert.Equal(0, await client.FlushAsync(ct)); // waits for the refresh the call started
        Assert.Contains(handler.Seen, s => s.Url.StartsWith("http://bobr.test/admin/v1/resolve?"));

        gatewayUp = false;
        var second = await client.CallAsync(Ask with { MaxTokens = 9 }, ct);
        Assert.Equal("direct", second.Via);
        Assert.Equal("fake-a", second.Vendor);
        Assert.Equal("hi there", second.Text);
        Assert.Matches("^[0-9a-f]{8}-[0-9a-f]{4}-7[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$", second.CallId);
        Assert.Equal(new Usage(10, 2, 0, 0, 0, 5), second.Usage);
        Assert.Equal(0.000022, second.CostUsd!.Value, 12); // (10*1 + 2*1 + 5*2) / 1e6: no cache_read price, so cache reads bill at input

        var direct = handler.Seen[^1];
        Assert.Equal("https://vendor.test/v1/chat/completions", direct.Url);
        Assert.Equal("Bearer sk-a", direct.Authorization);
        var body = direct.Body!.AsObject();
        Assert.Equal("small-1", (string?)body["model"]);
        Assert.Equal(512, (int?)body["max_tokens"]); // the registry wins over the caller's 9
        Assert.Equal("low", (string?)body["reasoning_effort"]);
        Assert.False(body.ContainsKey("stream"));

        Assert.Equal(1, await client.FlushAsync(ct)); // the gateway is still down, so the row stays queued
    }

    [Fact]
    public async Task NoKeyForTheFirstVendorIsGatewayUnreachable()
    {
        var ct = TestContext.Current.CancellationToken;
        var gatewayUp = true;
        var handler = new FakeHandler(request =>
        {
            if (!gatewayUp)
            {
                throw new HttpRequestException("Connection refused");
            }
            return request.RequestUri!.ToString().Contains("/admin/v1/resolve")
                ? FakeHandler.Json(ResolvedJson)
                : FakeHandler.Json(CompletionJson, BobrHeaders);
        });
        using var client = new BobrClient(new BobrOptions { Url = "http://bobr.test", Key = "k" }, new HttpClient(handler) { Timeout = Timeout.InfiniteTimeSpan });

        await client.CallAsync(Ask, ct);
        await client.FlushAsync(ct); // waits for the refresh the call started
        gatewayUp = false;
        var sent = handler.Seen.Count;
        var e = await Assert.ThrowsAsync<BobrException>(() => client.CallAsync(Ask, ct));
        Assert.Equal("gateway_unreachable", e.Code);
        Assert.Equal(0, e.Status);
        Assert.Contains("fake-a", e.Message);
        Assert.Equal(sent + 1, handler.Seen.Count); // the one refused gateway request, nothing to the vendor
    }
}
