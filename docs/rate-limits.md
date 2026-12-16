---
test: none
---
# Rate limits

A rate limit caps how many calls a minute one slice of your traffic makes: all of it, or one number per tenant, operation, group or model. When a bucket is full, a call waits its turn for up to the limit's `wait_ms`, then goes to the vendor. A call that cannot wait that long is refused with 429 `rate_limited` before any vendor sees it, and `Retry-After` says when there is room. Every tenant, operation and number on this page is invented.

## A rate limit

A rate limit is a registry object of kind `rate_limit`. Write it like any object, as admin:

```sh
bobr set rate_limit per-tenant --spec '{"split_by": ["tenant"], "rpm": 60, "bucket_limits": {"acme": 600, "staff": 0}, "wait_ms": 30000}' --note "a fair share per customer"
bobr get rate_limit per-tenant
```

| Field | What it does |
| -- | -- |
| `match`, `exclude` | the calls it counts, by `group`, `operation`, `model` (the model the call ran on) and `tenant`. Values in a field are OR, fields are AND, a field left out matches every call. A call that `exclude` names in any field is not counted. |
| `split_by` | none (one bucket for every call it matches) or one of `tenant`, `operation`, `group`, `model` (one bucket per value) |
| `rpm` | requests a minute per bucket, above 0 |
| `bucket_limits` | one bucket's own requests a minute, by the bare value (`acme`, not `tenant=acme`); `0` means that value is not limited. Up to 10,000 keys. |
| `wait_ms` | how long a call may wait for room, 0 (default) to 120000 |
| `no_tenant` | with `split_by: [tenant]`: `skip` (default) leaves calls with no tenant out; `count` counts them in bucket `tenant=` |
| `mode` | `enforce` (default), or `observe`: count and report, never wait or refuse |
| `at` | `call` (default): count each call once, before a vendor is picked, as this page describes; or `entry`: count the tries at the route entries that name the limit, and leave a full entry out of the call's route ([below](#at-a-route-entry)) |
| `note` | free text |

A project holds up to 100 rate limits. The groups, operations and models a limit names must exist. `bobr audit list --kind rate_limit` lists the changes.

## What a call sees

A bucket holds up to `rpm` requests and refills at `rpm` a minute, so a quiet tenant can burst up to its rate at once, and send about twice its rate in the first minute after a quiet spell: the full bucket, then what refills. When a call finds its bucket empty:

- It waits for the next free request, in the order calls arrived, when that comes within `wait_ms` and before the call's own deadline (`X-Bobr-Deadline-Ms`). It then goes to the vendor, and its answer carries `X-Bobr-Rate-Wait` (the milliseconds it waited) and `X-Bobr-Rate-Limit` with `action=waited`. `X-Bobr-Overhead-Ms` leaves the wait out.
- Else it is refused: HTTP 429, code `rate_limited`, `Retry-After` in whole seconds, `x-should-retry: true`, and `X-Bobr-Rate-Limit` with `action=refused`. The official OpenAI and Anthropic SDKs retry it after `Retry-After`. The ledger gets one row with status `refused` and error kind `limited`, and no vendor is called or billed.

```text
HTTP/1.1 429 Too Many Requests
Retry-After: 60
x-should-retry: true
X-Bobr-Rate-Limit: name="per-tenant", bucket="tenant=acme", rpm=60, action=refused

{"error": {"message": "rate limit per-tenant is full for tenant=acme (rpm 60)", "type": "invalid_request_error", "param": null, "code": "rate_limited"}}
```

The Anthropic route answers the same refusal with `error.type` `rate_limit_error`, and the native routes with `code` `rate_limited` and `kind` `limited`. A limit with no `split_by` names its bucket `all calls` in the message and leaves `bucket` out of the header.

A call counted by several limits needs room in each. It waits for the slowest of them, and only as long as the smallest `wait_ms` among the full ones allows; when it is refused, the header and the message name the limit it would have waited longest for. A call that waits holds its place, so the next call in the same bucket waits behind it. A call whose caller goes away while it waits gives its place back and ends `canceled`.

A limit in `observe` mode never holds a call: when it would have, the answer carries `X-Bobr-Rate-Limit` with `action=observed`, unless an enforce limit waited or refused, whose mark wins. Try a new limit in observe mode first, then switch it to `enforce`.

A realtime socket (`GET /v1/realtime/{kind}`) is one call: the 101 that opens it carries `X-Bobr-Rate-Wait` and `X-Bobr-Rate-Limit` the same way, and a refused upgrade answers 429 like any call.

## Which calls count

