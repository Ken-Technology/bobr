# bobr for C#

A thin C# client for a bobr gateway. It has the eight methods every bobr SDK has: call, stream, resolve, report, flush, outcome, score and check budgets, plus evaluate and OCR. When the gateway is down, a call or stream goes to the operation's first vendor directly with the last config it resolved; evaluate and OCR never do. It targets .NET 10 and references no package: `HttpClient` and `System.Text.Json` come with the framework.

It is not on NuGet yet. Reference the project from your app:

```xml
<ItemGroup>
  <ProjectReference Include="path/to/bobr/sdk/csharp/Bobr/Bobr.csproj" />
</ItemGroup>
```

## Calling an operation

```csharp
using Bobr;

// Reads BOBR_URL (default http://127.0.0.1:8080) and BOBR_KEY.
using var bobr = new BobrClient();

var reply = await bobr.CallAsync(new CallRequest
{
    Operation = "support.reply",
    Messages = [new Message("system", "You answer support questions."), new Message("user", "Where is my order?")],
    Tenant = "acme",
});
Console.WriteLine($"{reply.Text} ({reply.Vendor}, {reply.CostUsd} USD)");

await foreach (var ev in bobr.StreamAsync(new CallRequest { Operation = "support.reply", Messages = [new Message("user", "Hi")] }))
{
    if (ev.Text is not null)
    {
        Console.Write(ev.Text);
    }
    else
    {
        Console.WriteLine($" [{ev.Result!.FinishReason}]");
    }
}
```

Besides `Tenant`, a `CallRequest` can set `Entity`, `Unit`, `Session`, `Run` (the eval run the call belongs to, sent as `X-Bobr-Run`), `Variant` (run this variant of the operation instead of drawing one, sent as `X-Bobr-Variant`) and `TraceParent` (the W3C trace context of your span, sent as `traceparent`). Each travels as a header, so it must be printable ASCII.

`ResolveAsync` returns the config a direct call would run with: the named `Variant`, or, when none is named, the operation's stable variant (bobr's `fallback=true`), never an A/B arm. A `ResolveQuery` takes no unit. The answer has the typed fields, and `Raw`, bobr's JSON as it was sent. `ReportAsync` posts ledger rows made elsewhere, as `JsonObject`s in bobr's `CallRow` shape. `FlushAsync` posts the rows of direct calls that are still queued and returns how many are left.

## Response cache

When the operation's settings turn the gateway's response cache on, a call may be answered from a stored answer. A `CallRequest` can steer it with `Cache`, a `CacheOptions` sent as `X-Bobr-Cache-Control`:

- `NoCache = true` - skip the stored answer, call the vendor and store the fresh one.
- `NoStore = true` - do not store this answer.
- `MaxAgeSeconds` - accept only a stored answer younger than this many seconds, from 0 to 31536000 (any other is not sent).

```csharp
var reply = await bobr.CallAsync(new CallRequest
{
    Operation = "support.reply",
    Messages = [new Message("user", "Where is my order?")],
    Tenant = "acme",
    Cache = new CacheOptions { NoStore = true },
});
Console.WriteLine($"{reply.Cache.Status} {reply.Cache.Reason} {reply.Cache.AgeSeconds}");
```

Every call and stream result has `Cache`, a `CacheResult`: `Status` (`off`, `hit`, `miss`, `partial`, `bypass`, `refresh`, or a value added later), `Reason` (why, such as `not_found`, `too_old`, `no_cache` or `no_tenant`; `""` when there is none) and `AgeSeconds` (on a hit, how old the stored answer is; else 0). A hit costs 0 and has no vendor. A direct call while the gateway is down has no response cache: its status is `off`.

## Budgets

When a budget acted on a call, every call and stream result has `Budget`, a `BudgetMark` read from bobr's `X-Bobr-Budget` header; it is null when no budget acted on the call, on a direct call, and when the header does not parse:

```csharp
var reply = await bobr.CallAsync(new CallRequest { Operation = "support.reply", Messages = [new Message("user", "Hi")], Tenant = "acme" });
if (reply.Budget is { } b)
{
    // BudgetMark { Name = support-tenants, Bucket = tenant=acme, Used = 0.83, Remaining = 51.2, Resets = 1764547200, Action = over }
    Console.WriteLine($"{b.Name}: {b.Used:P0} used, {b.Action}");
}
```

