---
test: none
---

# C# SDK

The C# SDK is a thin .NET client for one bobr gateway: it makes chat calls, streams them, resolves configs and reports ledger rows, and when the gateway is down it calls the operation's first vendor directly with your app's own key and reports the call later. This page covers `BobrClient`, its options, its five methods, batch jobs, the fallback and its errors.

It targets .NET 10 and references no package: `HttpClient` and `System.Text.Json` come with the framework. It follows the rules R1 to R15 that every bobr SDK follows, written in `sdk/testcases/README.md` in the repo, and passes the shared test cases there.

## Install

The package is not on NuGet yet. Reference the project from your app's `.csproj`:

```xml
<ItemGroup>
  <ProjectReference Include="path/to/bobr/sdk/csharp/Bobr/Bobr.csproj" />
</ItemGroup>
```

Its namespace is `Bobr`.

## The client

```cs
using Bobr;

// Reads BOBR_URL and BOBR_KEY from the environment.
using var bobr = new BobrClient();
```

`new BobrClient(options, http)` takes a `BobrOptions`, or null for every default, and optionally your own `HttpClient`. `BobrOptions` has these properties:

| Property | Default | What it is |
| -- | -- | -- |
| `Url` | `BOBR_URL`, else `http://127.0.0.1:8080` | bobr's root URL. |
| `Key` | `BOBR_KEY` | Your bobr key, sent as `Authorization: Bearer <key>`. It must be printable ASCII, or the constructor throws `ArgumentException`. Give the app a `call` key. |
| `VendorKeys` | empty | The vendor keys your app holds, by vendor name. Used only for the direct call while the gateway is down. |
| `Timeout` | 60 seconds | How long to wait for the response headers of each request. A stream's body has no timeout once its headers have arrived. |
| `ResolveTtl` | 5 minutes | How long a resolved config counts as fresh. |
| `ConfigPath` | none | A file that keeps the resolved configs, and the queue of rows, across restarts. Without it they live in memory only. |

The client is `IDisposable`: dispose it when your app is done with it. An `HttpClient` you pass in is used as is and never disposed. Build it on a `SocketsHttpHandler` with `AllowAutoRedirect = false`, so a call is sent once and a key header never goes to another host, and `ActivityHeadersPropagator = null`, so .NET adds no trace headers of its own. Give it `Timeout = Timeout.InfiniteTimeSpan`, since the client applies its own timeout. The client's own `HttpClient` does all three.

## CallAsync

`CallAsync(request, cancellationToken)` sends one chat call through the gateway (`POST /v1/chat/completions`) and returns a `CallResult`.

```cs
var reply = await bobr.CallAsync(new CallRequest
{
    Operation = "support.triage",
    Messages = [new Message("user", "I was charged twice this month.")],
    Tenant = "acme",
});
Console.WriteLine($"{reply.Text} ({reply.Vendor}, {reply.Model}, {reply.CostUsd} USD)");
```

`CallRequest` has these properties:

| Property | What it is |
| -- | -- |
| `Operation` | The operation, sent as `X-Bobr-Operation`. Required. |
| `Messages` | Text messages, each a `Message(Role, Content)` with role `system`, `user` or `assistant`. Required. |
| `Model` | The model in the request. It runs when the registry sets no model, and over the project defaults' and the group's model for a new operation or one still in group `unsorted`; a model set on the operation, a variant or an override beats it. |
| `MaxTokens`, `Temperature` | Sent as `max_tokens` and `temperature`. The registry's settings win over them. |
| `Thinking` | The thinking level: `none`, `minimal`, `low`, `medium`, `high` or `max` (sent as `reasoning_effort`, `max` as `xhigh`). |
| `Tenant`, `Entity`, `Unit`, `Session` | Sent as `X-Bobr-Tenant`, `X-Bobr-Entity`, `X-Bobr-Unit` and `X-Bobr-Session`. |
| `Run` | The eval run or climb the call belongs to, sent as `X-Bobr-Run`. |
| `Variant` | Run this variant of the operation instead of drawing one, sent as `X-Bobr-Variant`. |
| `TraceParent`, `TraceState` | The W3C trace context of your span. `TraceState` is sent only with a `TraceParent`. |

Every value sent as a header (the operation, the scope, the run, the variant and the trace context) must be printable ASCII; anything else throws `ArgumentException`. bobr's registry decides the model, the vendor, the max tokens and the thinking level of the operation; the request only fills what the registry leaves open.

