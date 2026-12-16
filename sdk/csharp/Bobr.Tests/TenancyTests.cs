// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

using System.Net;
using System.Text.Json;
using System.Text.Json.Nodes;
using static Bobr.Tests.FallbackTests;

namespace Bobr.Tests;

// TenancyTests covers picks and privacy on a call, the payer and privacy of its answer, the final codes, the cache key
// with a pick or a privacy requirement, and the tenant key and pick helpers.
public class TenancyTests
{
    static CancellationToken Ct => TestContext.Current.CancellationToken;

    const string Sse = "data: {\"choices\":[{\"delta\":{\"content\":\"hi\"}}]}\n\ndata: [DONE]\n\n";

    // Rig is a fake bobr at http://bobr.test in front of the vendor at https://vendor.test. Gateway may answer a request
    // to bobr; when it answers null the default goes out. Up false refuses every request to bobr.
    sealed class Rig
    {
        public Func<HttpRequestMessage, HttpResponseMessage?> Gateway { get; set; } = _ => null;
        public bool Up { get; set; } = true;
        public FakeHandler Handler { get; }

        public Rig() => Handler = new FakeHandler(request =>
        {
            var url = request.RequestUri!.AbsoluteUri;
            if (url.StartsWith("https://vendor.test/"))
            {
                return FakeHandler.Json(CompletionJson);
            }
            if (!Up)
            {
                throw new HttpRequestException("Connection refused");
            }
            if (Gateway(request) is { } answer)
            {
                return answer;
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
                ? FakeHandler.Answer(HttpStatusCode.OK, Sse, "text/event-stream", BobrHeaders)
                : FakeHandler.Json(CompletionJson, BobrHeaders);
        });

        public BobrClient Client(string? configPath = null) => new(
            new BobrOptions { Url = "http://bobr.test", Key = "k", VendorKeys = new Dictionary<string, string> { ["fake-a"] = "sk-a" }, ConfigPath = configPath },
            new HttpClient(Handler) { Timeout = Timeout.InfiniteTimeSpan });

        public List<HttpRequestMessage> Sent => [.. Handler.Seen.Select(s => s.Request)];
        public List<HttpRequestMessage> Chats => [.. Sent.Where(r => r.RequestUri!.AbsoluteUri.StartsWith("http://bobr.test/v1/chat/completions"))];
        public List<HttpRequestMessage> ToVendor => [.. Sent.Where(r => r.RequestUri!.AbsoluteUri.StartsWith("https://vendor.test/"))];
        public JsonNode? LastBody => Handler.Seen[^1].Body;
    }

    static string? H(HttpRequestMessage request, string name) =>
        request.Headers.TryGetValues(name, out var values) ? string.Join(", ", values) : null;

    static HttpResponseMessage Error(HttpStatusCode status, string code, params (string, string)[] headers) =>
        FakeHandler.Answer(status, $$$"""{"error":{"code":"{{{code}}}","message":"bobr said {{{code}}}"}}""", "application/json", headers);

    static async Task<List<StreamEvent>> Drain(IAsyncEnumerable<StreamEvent> events)
    {
        var all = new List<StreamEvent>();
        await foreach (var e in events)
        {
            all.Add(e);
        }
        return all;
    }

    [Fact]
    public async Task SendsPickAndPrivacyHeaders()
    {
        var rig = new Rig();
        using var client = rig.Client();
        await client.CallAsync(Ask with { Pick = "alt-1", Privacy = new PrivacyNeed { Zdr = true, NoTraining = true, Regions = ["eu", "us"] } }, Ct);
        Assert.Equal("alt-1", H(rig.Chats[^1], "X-Bobr-Pick"));
        Assert.Equal("zdr, no-training, region=eu, region=us", H(rig.Chats[^1], "X-Bobr-Privacy"));

        await client.CallAsync(Ask with { Privacy = new PrivacyNeed() }, Ct);
        Assert.Null(H(rig.Chats[^1], "X-Bobr-Privacy"));
        Assert.Null(H(rig.Chats[^1], "X-Bobr-Pick"));

        await Drain(client.StreamAsync(Ask with { Pick = "alt-1", Privacy = new PrivacyNeed { Regions = ["eu-west-1"] } }, Ct));
        Assert.Equal("alt-1", H(rig.Chats[^1], "X-Bobr-Pick"));
        Assert.Equal("region=eu-west-1", H(rig.Chats[^1], "X-Bobr-Privacy"));
    }