`Used` is the share of the limit used, `Remaining` what is left in the budget's metric (dollars, tokens or calls), `Resets` when the window resets in Unix seconds (null for a total window), and `Action` one of `rerouted`, `switched`, `over` and `blocked`, read as a plain string.

`CheckBudgetsAsync` asks bobr how its budgets would treat one call now, so the app can ask how much a tenant has left before it queues work. A `call` key may use it, as it may `ResolveAsync`. The answer has the typed fields, and `Raw`, bobr's JSON as it was sent:

```csharp
var check = await bobr.CheckBudgetsAsync(new BudgetCheckQuery { Operation = "support.reply", Tenant = "acme" });
if (!check.WouldAdmit)
{
    Console.WriteLine($"over budget, switching to {check.SwitchTo ?? "nothing"}");
}
foreach (var bucket in check.Budgets)
{
    Console.WriteLine($"{bucket.Budget} {bucket.Bucket}: {bucket.Remaining} {bucket.Metric} left of {bucket.Limit} ({(bucket.Hard ? "hard" : "soft")})");
}
```

A call a hard budget blocks throws a `BobrException` with `Code` `budget_exceeded` (status 429). It is final: do not retry it; wait `RetryAfter`, when the window resets, or ask a person to raise the budget.

## When the gateway is down

The gateway is down when a request gets no HTTP answer, or a 502, 503 or 504 without an `X-Bobr-Call-Id` header. Then, if the app holds a key for the operation's first vendor and that vendor speaks the OpenAI format, the client calls it directly with the last config it resolved for that operation, tenant, entity and variant (the stable variant for a call that names none, never the A/B arm one unit drew), and posts the call's ledger row once the gateway answers again. With no key, no cached config or another kind of vendor, the call fails with `gateway_unreachable`. So does a call whose config bobr marked `no_direct_fallback` (a rule that must hold even while the gateway is down): it never goes to the vendor directly. A call that names a variant falls back only on that variant's own config. The direct call goes only to an https endpoint or one on this machine: the app's vendor key never travels over plain http.

```csharp
using var bobr = new BobrClient(new BobrOptions
{
    VendorKeys = new Dictionary<string, string> { ["fake-a"] = Environment.GetEnvironmentVariable("FAKE_A_KEY")! },
    // Keeps the resolved configs across restarts, so an app that starts while the gateway is down can still fall back.
    ConfigPath = "/var/lib/myapp/bobr-config.json",
});
```

A timeout, a 401 and any error bobr itself answers are errors, never a reason to fall back: the gateway may still be calling the vendor.

The client writes the config file with mode 0600, and on Unix it ignores a config file that its group or other users may read, write or run: another local user could plant a `base_url` there that receives your vendor key. The file holds no keys. With a config file, the queue of ledger rows for direct calls is kept next to it in `<ConfigPath>.queue`, written the same way before a direct call returns and ignored on the same terms, so the rows survive a restart while the gateway is down. Give each process its own `ConfigPath`: processes that share one overwrite each other's queue.

## Traces

A call or stream made while an `Activity` is current joins that activity's trace with no code change. When you set no `TraceParent`, the client sends the current activity's `traceparent`, and its `tracestate` when that is printable ASCII of at most 512 bytes, so bobr's spans for the call land in your trace. Only a W3C activity counts (the .NET default); with none, the call carries no trace context. The client reads `Activity.Current` and needs no package. A `TraceParent` you set yourself, with your `TraceState` when you set one, overrides the activity; a `TraceState` without a `TraceParent` is never sent. Every result carries `TraceId`: bobr's `X-Bobr-Trace-Id` (`""` when absent), or on a direct call the trace id of its ledger row.

The client's own `HttpClient` adds no trace headers of its own (its handler's `ActivityHeadersPropagator` is null), so bobr gets exactly that pair. Give an `HttpClient` you pass in the same, or .NET may add the current activity's `tracestate` beside a `TraceParent` you set.

## Tracing

`BobrTracing` traces your agent with four helpers: `Trace`, `Span`, `Tool` and `Retrieval`. Each starts an `Activity` on the source `BobrTracing.SourceName` (`Bobr`), with the `bobr.*` and `gen_ai.*` attributes bobr reads, so your OpenTelemetry SDK's OTLP exporter sends a trace bobr stores and shows. Add the source and point the exporter at bobr with `BobrTracing.Otlp`:

```csharp
using OpenTelemetry;
using OpenTelemetry.Exporter;
using OpenTelemetry.Trace;

var otlp = BobrTracing.Otlp(client);
using var tracing = Sdk.CreateTracerProviderBuilder()
    .AddSource(BobrTracing.SourceName)
    .AddOtlpExporter(o =>
    {
        o.Endpoint = otlp.Endpoint;
        o.Protocol = OtlpExportProtocol.HttpProtobuf;
        o.Headers = string.Join(",", otlp.Headers.Select(h => h.Key + "=" + h.Value));
    })
    .Build();

using (var t = BobrTracing.Trace("support-bot", session: "sess-1", user: "user-1", input: question))
{
    var order = await BobrTracing.Tool("lookup_order", new { order_id = "1234" }, () => orders.GetAsync("1234"));
    var docs = await BobrTracing.Retrieval(question, () => SearchAsync(question), source: "kb");
    var result = await client.CallAsync(new CallRequest { Operation = "support.reply", Messages = [new Message("user", question)] });
    t.Output(result.Text);
}
```

| Helper | Span name | What it records |
| -- | -- | -- |
| `Trace(name, ...)` | `name` | `bobr.span.type` (`type`, default `Agent`), `bobr.trace.name`, `bobr.session`, `bobr.user`, `bobr.tags`, `bobr.metadata.<key>`, `bobr.environment`, `bobr.release`, `bobr.input`, and `bobr.output` from `Output(value)`. A root, or a child of the current activity. Dispose it to end it; call `Fail(error)` first when the work failed |
| `Span(name, fn, ...)` | `name` | `bobr.span.type` (default `Span`), `bobr.input` |
| `Tool(name, args, fn)` | `execute_tool <name>` | `bobr.span.type` `tool`, `gen_ai.tool.name`, the arguments and the return value |
| `Retrieval(query, fn, source)` | `retrieval` or `retrieval <source>` | `bobr.span.type` `retriever`, the query, `gen_ai.data_source.id`, and the documents (`[{id, score}]`) when `fn` returns a list whose every item has a string `id` and a numeric `score` (property names compared without case), else its result as output |

Span types are written lowercase (`SpanType.Retriever` is `retriever`). A string is written as it is and any other value as its compact JSON (`System.Text.Json`), cut at 1 MiB. A lazy sequence (an iterator, a LINQ or EF query) is left out, so the helpers never run it a second time. An error the function throws is recorded on the span (status ERROR and an `exception` event) and thrown again, unchanged. `sensitive: true` on any helper records no input, output, arguments, result, query or documents on that span or on any span the helpers open under it, and an error there keeps its type only; names, types, tags and metadata are still written. A call or stream through the client inside a trace joins it (its `traceparent`, as above) and sends the trace's `session` as `X-Bobr-Session` when it sets none. With no listener on the source, the helpers run the function and record nothing, and `TraceId` and `SpanId` are `""`. Tracing never throws into your app, and the SDK needs no package for it. The client's own calls get no span of their own: bobr builds them from its ledger. `BobrTracing.Otlp(client)` is the endpoint `<bobr URL>/otlp/v1/traces` and the header `Authorization: Bearer <key>`; the key goes in the exporter's header, never in a span.

## Picks, privacy and tenant keys

A call may pick a model from its operation's allow-list (`Pick`, sent as `X-Bobr-Pick`) and require a privacy level of the vendor that serves it (`Privacy`, sent as `X-Bobr-Privacy`). When no vendor meets the requirement, bobr refuses the call with `privacy_unmet` and sends the prompt nowhere. A region is 1 to 64 characters of `a-z`, `0-9` and `-`; the client refuses any other with `invalid` before sending. The result says who paid for the call (`Payer`, `operator` or `tenant`, `""` on a stream and a direct call) and which requirement it met (`Privacy`).

```csharp
var res = await bobr.CallAsync(new CallRequest
{
    Operation = "support.reply",
    Messages = [new Message("user", "Where is my order?")],
    Tenant = "acme",
    Pick = "small-2",
    Privacy = new PrivacyNeed { Zdr = true, NoTraining = true, Regions = ["eu"] },
});
Console.WriteLine($"{res.Payer} {res.Privacy}"); // tenant zdr, no-training, region=eu
```

