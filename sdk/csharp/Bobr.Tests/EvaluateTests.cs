// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

using System.Net;
using System.Text.Json.Nodes;

namespace Bobr.Tests;

// EvaluateTests covers EvaluateAsync and OcrAsync (R18): the request, the typed answer, unknown values (R14), errors
// (R4), the gateway down (R5) with no fallback, no retry (R13), the timeout (R6), and nothing sent after a success.
public class EvaluateTests
{
    static CancellationToken Ct => TestContext.Current.CancellationToken;

    const string EvaluationJson = """
        {"id":"0193f1c2-7a4e-7cc1-9b2a-5d4e3f2a1b0c",
         "verdicts":[{"item":"c1","answers":[
           {"question":"b2b","kind":"boolean","boolean":true,"probability":0.9},
           {"question":"size","kind":"choice","choice":"mid","probabilities":{"small":0.2,"mid":0.7,"large":0.1},"confidence":0.7},
           {"question":"intent","kind":"score","score":1.4,"level":"medium","probabilities":{"low":0.1,"medium":0.4,"high":0.5}},
           {"question":"tone","kind":"boolean","abstained":true,"reason":"there is no text to judge"}]}],
         "usage":{"units":400,"unit_kind":"vendor_unit"}}
        """;

    const string OcrJson = """
        {"pages":[{"index":0,"markdown":"# Page 1","images":[],"dimensions":null},
                  {"index":1,"markdown":"# Page 2","images":[{"id":"img-0.jpeg"}],"dimensions":{"dpi":200}},
                  {"index":2,"markdown":"# Page 3","images":[],"dimensions":null}],
         "model":"ocr-large-latest","usage_info":{"pages_processed":3}}
        """;

    static readonly (string, string)[] CallHeaders =
        [("X-Bobr-Call-Id", "c-eval-1"), ("X-Bobr-Vendor", "fake-w"), ("X-Bobr-Model", "judge-1"), ("X-Bobr-Variant", "default"), ("X-Bobr-Cost", "0.008")];

    static readonly EvaluateRequest Fit = new()
    {
        Operation = "lead.fit",
        Items = [new EvalItem { Id = "c1", Text = "A payroll tool for mid-size firms." }, new EvalItem { Id = "c2", Text = "A bakery open since 1998." }],
        Questions =
        [
            new EvalQuestion { Id = "b2b", Kind = "boolean", Instructions = "Does it sell to businesses?" },
            new EvalQuestion { Id = "size", Kind = "choice", Instructions = "Company size", Options = ["small", "mid", "large"] },
        ],
    };

    static readonly OcrRequest Read = new() { Operation = "doc.read", Document = OcrDocument.FromDocumentUrl("https://example.com/deck.pdf") };

    static (BobrClient Client, FakeHandler Handler) Bobr(Func<HttpRequestMessage, HttpResponseMessage> answer, TimeSpan? timeout = null, string? configPath = null)
    {
        var handler = new FakeHandler(answer);
        var options = new BobrOptions { Url = "http://bobr.test", Key = "k", Timeout = timeout ?? TimeSpan.FromSeconds(60), ConfigPath = configPath };
        return (new BobrClient(options, new HttpClient(handler) { Timeout = Timeout.InfiniteTimeSpan }), handler);
    }

    static string Header(HttpRequestMessage request, string name) =>
        request.Headers.TryGetValues(name, out var values) ? values.Single() : "";

