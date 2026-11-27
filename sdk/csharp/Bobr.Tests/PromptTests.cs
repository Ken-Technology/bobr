// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

using System.Net;
using System.Security.Cryptography;
using System.Text;
using System.Text.Json;
using System.Text.Json.Nodes;
using static Bobr.Tests.FallbackTests;

namespace Bobr.Tests;

// PromptTests covers the prompt rules P1 to P8: the template language (render.json), the memory cache and its refresh,
// the disk cache, the fallback, variables and a fetched prompt on a call, and a bound prompt on the direct call.
public class PromptTests
{
    static CancellationToken Ct => TestContext.Current.CancellationToken;

    const string Name = "support/reply-system";
    const string Escaped = "support%2Freply-system";

    static string TextPrompt(string name, long version, string text, string? label = "production", string variables = "[]") =>
        $$"""{"name":{{JsonSerializer.Serialize(name)}},"version":{{version}}{{(label is null ? "" : $",\"label\":\"{label}\"")}},"type":"text","text":{{JsonSerializer.Serialize(text)}},"variables":{{variables}},"hash":"h{{version}}"}""";

    // FakeBobr is a fake bobr at http://bobr.test in front of the vendor at https://vendor.test. GET /v1/prompts/{name}
    // answers Prompts["<name>@<label>"] or Prompts["<name>@v<N>"] with the ETag "<its hash>", or 304 when If-None-Match
    // holds it, or 404; GET /v1/prompts?label= answers every prompt at that label. Resolve answers Resolved, the chat
    // route Gateway, the ledger 200, and the vendor CompletionJson. With Down every request to bobr is refused; Answer,
    // when set, answers every request to bobr instead.
    sealed class FakeBobr
    {
        public Dictionary<string, string> Prompts { get; } = new() { [$"{Name}@production"] = TextPrompt(Name, 1, "Hi {{customer_name}}.") };
        public bool Down { get; set; }
        public Func<HttpRequestMessage, CancellationToken, Task<HttpResponseMessage>>? Answer { get; set; }
        public Func<HttpRequestMessage, HttpResponseMessage> Gateway { get; set; } = _ => FakeHandler.Json(CompletionJson, BobrHeaders);
        public string Resolved { get; set; } = ResolvedJson;
        public FakeHandler Handler { get; }

        public FakeBobr() => Handler = new FakeHandler((request, ct) =>
        {
            var uri = request.RequestUri!;
            if (uri.Host == "vendor.test")
            {
                return Task.FromResult(FakeHandler.Json(CompletionJson));
            }
            if (Answer is { } answer)
            {
                return answer(request, ct);
            }
            if (Down)
            {
                throw new HttpRequestException("Connection refused");
            }
            var query = uri.Query.TrimStart('?').Split('&', StringSplitOptions.RemoveEmptyEntries).Select(p => p.Split('=', 2))
                .ToDictionary(p => p[0], p => Uri.UnescapeDataString(p[1]));
            var path = uri.AbsolutePath;
            if (path == "/v1/prompts")
            {
                var list = Prompts.Where(p => p.Key.EndsWith("@" + query["label"])).Select(p => p.Value);
                return Task.FromResult(FakeHandler.Json($$"""{"label":"{{query["label"]}}","prompts":[{{string.Join(",", list)}}]}""", ("ETag", "\"list\"")));
            }
            if (path.StartsWith("/v1/prompts/"))
            {
                var name = Uri.UnescapeDataString(path["/v1/prompts/".Length..]);
                var key = query.TryGetValue("version", out var v) ? $"{name}@v{v}" : $"{name}@{query["label"]}";
                if (!Prompts.TryGetValue(key, out var body))
                {
                    return Task.FromResult(FakeHandler.Answer(HttpStatusCode.NotFound, """{"error":{"code":"not_found","message":"no such prompt"}}""", "application/json"));
                }
                var etag = $"\"{JsonNode.Parse(body)!["hash"]}\"";
                return Task.FromResult(IfNoneMatch(request) == etag
                    ? FakeHandler.Answer(HttpStatusCode.NotModified, "", "application/json", ("ETag", etag))
                    : FakeHandler.Json(body, ("ETag", etag)));
            }
            if (path == "/admin/v1/resolve")
            {
                return Task.FromResult(FakeHandler.Json(Resolved));
            }
            return Task.FromResult(path == "/v1/ledger/calls" ? FakeHandler.Json("""{"inserted":1,"skipped":0}""") : Gateway(request));
        });

        public BobrClient Client(TimeSpan? ttl = null, string? cacheDir = null, TimeSpan? timeout = null) => new(
            new BobrOptions
            {
                Url = "http://bobr.test", Key = "k", VendorKeys = new Dictionary<string, string> { ["fake-a"] = "sk-a" },
                Timeout = timeout ?? TimeSpan.FromSeconds(60), PromptTtl = ttl ?? TimeSpan.FromSeconds(60), CacheDir = cacheDir,
            },
            new HttpClient(Handler) { Timeout = Timeout.InfiniteTimeSpan });

        // Sent is the requests to bobr whose URL, as sent, starts with prefix.
        public List<HttpRequestMessage> Sent(string prefix) =>
            [.. Handler.Seen.Select(s => s.Request).Where(r => r.RequestUri!.OriginalString.StartsWith(prefix))];

        public int VendorCalls => Handler.Seen.Count(s => s.Url.StartsWith("https://vendor.test/"));
    }