While the gateway is down, a call with a pick or a privacy requirement falls back only on the config resolved for exactly that pick and requirement. bobr marks a config resolved with a requirement, or for a tenant with its own key, `no_direct_fallback`, so such a call fails with `gateway_unreachable` rather than go to a vendor on your key.

`bobr.TenantKeys` and `bobr.Picks` manage tenants' own vendor keys and stored picks through bobr's admin API. Each sends one request with the client's key, never retries and never falls back. Every write takes an `Audit` with an optional `Reason`, the change's note (sent as `X-Bobr-Reason`; with none the change has no note), and optionally `OnBehalfOf` and `DryRun`. A tenant key goes only in the body of the request that sets it: read it from your secret store, never write it in code.

```csharp
await bobr.TenantKeys.SetAsync("acme", "fake-a", Environment.GetEnvironmentVariable("ACME_FAKE_A_KEY")!,
    new Audit("acme brings its own key"), claims: new TenantKeyClaims(Zdr: "account", Evidence: "acme's signed DPA"));
await bobr.TenantKeys.SetModeAsync("acme", "fake-a", "exclusive", new Audit("acme's calls never use our key"));
var keys = await bobr.TenantKeys.ListAsync("acme"); // each with Hint, Mode and Health; never the key
await bobr.Picks.SetAsync(new PickScope(Operation: "support.reply", Tenant: "acme"), "small-2", new Audit("acme asked for small-2"));
```

## Prompts