`CallResult` has every member set, `""` and 0 for what is unknown:

| Member | What it is |
| -- | -- |
| `Text` | The answer's text. |
| `FinishReason` | Why the answer ended, such as `stop` or `length`. |
| `Usage` | Six token counts that do not overlap: `InputTokens`, `CacheReadTokens`, `CacheWriteTokens`, `CacheWriteLongTokens`, `ReasoningTokens`, `OutputTokens`. |
| `CallId` | The call's id in the ledger (`X-Bobr-Call-Id`). |
| `Vendor`, `Model`, `Variant` | The vendor that answered, bobr's model name and the variant the call ran. |
| `CostUsd` | The cost in USD from `X-Bobr-Cost`, or null when bobr sent none (a stream). |
| `FellBack` | True when the gateway moved to another vendor after an earlier attempt failed. |
| `Via` | `gateway`, or `direct` when the client called the vendor itself. |
| `TraceId` | bobr's `X-Bobr-Trace-Id`, or on a direct call the trace id of its ledger row. |

## StreamAsync

`StreamAsync(request, cancellationToken)` takes the same `CallRequest` and returns an `IAsyncEnumerable<StreamEvent>`. Each `StreamEvent(Text, Result)` is either a piece of text as it arrives, or, last, the call's result with `Text` null. A stream through the gateway has `CostUsd` null: bobr sends no cost on a stream, and the cost is on the call's ledger row. A stream that fell back to a direct call has the cost the client computed.

```cs
var request = new CallRequest { Operation = "support.triage", Messages = [new Message("user", "I was charged twice this month.")] };
await foreach (var ev in bobr.StreamAsync(request))
{
    if (ev.Text is not null)
    {
        Console.Write(ev.Text);
    }
    else
    {
        Console.WriteLine($" [{ev.Result!.FinishReason}, {ev.Result.CallId}]");
    }
}
```

When the gateway is down, the stream makes the direct call, not streamed, and yields its whole text as one event, then the result.

## ResolveAsync

`ResolveAsync(query, cancellationToken)` returns the config a direct call would run with (`GET /admin/v1/resolve`): the named variant, or, when none is named, the operation's stable variant, never the A/B arm one unit drew. A `ResolveQuery` has `Operation` (required), `Model`, `Tenant`, `Entity` and `Variant`, and takes no unit. The client keeps every config it resolves for the fallback.

```cs
var config = await bobr.ResolveAsync(new ResolveQuery { Operation = "support.triage", Tenant = "acme" });
Console.WriteLine($"{config.ModelName} {config.Settings.Thinking} {config.NoDirectFallback}");
Console.WriteLine(config.Raw.GetProperty("config_hash").GetString());
```

The answer, a `Resolved`, has the typed fields the fallback reads (`Operation`, `Group`, `Variant`, `Settings`, `ModelName`, `ModelVersion`, `Model`, `ConfigHash`, `Vendors`, `NoDirectFallback`) and `Raw`, bobr's JSON as it was sent, as a `JsonElement`.

You rarely need to call it yourself. After every successful call or stream, when the client holds no config for that operation, tenant, entity and variant, or holds one older than `ResolveTtl`, it resolves one in the background. The call does not wait for it, and a failed resolve keeps the old config.

## ReportAsync and FlushAsync

`ReportAsync(rows, cancellationToken)` posts ledger rows your app made elsewhere to `POST /v1/ledger/calls`, as `JsonObject`s in bobr's call row shape, and returns a `ReportResult(Inserted, Skipped)`. A row with no `id` gets a new UUIDv7, and a row with no `call_id` or `external_id` gets its `id`. The rows are changed in place, so sending the same row again stores it once.

```cs
using System.Text.Json.Nodes;

var row = new JsonObject
{
    ["external_id"] = "billing-app-1001",
    ["operation"] = "support.triage",
    ["status"] = "ok",
    ["started_at"] = DateTimeOffset.UtcNow.ToString("O"),
};
var stored = await bobr.ReportAsync([row]);
Console.WriteLine($"{stored.Inserted} inserted, {stored.Skipped} skipped");
```

`FlushAsync(cancellationToken)` waits for every background resolve, posts the rows of direct calls that are still queued, and returns how many are left. Call it before your process exits.