    // Tag is the ETag bobr's GET /v1/prompts/{name} sends with a prompt, which a preload stores (P3): the first 16 hex
    // characters of the SHA-256 of "<version> <hash>", in double quotes.
    static string Tag(long version, string hash) => "\"" + Convert.ToHexStringLower(SHA256.HashData(Encoding.UTF8.GetBytes($"{version} {hash}")))[..16] + "\"";

    static string? IfNoneMatch(HttpRequestMessage request) =>
        request.Headers.TryGetValues("If-None-Match", out var values) ? string.Join(",", values) : null;

    static Dictionary<string, object?> Values(params (string Name, object? Value)[] values) => values.ToDictionary(v => v.Name, v => v.Value);

    static ResolvedPrompt Parse(string json) => ResolvedPrompt.Parse(JsonSerializer.Deserialize<JsonElement>(json));

    // The render vectors

    static string RepoRoot()
    {
        var dir = new DirectoryInfo(AppContext.BaseDirectory);
        while (dir is not null && !File.Exists(Path.Combine(dir.FullName, "go.mod")))
        {
            dir = dir.Parent;
        }
        return dir?.FullName ?? throw new FileNotFoundException("no go.mod above " + AppContext.BaseDirectory);
    }

    static JsonElement[] Vectors() =>
        [.. JsonSerializer.Deserialize<JsonElement>(File.ReadAllText(Path.Combine(RepoRoot(), "sdk", "testcases", "prompts", "render.json"))).GetProperty("cases").EnumerateArray()];

    // VectorIndexes is one row per vector of render.json; a missing file is one row that fails, never a skip.
    public static TheoryData<int> VectorIndexes()
    {
        try
        {
            return [.. Enumerable.Range(0, Vectors().Length)];
        }
        catch (IOException)
        {
            return [-1];
        }
    }

    [Theory]
    [MemberData(nameof(VectorIndexes))]
    public void RenderJsonVectorsGiveTheirOutputOrError(int index)
    {
        Assert.True(index >= 0, "sdk/testcases/prompts/render.json was not found above the test folder");
        var v = Vectors()[index];
        var template = v.GetProperty("template").GetString()!;
        var declared = v.TryGetProperty("declared", out var d)
            ? d.Deserialize<List<PromptVariable>>(Wire.Options)!
            : PromptTemplate.Used([template]).Select(n => new PromptVariable { Name = n }).ToList();
        var values = v.GetProperty("variables").EnumerateObject()
            .ToDictionary(p => p.Name, p => p.Value.ValueKind == JsonValueKind.Null ? null : (object?)p.Value.Clone());
        var name = v.GetProperty("name").GetString();
        if (v.TryGetProperty("output", out var output))
        {
            Assert.True(output.GetString() == PromptTemplate.Render(template, declared, values), name);
            return;
        }
        var error = v.GetProperty("error");
        var names = error.GetProperty("names").EnumerateArray().Select(n => n.GetString()).ToList();
        var e = Assert.Throws<BobrException>(() => PromptTemplate.Render(template, declared, values));
        Assert.Equal(("invalid", 0), (e.Code, e.Status));
        Assert.Equal(error.GetProperty("code").GetString() == "missing_variable"
            ? "missing variables: " + string.Join(", ", names)
            : $"variables {string.Join(", ", names)} must be strings, numbers or booleans", e.Message);
    }

    [Fact]
    public void AValueIsNeverScannedAgain()
    {
        Assert.Equal("{{b}}x", PromptTemplate.Render("{{ a }}{{b}}", [], Values(("a", "{{b}}"), ("b", "x"))));
    }

    [Fact]
    public void NumbersAndBooleansAreWrittenAsJsonWritesThem()
    {
        object[] values = [1, 1.0, 1.5, 1e21, 1e-7, true, 42L, -0.0, -2, 0.000001, 1e20, 1.5e300, 0.1 + 0.2, 1.1f, 1.50m, false];
        string[] want = ["1", "1", "1.5", "1e+21", "1e-7", "true", "42", "0", "-2", "0.000001", "100000000000000000000", "1.5e+300", "0.30000000000000004", "1.1", "1.5", "false"];
        Assert.Equal(want, values.Select(v => PromptTemplate.JsonValue("n", v)));
        Assert.Equal("2.5", PromptTemplate.JsonValue("n", JsonSerializer.Deserialize<JsonElement>("2.50")));

        object?[] bad = [null, new Dictionary<string, string> { ["k"] = "hush" }, new[] { "hush" }, double.NaN, JsonSerializer.Deserialize<JsonElement>("null")];
        foreach (var v in bad)
        {
            var e = Assert.Throws<BobrException>(() => PromptTemplate.JsonValue("plan", v));
            Assert.Equal(("invalid", 0, "variables plan must be strings, numbers or booleans"), (e.Code, e.Status, e.Message));
        }
    }

    [Fact]
    public void OneErrorNamesEveryMissingRequiredVariable()
    {
        List<PromptVariable> declared = [new() { Name = "a" }, new() { Name = "b", Required = true }, new() { Name = "c", Required = false, Default = "x" }, new() { Name = "d", Required = false }];
        var e = Assert.Throws<BobrException>(() => PromptTemplate.Render("{{a}} {{b}} {{c}} {{d}} {{e}}", declared, Values(("c", "secret-value"))));
        Assert.Equal(("invalid", 0, "missing variables: a, b, e"), (e.Code, e.Status, e.Message));
        Assert.Equal("1 2 x [] 5", PromptTemplate.Render("{{a}} {{b}} {{c}} [{{d}}] {{e}}", declared, Values(("a", 1), ("b", 2), ("e", 5))));
    }