    [Fact]
    public async Task EvaluateSendsTheRequest()
    {
        var (client, handler) = Bobr(_ => FakeHandler.Json(EvaluationJson, CallHeaders));
        using (client)
        {
            await client.EvaluateAsync(Fit with { Tenant = "t1", Run = "r1" }, Ct);
            Assert.Equal(0, await client.FlushAsync(Ct)); // waits for any refresh in flight: there is none
        }

        var sent = Assert.Single(handler.Seen); // no resolve refresh and no queue post after a success (R18)
        Assert.Equal(HttpMethod.Post, sent.Request.Method);
        Assert.Equal("http://bobr.test/v1/evaluations", sent.Url);
        Assert.Equal("Bearer k", sent.Authorization);
        Assert.Equal("application/json", sent.Request.Content!.Headers.ContentType!.MediaType);
        Assert.Equal("application/json", sent.Request.Headers.Accept.Single().MediaType);
        Assert.Equal("lead.fit", Header(sent.Request, "X-Bobr-Operation"));
        Assert.Equal("t1", Header(sent.Request, "X-Bobr-Tenant"));
        Assert.Equal("r1", Header(sent.Request, "X-Bobr-Run"));
        foreach (var unset in new[] { "X-Bobr-Entity", "X-Bobr-Unit", "X-Bobr-Session", "X-Bobr-Variant", "traceparent" })
        {
            Assert.False(sent.Request.Headers.Contains(unset), unset);
        }

        var body = sent.Body!.AsObject();
        Assert.Equal(["items", "questions"], body.Select(kv => kv.Key));
        Assert.Equal("""[{"id":"c1","text":"A payroll tool for mid-size firms."},{"id":"c2","text":"A bakery open since 1998."}]""", body["items"]!.ToJsonString());
        Assert.Equal(
            """[{"id":"b2b","kind":"boolean","instructions":"Does it sell to businesses?"},{"id":"size","kind":"choice","instructions":"Company size","options":["small","mid","large"]}]""",
            body["questions"]!.ToJsonString());
    }

    [Fact]
    public async Task EvaluateSendsTheOptionalFields()
    {
        var (client, handler) = Bobr(_ => FakeHandler.Json(EvaluationJson, CallHeaders));
        using (client)
        {
            await client.EvaluateAsync(new EvaluateRequest
            {
                Operation = "lead.fit",
                Items =
                [
                    new EvalItem { Id = "j1", Json = new JsonObject { ["name"] = "Example Ltd", ["staff"] = 40 } },
                    new EvalItem { Id = "p1", Parts = [new EvalPart { Type = "text", Text = "The logo:" }, new EvalPart { Type = "image_url", ImageUrl = "data:image/png;base64,iVBORw0KGgo=" }] },
                ],
                Questions = [new EvalQuestion { Id = "intent", Kind = "score", Instructions = "Buying intent", Levels = ["low", "high"], Criteria = "Hiring counts." }],
                Context = "We sell payroll software.", AllowAbstain = true, Extra = new JsonObject { ["seed"] = 7 }, Model = "judge-1",
                Entity = "e1", Unit = "u1", Session = "s1", Variant = "cand", TraceParent = "00-4bf92f3577b34da6a3ce929d0e0e4736-00f067aa0ba902b7-01",
            }, Ct);
        }

        var sent = Assert.Single(handler.Seen);
        Assert.Equal(
            """
            {"items":[{"id":"j1","json":{"name":"Example Ltd","staff":40}},{"id":"p1","parts":[{"type":"text","text":"The logo:"},{"type":"image_url","image_url":"data:image/png;base64,iVBORw0KGgo="}]}],"questions":[{"id":"intent","kind":"score","instructions":"Buying intent","levels":["low","high"],"criteria":"Hiring counts."}],"context":"We sell payroll software.","allow_abstain":true,"extra":{"seed":7},"model":"judge-1"}
            """,
            sent.Body!.ToJsonString());
        Assert.Equal("e1", Header(sent.Request, "X-Bobr-Entity"));
        Assert.Equal("u1", Header(sent.Request, "X-Bobr-Unit"));
        Assert.Equal("s1", Header(sent.Request, "X-Bobr-Session"));
        Assert.Equal("cand", Header(sent.Request, "X-Bobr-Variant"));
        Assert.Equal("00-4bf92f3577b34da6a3ce929d0e0e4736-00f067aa0ba902b7-01", Header(sent.Request, "traceparent"));
        Assert.False(sent.Request.Headers.Contains("tracestate"));
    }