bobr keeps prompts as versioned objects: a name with folders (`support/reply-system`), numbered versions that never change, and labels such as `production` that point at a version. A prompt is `text` (one template) or `chat` (messages, plus placeholders such as `messages` where the caller's messages go). `bobr.Prompts` fetches them, caches them and renders them locally:

```csharp
var p = await bobr.Prompts.GetAsync("support/reply-system", new PromptQuery { Label = "production", Fallback = "You answer support questions." });
Console.WriteLine($"{p.Name} v{p.Version} {p.Hash} {p.IsFallback}");
string system = p.RenderText(new Dictionary<string, object?> { ["customer_name"] = "Ana", ["seats"] = 3 });
// a chat prompt: IReadOnlyList<Message> messages = p.RenderMessages(values);

await bobr.Prompts.PreloadAsync("production"); // every production prompt in one request, at startup
```

- `GetAsync(name, query)` takes a `Label` or a `Version`, never both (`invalid`); with neither it asks for `production`. A copy younger than `PromptTtl` (default 60 seconds) is returned with no request. An older one is returned at once while one background refresh per prompt asks bobr with `If-None-Match`; `FlushAsync` also waits for those refreshes. An unknown prompt or label is an error (`not_found`), fallback or not.
- `PreloadAsync(label)` fetches every prompt at a label in one request and returns how many it cached.
- `RenderText` renders a text prompt and `RenderMessages` a chat prompt, its placeholders left out; each throws `InvalidOperationException` for the other type. `{{ name }}` is a variable. A value is a string, a number or a boolean (numbers written as JSON writes them: `3`, `1.5`, `1e+21`), inserted as it is and never scanned again. A missing required variable is `invalid` with the message `missing variables: <names>`; an optional one takes its default, else `""`. There is no logic in a template, no conditions or loops.
- With `CacheDir`, the last good copy of each prompt is written to that folder (mode 0600, files named by a hash, never by the prompt's name) and read back when the client is built, so an app that restarts while bobr is down still has every prompt it held. On Unix a file its group or other users may read, write or run is ignored.
- While bobr is down (no answer, or a 502, 503 or 504 without `X-Bobr-Call-Id`), a get returns the cached copy of any age. With nothing cached it returns the query's `Fallback` text or `FallbackMessages`, with `IsFallback` true, version 0 and every variable it uses required, and with no fallback it throws `gateway_unreachable`. A fallback is never cached. A timeout is an error, never a reason to use the fallback.

A prompt reaches a call in two ways:

```csharp
// Bound: the operation names a prompt, and the gateway renders it with the call's variables.
await bobr.CallAsync(new CallRequest
{
    Operation = "support.reply", Messages = [new Message("user", "Where is my order?")],
    Variables = new Dictionary<string, object?> { ["customer_name"] = "Ana" },
});

// Fetched: the app rendered p into its messages itself; passing it puts its name and version on the call's ledger row.
await bobr.CallAsync(new CallRequest
{
    Operation = "support.triage", Messages = [new Message("system", system), new Message("user", "Where is my order?")], Prompt = p,
});
```

`Variables` travel to the gateway as `bobr_variables` and never to a vendor; a value that is not a string, number or boolean is refused with `invalid` before anything is sent. A fetched `Prompt` is sent as `X-Bobr-Prompt: <name>@<version>`; a fallback sends nothing. While the gateway is down, the direct call renders the bound prompt of the last config it resolved with the call's `Variables`, as the gateway would: a text prompt becomes the first system message, and a chat prompt's messages surround the caller's at its `messages` placeholder. A missing variable then fails the call with `invalid` before anything is sent.

Prompt text is configuration: it is cached in memory and on disk and sent to vendors. Keep secrets out of prompts and their defaults.

## Errors

Every failure is a `BobrException`:

| Member | What it is |
| -- | -- |
| `Code` | the error kind on a call (`rate_limit`, `server_error`, `context_length`, ...), bobr's error code, `http_<status>` when the answer had none, or one of the client's own: `gateway_unreachable`, `vendor_error`, `timeout`, `stream_error` and `bad_response` (a 200 answer that is not a JSON object) |
| `Message` | bobr's message, or the status line |
| `Status` | the HTTP status; 0 when there was no HTTP answer |
| `RetryAfter` | the `Retry-After` header; `TimeSpan.Zero` when absent |
| `CallId` | the `X-Bobr-Call-Id` header; `""` when absent |
| `Retryable` | true only when bobr says a retry may succeed; never for the final codes below |

Four codes of bobr's are final: `privacy_unmet`, `pick_not_allowed`, `tenant_key_required` and `tenant_key_rejected` (the tenant's own key was refused by its vendor). They are never retryable and never a reason to call the vendor directly, even in an answer without `X-Bobr-Call-Id`: that would send the prompt to a vendor that does not meet the requirement, or on your key instead of the tenant's.

The client never retries. An answer with a call id is final: the gateway already tried the route, and a retry would bill the call again. The app reads `Retryable` and `RetryAfter` and decides. A cancelled `CancellationToken` throws `OperationCanceledException` and never falls back.

## Outcomes

`OutcomeAsync` reports a business result for a unit after its calls, such as a reply or a booking, for bobr's A/B reports:

```csharp
var result = await client.OutcomeAsync(new Outcome("reply") { Unit = "u0042", ExternalId = "reply-8812" });
```

Set exactly one subject: `Unit`, `Tenant`, `Entity` or `CallId` (a call's `X-Bobr-Call-Id`: bobr copies that call's unit, tenant and entity). `Value` defaults to 1, and `At` to when bobr receives the outcome. `OutcomeAsync` never throws: a failure, no answer from bobr included, comes back in `Error` with `Inserted` and `Duplicates` at 0, and as one `Trace` warning line that names the error code and status and nothing of the outcome. A failure of the client itself, such as a `Value` that is not a finite number, has the code `client_error`. The one exception is `OperationCanceledException` when your own `CancellationToken` asked for it. It is sent once. To retry, send it again with the same `ExternalId`: bobr stores it once. A unit key must never be an email address or a name: hash it in your app if you need to.

## Scores

`ScoreAsync` attaches a score to one of your calls, such as a thumbs up, a thumbs down or "sent unedited":

```csharp
var result = await client.ScoreAsync(callId, new ScoreInput("user_rating", Value: 1, ExternalId: "fb-1"));
if (result.Ok) Console.WriteLine(result.Score!["id"]);
```

`callId` is the call's `X-Bobr-Call-Id`. A score can also target a trace, one of its spans or a session: `ScoreAsync(new ScoreTarget(TraceId: t.TraceId), ...)`, with `SpanId` beside `TraceId`, or `new ScoreTarget(SessionId: ...)`. Set `Value` or `Choice`, not both. bobr stores the score with source `feedback`, and `Score` is the score as bobr stored it, its JSON as bobr sent it. A `Comment` is sealed at rest, and bobr drops it when the call may be sensitive: its operation is sensitive, it was a zero-retention call, or bobr holds no row for it yet. `ScoreAsync` never throws: a failure, no answer from bobr included, comes back with `Ok` false and its `Error`, and as one `Trace` warning line that names the error code and status and never the comment. A failure of the client itself has the code `local`. The one exception is `OperationCanceledException` when your own `CancellationToken` asked for it. It is sent once. A repeat with the same `ExternalId` replaces the score, so a retry is safe. `DeleteScoreAsync(externalId: "fb-1")`, or `DeleteScoreAsync(scoreId)`, withdraws a score, such as when a person clears a rating: `Ok` true, or `Ok` false with its `Error` (`not_found` for a score bobr does not hold), and it never throws either.

## Evaluation and OCR

`EvaluateAsync` judges every item on every question in one call to `POST /v1/evaluations`. Each answer has the typed fields of its kind: `Boolean` and `Probability`; `Choice`, `Probabilities` and `Confidence`; or `Score`, `Level` and `Probabilities`. An item has exactly one of `Text`, `Json` and `Parts`.

```csharp
var result = await bobr.EvaluateAsync(new EvaluateRequest
{
    Operation = "lead.fit",
    Items = [new EvalItem { Id = "c1", Text = "A payroll tool for mid-size firms." }],
    Questions =
    [
        new EvalQuestion { Id = "b2b", Kind = "boolean", Instructions = "Does it sell to businesses?" },
        new EvalQuestion { Id = "size", Kind = "choice", Instructions = "Company size", Options = ["small", "mid", "large"] },
    ],
    Tenant = "acme",
});
foreach (var answer in result.Verdicts[0].Answers)
{
    Console.WriteLine($"{answer.Question}: {answer.Boolean?.ToString() ?? answer.Choice} ({result.CostUsd} USD)");
}
```

`OcrAsync` reads a document or an image as Markdown pages through `POST /v1/ocr`, in Mistral's request shape:

```csharp
var read = await bobr.OcrAsync(new OcrRequest { Operation = "doc.read", Document = OcrDocument.FromDocumentUrl("https://example.com/deck.pdf", "deck.pdf") });
Console.WriteLine($"{read.Usage.PagesProcessed} pages: {read.Pages[0].Markdown}");
```

Both take the scope fields of a `CallRequest` (`Tenant`, `Entity`, `Unit`, `Session`, `Run`, `Variant`, `TraceParent`) and a `Model`, and their results carry `CallId`, `Vendor`, `Model`, `Variant`, `CostUsd` and `FellBack` from bobr's headers. Neither has a direct fallback: when the gateway is down, they throw `gateway_unreachable` and call no vendor. A success starts no config refresh and posts no queued rows. A `Kind` or `UnitKind` bobr adds later is read as a plain string.

Audio and images have no method here: call them with the official OpenAI client pointed at bobr's URL, with bobr's key.

## Options

| `BobrOptions` | Default |
| -- | -- |
| `Url` | `BOBR_URL`, else `http://127.0.0.1:8080` |
| `Key` | `BOBR_KEY`; it must be printable ASCII, or the constructor throws `ArgumentException` |
| `VendorKeys` | none |
| `Timeout` | 60 seconds, for the response headers of each request; a stream's body has none |
| `ResolveTtl` | 5 minutes |
| `ConfigPath` | none: the config cache lives in memory only |
| `CacheDir` | none: fetched prompts live in memory only |
| `PromptTtl` | 60 seconds: how long a fetched prompt is served with no request |

`new BobrClient(options, http)` takes your own `HttpClient` too. The client never disposes it; give it `Timeout = Timeout.InfiniteTimeSpan`, since the client applies its own timeout. The client's own `HttpClient` never follows a redirect, so a call is sent once and a custom key header never goes to another host; give yours `AllowAutoRedirect = false` too.

## Tests

From the repo root, one at a time:

```bash
dotnet build sdk/csharp/Bobr.Driver/Bobr.Driver.csproj -c Release -m:4
dotnet test sdk/csharp/Bobr.Tests/Bobr.Tests.csproj -c Release -m:4 --filter "FullyQualifiedName~Bobr.Tests"
make test-db
make sdk-cases DRIVER="dotnet sdk/csharp/Bobr.Driver/bin/Release/net10.0/Bobr.Driver.dll"
```

The last command runs the shared SDK cases of `sdk/testcases` through the driver in `Bobr.Driver`. The rules every SDK follows are in `sdk/testcases/README.md`.