    [Fact]
    public void AChatPromptRendersItsMessagesWithoutPlaceholders()
    {
        var prompt = new Prompt(Parse("""
            {"name":"support/triage","version":1,"label":"production","type":"chat","hash":"h1",
             "messages":[{"role":"system","content":"Sort tickets for {{product}}."},{"placeholder":"messages"},{"role":"assistant","content":"Category:"}]}
            """), "production");
        Assert.Equal([new Message("system", "Sort tickets for Widget."), new Message("assistant", "Category:")], prompt.RenderMessages(Values(("product", "Widget"))));
        Assert.Equal("", prompt.Text);
        Assert.Throws<InvalidOperationException>(() => prompt.RenderText(Values(("product", "Widget"))));
        var e = Assert.Throws<BobrException>(() => prompt.RenderMessages());
        Assert.Equal("missing variables: product", e.Message);
        Assert.Throws<InvalidOperationException>(() => new Prompt(Parse(TextPrompt(Name, 1, "Hi.")), "production").RenderMessages());

        // A type that is neither is invalid, as the gateway refuses it, from either method.
        var unknown = new Prompt(Parse("""{"name":"a/b","version":1,"type":"voice","hash":"h1","text":"Hi."}"""), "production");
        foreach (var render in new Action[] { () => unknown.RenderText(), () => unknown.RenderMessages() })
        {
            e = Assert.Throws<BobrException>(render);
            Assert.Equal(("invalid", 0, "prompt a/b has unknown type \"voice\""), (e.Code, e.Status, e.Message));
        }
    }

    // The memory cache, the refresh and the fallback

    [Fact]
    public async Task AFreshCopyIsServedWithNoRequestAndAStaleOneRefreshesWithIfNoneMatch()
    {
        var bobr = new FakeBobr();
        using (var fresh = bobr.Client())
        {
            var p = await fresh.Prompts.GetAsync(Name, cancellationToken: Ct);
            Assert.Equal((Name, 1L, "production", "text", "Hi {{customer_name}}.", "h1", false), (p.Name, p.Version, p.Label, p.Type, p.Text, p.Hash, p.IsFallback));
            Assert.Equal(Name, p.Raw!.Name);
            await fresh.Prompts.GetAsync(Name, cancellationToken: Ct);
            var sent = Assert.Single(bobr.Sent("http://bobr.test/v1/prompts/"));
            Assert.Equal($"http://bobr.test/v1/prompts/{Escaped}?label=production", sent.RequestUri!.OriginalString);
            Assert.Equal("Bearer k", sent.Headers.Authorization?.ToString());
            Assert.Null(IfNoneMatch(sent));
        }

        var release = new TaskCompletionSource();
        using var stale = bobr.Client(ttl: TimeSpan.Zero);
        await stale.Prompts.GetAsync(Name, cancellationToken: Ct);
        bobr.Answer = async (request, ct) =>
        {
            await release.Task.WaitAsync(ct);
            bobr.Answer = null;
            return FakeHandler.Answer(HttpStatusCode.NotModified, "", "application/json");
        };
        var again = await stale.Prompts.GetAsync(Name, cancellationToken: Ct); // at once, while the refresh waits
        Assert.Equal(1, again.Version);
        var flush = stale.FlushAsync(Ct);
        Assert.False(flush.IsCompleted);
        release.SetResult();
        Assert.Equal(0, await flush);
        var refresh = bobr.Sent("http://bobr.test/v1/prompts/")[^1];
        Assert.Equal("\"h1\"", IfNoneMatch(refresh));
        Assert.Equal(3, bobr.Sent("http://bobr.test/v1/prompts/").Count);
    }

    [Fact]
    public async Task A304KeepsTheCopyAndA200ReplacesIt()
    {
        var bobr = new FakeBobr();
        using var client = bobr.Client(ttl: TimeSpan.Zero);
        await client.Prompts.GetAsync(Name, cancellationToken: Ct);
        Assert.Equal(1, (await client.Prompts.GetAsync(Name, cancellationToken: Ct)).Version);
        await client.FlushAsync(Ct); // the refresh: 304
        Assert.Equal(1, (await client.Prompts.GetAsync(Name, cancellationToken: Ct)).Version);
        await client.FlushAsync(Ct);

        bobr.Prompts[$"{Name}@production"] = TextPrompt(Name, 2, "Hello {{customer_name}}.");
        Assert.Equal(1, (await client.Prompts.GetAsync(Name, cancellationToken: Ct)).Version); // stale, served while it refreshes
        await client.FlushAsync(Ct); // the refresh: 200
        var p = await client.Prompts.GetAsync(Name, cancellationToken: Ct);
        Assert.Equal((2L, "Hello {{customer_name}}.", "h2"), (p.Version, p.Text, p.Hash));
        await client.FlushAsync(Ct);
        Assert.Equal("\"h2\"", IfNoneMatch(bobr.Sent("http://bobr.test/v1/prompts/")[^1])); // the new copy's ETag
    }