    [Fact]
    public async Task EvaluateReadsTypedAnswers()
    {
        var (client, _) = Bobr(_ => FakeHandler.Json(EvaluationJson, [.. CallHeaders, ("X-Bobr-Fell-Back", "true")]));
        EvaluateResult result;
        using (client)
        {
            result = await client.EvaluateAsync(Fit, Ct);
        }

        Assert.Equal("0193f1c2-7a4e-7cc1-9b2a-5d4e3f2a1b0c", result.Id);
        Assert.Equal("c-eval-1", result.CallId);
        Assert.Equal("fake-w", result.Vendor);
        Assert.Equal("judge-1", result.Model);
        Assert.Equal("default", result.Variant);
        Assert.Equal(0.008, result.CostUsd);
        Assert.True(result.FellBack);
        Assert.Equal("gateway", result.Via);
        Assert.Equal(new EvalUsage { Units = 400, UnitKind = "vendor_unit" }, result.Usage);

        var verdict = Assert.Single(result.Verdicts);
        Assert.Equal("c1", verdict.Item);
        Assert.Equal(4, verdict.Answers.Count);
        var (boolean, choice, score, abstained) = (verdict.Answers[0], verdict.Answers[1], verdict.Answers[2], verdict.Answers[3]);

        Assert.Equal(("b2b", "boolean"), (boolean.Question, boolean.Kind));
        Assert.True(boolean.Boolean);
        Assert.Equal(0.9, boolean.Probability);
        Assert.Null(boolean.Choice);
        Assert.Null(boolean.Probabilities);
        Assert.False(boolean.Abstained);

        Assert.Equal(("size", "choice", "mid"), (choice.Question, choice.Kind, choice.Choice));
        Assert.Equal(0.7, choice.Confidence);
        Assert.Equal(new Dictionary<string, double> { ["small"] = 0.2, ["mid"] = 0.7, ["large"] = 0.1 }, choice.Probabilities);
        Assert.Null(choice.Boolean);

        Assert.Equal(("intent", "score", "medium"), (score.Question, score.Kind, score.Level));
        Assert.Equal(1.4, score.Score);
        Assert.Equal(0.5, score.Probabilities!["high"]);

        Assert.True(abstained.Abstained);
        Assert.Equal("there is no text to judge", abstained.Reason);
        Assert.Null(abstained.Boolean);
        Assert.Null(abstained.Probability);
    }

    [Fact]
    public async Task EvaluateKeepsUnknownValues()
    {
        const string body = """
            {"id":"e1","extra_field":{"a":1},
             "verdicts":[{"item":"c1","extra_field":true,"answers":[
               {"question":"rank","kind":"ranking","extra_field":"x","score":2,"probabilities":{"a":0.5,"b":"high"}},
               "not an answer"]},
               7],
             "usage":{"units":12.5,"unit_kind":"credits_v2","units_counted":true,"extra_field":1}}
            """;
        var (client, _) = Bobr(_ => FakeHandler.Json(body)); // no bobr headers at all
        EvaluateResult result;
        using (client)
        {
            result = await client.EvaluateAsync(Fit, Ct);
        }

        var answer = Assert.Single(Assert.Single(result.Verdicts).Answers); // what is not an object is skipped
        Assert.Equal("ranking", answer.Kind);
        Assert.Equal(2.0, answer.Score);
        Assert.Equal(new Dictionary<string, double> { ["a"] = 0.5 }, answer.Probabilities); // a value that is not a number is left out
        Assert.Equal(new EvalUsage { Units = 12.5, UnitKind = "credits_v2", UnitsCounted = true }, result.Usage);
        Assert.Equal(("", "", "", ""), (result.CallId, result.Vendor, result.Model, result.Variant));
        Assert.Null(result.CostUsd);
        Assert.False(result.FellBack);
    }

    [Fact]
    public async Task EvaluateReadsTokenCounts()
    {
        // An evaluation run through a chat model: bobr sends its tokens in the six classes of a call's usage.
        const string tokens = """
            {"id":"e1","verdicts":[],
             "usage":{"input_tokens":1200,"cache_read_tokens":300,"cache_write_tokens":40,"cache_write_long_tokens":5,
                      "reasoning_tokens":64,"output_tokens":90,"units_counted":true}}
            """;
        // A broken count reads as 0 when it is below 0 or not a finite number, and as long.MaxValue when it is larger.
        const string broken = """
            {"id":"e2","verdicts":[],
             "usage":{"input_tokens":-3,"cache_read_tokens":1e300,"reasoning_tokens":"7","output_tokens":1e400}}
            """;
        var answers = new Queue<string>([tokens, broken]);
        var (client, _) = Bobr(_ => FakeHandler.Json(answers.Dequeue(), CallHeaders));
        using (client)
        {
            var read = await client.EvaluateAsync(Fit, Ct);
            Assert.Equal(new EvalUsage
            {
                InputTokens = 1200, CacheReadTokens = 300, CacheWriteTokens = 40, CacheWriteLongTokens = 5, ReasoningTokens = 64, OutputTokens = 90,
                UnitsCounted = true,
            }, read.Usage);

            var clamped = await client.EvaluateAsync(Fit, Ct);
            Assert.Equal(new EvalUsage { CacheReadTokens = long.MaxValue }, clamped.Usage);
        }
    }

