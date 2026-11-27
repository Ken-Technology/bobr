// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

using System.Net;
using static Bobr.Tests.FallbackTests;

namespace Bobr.Tests;

// BudgetTests covers the budget surface of R17: Budget on a result, read from X-Bobr-Budget (null when it is absent or
// does not parse, and on a direct call), and CheckBudgetsAsync, which sends GET /admin/v1/budget-check and fails by R4.
public class BudgetTests
{
    static CancellationToken Ct => TestContext.Current.CancellationToken;

    const string Example = "name=\"b1\", bucket=\"tenant=t1\", used=0.83, remaining=51.2, resets=1764547200, action=over";

    const string StreamBody = "data: {\"choices\":[{\"delta\":{\"content\":\"hi\"},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n";

    const string CheckJson = """
        {"operation":"support.capped","tenant":"t 1","would_admit":false,"switch_to":"small-0","later":{"kept":true},
         "budgets":[{"budget":"capped-hard","bucket":"tenant=t 1","metric":"calls","spent":1,"limit":1,"remaining":0,
                     "hard":true,"mode":"enforce","would_admit":false,"resets_at":"2026-12-01T00:00:00Z"}]}
        """;

    // Fake is a fake bobr at http://bobr.test in front of the vendor at https://vendor.test. Its chat route answers a
    // completion, or a stream when one is asked for, with the bobr headers and X-Bobr-Budget when budget is set; its
    // budget check route answers check.
    static (BobrClient Client, FakeHandler Handler) Fake(Func<string?> budget, Func<HttpResponseMessage>? check = null, Func<bool>? up = null)
    {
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
            if (url.Contains("/admin/v1/budget-check"))
            {
                return check?.Invoke() ?? FakeHandler.Json(CheckJson);
            }
            if (url.Contains("/admin/v1/resolve"))
            {
                return FakeHandler.Json(ResolvedJson);
            }
            if (url.Contains("/v1/ledger/calls"))
            {
                return FakeHandler.Json("""{"inserted":0,"skipped":0}""");
            }
            (string, string)[] headers = budget() is { } b ? [.. BobrHeaders, ("X-Bobr-Budget", b)] : BobrHeaders;
            return request.Headers.Accept.Any(a => a.MediaType == "text/event-stream")
                ? FakeHandler.Answer(HttpStatusCode.OK, StreamBody, "text/event-stream", headers)
                : FakeHandler.Json(CompletionJson, headers);
        });
        var client = new BobrClient(
            new BobrOptions { Url = "http://bobr.test", Key = "k", VendorKeys = new Dictionary<string, string> { ["fake-a"] = "sk-a" } },
            new HttpClient(handler) { Timeout = Timeout.InfiniteTimeSpan });
        return (client, handler);
    }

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
    public async Task BudgetHeaderIsRead()
    {
        string? header = Example;
        var (client, _) = Fake(() => header);
        using var _ = client;
        Assert.Equal(new BudgetMark("b1", "tenant=t1", 0.83, 51.2, 1764547200, "over"), (await client.CallAsync(Ask, Ct)).Budget);

        header = "name=\"soft-cap\", used=1.0, remaining=0.0, action=over"; // no bucket, no resets
        Assert.Equal(new BudgetMark("soft-cap", "", 1, 0, null, "over"), (await client.CallAsync(Ask, Ct)).Budget);
        Assert.Equal(new BudgetMark("soft-cap", "", 1, 0, null, "over"), (await Last(client.StreamAsync(Ask, Ct))).Budget);

        header = null;
        Assert.Null((await client.CallAsync(Ask, Ct)).Budget);
    }

    [Theory]
    [InlineData("bucket=\"tenant=t1\", used=0.5, remaining=1.0, action=over")] // no name
    [InlineData("name=\"b1\", used=lots, remaining=1.0, action=over")] // used is not a number
    [InlineData("name=\"b1, used=0.5, remaining=1.0, action=over")] // a quote left open
    [InlineData("%%% not a dictionary")]
    public async Task BadBudgetHeaderIsNull(string header)
    {
        var (client, _) = Fake(() => header);
        using var _ = client;
        var result = await client.CallAsync(Ask, Ct);
        Assert.Equal("gateway", result.Via);
        Assert.Null(result.Budget);
    }

    [Fact]
    public void BudgetHeaderEdgeCases()
    {
        Assert.Equal(new BudgetMark("a \"b\" \\ c, d", "", 0, -1.5, -1, "switched"),
            OpenAi.ParseBudget("name=\"a \\\"b\\\" \\\\ c, d\", used=0, remaining=-1.5, resets=-1, action=\"switched\", later=?1, x=:aGk=:"));
        Assert.Equal(new BudgetMark("b1", "", 1, 2, null, "some-new:value/1"),
            OpenAi.ParseBudget("\tname=\"b1\" ,used=1,remaining=2,action=some-new:value/1"));
        string[] bad =
        [
            "", " ", "garbage", "name=\"b1\"",
            "used=1, remaining=2, action=over", "name=\"\", used=1, remaining=2, action=over",
            "name=\"b1\", used=1, remaining=2", "name=\"b1\", used=1, remaining=2, action=\"\"",
            "name=b1, used=1, remaining=2, action=over", "name=\"b1\", bucket=t1, used=1, remaining=2, action=over",
            "name=\"b1\", used=\"1\", remaining=2, action=over", "name=\"b1\", used=1, remaining=lots, action=over",
            "name=\"b1\", used=1e3, remaining=2, action=over", "name=\"b1\", used=.5, remaining=2, action=over",
            "name=\"b1\", used=1, remaining=2, resets=1.5, action=over", "name=\"b1\", used=1, remaining=2, resets=1234567890123456, action=over",
            "name=\"b1\", used=1, remaining=2, action=1over", "name=\"b1, used=1, remaining=2, action=over",
            "name=\"b\\1\", used=1, remaining=2, action=over", "name=\"b1\"x, used=1, remaining=2, action=over",
            "name=\"bé1\", used=1, remaining=2, action=over", "name=\"b1\", used=1, remaining=2, action=over,",
            "Name=\"b1\", used=1, remaining=2, action=over", "name = \"b1\", used=1, remaining=2, action=over",
            $"name=\"b1\", used=1{new string('0', 400)}, remaining=2, action=over",
            "name=\"b1\", used=1, remaining=2\n, action=over", "name=\"b1\", used=1, remaining=2, action=over\n",
        ];
        foreach (var value in bad)
        {
            Assert.Null(OpenAi.ParseBudget(value));
        }
        Assert.Null(OpenAi.ParseBudget(null));
    }

    [Theory]
    [InlineData("name=\"b1\", fresh, used=1, remaining=2, action=over")] // a flag, with no =
    [InlineData("name=\"b1\", used=1, remaining=2, action=over, x=1;a=2, y;b=\"c, d\"")] // parameters
    [InlineData("name=\"b1\", x=(1 \"a, b\" c);p, used=1, remaining=2, action=over")] // a list in parentheses
    public void UnknownBudgetKeyIsSkippedWhateverFollowsIt(string header) =>
        Assert.Equal(new BudgetMark("b1", "", 1, 2, null, "over"), OpenAi.ParseBudget(header));

    [Theory]
    [InlineData("name=\"b1\", used=1, remaining=2, action")] // a known key as a flag
    [InlineData("name=\"b1\";p=1, used=1, remaining=2, action=over")] // parameters on a known key
    [InlineData("name=\"b1\", used=1;p, remaining=2, action=over")]
    [InlineData("name=\"b1\", X=1, used=1, remaining=2, action=over")] // not a key
    public void KnownBudgetKeyStaysStrict(string header) => Assert.Null(OpenAi.ParseBudget(header));

    [Fact]
    public async Task DirectResultHasNoBudget()
    {
        var up = true;
        var (client, _) = Fake(() => Example, up: () => up);
        using var _ = client;
        Assert.NotNull((await client.CallAsync(Ask, Ct)).Budget);
        await client.FlushAsync(Ct); // waits for the refresh the call started
        up = false;
        var direct = await client.CallAsync(Ask, Ct);
        Assert.Equal("direct", direct.Via);
        Assert.Null(direct.Budget);
    }

    [Fact]
    public async Task CheckBudgetsSendsTheQueryAndReturnsTheAnswer()
    {
        var up = true;
        var (client, handler) = Fake(() => null, up: () => up);
        using var _ = client;
        // A queued row of a direct call stays queued: a check posts nothing.
        await client.ResolveAsync(new ResolveQuery { Operation = "support.reply" }, Ct);
        up = false;
        await client.CallAsync(Ask, Ct);
        up = true;
        var posts = handler.Seen.Count(s => s.Url.Contains("/v1/ledger/calls"));

        var check = await client.CheckBudgetsAsync(new BudgetCheckQuery { Operation = "support.capped", Tenant = "t 1", Entity = "e&1" }, Ct);
        Assert.False(check.WouldAdmit);
        Assert.Equal("small-0", check.SwitchTo);
        Assert.Equal([new BudgetCheckBucket("capped-hard", "tenant=t 1", "calls", 1, 1, 0, true)], check.Budgets);
        Assert.True(check.Raw.GetProperty("later").GetProperty("kept").GetBoolean()); // a field the SDK does not know, kept
        Assert.Equal("enforce", check.Raw.GetProperty("budgets")[0].GetProperty("mode").GetString());

        await client.CheckBudgetsAsync(new BudgetCheckQuery { Operation = "support.reply" }, Ct);
        var checks = handler.Seen.Where(s => s.Url.Contains("/admin/v1/budget-check")).ToList();
        Assert.Equal(2, checks.Count);
        Assert.Equal("/admin/v1/budget-check", checks[0].Request.RequestUri!.AbsolutePath);
        Assert.Equal("?operation=support.capped&tenant=t%201&entity=e%261", checks[0].Request.RequestUri!.Query); // as sent, escaped
        Assert.Equal("Bearer k", checks[0].Authorization);
        Assert.Null(checks[0].Body);
        Assert.Equal("http://bobr.test/admin/v1/budget-check?operation=support.reply", checks[1].Url);
        Assert.Equal(posts, handler.Seen.Count(s => s.Url.Contains("/v1/ledger/calls")));
    }

    [Fact]
    public async Task CheckBudgetsErrorIsR4()
    {
        var up = true;
        HttpResponseMessage answer = FakeHandler.Answer(HttpStatusCode.Forbidden,
            """{"error":{"code":"forbidden","message":"the key cannot check budgets"}}""", "application/json", ("X-Bobr-Call-Id", "c9"));
        var (client, handler) = Fake(() => null, () => answer, () => up);
        using var _ = client;
        var query = new BudgetCheckQuery { Operation = "support.capped" };

        var e = await Assert.ThrowsAsync<BobrException>(() => client.CheckBudgetsAsync(query, Ct));
        Assert.Equal(("forbidden", 403, "the key cannot check budgets", "c9", false), (e.Code, e.Status, e.Message, e.CallId, e.Retryable));

        answer = FakeHandler.Json("""["not","an","object"]""");
        e = await Assert.ThrowsAsync<BobrException>(() => client.CheckBudgetsAsync(query, Ct));
        Assert.Equal(("bad_response", 200), (e.Code, e.Status));

        answer = FakeHandler.Answer(HttpStatusCode.ServiceUnavailable, "gateway unavailable", "text/plain"); // a proxy: an error, never a fallback
        e = await Assert.ThrowsAsync<BobrException>(() => client.CheckBudgetsAsync(query, Ct));
        Assert.Equal(("http_503", 503), (e.Code, e.Status));

        up = false;
        e = await Assert.ThrowsAsync<BobrException>(() => client.CheckBudgetsAsync(query, Ct));
        Assert.Equal(("gateway_unreachable", 0), (e.Code, e.Status));

        Assert.Equal(4, handler.Seen.Count(s => s.Url.Contains("/admin/v1/budget-check"))); // each sent once
        Assert.DoesNotContain(handler.Seen, s => s.Url.StartsWith("https://vendor.test/"));
    }
}