    [Fact]
    public async Task RefusesABadRegionBeforeSending()
    {
        var rig = new Rig();
        using var client = rig.Client();
        // The region is quoted as JSON, as TypeScript's JSON.stringify quotes it: a control character is escaped.
        var bad = new[]
        {
            ("eu,zdr", "\"eu,zdr\""), ("EU", "\"EU\""), ("-eu", "\"-eu\""), ("", "\"\""), (new string('a', 65), $"\"{new string('a', 65)}\""),
            ("region=eu", "\"region=eu\""), ("eu\n", "\"eu\\n\""), ("é<\u0001", "\"é<\\u0001\""),
        };
        foreach (var (region, quoted) in bad)
        {
            var e = await Assert.ThrowsAsync<BobrException>(() => client.CallAsync(Ask with { Privacy = new PrivacyNeed { Regions = [region] } }, Ct));
            Assert.Equal("invalid", e.Code);
            Assert.Equal(0, e.Status);
            Assert.Equal($"privacy region {quoted} must be lowercase letters, digits and dashes", e.Message);
            e = await Assert.ThrowsAsync<BobrException>(() =>
                client.ResolveAsync(new ResolveQuery { Operation = "support.reply", Privacy = new PrivacyNeed { Regions = [region] } }, Ct));
            Assert.Equal("invalid", e.Code);
        }
        var stream = await Assert.ThrowsAsync<BobrException>(() => Drain(client.StreamAsync(Ask with { Privacy = new PrivacyNeed { Regions = ["eu,zdr"] } }, Ct)));
        Assert.Equal("invalid", stream.Code);
        var resolve = await Assert.ThrowsAsync<BobrException>(() =>
            client.ResolveAsync(new ResolveQuery { Operation = "support.reply", Privacy = new PrivacyNeed { Regions = ["eu=1"] } }, Ct));
        Assert.Equal("invalid", resolve.Code);
        Assert.Empty(rig.Sent);
    }

    [Fact]
    public async Task ReadsPayerAndPrivacy()
    {
        (string, string)[] extra = [("X-Bobr-Payer", "tenant"), ("X-Bobr-Privacy", "zdr")];
        var rig = new Rig
        {
            Gateway = request => !request.RequestUri!.AbsoluteUri.Contains("/v1/chat/completions") ? null
                : request.Headers.Accept.Any(a => a.MediaType == "text/event-stream")
                    ? FakeHandler.Answer(HttpStatusCode.OK, Sse, "text/event-stream", [.. BobrHeaders, .. extra])
                    : FakeHandler.Json(CompletionJson, [.. BobrHeaders, .. extra]),
        };
        using var client = rig.Client();
        var with = await client.CallAsync(Ask, Ct);
        Assert.Equal("tenant", with.Payer);
        Assert.Equal("zdr", with.Privacy);

        extra = [];
        var without = await client.CallAsync(Ask, Ct);
        Assert.Equal("", without.Payer);
        Assert.Equal("", without.Privacy);

        extra = [("X-Bobr-Privacy", "zdr, region=eu")]; // bobr sends no payer on a stream
        var result = (await Drain(client.StreamAsync(Ask, Ct)))[^1].Result!;
        Assert.Equal("", result.Payer);
        Assert.Equal("zdr, region=eu", result.Privacy);
    }