    [Fact]
    public async Task EvaluateAnswerThatIsNotAnEvaluationIsABadResponse()
    {
        foreach (var body in new[] { """{"id":"e1","usage":{}}""", """[1,2]""", "not json" })
        {
            var (client, _) = Bobr(_ => FakeHandler.Json(body, CallHeaders));
            using (client)
            {
                var e = await Assert.ThrowsAsync<BobrException>(() => client.EvaluateAsync(Fit, Ct));
                Assert.Equal(("bad_response", 200, "c-eval-1"), (e.Code, e.Status, e.CallId));
            }
        }
    }

    [Fact]
    public async Task EvaluateGatewayDown()
    {
        foreach (var down in new Func<HttpRequestMessage, HttpResponseMessage>[]
        {
            _ => throw new HttpRequestException("Connection refused"),
            _ => FakeHandler.Answer(HttpStatusCode.ServiceUnavailable, "<html>bad gateway</html>", "text/html"),
        })
        {
            var (client, handler) = Bobr(down);
            using (client)
            {
                var e = await Assert.ThrowsAsync<BobrException>(() => client.EvaluateAsync(Fit, Ct));
                Assert.Equal(("gateway_unreachable", 0, "", false), (e.Code, e.Status, e.CallId, e.Retryable));
                Assert.Equal(0, await client.FlushAsync(Ct)); // nothing queued
            }
            var sent = Assert.Single(handler.Seen); // the one request to bobr: no vendor, no resolve
            Assert.Equal("http://bobr.test/v1/evaluations", sent.Url);
        }
    }

    [Fact]
    public async Task EvaluateBobrError()
    {
        var (client, handler) = Bobr(_ => FakeHandler.Answer(HttpStatusCode.BadRequest,
            """{"error":{"code":"invalid_request","message":"items: 101 items, at most 100","kind":"bad_request"}}""", "application/json",
            ("X-Bobr-Call-Id", "c-bad-1"), ("x-should-retry", "false")));
        using (client)
        {
            var e = await Assert.ThrowsAsync<BobrException>(() => client.EvaluateAsync(Fit, Ct));
            Assert.Equal(("invalid_request", "items: 101 items, at most 100", 400, "c-bad-1", false), (e.Code, e.Message, e.Status, e.CallId, e.Retryable));
        }
        Assert.Single(handler.Seen); // sent once (R13)

        // A 503 with X-Bobr-Call-Id is bobr's own answer, not the gateway down: an error by R4, never retried.
        var (busy, busyHandler) = Bobr(_ => FakeHandler.Answer(HttpStatusCode.ServiceUnavailable,
            """{"error":{"code":"unavailable","message":"no vendor answered"}}""", "application/json",
            ("X-Bobr-Call-Id", "c-busy-1"), ("Retry-After", "3"), ("x-should-retry", "true")));
        using (busy)
        {
            var e = await Assert.ThrowsAsync<BobrException>(() => busy.EvaluateAsync(Fit, Ct));
            Assert.Equal(("unavailable", 503, "c-busy-1", true, TimeSpan.FromSeconds(3)), (e.Code, e.Status, e.CallId, e.Retryable, e.RetryAfter));
        }
        Assert.Single(busyHandler.Seen);
    }