    [Fact]
    public async Task A304ForACopyReplacedMeanwhileLeavesItsAgeAlone()
    {
        // A 304 answers the ETag the refresh sent. When a preload replaced the copy while the refresh waited, the 304
        // says nothing about the new copy, so it must not restart that copy's time-to-live.
        var ttl = TimeSpan.FromMilliseconds(200);
        var bobr = new FakeBobr();
        using var client = bobr.Client(ttl: ttl);
        await client.Prompts.GetAsync(Name, cancellationToken: Ct); // ETag "h1"
        await Task.Delay(ttl + TimeSpan.FromMilliseconds(100), Ct);

        var (started, release) = (new TaskCompletionSource(), new TaskCompletionSource());
        bobr.Answer = async (request, ct) =>
        {
            bobr.Answer = null; // the preload below gets bobr's own answer
            started.SetResult();
            await release.Task.WaitAsync(ct);
            return FakeHandler.Answer(HttpStatusCode.NotModified, "", "application/json");
        };
        Assert.Equal(1, (await client.Prompts.GetAsync(Name, cancellationToken: Ct)).Version); // stale: the refresh starts
        await started.Task.WaitAsync(Ct);
        bobr.Prompts[$"{Name}@production"] = TextPrompt(Name, 2, "Hello {{customer_name}}.");
        Assert.Equal(1, await client.Prompts.PreloadAsync(cancellationToken: Ct)); // the copy is now v2, ETag Tag(2, "h2")
        await Task.Delay(ttl + TimeSpan.FromMilliseconds(100), Ct); // the preload's copy is stale by its own age
        release.SetResult(); // the refresh's 304 for "h1"
        await client.FlushAsync(Ct);

        var p = await client.Prompts.GetAsync(Name, cancellationToken: Ct);
        Assert.Equal((2L, "h2"), (p.Version, p.Hash)); // the 304 did not bring back the old copy
        await client.FlushAsync(Ct);
        var prompts = bobr.Sent("http://bobr.test/v1/prompts/");
        Assert.Equal(3, prompts.Count); // the get, the held refresh, and a new refresh: the copy stayed stale
        Assert.Equal(["\"h1\"", Tag(2, "h2")], prompts.Skip(1).Select(IfNoneMatch));
    }

    [Fact]
    public async Task OneRefreshPerKey()
    {
        var bobr = new FakeBobr();
        bobr.Prompts["support/reply@production"] = TextPrompt("support/reply", 1, "A.");
        using var client = bobr.Client(ttl: TimeSpan.Zero);
        await client.Prompts.GetAsync(Name, cancellationToken: Ct);
        await client.Prompts.GetAsync("support/reply", cancellationToken: Ct);
        var release = new TaskCompletionSource();
        bobr.Answer = async (request, ct) =>
        {
            await release.Task.WaitAsync(ct);
            return FakeHandler.Answer(HttpStatusCode.NotModified, "", "application/json");
        };
        for (var i = 0; i < 3; i++)
        {
            await client.Prompts.GetAsync(Name, cancellationToken: Ct);
            await client.Prompts.GetAsync("support/reply", cancellationToken: Ct);
        }
        release.SetResult();
        await client.FlushAsync(Ct);
        var refreshes = bobr.Sent("http://bobr.test/v1/prompts/").Where(r => IfNoneMatch(r) is not null).ToList();
        Assert.Equal(2, refreshes.Count); // one for each key: support/reply is not a prefix match of support/reply-system
        Assert.Single(refreshes, r => r.RequestUri!.OriginalString.Contains(Escaped));
    }

    [Fact]
    public async Task AStaleCopyIsServedWhileBobrIsDown()
    {
        var bobr = new FakeBobr();
        using var client = bobr.Client(ttl: TimeSpan.Zero);
        await client.Prompts.GetAsync(Name, cancellationToken: Ct);
        bobr.Down = true;
        var p = await client.Prompts.GetAsync(Name, new PromptQuery { Fallback = "Default." }, Ct);
        Assert.Equal((1L, false, "Hi {{customer_name}}."), (p.Version, p.IsFallback, p.Text));
        Assert.Equal(0, await client.FlushAsync(Ct)); // the failed refresh is ignored
        bobr.Down = false;
        bobr.Answer = (_, _) => Task.FromResult(FakeHandler.Answer(HttpStatusCode.ServiceUnavailable, "gateway unavailable", "text/plain"));
        Assert.Equal(1, (await client.Prompts.GetAsync(Name, cancellationToken: Ct)).Version);
        await client.FlushAsync(Ct);
    }