A rate limit counts calls, not attempts: a call that falls back to a second vendor counts once. It counts the calls that come in through the gateway routes and that the response cache did not answer, whatever lane serves them: a call forced onto the flex lane with `X-Bobr-Lane: flex` counts like a sync one, so a limit means the same on either lane. A flex-first call that moves on to the sync lane counts once, and its answer carries the `X-Bobr-Rate-Wait` and `X-Bobr-Rate-Limit` of the run that counted it, unless [rate limits at entry](#at-a-route-entry) refuse the sync run: its 429 names their bucket. A rate limit's refusal is that call's answer: it does not move on to sync, where the same limit counts it. The one exception is a flex run refused because the wait is longer than its share of the deadline (the deadline less the sync p95 and 1 second) but fits the whole deadline: the call then moves on to sync, which waits under the time left, so it is answered as the same call on sync would be. Batch rows, playground runs, eval runs and bobr's own catalog probes are never counted.

## Several bobr processes

Each process keeps its buckets in memory and takes its share of each limit: with two live processes, each lets through `rpm / 2` a minute and holds at most that many at once, so the total holds when a load balancer spreads calls evenly. Nothing on the call path reads the database. Every 10 seconds each process reads how many processes are live (the same count [pools](capacity.md) use); for up to a minute after a process starts or stops, a bucket may let a few more calls through than its rate.

## Setting limits from your app

An app that sells AI to its own customers usually keeps one rate per plan and sets each customer's rate when the customer's plan changes. An admin writes the limit once and gives the app a key with the grant `rate-limits:<name>`. That key may set or clear that one limit's `bucket_limits`, and nothing else: any other field, any other limit, a write of the whole spec, a delete and a revert answer 403 `forbidden`, and a key bound to a tenant cannot use the grant.

```sh
bobr set rate_limit per-tenant --spec '{"split_by": ["tenant"], "rpm": 60, "wait_ms": 30000}' --note "a fair share per customer"
PLAN_KEY=$(bobr key create plan-sync --role call --grant rate-limits:per-tenant --json | jq -r .key)
BOBR_KEY=$PLAN_KEY bobr set rate_limit per-tenant --patch '{"bucket_limits": {"acme": 600, "globex": 180, "initech": null}}' --note "plan sync"
```

The patch is a JSON merge patch: a key with a number sets that tenant's rate, a key with `null` clears it back to `rpm`, and keys left out stay as they are. So one write pushes every change at once. Over HTTP it is `PATCH /admin/v1/objects/rate_limit/per-tenant` with the body `{"patch": {"bucket_limits": {...}}}` and, for a note, an `X-Bobr-Reason` header. To exempt a tenant, set its rate to `0`.

## At a route entry

A rate limit with `at: entry` counts no calls at the call-level step. It counts tries at each route entry whose `rate_limit` names it, and a call whose bucket at an entry is full when it tries the entry passes over it and goes on to the next entry at once, without waiting, whatever the entry's `on` rule for `limited` says. An entry of a [pool](capacity.md) tier cannot name one yet: a pool has its own queue and slot accounting. Use it to keep each tenant near a vendor's rate per customer while the model's other entries take the rest. It is the same token bucket as above, split over the live processes, so a quiet tenant can send about twice `rpm` in its first minute, and a tenant whose calls reach one process of N gets `rpm / N` there: set it below the vendor's hard cap, about half of it when a burst must stay under. Only when every entry is full, at the call's start or at each of its tries, is the call refused, with the same 429 as above. `wait_ms` must be `0` and `mode` `enforce`; `split_by`, `rpm`, `bucket_limits`, `match`, `exclude` and `no_tenant` work as above, and so does the grant below. A try counts when it is sent, whatever the vendor answers, and a try on a tenant's own key is never counted. [Cap a tenant's requests a minute at one entry](concepts/models-vendors-and-routes.md#cap-a-tenants-requests-a-minute-at-one-entry) has the details.

## Why not a budget, the gate or a pool

A [budget](budgets.md) counts spend over a day or more, refreshes from the database every few seconds, and when spent moves a call to another vendor or model, or refuses it; it never waits. The gate's `limits.rpm` on a route entry protects one vendor account and refuses an attempt at once so the next vendor is tried. A [pool](capacity.md) waits for a free concurrent slot at a vendor. A rate limit is about who is calling and how often: it counts calls before any vendor is picked, per tenant or other slice, and it waits. A rate limit at entry is the gate's `limits.rpm` per tenant or other slice: it leaves a full entry out instead of refusing an attempt there.

## Errors

| Answer | When |
| -- | -- |
| 429 `rate_limited` | a bucket is full and the call could not wait within `wait_ms` or its deadline |
| 499 `canceled` | the caller went away while the call waited |
| 400 `invalid` | a write with a bad spec, a missing group, operation or model, or a 101st rate limit; a model whose entry names a missing rate limit or one at `call` |
| 409 | a delete of a rate limit a route entry names |
| 403 `forbidden` | a grant key changed more than `bucket_limits`, or another limit |