    [Fact]
    public async Task EvaluateItemNeedsOneBody()
    {
        var (client, handler) = Bobr(_ => FakeHandler.Json(EvaluationJson, CallHeaders));
        using (client)
        {
            foreach (var item in new[]
            {
                new EvalItem { Id = "c1", Text = "A payroll tool.", Json = JsonValue.Create("A payroll tool.") },
                new EvalItem { Id = "c1" },
                new EvalItem { Id = "c1", Json = null, Parts = [] },
                new EvalItem { Id = "c1", Text = "A payroll tool.", Parts = [new EvalPart { Type = "text", Text = "more" }] },
            })
            {
                var e = await Assert.ThrowsAsync<ArgumentException>(() => client.EvaluateAsync(Fit with { Items = [item] }, Ct));
                Assert.StartsWith("an item has exactly one of Text, Json or Parts", e.Message);
            }
            await Assert.ThrowsAsync<ArgumentException>(() => client.EvaluateAsync(Fit with { Tenant = "té" }, Ct)); // a header must be printable ASCII
        }
        Assert.Empty(handler.Seen);
    }

    [Fact]
    public async Task TypedCallTimesOut()
    {
        var handler = new FakeHandler(async (_, ct) =>
        {
            await Task.Delay(Timeout.InfiniteTimeSpan, ct);
            return FakeHandler.Json(EvaluationJson, CallHeaders);
        });
        using var client = new BobrClient(new BobrOptions { Url = "http://bobr.test", Key = "k", Timeout = TimeSpan.FromMilliseconds(50) },
            new HttpClient(handler) { Timeout = Timeout.InfiniteTimeSpan });
        foreach (var call in new Func<Task>[] { () => client.EvaluateAsync(Fit, Ct), () => client.OcrAsync(Read, Ct) })
        {
            var e = await Assert.ThrowsAsync<BobrException>(call);
            Assert.Equal(("timeout", 0), (e.Code, e.Status));
        }
        Assert.Equal(["http://bobr.test/v1/evaluations", "http://bobr.test/v1/ocr"], handler.Seen.Select(s => s.Url)); // each sent once
    }

    [Fact]
    public async Task AfterASuccessNoQueuedRowIsPosted()
    {
        var dir = Directory.CreateTempSubdirectory("bobr-sdk-test-");
        try
        {
            var path = Path.Combine(dir.FullName, "bobr-config.json");
            await File.WriteAllTextAsync(path + ".queue", """[{"id":"r1","source":"ingest"}]""", Ct);
            if (!OperatingSystem.IsWindows())
            {
                File.SetUnixFileMode(path + ".queue", UnixFileMode.UserRead | UnixFileMode.UserWrite);
            }
            var (client, handler) = Bobr(request => request.RequestUri!.AbsolutePath switch
            {
                "/v1/evaluations" => FakeHandler.Json(EvaluationJson, CallHeaders),
                "/v1/ocr" => FakeHandler.Json(OcrJson, CallHeaders),
                _ => FakeHandler.Json("""{"inserted":1,"skipped":0}"""),
            }, configPath: path);
            using (client)
            {
                await client.EvaluateAsync(Fit, Ct);
                await client.OcrAsync(Read, Ct);
                Assert.Equal(["http://bobr.test/v1/evaluations", "http://bobr.test/v1/ocr"], handler.Seen.Select(s => s.Url));

                Assert.Equal(0, await client.FlushAsync(Ct)); // the row was queued all along: flush posts it
                Assert.Equal("http://bobr.test/v1/ledger/calls", handler.Seen[^1].Url);
            }
        }
        finally
        {
            dir.Delete(recursive: true);
        }
    }