    [Fact]
    public async Task AColdCacheWithBobrDownGivesTheFallbackOrGatewayUnreachable()
    {
        var bobr = new FakeBobr { Down = true };
        using var client = bobr.Client();
        var p = await client.Prompts.GetAsync(Name, new PromptQuery { Fallback = "Hi {{customer_name}}, about {{ product }}." }, Ct);
        Assert.Equal((Name, 0L, "production", "text", "Hi {{customer_name}}, about {{ product }}.", "", true), (p.Name, p.Version, p.Label, p.Type, p.Text, p.Hash, p.IsFallback));
        Assert.Null(p.Raw);
        Assert.Equal([("customer_name", true), ("product", true)], p.Variables.Select(v => (v.Name, v.Required == true)));
        var missing = Assert.Throws<BobrException>(() => p.RenderText(Values(("product", "Widget"))));
        Assert.Equal(("invalid", "missing variables: customer_name"), (missing.Code, missing.Message));

        var e = await Assert.ThrowsAsync<BobrException>(() => client.Prompts.GetAsync(Name, cancellationToken: Ct));
        Assert.Equal(("gateway_unreachable", 0), (e.Code, e.Status));

        bobr.Down = false;
        bobr.Answer = (_, _) => Task.FromResult(FakeHandler.Answer(HttpStatusCode.ServiceUnavailable, "gateway unavailable", "text/plain"));
        var chat = await client.Prompts.GetAsync(Name, new PromptQuery { FallbackMessages = [new Message("system", "Be brief.")] }, Ct);
        Assert.Equal(("chat", "", true), (chat.Type, chat.Text, chat.IsFallback));
        Assert.Equal([new Message("system", "Be brief.")], chat.RenderMessages());
        e = await Assert.ThrowsAsync<BobrException>(() => client.Prompts.GetAsync(Name, cancellationToken: Ct));
        Assert.Equal("gateway_unreachable", e.Code);

        // bobr's own 503 carries X-Bobr-Call-Id: an error, never the fallback.
        bobr.Answer = (_, _) => Task.FromResult(FakeHandler.Answer(HttpStatusCode.ServiceUnavailable, """{"error":{"code":"unavailable","message":"m"}}""", "application/json", ("X-Bobr-Call-Id", "c1")));
        e = await Assert.ThrowsAsync<BobrException>(() => client.Prompts.GetAsync(Name, new PromptQuery { Fallback = "Default." }, Ct));
        Assert.Equal(("unavailable", 503), (e.Code, e.Status));

        // The fallback was never stored: with bobr back, the get asks it.
        bobr.Answer = null;
        var real = await client.Prompts.GetAsync(Name, new PromptQuery { Fallback = "Default." }, Ct);
        Assert.Equal((1L, false), (real.Version, real.IsFallback));

        // A 404 is an error, fallback or not.
        e = await Assert.ThrowsAsync<BobrException>(() => client.Prompts.GetAsync("support/missing", new PromptQuery { Fallback = "Default." }, Ct));
        Assert.Equal(("not_found", 404), (e.Code, e.Status));

        // A timeout is an error, fallback or not.
        using var slow = bobr.Client(timeout: TimeSpan.FromMilliseconds(50));
        bobr.Answer = async (_, ct) =>
        {
            await Task.Delay(Timeout.Infinite, ct);
            throw new InvalidOperationException("unreachable");
        };
        e = await Assert.ThrowsAsync<BobrException>(() => slow.Prompts.GetAsync(Name, new PromptQuery { Fallback = "Default." }, Ct));
        Assert.Equal(("timeout", 0), (e.Code, e.Status));
    }

    [Fact]
    public async Task NoLabelAsksForProductionAndLabelWithVersionIsInvalid()
    {
        var bobr = new FakeBobr();
        bobr.Prompts[$"{Name}@v2"] = TextPrompt(Name, 2, "Two.", label: null);
        bobr.Prompts[$"{Name}@staging"] = TextPrompt(Name, 2, "Two.", label: "staging");
        using var client = bobr.Client();
        await client.Prompts.GetAsync(Name, cancellationToken: Ct);
        await client.Prompts.GetAsync(Name, new PromptQuery { Label = "production" }, Ct); // the same key: nothing sent
        Assert.Single(bobr.Sent("http://bobr.test/"));

        var e = await Assert.ThrowsAsync<BobrException>(() => client.Prompts.GetAsync(Name, new PromptQuery { Label = "production", Version = 1 }, Ct));
        Assert.Equal(("invalid", 0), (e.Code, e.Status));
        Assert.Single(bobr.Sent("http://bobr.test/"));

        var v2 = await client.Prompts.GetAsync(Name, new PromptQuery { Version = 2 }, Ct);
        Assert.Equal((2L, ""), (v2.Version, v2.Label));
        Assert.Equal($"http://bobr.test/v1/prompts/{Escaped}?version=2", bobr.Sent("http://bobr.test/")[^1].RequestUri!.OriginalString);
        var staging = await client.Prompts.GetAsync(Name, new PromptQuery { Label = "staging" }, Ct);
        Assert.Equal((2L, "staging"), (staging.Version, staging.Label));
        Assert.Equal($"http://bobr.test/v1/prompts/{Escaped}?label=staging", bobr.Sent("http://bobr.test/")[^1].RequestUri!.OriginalString);
    }

    // The disk cache