    [Fact]
    public async Task FinalCodesAreNeverRetryable()
    {
        HttpResponseMessage answer = FakeHandler.Json("{}");
        var rig = new Rig { Gateway = request => request.RequestUri!.AbsoluteUri.Contains("/v1/chat/completions") ? answer : null };
        using var client = rig.Client();
        (string, string)[] retry = [("X-Bobr-Call-Id", "c9"), ("x-should-retry", "true")];

        answer = Error(HttpStatusCode.BadGateway, "tenant_key_rejected", [.. retry, ("Retry-After", "3")]);
        var e = await Assert.ThrowsAsync<BobrException>(() => client.CallAsync(Ask, Ct));
        Assert.Equal(("tenant_key_rejected", 502, false, "c9"), (e.Code, e.Status, e.Retryable, e.CallId));
        foreach (var code in new[] { "privacy_unmet", "pick_not_allowed", "tenant_key_required" })
        {
            answer = Error(HttpStatusCode.BadRequest, code, retry);
            e = await Assert.ThrowsAsync<BobrException>(() => client.CallAsync(Ask, Ct));
            Assert.Equal((code, 400, false), (e.Code, e.Status, e.Retryable));
            answer = Error(HttpStatusCode.BadRequest, code, retry);
            e = await Assert.ThrowsAsync<BobrException>(() => Drain(client.StreamAsync(Ask, Ct)));
            Assert.Equal((code, 400, false), (e.Code, e.Status, e.Retryable));
        }
        answer = Error(HttpStatusCode.TooManyRequests, "limited", [.. retry, ("Retry-After", "2")]);
        e = await Assert.ThrowsAsync<BobrException>(() => client.CallAsync(Ask, Ct));
        Assert.Equal(("limited", 429, true, TimeSpan.FromSeconds(2)), (e.Code, e.Status, e.Retryable, e.RetryAfter));
        Assert.Equal(8, rig.Chats.Count); // one request per call: never retried
        Assert.Empty(rig.ToVendor);
    }

    [Fact]
    public async Task AFinalCodeWithoutACallIdIsNotAFallback()
    {
        Func<HttpResponseMessage>? answer = null;
        var rig = new Rig { Gateway = request => request.RequestUri!.AbsoluteUri.Contains("/v1/chat/completions") ? answer?.Invoke() : null };
        using var client = rig.Client();
        await client.ResolveAsync(new ResolveQuery { Operation = "support.reply" }, Ct); // a config the fallback could use

        answer = () => Error(HttpStatusCode.BadGateway, "tenant_key_rejected");
        var e = await Assert.ThrowsAsync<BobrException>(() => client.CallAsync(Ask, Ct));
        Assert.Equal(("tenant_key_rejected", 502, false), (e.Code, e.Status, e.Retryable));
        e = await Assert.ThrowsAsync<BobrException>(() => Drain(client.StreamAsync(Ask, Ct)));
        Assert.Equal(("tenant_key_rejected", 502), (e.Code, e.Status));
        answer = () => Error(HttpStatusCode.ServiceUnavailable, "privacy_unmet");
        e = await Assert.ThrowsAsync<BobrException>(() => client.CallAsync(Ask, Ct));
        Assert.Equal(("privacy_unmet", 503), (e.Code, e.Status));
        Assert.Empty(rig.ToVendor);
        Assert.Equal(0, await client.FlushAsync(Ct)); // no direct call, no row

        // A proxy's 502 with a text body is still the gateway being down (R5).
        answer = () => FakeHandler.Answer(HttpStatusCode.BadGateway, "bad gateway", "text/plain");
        var direct = await client.CallAsync(Ask, Ct);
        Assert.Equal(("direct", "", ""), (direct.Via, direct.Payer, direct.Privacy));
        Assert.Single(rig.ToVendor);
    }