    [Fact]
    public async Task OcrSendsTheRequest()
    {
        var (client, handler) = Bobr(_ => FakeHandler.Json(OcrJson, CallHeaders));
        using (client)
        {
            await client.OcrAsync(new OcrRequest { Operation = "doc.read", Document = OcrDocument.FromImageUrl("data:image/png;base64,iVBORw0KGgo=") }, Ct);
            await client.OcrAsync(new OcrRequest
            {
                Operation = "doc.new", Document = OcrDocument.FromDocumentUrl("https://example.com/deck.pdf", "deck.pdf"),
                Model = "ocr-x", Pages = [0, 2], IncludeImageBase64 = true,
                Tenant = "t1", Entity = "e1", Unit = "u1", Session = "s1", Run = "r1", Variant = "cand",
                TraceParent = "00-4bf92f3577b34da6a3ce929d0e0e4736-00f067aa0ba902b7-01",
            }, Ct);
            Assert.Equal(0, await client.FlushAsync(Ct));
        }

        Assert.Equal(2, handler.Seen.Count);
        var (image, document) = (handler.Seen[0], handler.Seen[1]);
        Assert.Equal(HttpMethod.Post, image.Request.Method);
        Assert.Equal("http://bobr.test/v1/ocr", image.Url);
        Assert.Equal("Bearer k", image.Authorization);
        Assert.Equal("application/json", image.Request.Content!.Headers.ContentType!.MediaType);
        Assert.Equal("application/json", image.Request.Headers.Accept.Single().MediaType);
        Assert.Equal("doc.read", Header(image.Request, "X-Bobr-Operation"));
        Assert.False(image.Request.Headers.Contains("X-Bobr-Tenant"));
        Assert.Equal("""{"document":{"type":"image_url","image_url":"data:image/png;base64,iVBORw0KGgo="}}""", image.Body!.ToJsonString());

        Assert.Equal(
            """{"document":{"type":"document_url","document_url":"https://example.com/deck.pdf","document_name":"deck.pdf"},"pages":[0,2],"include_image_base64":true,"model":"ocr-x"}""",
            document.Body!.ToJsonString());
        foreach (var (name, value) in new[]
        {
            ("X-Bobr-Operation", "doc.new"), ("X-Bobr-Tenant", "t1"), ("X-Bobr-Entity", "e1"), ("X-Bobr-Unit", "u1"), ("X-Bobr-Session", "s1"),
            ("X-Bobr-Run", "r1"), ("X-Bobr-Variant", "cand"), ("traceparent", "00-4bf92f3577b34da6a3ce929d0e0e4736-00f067aa0ba902b7-01"),
        })
        {
            Assert.Equal(value, Header(document.Request, name));
        }
    }

    [Fact]
    public async Task OcrDocumentNeedsTheUrlOfItsType()
    {
        var (client, handler) = Bobr(_ => FakeHandler.Json(OcrJson, CallHeaders));
        using (client)
        {
            foreach (var document in new[]
            {
                OcrDocument.FromDocumentUrl(""),
                new OcrDocument { Type = "document_url", ImageUrl = "https://example.com/a.png" },
                new OcrDocument { Type = "image_url", DocumentUrl = "https://example.com/deck.pdf" },
            })
            {
                var e = await Assert.ThrowsAsync<ArgumentException>(() => client.OcrAsync(Read with { Document = document }, Ct));
                Assert.StartsWith("the document needs the URL of its type", e.Message);
            }
            Assert.Empty(handler.Seen);

            // A type bobr adds later is sent as it is (R14).
            await client.OcrAsync(Read with { Document = new OcrDocument { Type = "file_id", DocumentUrl = "f-1" } }, Ct);
        }
        Assert.Equal("""{"type":"file_id","document_url":"f-1"}""", Assert.Single(handler.Seen).Body!["document"]!.ToJsonString());
    }

    [Fact]
    public async Task OcrReadsPages()
    {
        var (client, _) = Bobr(_ => FakeHandler.Json(OcrJson, [("X-Bobr-Call-Id", "c-ocr-1"), ("X-Bobr-Vendor", "fake-mi"), ("X-Bobr-Model", "ocr-x"), ("X-Bobr-Cost", "0.003")]));
        OcrResult result;
        using (client)
        {
            result = await client.OcrAsync(Read, Ct);
        }

        Assert.Equal([0, 1, 2], result.Pages.Select(p => p.Index));
        Assert.Equal(["# Page 1", "# Page 2", "# Page 3"], result.Pages.Select(p => p.Markdown));
        Assert.Empty(result.Pages[0].Images);
        Assert.Equal("img-0.jpeg", Assert.Single(result.Pages[1].Images).GetProperty("id").GetString());
        Assert.Equal(new OcrUsage { PagesProcessed = 3 }, result.Usage);
        Assert.Equal(("c-ocr-1", "fake-mi", "ocr-x", ""), (result.CallId, result.Vendor, result.Model, result.Variant)); // Model is bobr's, not the vendor's
        Assert.Equal(0.003, result.CostUsd);
        Assert.False(result.FellBack);
        Assert.Equal("gateway", result.Via);

        // A page that is not an object is skipped, and no usage_info reads as 0 pages processed.
        var (sparse, _) = Bobr(_ => FakeHandler.Json("""{"pages":[{"index":4,"markdown":"tail","extra_field":1},null,"x"],"model":"m"}"""));
        using (sparse)
        {
            var r = await sparse.OcrAsync(Read, Ct);
            var page = Assert.Single(r.Pages);
            Assert.Equal((4, "tail"), (page.Index, page.Markdown));
            Assert.Empty(page.Images);
            Assert.Equal(0, r.Usage.PagesProcessed);
        }
    }

