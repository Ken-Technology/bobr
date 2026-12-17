---
test: none
---

# Batch jobs

A batch job is one operation run on many rows by a deadline. bobr picks a lane for every row (a normal call, a cheaper and slower flex call, or a vendor's batch API) and a vendor, and gets each row one answer before the deadline at the lowest price that can still make it. Rows a vendor expires or fails move to the next vendor on their own. Every attempt is a row in the ledger, and the job shows its cost next to what the same rows would have cost as normal calls.

[Run a batch job](recipes/run-a-batch-job.md) walks through one on the demo. This page explains how it works.

## Words

| Word | What it is |
| -- | -- |
| Job | One operation, a deadline, and up to 1,000,000 rows. Its id is a UUIDv7 |
| Row | One request in a job: a chat `request` or an embedding `embed`, your `custom_id` (unique in the job), and an optional `tenant`, `entity`, `unit` and `privacy` (the object a call's `privacy` is: `{"zdr": true}`). A row is one call in the ledger: its id is the call id of all its attempts |
| Lane | How a row runs: `sync` (a normal call), `flex` (a normal call at a cheaper, slower service tier) or `batch` (a vendor's batch API) |
| Target | One route entry: a vendor on one lane, written `vendor@lane`, like `fake-a@batch` |
| Chunk | Rows sent to one target together: one vendor batch, or one run of sync or flex calls |
| Attempt | One row sent once. One ledger row each, all under the row's call id |

## Lanes are route entries

A model's route holds each vendor at most once per lane. An entry with no `lane` is sync. A flex or batch entry has its own `price`, the price of that lane:

```yaml
kind: model
name: small-1
spec:
  types: [chat]
  price: {input: 1.00, output: 4.00}           # USD per million tokens, the sync price
  route:
    - vendors:
        - {vendor: vendor-a, vendor_model: s1}                                   # sync
        - {vendor: vendor-a, vendor_model: s1, lane: flex, service_tier: flex,
           price: {input: 0.50, output: 2.00}}
        - {vendor: vendor-a, vendor_model: s1-batch, lane: batch,
           price: {input: 0.50, output: 2.00}}
    - vendors:
        - {vendor: vendor-b, vendor_model: small-one}
        - {vendor: vendor-b, vendor_model: small-one, lane: batch,
           price: {input: 0.50, output: 2.00}}
```

- A live call runs on the sync entries only, so it is never billed at a batch price.
- A row that fails moves along the lane's entries in tier order: `vendor-a@batch`, then `vendor-b@batch`, or another lane when the plan says so.
- `service_tier` is what goes on the wire: `flex` asks OpenAI for its flex tier.
- A model a job runs needs a sync entry. A batch-only model can be registered, not run.
- A flex or batch entry with no `price` bills at the model's price. The plan notes it `unpriced_lane`, and the job shows no savings for it.

Because a JSON merge patch replaces the whole `route` list, two CLI commands edit one entry and write the model back with the version they read:

```sh
bobr model lane add small-1 --vendor vendor-a --lane batch --tier 0 --vendor-model s1-batch --price-input 0.5 --price-output 2 --note "batch at half price"
bobr model lane add small-1 --vendor vendor-a --lane flex --tier 0 --service-tier flex --price-input 0.5 --price-output 2 --note "flex at half price"
bobr model lane remove small-1 --vendor vendor-a --lane flex --note "flex is too busy"
```

`--tier` counts from 0, and `--vendor-model` defaults to the vendor's sync entry in that tier. A second entry for the same vendor and lane is refused, and nothing changes. Both commands take `--dry-run` and `--on-behalf-of`, and need role `change`. They are CLI only: an agent edits a route with the `get` and `set` tools.

## A vendor's batch API

A vendor with a batch API gets a `batch` block. Each field is optional:

```sh
bobr set vendor vendor-a --patch '{"batch": {"max_active": 10, "expected_minutes": 60}}' --note "vendor-a takes batches"
```

| Field | Default | What it is |
| -- | -- | -- |
| `api` | the vendor's adapter | `openai` (OpenAI's Batch API and the APIs shaped like it: files uploaded as JSONL, `/batches`, results as JSONL files) or `anthropic` (message batches) |
| `max_active` | 20 | vendor batches in flight per project |
| `expected_minutes` | the window | the turnaround bobr assumes until it has measured 10 batches |
| `cancel_minutes` | 10 | the time bobr assumes a cancel takes, until it has measured the vendor's own |
| `window_hours` | 24 | the completion window, at most 168; an `anthropic` API takes only 24 |
| `max_rows`, `max_bytes` | the API's own | rows and bytes per vendor batch: 50,000 rows and 200 MB for `openai`, 100,000 rows and 256 MB for `anthropic` |
| `queued_tokens` | no cap | input tokens queued at the vendor per vendor model |
| `upload_path` | `/files` | `openai` only: where the batch file is uploaded, under the vendor's base URL |
| `file_purpose` | `batch` | `openai` only: the upload's `purpose` field |
| `file_name_field` | none | `openai` only: a form field the upload adds, holding the file's name, for a vendor that asks for one |

The `openai` API reads the ways vendors shaped like OpenAI's differ in their answers, with no setting: statuses in any letter case, `created_at` as Unix seconds or an RFC 3339 time, a batch error as OpenAI's `errors` list object, a bare `errors` list or an `error` string, a create answer wrapped in `job`, a batch list answered as a bare list, and result lines with `status_code` 0, which are read by their body. A vendor that uploads files elsewhere sets the three upload fields:

```sh
bobr set vendor vendor-b --patch '{"batch": {"api": "openai", "upload_path": "/files/upload", "file_purpose": "batch-api", "file_name_field": "file_name"}}' --note "vendor-b uploads batch files at /files/upload"
```

bobr finds a batch whose create got no answer by `metadata.bobr_chunk`. A vendor that drops a batch's metadata cannot be searched that way, so such a chunk is sent again. A batch list answered as a bare list is read whole, in no assumed order; when it holds 100 batches or more and none is the chunk's, the list may be cut, so bobr does not send the chunk again and looks again on the next round.

A new vendor with no `expected_minutes` gets no batch work for a deadline under a day until 10 of its batches have run: bobr does not guess that a vendor is fast. A vendor write needs role `admin`.

Each line of a vendor batch is built by the same code as a live call to that vendor, so tools, JSON output, thinking and cache hints mean the same in a batch. Rows cross formats: a row that came in as an OpenAI request can run on Anthropic's batch API and comes back in the same shape as the others. bobr sends the vendor its own custom ids (`r`, the row's number in base 36, `-`, the attempt: `r2r-1` is row 99, attempt 1), never yours. Your `custom_id`, tenant, entity, unit and privacy stay in bobr.

## A job's life

| Job state | Meaning |
| -- | -- |
| `draft` | Created; rows are being added. Nothing runs |
| `running` | Started. An open job still takes rows |
| `canceling` | Cancel asked; vendor batches are being cancelled |
| `completed` | Every row has ended |
| `canceled` | Cancelled; rows that had not finished are `canceled` |

A row is `queued` (waiting for the plan), `running` (in a chunk), then `succeeded`, `failed` or `canceled`. A row's answer never changes once it succeeded. The results route shows rows as they finish, with every attempt each one made.

- **The operation must be registered** when the job is created; a job never registers one. An operation with `no_batch: true` refuses jobs: a job, a file or a plan naming it answers 400 `batch_refused`, and nothing is stored. Live calls are not touched.
- **A sensitive operation runs as a job.** Its rows are sealed at rest like every row, and each row's request and answer text are deleted the first time its result is read: a later read returns the row with `text_deleted: true` and no answer. Text never read goes when the results expire. The vendor keeps the text for its batch window, up to 29 days. That is the one exception to "sensitive means never stored" ([Capture and sensitive calls](concepts/capture-and-sensitive-calls.md)).
- **A privacy requirement runs on sync only.** Rows whose resolved config carries one ([Tenancy](tenancy.md)) get no flex or batch target, noted `privacy_unmet`. A row's own `privacy` counts too: it narrows the requirement the row resolves with, as a call's `privacy` does, and the row's call carries it. A bad one, such as a region label in capitals, refuses the add with 400 `invalid`, and so does a `privacy` that is not such an object, `null` or a field set to `null` included, so a row that fills it from a template and leaves it unset is never read as no requirement. While a process of v0.2.5 or older still runs on the database, which would ignore it, a row's own `privacy` refuses the add with 409 `conflict` until the upgrade is done ([Upgrades and migrations](run/upgrades-and-migrations.md#upgrade-the-binary)).
- **When a job ends** (completed, or canceled after it started), bobr sends one notification to each channel the project setting `batch.notify` names, with the job and no row text, and writes a `notified` event with the channel and any error.

## How the plan picks a lane

A job's deadline is `within` (a duration from `5m` to `168h`, counted from the start; `24h` when neither is given) or `deadline` (a time). Every tick, the plan takes the queued rows and, per row, the targets its resolved model offers on the lanes the job allows (`lanes`, all three by default). It estimates each target's finish from its measured turnaround at the job's `confidence` (0.95 by default), and sends each row to the cheapest target that fits, filling targets up to their capacity (free vendor batch slots, `max_rows`, `max_bytes`, the queued-token cap). A batch target fits when its queue wait plus turnaround leaves a margin before the deadline: the larger of 30 seconds and 5% of the time left.

Rows resolve as live calls do, grouped by tenant, entity, unit and privacy, so A/B variants, overrides, privacy and budgets apply per row, and a model switch reaches rows not yet planned.

A target's price for a row is the row's input tokens at the entry's input price plus its estimated output tokens at the output price: the operation's measured output, else a quarter of its `max_tokens`, else a default. A route entry's own `max_tokens` ([Cap max tokens and reasoning per entry](concepts/models-vendors-and-routes.md#cap-max-tokens-and-reasoning-per-entry)) caps that estimate at its target, since a row there never asks for more.

**`escalate`** says what happens when a vendor batch runs late:

- **`never`**, the default: nothing. Its rows stay, and finish late and cheap. No row fails for lateness.
- **`auto`**: bobr keeps room to move a late batch's rows to a faster lane. It needs the job's `max_cost_usd` (else 400 `invalid`, "escalate auto needs max_cost_usd"), and a batch target fits only when, after its turnaround, there is still time to cancel it and run its rows fast. At the **cancel point** bobr cancels the vendor batch and takes the rows it finished. When the cancel is done, or at the **last moment**, the rows still unanswered run on flex or sync. An escalation goes ahead only while the job's cost so far plus the escalated rows' estimate stays within `max_cost_usd`; past it the rows stay, an event `budget_exceeded` says so, and at the deadline they fail with kind `budget`.

Rows no target can take in time are `at_risk`: with `auto` they go to the fastest target, with `never` to the cheapest.

`bobr batch plan` runs the same plan on rows you have not stored, and stores nothing. It prints, per target, the rows, the rows at risk, the estimated cost and finish, and whether the target's stats are `measured` or a `prior`, then the total next to what the rows would cost all on sync, then a note for each target it did not use, or used for fewer rows:

| Note | Why |
| -- | -- |
| `batch_too_slow` | the target cannot finish before the deadline (with `auto`, before the cancel point) |
| `no_capacity` | the vendor is at `max_active` or its queued-token cap |
| `unpriced_lane` | the entry has no price, so it saves nothing |
| `lane_not_allowed` | the job's `lanes` leave the lane out |
| `excluded` | the target already failed these rows |
| `privacy_unmet` | these rows carry a privacy requirement, so they run on sync only |

## Failover

A failed row follows its route entry's rule for the failure kind (the entry's `on`, else the defaults), as a live call does:

- `expired`, `server_error`, `rate_limit`, `timeout`, `unavailable`, `empty_output`, `bad_output`, `billing`, `auth`, `context_length`, `budget` and `privacy` go back to `queued` with that target left out for the row. The next plan picks the next target that fits, in any allowed lane.
- `bad_request` and `refused` stop: the row fails, with the kind and the vendor's message.
- A rule `retry` keeps the same target, at most twice.
- `limited` is bobr's own back-pressure: an entry's `limits`, a budget's hold, or a [rate limit at entry](concepts/models-vendors-and-routes.md#cap-a-tenants-requests-a-minute-at-one-entry) whose every entry is full. Nothing was sent, so the row goes back to `queued` with no target left out, and the refusal is not one of its 4 placements. The chunk's entry waits for the refusal's `Retry-After`, at least a second, so its other rows are not refused too; a full rate limit at entry holds it until its bucket has room. When every full bucket was the row's tenant's, the entry is not held: only that tenant's rows wait, with no call and so no refusal, and start one at a time as the bucket refills, while other tenants' rows go on. A limited answer of the entry's own `limits` also halves the executor's share of them for a minute. A row bobr's own limits keep refusing fails with `limited` once it holds 100 ledger rows: about 100 refusals, some 17 minutes at the default 10-second tick. A row waiting for its tenant's rate limit at entry spends none, so a tenant's backlog of any length goes at its rate; the executor stamps the rows it holds that way every 5 minutes, so the recovery after a crash, which puts a row left running for 15 minutes back in the queue, leaves them in their chunk.

A row is placed at most 4 times; then it fails with its last kind. A vendor batch that fails as a whole (its create refused, or its status `failed`) writes one ledger row per row with that kind, and each row follows the rules. A vendor batch still running an hour past its window is cancelled and its rows move on. After a crash or a restart, a batch sent just before is found at the vendor before anything is sent again.

## Late answers and hedge tax

A cancelled or abandoned vendor batch is still read until it ends at the vendor, or until 6 hours past its window. The first answer for a row wins. A billed answer that comes after the row was answered elsewhere is never dropped: it becomes a ledger row, and the job's `superseded_usd` adds its cost. That is the hedge tax, in dollars. `bobr batch repoll <chunk> --note R` reads an abandoned vendor batch again on demand and takes its billed answers.

## Sync and flex rows

Sync and flex rows run through the same pipeline as a live call: resolution, prompt fill, variants, the response cache, budgets, limits, the ledger. At most 32 rows run at once per process (`BOBR_BATCH_WORKERS`), 8 per job (`max_concurrency`), and never more than half of a route entry's concurrency and RPM limits, so live traffic comes first. A flex row the vendor answers busy (`rate_limit` or `unavailable`) tries flex again after its `Retry-After`, within its attempts.

**A live call can run on flex too.** Give an operation a `flex` setting, at any registry level:

```sh
bobr set operation support.summarize --patch '{"settings": {"flex": {"min_deadline_ms": 300000}}}' --note "slow calls may wait"
```

Then a native call (`POST /v1/calls`) whose `deadline_ms` is at least `min_deadline_ms`, on a model with a flex entry, runs on flex first. When flex answers busy or times out, or the input is over every flex entry's [`max_input_tokens`](concepts/models-vendors-and-routes.md#leave-out-a-vendor-that-cannot-take-the-input), or every flex entry's [rate limit at entry](concepts/models-vendors-and-routes.md#cap-a-tenants-requests-a-minute-at-one-entry) is full, and the deadline still leaves room for a sync call, the same call goes on on sync, under the same call id; its answer lists both attempts. The request header `X-Bobr-Lane: flex` or `X-Bobr-Lane: sync` forces the lane: a forced flex never goes on to sync, and with a privacy requirement it answers 400 `privacy_unmet`. The answer's `X-Bobr-Lane` names the lane that served it. A [rate limit](rate-limits.md) counts the call once on either lane, and its refusal is the answer: the call does not go on to sync, unless the flex run was refused only because the wait does not fit its share of the deadline, and the sync run can still wait for it.

## Open jobs

A job created with `open: true` keeps taking rows after its start, until you close it: for rows that arrive one by one, as a pipeline's do. Its queued rows wait to form a vendor batch until there are `min_chunk_rows` of them (1,000 by default) or the oldest has waited `max_wait_s` (300 seconds), and never past the moment the plan needs them sent.

```sh
bobr batch create --op support.summarize --open --within 1h --min-chunk-rows 500 --max-wait 120s
bobr batch start <id>
bobr batch add <id> --rows more.jsonl
bobr batch close <id>
```

## Prefix order and warming

Before a vendor batch is sent, its rows are sorted so rows sharing a prompt prefix (tools, system, first message) sit together. For each prefix with a cache hint shared by at least 50 rows, bobr makes one call with that prefix and `max_tokens: 1` to the same vendor just before the batch, so the batch reads a warm cache. A warm call is a ledger row with the job id and lane `sync` that belongs to no row, and an event `warmed`. A prefix over the vendor's sync entry's [`max_input_tokens`](concepts/models-vendors-and-routes.md#leave-out-a-vendor-that-cannot-take-the-input) is not warmed: the call sends nothing, its event says `context_length`, and the batch is sent as after any failed warm. A warm call counts at the sync entry's [rate limit at entry](concepts/models-vendors-and-routes.md#cap-a-tenants-requests-a-minute-at-one-entry) like any call: when its bucket is full, the call sends nothing, its event says `limited`, and the batch is sent the same way.

## Money

Each attempt is priced at its lane entry's price, and also at the sync price of the same vendor. A job shows:

| Field | What it is |
| -- | -- |
| `cost_usd` | what every attempt cost |
| `sync_equivalent_usd` | the same usage at the sync price |
| `savings_usd` | `sync_equivalent_usd - cost_usd`; negative when the job cost more than sync |
| `superseded_usd` | the hedge tax: billed answers that came after their row was answered |
| `by_lane` | the same per lane, with the rows each lane answered and its attempts |

`bobr calls list --job <id>` lists a job's ledger rows, and `bobr spend --by lane` splits spend by lane. A start whose plan is over the job's `max_cost_usd` is refused 409 `budget_exceeded`, with the estimate in the message. Budgets count batch rows like any others: before a vendor batch is sent, each row asks the budgets as one call would, the money stays held until the row's answer is read in, and a refused row moves to the next target. A vendor batch is always sent with the vendor's own key, never a tenant's.

## Learned target stats

`bobr batch targets` lists each target with what bobr measured in the last 30 days: the batch lane's turnaround (p50 and p95), cancel time, row failure rate and batches in flight against `max_active`; the sync and flex lanes' latency (p50 and p95); and the flex lane's busy rate. Until a target has 10 samples it shows its priors (`expected_minutes`, `cancel_minutes`, 5 and 20 seconds of latency, twice that on flex), with `source` `prior`. The plan uses the same numbers.

## Project settings

The project's `batch` settings, written with `bobr set settings` (role `admin`):

| Field | Default | What it is |
| -- | -- | -- |
| `notify` | none | up to 5 channel names a job's end is sent to |
| `results_days` | 7 | how long results are kept, 1 to 30 days; then the rows are deleted, and the ledger keeps every attempt |
| `max_stored_bytes` | 20 GiB | request text stored across the project's jobs |
| `max_running_jobs` | 100 | jobs in draft or running |

```sh
bobr set settings --patch '{"batch": {"notify": ["ops"], "results_days": 3}}' --note "tell ops when a job ends"
```

A row that names a tenant (`tenant` in the row) also goes, with its request and result, when that tenant's data is deleted ([Deleting a tenant's data](tenancy.md#deleting-a-tenants-data)). A row still queued is canceled first, so its job never sends it. A row still running, and every row of a job with a vendor batch that has not ended, stays until a later run of the delete after they have ended; of those, the rows that have ended lose their request and result at once.

## Limits

| Limit | Value |
| -- | -- |
| Rows per job | 1,000,000, and 2 GiB of request text |
| Rows on create | 1,000 |
| Rows per add | 10,000, and 32 MiB |
| Rows per plan | 10,000 |
| Results per page | 1,000 |
| Attempts per row | 4 |
| Deadline | 5 minutes to 168 hours |
| Vendor batch polls | 30 seconds after it is sent, doubling to 5 minutes, back to 30 seconds when it moves |
| Scheduler tick | `BOBR_BATCH_TICK`, 10 seconds by default |

## Who sees what

Any key may create a job. A `call` key sees and acts on only the jobs and files it created: another key's job answers 404 `not_found`. A key or user of role `read` or above sees every job of the project, results included, except a sensitive job's answers: those go only to the key or user that created the job, since its text is served once, and anyone else gets 403 `forbidden` on its results and its output and error files, with nothing deleted. Cancelling a job another key created needs `change`. A key that is revoked has its running jobs cancelled at their next tick, with the reason `key_revoked`.

## The OpenAI-compatible routes

The OpenAI client's batch flow works against bobr: upload a JSONL file to `/v1/files` with purpose `batch`, create a batch on it with `/v1/batches`, poll it, then download its output file. Each line is `{"custom_id", "method": "POST", "url", "body"}`, with an optional `privacy` object such as `{"zdr": true}` (the row's own requirement, as above; a `privacy` that is not such an object, `null` or a field set to `null` included, refuses the line), url `/v1/chat/completions` or `/v1/embeddings`, at most 1 MiB a line and 200 MiB a file. The upload is read as it streams: each line is checked and stored as a row of a draft job, so a bad line is refused at once.

```python
import os

from openai import OpenAI

client = OpenAI(base_url="http://127.0.0.1:8080/v1", api_key=os.environ["BOBR_KEY"],
                default_headers={"X-Bobr-Operation": "support.summarize"})
upload = client.files.create(file=open("rows.openai.jsonl", "rb"), purpose="batch")
batch = client.batches.create(input_file_id=upload.id, endpoint="/v1/chat/completions", completion_window="24h")
```

- Name the operation with `X-Bobr-Operation` on the upload. On the create, the operation is `X-Bobr-Operation`, else `metadata.bobr_operation`, else the upload's; one that differs is checked as a job's is.
- `completion_window` is the deadline: `24h`, or any `<n>m` or `<n>h` from 5 minutes to 168 hours. The job may use every lane.
- The batch id is the job id, so `bobr batch show <id>` and the other job commands work on it too.
- The status maps from the job: draft is `validating`, running is `in_progress` (`finalizing` once every row has ended), completed is `completed` (or `expired` when a row failed with kind `expired`), canceling is `cancelling`, canceled is `cancelled`. `request_counts` are `total`, `completed` and `failed`.
- A tenant delete removes that tenant's rows from the batch. When they were the only rows that failed with kind `expired`, a completed batch then reads `completed` instead of `expired`. The output and error files no longer hold those rows, and `request_counts` stay as they were.
- The output and error files are built from the rows when read. Reading a sensitive job's output file deletes the text it returns; a later read has `response` null and the error code `text_deleted`.
- The batch object carries a `bobr` object, which the OpenAI client ignores: the job id, `by_lane`, `cost_usd`, `savings_usd` and `superseded_usd`.

These routes answer in OpenAI's error format; the native routes in bobr's.

## Commands, routes and tools

Every command but `bobr batch submit` is one request and an MCP tool of its words joined by `_`. [The CLI](cli.md#batch-jobs) has every flag.

| Command | Route | MCP tool | Role |
| -- | -- | -- | -- |
| `bobr batch submit FILE --op O` | create, add in pages, start | none | `call` |
| `bobr batch create --op O` | `POST /v1/batch/jobs` | `batch_create` | `call` |
| `bobr batch add <id> --rows FILE` | `POST /v1/batch/jobs/{id}/rows` | `batch_add` | `call` |
| `bobr batch start <id>` | `POST /v1/batch/jobs/{id}/start` | `batch_start` | `call` |
| `bobr batch close <id>` | `POST /v1/batch/jobs/{id}/close` | `batch_close` | `call` |
| `bobr batch cancel <id>` | `POST /v1/batch/jobs/{id}/cancel` | `batch_cancel` | `call`; `change` for another key's job |
| `bobr batch list` | `GET /v1/batch/jobs` | `batch_list` | `call` |
| `bobr batch show <id>` | `GET /v1/batch/jobs/{id}` | `batch_show` | `call` |
| `bobr batch results <id>` | `GET /v1/batch/jobs/{id}/results` | `batch_results` | `call` |
| `bobr batch plan --rows FILE --op O` | `POST /v1/batch/plan` | `batch_plan` | `call` |
| `bobr batch explain <id>` | `GET /admin/v1/batch/jobs/{id}/explain` | `batch_explain` | `read` |
| `bobr batch targets` | `GET /admin/v1/batch/targets` | `batch_targets` | `read` |
| `bobr batch repoll <chunk> --note R` | `POST /admin/v1/batch/chunks/{id}/repoll` | `batch_repoll` | `change` |
| `bobr model lane add` and `remove` | the model, read then written | none | `change` |

The SDKs have batch methods too: [Python](surfaces/sdk-python.md#batch-jobs), [TypeScript](surfaces/sdk-typescript.md#batch-jobs) and [C#](surfaces/sdk-csharp.md#batch-jobs). A job needs bobr to track its vendor batches, so no SDK falls back to the vendor for a job: with bobr down, each batch method fails with `gateway_unreachable` and sends nothing.

`examples/batch/` in the repo is a local stack to try all of this with no vendor account: bobr with a one-second tick and two fake vendors, one OpenAI-shaped and one Anthropic-shaped, batch APIs included.