    [Fact]
    public async Task ResolveQueryAndCacheKey()
    {
        var picked = JsonNode.Parse(ResolvedJson)!.AsObject();
        picked["model_name"] = "alt-1";
        picked["model"]!["route"]![0]!["vendors"]![0]!["vendor_model"] = "alt-1";
        var rig = new Rig
        {
            Gateway = request => request.RequestUri!.AbsoluteUri.Contains("/admin/v1/resolve") && request.RequestUri.Query.Contains("pick=alt-1")
                ? FakeHandler.Json(picked.ToJsonString()) : null,
        };
        using var client = rig.Client();
        await client.ResolveAsync(new ResolveQuery { Operation = "support.reply", Pick = "alt-1", Privacy = new PrivacyNeed { Zdr = true } }, Ct);
        var query = rig.Sent[^1].RequestUri!.Query;
        Assert.Contains("&pick=alt-1", query);
        Assert.Contains("&privacy=zdr", query);
        Assert.Contains("&fallback=true", query);

        rig.Up = false;
        var direct = await client.CallAsync(Ask with { Pick = "alt-1", Privacy = new PrivacyNeed { Zdr = true } }, Ct);
        Assert.Equal(("direct", "alt-1"), (direct.Via, direct.Model));
        Assert.Equal("alt-1", (string?)rig.LastBody!["model"]);
        var e = await Assert.ThrowsAsync<BobrException>(() => client.CallAsync(Ask with { Pick = "alt-1" }, Ct));
        Assert.Equal(("gateway_unreachable", 0), (e.Code, e.Status));
        e = await Assert.ThrowsAsync<BobrException>(() => client.CallAsync(Ask, Ct)); // nothing resolved without a pick
        Assert.Equal("gateway_unreachable", e.Code);
        Assert.Single(rig.ToVendor);

        // A refresh after a call carries the call's pick and privacy.
        rig.Up = true;
        await client.CallAsync(Ask with { Pick = "alt-2", Privacy = new PrivacyNeed { NoTraining = true, Regions = ["eu"] } }, Ct);
        await client.FlushAsync(Ct);
        var refresh = rig.Sent.Last(r => r.RequestUri!.AbsoluteUri.Contains("/admin/v1/resolve")).RequestUri!.Query;
        Assert.Contains("&pick=alt-2", refresh);
        Assert.Contains("&privacy=" + Uri.EscapeDataString("no-training, region=eu"), refresh);

        // A config file of four-value keys, as an older client wrote it, still serves a call with no pick or privacy.
        var dir = Directory.CreateTempSubdirectory("bobr-tenancy-");
        try
        {
            var path = Path.Combine(dir.FullName, "bobr-config.json");
            var file = new JsonObject { ["support.reply\0\0\0"] = new JsonObject { ["resolved"] = JsonNode.Parse(ResolvedJson), ["at"] = DateTimeOffset.UtcNow.ToUnixTimeMilliseconds() } };
            File.WriteAllText(path, file.ToJsonString());
            if (!OperatingSystem.IsWindows())
            {
                File.SetUnixFileMode(path, UnixFileMode.UserRead | UnixFileMode.UserWrite);
            }
            var older = new Rig { Up = false };
            using var restarted = older.Client(path);
            Assert.Equal("direct", (await restarted.CallAsync(Ask, Ct)).Via);
            e = await Assert.ThrowsAsync<BobrException>(() => restarted.CallAsync(Ask with { Privacy = new PrivacyNeed { Zdr = true } }, Ct));
            Assert.Equal("gateway_unreachable", e.Code);
        }
        finally
        {
            dir.Delete(recursive: true);
        }
    }

    [Fact]
    public async Task TenantKeysSetSendsOneRequestAndKeepsNoKey()
    {
        const string write = """{"tenant_key":{"id":"tk_1","tenant":"acme corp/eu","vendor":"fake-a","hint":"st-1","verified":"ok","mode":"fallback","created_at":"2026-01-02T03:04:05Z","created_by":"admin","unknown":1},"change":{"id":7}}""";
        Func<HttpResponseMessage> answer = () => FakeHandler.Json(write);
        var rig = new Rig { Gateway = request => request.RequestUri!.AbsoluteUri.Contains("/admin/v1/tenants/") ? answer() : null };
        using var client = rig.Client();
        var got = await client.TenantKeys.SetAsync("acme corp/eu", "fake-a", "sk-test-1", new Audit("onboarding"),
            claims: new TenantKeyClaims(Zdr: "account", Evidence: "test DPA"), cancellationToken: Ct);
        Assert.Equal(("tk_1", "acme corp/eu", "st-1", "fallback", "2026-01-02T03:04:05Z"), (got.TenantKey!.Id, got.TenantKey.Tenant, got.TenantKey.Hint, got.TenantKey.Mode, got.TenantKey.CreatedAt));
        Assert.Equal(7, got.Change!.Value.GetProperty("id").GetInt32());
        var sent = Assert.Single(rig.Sent);
        Assert.Equal(HttpMethod.Put, sent.Method);
        Assert.Equal("http://bobr.test/admin/v1/tenants/acme%20corp%2Feu/keys/fake-a", sent.RequestUri!.AbsoluteUri);
        Assert.True(JsonNode.DeepEquals(JsonNode.Parse("""{"key":"sk-test-1","privacy":{"zdr":"account","evidence":"test DPA"}}"""), rig.LastBody));
        Assert.Equal("onboarding", H(sent, "X-Bobr-Reason"));
        Assert.Equal("Bearer k", H(sent, "Authorization"));

        foreach (var message in new[] { "vendor fake-a refused this key (401)", "a proxy echoed sk-test-1 back" })
        {
            answer = () => FakeHandler.Answer(HttpStatusCode.BadRequest, $$$"""{"error":{"code":"invalid","message":"{{{message}}}"}}""", "application/json");
            var e = await Assert.ThrowsAsync<BobrException>(() => client.TenantKeys.SetAsync("acme", "fake-a", "sk-test-1", new Audit("onboarding"), cancellationToken: Ct));
            Assert.Equal(("invalid", 400), (e.Code, e.Status));
            Assert.DoesNotContain("sk-test-1", e.Message);
            Assert.DoesNotContain("sk-test-1", e.ToString());
        }
        Assert.Equal(3, rig.Sent.Count); // one request per write: no resolve, no ledger post, no retry
    }