    [Fact]
    public async Task OcrCountsNeverWrap()
    {
        // A broken index or count is clamped into an int: below 0 or not a finite number reads as 0, larger as int.MaxValue.
        var (client, _) = Bobr(_ => FakeHandler.Json("""
            {"pages":[{"index":4294967296,"markdown":"a"},{"index":-1,"markdown":"b"},{"index":1e400,"markdown":"c"},{"index":2,"markdown":"d"}],
             "usage_info":{"pages_processed":1e300}}
            """));
        using (client)
        {
            var r = await client.OcrAsync(Read, Ct);
            Assert.Equal([int.MaxValue, 0, 0, 2], r.Pages.Select(p => p.Index));
            Assert.Equal(int.MaxValue, r.Usage.PagesProcessed);
        }
    }

    [Fact]
    public async Task OcrAnswerThatIsNotAnOcrAnswerIsABadResponse()
    {
        // pages is required: an answer without a pages array is bad_response, as in the TypeScript and Python SDKs.
        foreach (var body in new[] { """{"usage_info":{"pages_processed":1}}""", """{"pages":{"index":0}}""", """[1,2]""", "not json" })
        {
            var (client, _) = Bobr(_ => FakeHandler.Json(body, CallHeaders));
            using (client)
            {
                var e = await Assert.ThrowsAsync<BobrException>(() => client.OcrAsync(Read, Ct));
                Assert.Equal(("bad_response", 200, "c-eval-1"), (e.Code, e.Status, e.CallId));
            }
        }
    }

    [Fact]
    public async Task OcrGatewayDown()
    {
        foreach (var down in new Func<HttpRequestMessage, HttpResponseMessage>[]
        {
            _ => throw new HttpRequestException("Connection refused"),
            _ => FakeHandler.Answer(HttpStatusCode.ServiceUnavailable, "", "text/plain"),
            _ => FakeHandler.Answer(HttpStatusCode.BadGateway, "", "text/plain"),
        })
        {
            var (client, handler) = Bobr(down);
            using (client)
            {
                var e = await Assert.ThrowsAsync<BobrException>(() => client.OcrAsync(Read, Ct));
                Assert.Equal(("gateway_unreachable", 0, ""), (e.Code, e.Status, e.CallId));
                Assert.Equal(0, await client.FlushAsync(Ct));
            }
            Assert.Equal("http://bobr.test/v1/ocr", Assert.Single(handler.Seen).Url);
        }
    }

    [Fact]
    public async Task OcrBobrErrorInTheOpenAiFormat()
    {
        var (client, handler) = Bobr(_ => FakeHandler.Answer(HttpStatusCode.UnprocessableEntity,
            """{"error":{"message":"document_url: not an http or https URL","type":"invalid_request_error","param":null,"code":"invalid_document"}}""",
            "application/json", ("X-Bobr-Call-Id", "c-ocr-2")));
        using (client)
        {
            var e = await Assert.ThrowsAsync<BobrException>(() => client.OcrAsync(Read, Ct));
            Assert.Equal(("invalid_document", "document_url: not an http or https URL", 422, "c-ocr-2"), (e.Code, e.Message, e.Status, e.CallId));
        }
        Assert.Single(handler.Seen);

        // A final code is bobr's own error even without X-Bobr-Call-Id, as for a call.
        var (refused, _) = Bobr(_ => FakeHandler.Answer(HttpStatusCode.BadGateway,
            """{"error":{"message":"the tenant's key was refused","code":"tenant_key_rejected"}}""", "application/json"));
        using (refused)
        {
            var e = await Assert.ThrowsAsync<BobrException>(() => refused.OcrAsync(Read, Ct));
            Assert.Equal(("tenant_key_rejected", 502), (e.Code, e.Status));
        }
    }
}