    [Fact]
    public async Task ADiskCopySurvivesARestartWhileBobrIsDown()
    {
        var root = Path.Combine(Path.GetTempPath(), "bobr-prompts-" + Guid.NewGuid().ToString("N"));
        var dir = Path.Combine(root, "prompts"); // missing: the client creates it
        try
        {
            var bobr = new FakeBobr();
            using (var first = bobr.Client(cacheDir: dir))
            {
                await first.Prompts.GetAsync(Name, cancellationToken: Ct);
            }
            var file = Path.Combine(dir, Convert.ToHexStringLower(SHA256.HashData(Encoding.UTF8.GetBytes($"{Name}@production"))) + ".json");
            var saved = JsonNode.Parse(File.ReadAllText(file))!.AsObject();
            Assert.Equal(($"{Name}@production", "\"h1\"", Name, 1L), ((string?)saved["key"], (string?)saved["etag"], (string?)saved["prompt"]!["name"], (long?)saved["prompt"]!["version"]));
            var fetchedAt = DateTimeOffset.Parse((string)saved["fetched_at"]!, System.Globalization.CultureInfo.InvariantCulture);
            Assert.InRange(DateTimeOffset.UtcNow - fetchedAt, TimeSpan.Zero, TimeSpan.FromMinutes(1));
            if (!OperatingSystem.IsWindows())
            {
                Assert.Equal(UnixFileMode.UserRead | UnixFileMode.UserWrite, File.GetUnixFileMode(file));
                Assert.Equal(UnixFileMode.UserRead | UnixFileMode.UserWrite | UnixFileMode.UserExecute, File.GetUnixFileMode(dir));
            }
            File.WriteAllText(Path.Combine(dir, "junk.json"), "not json"); // ignored
            if (!OperatingSystem.IsWindows())
            {
                File.SetUnixFileMode(Path.Combine(dir, "junk.json"), UnixFileMode.UserRead | UnixFileMode.UserWrite);
            }

            bobr.Down = true;
            var sent = bobr.Handler.Seen.Count;
            using (var restarted = bobr.Client(cacheDir: dir))
            {
                var p = await restarted.Prompts.GetAsync(Name, cancellationToken: Ct);
                Assert.Equal((1L, false, "Hi {{customer_name}}."), (p.Version, p.IsFallback, p.Text));
                Assert.Equal(sent, bobr.Handler.Seen.Count); // younger than the time-to-live: nothing sent
            }

            bobr.Down = false;
            using (var older = bobr.Client(ttl: TimeSpan.Zero, cacheDir: dir))
            {
                Assert.Equal(1, (await older.Prompts.GetAsync(Name, cancellationToken: Ct)).Version);
                await older.FlushAsync(Ct);
                Assert.Equal("\"h1\"", IfNoneMatch(Assert.Single(bobr.Sent("http://bobr.test/").Skip(1)))); // one refresh, with the stored ETag
            }

            saved["fetched_at"] = DateTimeOffset.UtcNow.AddDays(1).UtcDateTime.ToString("O");
            File.WriteAllText(file, saved.ToJsonString()); // keeps its mode 0600
            using (var ahead = bobr.Client(cacheDir: dir))
            {
                await ahead.Prompts.GetAsync(Name, cancellationToken: Ct);
                await ahead.FlushAsync(Ct);
                Assert.Equal(3, bobr.Sent("http://bobr.test/").Count); // fetched later than now: stale, so it refreshed
            }

            if (!OperatingSystem.IsWindows())
            {
                File.SetUnixFileMode(file, UnixFileMode.UserRead | UnixFileMode.UserWrite | UnixFileMode.GroupRead | UnixFileMode.OtherRead);
                bobr.Down = true;
                using var planted = bobr.Client(cacheDir: dir);
                var e = await Assert.ThrowsAsync<BobrException>(() => planted.Prompts.GetAsync(Name, cancellationToken: Ct));
                Assert.Equal("gateway_unreachable", e.Code); // a file others may write is ignored
            }
        }
        finally
        {
            Directory.Delete(root, recursive: true);
        }
    }

    [Fact]
    public async Task PreloadFillsEveryPromptAtItsLabelInOneRequest()
    {
        var bobr = new FakeBobr();
        bobr.Prompts["support/tone@production"] = TextPrompt("support/tone", 4, "Be brief.");
        bobr.Prompts["support/tone@staging"] = TextPrompt("support/tone", 5, "Be terse.", label: "staging");
        using var client = bobr.Client(ttl: TimeSpan.FromHours(1));
        Assert.Equal(2, await client.Prompts.PreloadAsync(cancellationToken: Ct));
        Assert.Equal("http://bobr.test/v1/prompts?label=production", Assert.Single(bobr.Sent("http://bobr.test/")).RequestUri!.OriginalString);
        Assert.Equal(1, (await client.Prompts.GetAsync(Name, cancellationToken: Ct)).Version);
        Assert.Equal(4, (await client.Prompts.GetAsync("support/tone", cancellationToken: Ct)).Version);
        Assert.Single(bobr.Sent("http://bobr.test/"));

        using var stale = bobr.Client(ttl: TimeSpan.Zero);
        Assert.Equal(1, await stale.Prompts.PreloadAsync("staging", Ct));
        Assert.Equal("staging", (await stale.Prompts.GetAsync("support/tone", new PromptQuery { Label = "staging" }, Ct)).Label);
        await stale.FlushAsync(Ct);
        Assert.Equal(Tag(5, "h5"), IfNoneMatch(bobr.Sent("http://bobr.test/")[^1])); // the ETag bobr sends for the prompt alone

        using var failed = bobr.Client();
        bobr.Down = true;
        var e = await Assert.ThrowsAsync<BobrException>(() => failed.Prompts.PreloadAsync(cancellationToken: Ct));
        Assert.Equal(("gateway_unreachable", 0), (e.Code, e.Status));
        bobr.Down = false;
        bobr.Answer = (_, _) => Task.FromResult(FakeHandler.Answer(HttpStatusCode.ServiceUnavailable, "gateway unavailable", "text/plain"));
        e = await Assert.ThrowsAsync<BobrException>(() => failed.Prompts.PreloadAsync(cancellationToken: Ct));
        Assert.Equal(("http_503", 503), (e.Code, e.Status));
        bobr.Down = true;
        e = await Assert.ThrowsAsync<BobrException>(() => failed.Prompts.GetAsync(Name, cancellationToken: Ct));
        Assert.Equal("gateway_unreachable", e.Code); // nothing was stored
    }