    [Fact]
    public async Task SetModeSendsTheMode()
    {
        var rig = new Rig { Gateway = _ => FakeHandler.Json("""{"tenant_key":{"id":"tk_1","tenant":"acme","vendor":"fake-a","mode":"exclusive"},"change":null}""") };
        using var client = rig.Client();
        var got = await client.TenantKeys.SetModeAsync("acme", "fake-a", "exclusive", new Audit("customer asked"), Ct);
        Assert.Equal("exclusive", got.TenantKey!.Mode);
        Assert.Null(got.Change);
        var sent = rig.Sent[^1];
        Assert.Equal(HttpMethod.Patch, sent.Method);
        Assert.Equal("http://bobr.test/admin/v1/tenants/acme/keys/fake-a", sent.RequestUri!.AbsoluteUri);
        Assert.True(JsonNode.DeepEquals(JsonNode.Parse("""{"mode":"exclusive"}"""), rig.LastBody));
        Assert.Equal("customer asked", H(sent, "X-Bobr-Reason"));

        var e = await Assert.ThrowsAsync<BobrException>(() => client.TenantKeys.SetModeAsync("acme", "fake-a", "required", new Audit("r"), Ct));
        Assert.Equal(("invalid", 0), (e.Code, e.Status));
        Assert.Single(rig.Sent);

        await client.TenantKeys.SetAsync("acme", "fake-a", "sk-test-2", new Audit("r"), mode: "exclusive", cancellationToken: Ct);
        Assert.True(JsonNode.DeepEquals(JsonNode.Parse("""{"key":"sk-test-2","mode":"exclusive"}"""), rig.LastBody));
        await client.TenantKeys.SetAsync("acme", "fake-a", "sk-test-3", new Audit("r"), verify: false, cancellationToken: Ct);
        Assert.True(JsonNode.DeepEquals(JsonNode.Parse("""{"key":"sk-test-3","verify":false}"""), rig.LastBody));
    }

    [Fact]
    public async Task AWritesNoteIsOptional()
    {
        var rig = new Rig { Gateway = _ => FakeHandler.Json("""{"tenant_key":{},"change":null}""") };
        using var client = rig.Client();
        var blank = new Audit(" ");
        await client.TenantKeys.SetAsync("acme", "fake-a", "sk-test-1", blank, cancellationToken: Ct);
        await client.TenantKeys.SetModeAsync("acme", "fake-a", "fallback", new Audit(), Ct);
        await client.TenantKeys.RevokeAsync("acme", "fake-a", blank, Ct);
        await client.TenantKeys.RevokeAsync("acme", "fake-a", null!, Ct);
        await client.Picks.SetAsync(new PickScope(Operation: "support.pickable", Tenant: "t2"), "alt-1", new Audit(""), Ct);
        await client.Picks.DeleteAsync(new PickScope(Operation: "support.pickable", Tenant: "t2"), blank, Ct);
        Assert.Equal(6, rig.Sent.Count);
        foreach (var s in rig.Sent)
        {
            Assert.Null(H(s, "X-Bobr-Reason"));
        }

        await client.TenantKeys.SetModeAsync("acme", "fake-a", "fallback", new Audit(" customer asked "), Ct);
        Assert.Equal("customer asked", H(rig.Sent[^1], "X-Bobr-Reason"));

        await client.TenantKeys.RevokeAsync("acme", "fake-a", new Audit("offboarding", OnBehalfOf: "TICKET-9", DryRun: true), Ct);
        var sent = rig.Sent[^1];
        Assert.Equal(HttpMethod.Delete, sent.Method);
        Assert.Equal("http://bobr.test/admin/v1/tenants/acme/keys/fake-a?dry_run=true", sent.RequestUri!.AbsoluteUri);
        Assert.Equal("offboarding", H(sent, "X-Bobr-Reason"));
        Assert.Equal("TICKET-9", H(sent, "X-Bobr-On-Behalf-Of"));
        Assert.Null(rig.LastBody);
    }