## When the gateway is down

The gateway is down when a request to bobr gets no HTTP answer (the connection is refused or reset, the name does not resolve, TLS fails), or gets a 502, 503 or 504 without an `X-Bobr-Call-Id` header: a proxy in front of bobr answered, or bobr could not check the key. Nothing else counts. An error bobr answers, a 401 and a timeout are errors, never a reason to fall back: after a timeout the gateway may still be calling the vendor, and a direct call would run the call twice.

When the gateway is down, the client calls the operation's first vendor directly, with the last config it resolved for the call's operation, tenant, entity and variant, and your key for that vendor:

```cs
using var bobr = new BobrClient(new BobrOptions
{
    VendorKeys = new Dictionary<string, string> { ["fake-a"] = Environment.GetEnvironmentVariable("FAKE_A_KEY")! },
    ConfigPath = "/var/lib/support-app/bobr-config.json",
});
```

The direct call fails with `gateway_unreachable` instead when:

- no config is cached for the call;
- bobr marked the config `no_direct_fallback`, a rule that must hold even while the gateway is down;
- the first vendor's base URL is not https and not a loopback address (`localhost`, `127.0.0.0/8` or `::1`): the client sends a vendor key nowhere else;
- the vendor does not speak the OpenAI format (adapter `openai`), the only one the client can call directly for now;
- your app holds no key for that vendor.

A call that names a variant falls back only on that variant's own config. The direct call sends the registry's model, max tokens, temperature and thinking level, as the gateway would, and its result has `Via` `direct`, a new `CallId` and the cost computed from the config's price. Whether it succeeds or fails, the client queues one ledger row for it, with `source` `ingest`, and posts the queue after the next successful answer from bobr, up to 100 rows per request. The queue holds at most 1000 rows; past that, the oldest is dropped. A failed post keeps the rows and never fails a call.

With `ConfigPath`, the client writes its resolved configs to that file after every change, with mode 0600, and loads them when it starts, so an app that starts while bobr is down can still fall back. The queue of rows is kept next to it in `<ConfigPath>.queue`, written before a direct call returns. Neither file holds a key. On Unix the client ignores either file when its group or other users may read, write or run it: another local user could plant a `base_url` there that receives your vendor key. Give each process its own `ConfigPath`: processes that share one overwrite each other's files.

## Batch jobs

`bobr.Batch` runs [batch jobs](../batch.md): many rows of one operation by a deadline, each on the cheapest lane that meets it.

| Method | What it does |
| -- | -- |
| `SubmitAsync(BatchSubmit)` | creates a job, adds `Rows` in pages of at most `PageRows` (10,000, the most bobr takes) and 32 MiB, and starts it. When an add or the start fails, it cancels the job with the reason `submit failed` and throws the first error |
| `OpenAsync(BatchOpen)` | creates and starts an open job, which takes rows with `AddAsync` until `CloseAsync` |
| `PlanAsync(BatchSubmit)` | answers which lane and vendor would run each row, at what estimated cost, as a `JsonElement`; stores nothing |
| `GetAsync(id)` | reads a job you already have the id of |

`BatchSubmit` and `BatchOpen` have `Operation` (required), `Within` (a duration such as `"4h"`) or `Deadline` (a `DateTimeOffset`), `Lanes` (`sync`, `flex`, `batch`; null means all), `Escalate` (`never` or `auto`, which needs `MaxCostUsd`), `MaxCostUsd`, `Confidence` and `MaxConcurrency`. `BatchSubmit` adds `Rows` and `PageRows`; `BatchOpen` adds `MinChunkRows` and `MaxWaitS`. A row is a `JsonObject` in bobr's row shape, sent as given: `custom_id`, and `request` (a chat row) or `embed`, with optional `tenant`, `entity` and `unit`.

Each method but `PlanAsync` returns a `BatchJobHandle`: `Id`, `Job` (the last `BatchJob` bobr answered: `Id`, `State` and the whole JSON as `Raw`), `Added` and `Skipped` (what `SubmitAsync` added and skipped, 0 otherwise), and these methods:

| Method | What it does |
| -- | -- |
| `AddAsync(rows)` | adds rows to an open job, in pages as `SubmitAsync` does; returns a `BatchAddResult(Added, Skipped)` |
| `CloseAsync()` | stops an open job from taking rows; it runs the ones it has |
| `CancelAsync(reason)` | cancels the job; the reason is optional |
| `RefreshAsync()` | reads the job again |
| `WaitAsync(firstDelay, maxDelay)` | reads the job after 1 second, then after each delay doubled up to 30 seconds, until it is `completed` or `canceled`, and returns it |
| `ResultsAsync(state, limit)` | an `IAsyncEnumerable<BatchRowResult>` over every finished row's result, page by page (up to 1,000 a page) |

```cs
using System.Text.Json.Nodes;

var rows = tickets.Select((text, i) => new JsonObject
{
    ["custom_id"] = $"ticket-{i}",
    ["request"] = new JsonObject
    {
        ["messages"] = new JsonArray(new JsonObject
        {
            ["role"] = "user",
            ["content"] = new JsonArray(new JsonObject { ["type"] = "text", ["text"] = text }),
        }),
    },
}).ToList();
var job = await bobr.Batch.SubmitAsync(new BatchSubmit { Operation = "support.triage", Rows = rows, Within = "4h" });
var done = await job.WaitAsync();
await foreach (var r in job.ResultsAsync())
{
    Console.WriteLine($"{r.CustomId} {r.State} {r.Lane} {r.CostUsd}");
}
```

A `BatchRowResult` has `CustomId`, `State`, `Lane`, `CostUsd` and the whole JSON as `Raw` (`response` or `embedding`, `error`, `attempts`). A state or lane the SDK does not know stays a string. Jobs have no fallback: a job needs bobr to track its vendor batches, so with bobr down every batch method throws `gateway_unreachable` with `Status` 0, sends nothing to a vendor and queues no ledger row. No method retries a request.

## Cancellation

Every method takes a `CancellationToken`. A cancelled token throws `OperationCanceledException` and never falls back: the call stops, and the client does not call the vendor directly.

## Traces

A call made while an `Activity` is current joins that activity's trace. When you set no `TraceParent`, the client sends the current activity's `traceparent`, and its `tracestate` when that is printable ASCII of at most 512 bytes. Only a W3C activity counts, the .NET default. The client reads `Activity.Current` and needs no package. A `TraceParent` you set wins over the activity. An `HttpClient` you pass in needs `ActivityHeadersPropagator = null` on its handler, or .NET may add the current activity's `tracestate` beside the `TraceParent` you set.

## Errors

Every failure from bobr, a vendor or the client is a `BobrException`:

| Member | What it is |
| -- | -- |
| `Code` | The error kind on a call (`rate_limit`, `server_error`, `context_length`, ...), bobr's error code, `http_<status>` when the answer had none, or one of the client's own codes below. |
| `Message` | bobr's message, or the client's. |
| `Status` | The HTTP status; 0 when there was no HTTP answer. |
| `RetryAfter` | The `Retry-After` header as a `TimeSpan`; `TimeSpan.Zero` when absent. |
| `CallId` | The `X-Bobr-Call-Id` header; `""` when absent. |
| `Retryable` | True only when bobr says a retry may succeed (`x-should-retry: true`). |

The client's own codes:

| Code | When |
| -- | -- |
| `gateway_unreachable` | The gateway is down and the client cannot call the vendor directly; or `ResolveAsync` or `ReportAsync` got no answer. |
| `vendor_error` | The direct call to the vendor failed; `Status` is the vendor's. |
| `timeout` | No response headers within `Timeout`. |
| `stream_error` | A stream broke before its end. Its message says which: `the stream ended before data: [DONE]` when the body ended, `the stream broke before data: [DONE]: <type>: <text>` when the connection broke. |
| `bad_response` | A 200 answer that is not a JSON object. |

The client never retries. An answer with a call id is final: bobr already walked the operation's route, and a retry would bill the call again. Your app decides from `Retryable` and `RetryAfter`:

```cs
try
{
    await bobr.CallAsync(request);
}
catch (BobrException e) when (e.Retryable)
{
    await Task.Delay(e.RetryAfter);
    // try once more, or queue the ticket for later
}
```

## Next

- [Call API](call-api.md): the HTTP routes the client calls, for apps that call bobr without an SDK.
- [When the gateway is down](../concepts/when-the-gateway-is-down.md): the fallback, from bobr's side.
- [TypeScript SDK](sdk-typescript.md): the same client for Node.