    // Variables and a prompt on a call

    [Fact]
    public async Task VariablesGoInTheBodyAndAPromptSendsXBobrPrompt()
    {
        var bobr = new FakeBobr();
        using var client = bobr.Client();
        var fetched = await client.Prompts.GetAsync(Name, cancellationToken: Ct);
        var request = Ask with
        {
            Variables = Values(("customer_name", "Ana"), ("seats", 3), ("trial", true), ("plan", JsonSerializer.Deserialize<JsonElement>("\"pro\""))),
            Prompt = fetched,
        };
        await client.CallAsync(request, Ct);
        var call = bobr.Handler.Seen.Last(s => s.Url == "http://bobr.test/v1/chat/completions");
        Assert.Equal("""{"customer_name":"Ana","seats":3,"trial":true,"plan":"pro"}""", call.Body!["bobr_variables"]!.ToJsonString());
        Assert.Equal("support/reply-system@1", call.Request.Headers.GetValues("X-Bobr-Prompt").Single());

        bobr.Down = true;
        var fallback = await client.Prompts.GetAsync("support/other", new PromptQuery { Fallback = "Default." }, Ct);
        bobr.Down = false;
        bobr.Gateway = _ => FakeHandler.Answer(HttpStatusCode.OK, "data: {\"choices\":[{\"delta\":{\"content\":\"hi\"}}]}\n\ndata: [DONE]\n\n", "text/event-stream", BobrHeaders);
        await foreach (var _ in client.StreamAsync(request with { Prompt = fallback }, Ct))
        {
        }
        var stream = bobr.Handler.Seen.Last(s => s.Url == "http://bobr.test/v1/chat/completions");
        Assert.Equal("Ana", (string?)stream.Body!["bobr_variables"]!["customer_name"]);
        Assert.False(stream.Request.Headers.Contains("X-Bobr-Prompt")); // a fallback is no version
        await foreach (var _ in client.StreamAsync(Ask with { Prompt = fetched }, Ct))
        {
        }
        stream = bobr.Handler.Seen.Last(s => s.Url == "http://bobr.test/v1/chat/completions");
        Assert.Equal("support/reply-system@1", stream.Request.Headers.GetValues("X-Bobr-Prompt").Single());
        Assert.False(stream.Body!.AsObject().ContainsKey("bobr_variables"));

        // A value that is not a string, number or boolean is refused before anything is sent: the direct call could not
        // render it, so it must not work only while the gateway is up.
        var sends = bobr.Handler.Seen.Count(s => s.Url == "http://bobr.test/v1/chat/completions");
        foreach (var (name, value) in new (string, object)[] { ("order_id", Guid.NewGuid()), ("day", DayOfWeek.Monday) })
        {
            var e = await Assert.ThrowsAsync<BobrException>(() => client.CallAsync(Ask with { Variables = Values(("customer_name", "Ana"), (name, value)) }, Ct));
            Assert.Equal(("invalid", 0, $"variables {name} must be strings, numbers or booleans"), (e.Code, e.Status, e.Message));
            e = await Assert.ThrowsAsync<BobrException>(async () =>
            {
                await foreach (var _ in client.StreamAsync(Ask with { Variables = Values((name, value)) }, Ct))
                {
                }
            });
            Assert.Equal(("invalid", $"variables {name} must be strings, numbers or booleans"), (e.Code, e.Message));
        }
        Assert.Equal(sends, bobr.Handler.Seen.Count(s => s.Url == "http://bobr.test/v1/chat/completions"));
        Assert.Equal(0, bobr.VendorCalls);
        await client.FlushAsync(Ct);
    }

    // The direct call with a bound prompt

    // Bound is FakeBobr with the operation bound to prompt, its resolved config cached, and the gateway then down.
    static async Task<(FakeBobr Bobr, BobrClient Client)> Bound(string prompt)
    {
        var config = JsonNode.Parse(ResolvedJson)!.AsObject();
        config["prompt"] = JsonNode.Parse(prompt);
        var bobr = new FakeBobr { Resolved = config.ToJsonString() };
        var client = bobr.Client();
        var resolved = await client.ResolveAsync(new ResolveQuery { Operation = "support.reply" }, Ct);
        Assert.Equal((Name, 3L), (resolved.Prompt!.Name, resolved.Prompt.Version));
        bobr.Down = true;
        return (bobr, client);
    }

    [Fact]
    public async Task ABoundTextPromptBecomesTheFirstSystemMessageOnTheDirectPath()
    {
        var (bobr, client) = await Bound(TextPrompt(Name, 3, "Hello {{customer_name}}.", variables: """[{"name":"customer_name"}]"""));
        using (client)
        {
            var result = await client.CallAsync(Ask with
            {
                Messages = [new Message("system", "Be brief."), new Message("user", "hi")], Variables = Values(("customer_name", "Ana")),
            }, Ct);
            Assert.Equal("direct", result.Via);
            var body = bobr.Handler.Seen.Single(s => s.Url.StartsWith("https://vendor.test/")).Body!.AsObject();
            Assert.Equal("""[{"role":"system","content":"Hello Ana."},{"role":"system","content":"Be brief."},{"role":"user","content":"hi"}]""", body["messages"]!.ToJsonString());
            Assert.False(body.ContainsKey("bobr_variables"));

            bobr.Down = false;
            Assert.Equal(0, await client.FlushAsync(Ct));
            var row = bobr.Handler.Seen.Single(s => s.Url == "http://bobr.test/v1/ledger/calls").Body!["calls"]![0]!;
            Assert.Equal((Name, 3L, "ingest"), ((string?)row["prompt_name"], (long?)row["prompt_version"], (string?)row["source"]));
        }
    }