    // A tenant or vendor of "." or ".." is a dot segment: .NET drops it from the path, so ".." would reach another route
    // (DELETE /admin/v1/tenants/../keys/<id> is DELETE /admin/v1/keys/<id>, an API key).
    [Fact]
    public async Task RefusesAnEmptyOrDotTenantOrVendorBeforeSending()
    {
        var rig = new Rig { Gateway = _ => FakeHandler.Json("""{"tenant_key":{},"change":null,"keys":[],"next_cursor":""}""") };
        using var client = rig.Client();
        foreach (var name in new[] { "", ".", "..", null })
        {
            var calls = new (string What, Func<Task> Call)[]
            {
                ("tenant", () => client.TenantKeys.SetAsync(name!, "fake-a", "sk-test-1", new Audit("r"), cancellationToken: Ct)),
                ("vendor", () => client.TenantKeys.SetAsync("acme", name!, "sk-test-1", new Audit("r"), cancellationToken: Ct)),
                ("tenant", () => client.TenantKeys.SetModeAsync(name!, "fake-a", "fallback", new Audit("r"), Ct)),
                ("vendor", () => client.TenantKeys.SetModeAsync("acme", name!, "fallback", new Audit("r"), Ct)),
                ("tenant", () => client.TenantKeys.RevokeAsync(name!, "fake-a", new Audit("r"), Ct)),
                ("vendor", () => client.TenantKeys.RevokeAsync("acme", name!, new Audit("r"), Ct)),
            };
            foreach (var (what, call) in calls)
            {
                var e = await Assert.ThrowsAsync<BobrException>(call);
                Assert.Equal(("invalid", 0, $"{what} must not be empty, . or .."), (e.Code, e.Status, e.Message));
            }
            if (!string.IsNullOrEmpty(name)) // no tenant lists the project's keys
            {
                var e = await Assert.ThrowsAsync<BobrException>(() => client.TenantKeys.ListAsync(name, cancellationToken: Ct));
                Assert.Equal(("invalid", 0, "tenant must not be empty, . or .."), (e.Code, e.Status, e.Message));
            }
        }
        Assert.Empty(rig.Sent);
        // A dot inside a name is no dot segment.
        await client.TenantKeys.RevokeAsync("...", "fake.a", new Audit("r"), Ct);
        Assert.Equal("http://bobr.test/admin/v1/tenants/.../keys/fake.a", rig.Sent[^1].RequestUri!.AbsoluteUri);
        await client.TenantKeys.ListAsync("a/..", cancellationToken: Ct);
        Assert.Equal("http://bobr.test/admin/v1/tenants/a%2F../keys", rig.Sent[^1].RequestUri!.AbsoluteUri);
    }

    [Fact]
    public async Task Lists()
    {
        var rig = new Rig
        {
            Gateway = request => FakeHandler.Json(request.RequestUri!.AbsoluteUri.Contains("/picks")
                ? """{"picks":[{"operation":"support.pickable","tenant":"t2","model":"alt-1","set_at":"2026-01-02T03:04:05Z"}],"next_cursor":""}"""
                : """{"keys":[{"id":"tk_1","tenant":"acme","vendor":"fake-a","health":{"calls_30d":4}}],"next_cursor":"n2"}"""),
        };
        using var client = rig.Client();
        var keys = await client.TenantKeys.ListAsync(cancellationToken: Ct);
        Assert.Equal(("tk_1", "n2", 4), (keys.Keys[0].Id, keys.NextCursor, keys.Keys[0].Health!.Value.GetProperty("calls_30d").GetInt32()));
        Assert.Equal("http://bobr.test/admin/v1/tenant-keys", rig.Sent[^1].RequestUri!.AbsoluteUri);
        await client.TenantKeys.ListAsync("acme", vendor: "fake-a", limit: 10, cancellationToken: Ct);
        Assert.Equal("http://bobr.test/admin/v1/tenants/acme/keys?vendor=fake-a&limit=10", rig.Sent[^1].RequestUri!.AbsoluteUri);
        await client.TenantKeys.ListAsync(cursor: "n2", cancellationToken: Ct);
        Assert.Equal("http://bobr.test/admin/v1/tenant-keys?cursor=n2", rig.Sent[^1].RequestUri!.AbsoluteUri);
        var picks = await client.Picks.ListAsync(new PickScope(Tenant: "t2"), cancellationToken: Ct);
        Assert.Equal(("alt-1", "support.pickable", ""), (picks.Picks[0].Model, picks.Picks[0].Operation, picks.NextCursor));
        Assert.Equal("http://bobr.test/admin/v1/picks?tenant=t2", rig.Sent[^1].RequestUri!.AbsoluteUri);
        Assert.All(rig.Sent, r =>
        {
            Assert.Equal(HttpMethod.Get, r.Method);
            Assert.Null(H(r, "X-Bobr-Reason"));
        });
    }