    [Fact]
    public async Task ABoundChatPromptPutsTheCallersMessagesAtItsPlaceholder()
    {
        var (bobr, client) = await Bound($$$"""
            {"name":"{{{Name}}}","version":3,"label":"production","type":"chat","hash":"h3","variables":[{"name":"product"}],
             "messages":[{"role":"system","content":"Sort tickets for {{product}}."},{"role":"user","content":"Route this ticket."},
                         {"placeholder":"messages"},{"role":"system","content":"Answer with one word."},{"placeholder":"notes"},
                         {"role":"assistant","content":"Category:"}]}
            """);
        using (client)
        {
            await client.CallAsync(Ask with
            {
                Messages = [new Message("system", "Be polite."), new Message("developer", "Use the ticket id."), new Message("user", "Charged twice."),
                    new Message("system", "Late note."), new Message("user", "Please help.")],
                Variables = Values(("product", "Widget")),
            }, Ct);
            var body = bobr.Handler.Seen.Single(s => s.Url.StartsWith("https://vendor.test/")).Body!;
            Assert.Equal(
                [("system", "Sort tickets for Widget."), ("system", "Answer with one word."), ("system", "Be polite."), ("developer", "Use the ticket id."),
                 ("user", "Route this ticket."), ("user", "Charged twice."), ("system", "Late note."), ("user", "Please help."), ("assistant", "Category:")],
                body["messages"]!.AsArray().Select(m => ((string)m!["role"]!, (string)m["content"]!)));
        }

        // With no messages placeholder, the caller's messages come after the prompt's.
        var noPlaceholder = Parse("""{"name":"a/b","version":1,"type":"chat","hash":"h","messages":[{"role":"system","content":"S"},{"role":"user","content":"U"}]}""");
        Assert.Equal([new Message("system", "S"), new Message("system", "Mine."), new Message("user", "U"), new Message("user", "x")],
            PromptTemplate.FillMessages(noPlaceholder, PromptTemplate.Empty, [new Message("system", "Mine."), new Message("user", "x")]));
    }

    [Theory]
    [InlineData("""{"name":"support/reply-system","version":2}""", "support/reply-system@v2")]
    [InlineData("""{"name":"support/reply-system","label":"staging"}""", "support/reply-system@staging")]
    [InlineData("""{"name":"support/reply-system"}""", "support/reply-system@production")]
    public async Task ABindingWithNoPromptOnTheDirectPathIsNotFoundAndSendsNothing(string binding, string reference)
    {
        // bobr could not serve the bound prompt when it answered the resolve: settings.prompt is set and prompt is not.
        var config = JsonNode.Parse(ResolvedJson)!.AsObject();
        config["settings"]!["prompt"] = JsonNode.Parse(binding);
        var bobr = new FakeBobr { Resolved = config.ToJsonString() };
        using var client = bobr.Client();
        Assert.Null((await client.ResolveAsync(new ResolveQuery { Operation = "support.reply" }, Ct)).Prompt);
        bobr.Down = true;

        var e = await Assert.ThrowsAsync<BobrException>(() => client.CallAsync(Ask with { Variables = Values(("customer_name", "Ana")) }, Ct));
        Assert.Equal(("not_found", 0), (e.Code, e.Status));
        Assert.Contains($"binds prompt {reference}, which bobr could not serve", e.Message);
        e = await Assert.ThrowsAsync<BobrException>(async () =>
        {
            await foreach (var _ in client.StreamAsync(Ask, Ct))
            {
            }
        });
        Assert.Equal("not_found", e.Code);
        Assert.Equal(0, bobr.VendorCalls);
        bobr.Down = false;
        Assert.Equal(0, await client.FlushAsync(Ct));
        Assert.Empty(bobr.Sent("http://bobr.test/v1/ledger/calls")); // no row was queued
    }

    [Fact]
    public async Task AMissingVariableOnTheDirectPathSendsNothingAndQueuesNoRow()
    {
        var (bobr, client) = await Bound(TextPrompt(Name, 3, "Hello {{customer_name}} on {{plan}}.",
            variables: """[{"name":"customer_name"},{"name":"plan","required":false,"default":"free"}]"""));
        using (client)
        {
            var e = await Assert.ThrowsAsync<BobrException>(() => client.CallAsync(Ask with { Variables = Values(("plan", "pro")) }, Ct));
            Assert.Equal(("invalid", 0, "missing variables: customer_name"), (e.Code, e.Status, e.Message));
            e = await Assert.ThrowsAsync<BobrException>(() => client.CallAsync(Ask, Ct)); // no variables at all
            Assert.Equal("missing variables: customer_name", e.Message);
            Assert.Equal(0, bobr.VendorCalls);
            Assert.Equal(0, await client.FlushAsync(Ct));
        }
    }
}