    [Fact]
    public async Task PicksWrite()
    {
        const string answer = """{"pick":{"operation":"support.pickable","tenant":"t2","model":"alt-1"},"change":{"id":1}}""";
        var rig = new Rig { Gateway = _ => FakeHandler.Json(answer) };
        using var client = rig.Client();
        var got = await client.Picks.SetAsync(new PickScope(Operation: "support.pickable", Tenant: "t2"), "alt-1", new Audit("r"), Ct);
        Assert.Equal("alt-1", got.GetProperty("pick").GetProperty("model").GetString());
        var sent = rig.Sent[^1];
        Assert.Equal(HttpMethod.Put, sent.Method);
        Assert.Equal("http://bobr.test/admin/v1/picks", sent.RequestUri!.AbsoluteUri);
        Assert.True(JsonNode.DeepEquals(JsonNode.Parse("""{"operation":"support.pickable","tenant":"t2","model":"alt-1"}"""), rig.LastBody));
        Assert.Equal("r", H(sent, "X-Bobr-Reason"));

        await client.Picks.DeleteAsync(new PickScope(Group: "support", Entity: "e9"), new Audit("r"), Ct);
        Assert.Equal(HttpMethod.Delete, rig.Sent[^1].Method);
        Assert.Equal("http://bobr.test/admin/v1/picks?group=support&entity=e9", rig.Sent[^1].RequestUri!.AbsoluteUri);

        var before = rig.Sent.Count;
        var bad = new Func<Task>[]
        {
            () => client.Picks.SetAsync(new PickScope("support.pickable", "support", "t2"), "alt-1", new Audit("r"), Ct),
            () => client.Picks.SetAsync(new PickScope(Tenant: "t2"), "alt-1", new Audit("r"), Ct),
            () => client.Picks.DeleteAsync(new PickScope("support.pickable", "support", "t2"), new Audit("r"), Ct),
            () => client.Picks.DeleteAsync(new PickScope(Tenant: "t2"), new Audit("r"), Ct),
        };
        foreach (var write in bad)
        {
            var e = await Assert.ThrowsAsync<BobrException>(write);
            Assert.Equal(("invalid", 0, "set exactly one of operation and group"), (e.Code, e.Status, e.Message));
        }
        Assert.Equal(before, rig.Sent.Count);
    }

    [Fact]
    public async Task AdminHelpersNeverFallBack()
    {
        var down = false;
        var rig = new Rig { Gateway = _ => down ? FakeHandler.Answer(HttpStatusCode.ServiceUnavailable, "gateway unavailable", "text/plain") : null };
        using var client = rig.Client();
        await client.ResolveAsync(new ResolveQuery { Operation = "support.reply" }, Ct); // a config a call could fall back on
        down = true;
        var before = rig.Sent.Count;
        var e = await Assert.ThrowsAsync<BobrException>(() => client.TenantKeys.ListAsync(cancellationToken: Ct));
        Assert.Equal(("http_503", 503, false), (e.Code, e.Status, e.Retryable));
        e = await Assert.ThrowsAsync<BobrException>(() => client.Picks.SetAsync(new PickScope(Group: "support", Tenant: "t2"), "alt-1", new Audit("r"), Ct));
        Assert.Equal(503, e.Status);
        Assert.Equal(before + 2, rig.Sent.Count);

        rig.Up = false;
        e = await Assert.ThrowsAsync<BobrException>(() => client.TenantKeys.RevokeAsync("acme", "fake-a", new Audit("r"), Ct));
        Assert.Equal(("gateway_unreachable", 0), (e.Code, e.Status));
        Assert.Equal(before + 3, rig.Sent.Count);
        Assert.Empty(rig.ToVendor);
    }
}
