---
test: none
---
# Capacity

A pool spreads one model's calls over several vendors at once, by what each can take. bobr learns each vendor's limit from its answers: it raises the limit while calls succeed and lowers it when the vendor pushes back. It also holds a vendor key that has run out of money, so calls skip it until it is paid. This page builds a pool on a local bobr with fake vendors, loads it, and reads what bobr learned.

Real vendors' limits, and the pools a deployed instance runs, are set by whoever operates that instance. Every vendor, model and number on this page is invented.

## Try it with fake vendors

Build bobr and run it on an empty database of your own, as under [The binary](../README.md#the-binary):

```sh
make build
export PATH="$PWD/bin:$PATH"
export BOBR_DATABASE_URL='postgres://bobr:bobr@127.0.0.1:5432/bobr?sslmode=disable'
export BOBR_MASTER_KEY=$(openssl rand -base64 32)
export BOBR_URL=http://127.0.0.1:8080
BOBR_LISTEN=127.0.0.1:8080 bobr serve &
bobr init --project demo
```

Start three [fake vendors](fake-vendor.md). `fake-a` takes 4 calls at once and `fake-b` 8; past that, each answers 429. Both take 300 ms per answer, and `fake-b` also sends OpenAI's rate-limit headers. `fake-c` is the fallback:

```sh
fakevendor -listen 127.0.0.1:0 -key sk-fake-a -max-inflight 4 -delay 300ms &
fakevendor -listen 127.0.0.1:0 -key sk-fake-b -max-inflight 8 -delay 300ms -ratelimit-requests 600 -ratelimit-tokens 100000 &
fakevendor -listen 127.0.0.1:0 -key sk-fake-c &
FAKE_A=http://127.0.0.1:<port>   # the address fake-a printed
FAKE_B=http://127.0.0.1:<port>
FAKE_C=http://127.0.0.1:<port>
```

Add the vendors, a model with two tiers (`fake-a` and `fake-b`, then `fake-c`), a group and an operation, a key for apps, and a shell function `load` that makes many calls at once and counts the vendors that answered:

```sh
bobr vendor add fake-a --adapter openai --base-url "$FAKE_A/v1"
bobr vendor add fake-b --adapter openai --base-url "$FAKE_B/v1"
bobr vendor add fake-c --adapter openai --base-url "$FAKE_C/v1"
printf sk-fake-a | bobr vendor key set fake-a --value -
printf sk-fake-b | bobr vendor key set fake-b --value -
printf sk-fake-c | bobr vendor key set fake-c --value -
bobr model add chat-1 --tier fake-a=m-1,fake-b=m-1 --tier fake-c=m-1 --price-input 1 --price-output 2
bobr group add drafts --model chat-1
bobr op add drafts.write --group drafts
CALL_KEY=$(bobr key create app --role call --json | jq -r .key)
load() {   # load <calls> <at once>
  seq "$1" | xargs -P "$2" -I{} curl -sS -o /dev/null -D - "$BOBR_URL/v1/chat/completions" \
    -H "Authorization: Bearer $CALL_KEY" -H 'X-Bobr-Operation: drafts.write' -H 'Content-Type: application/json' \
    -d '{"model": "chat-1", "messages": [{"role": "user", "content": "Write a line."}]}' |
    tr -d '\r' | grep -E '^HTTP|^X-Bobr-Vendor' | sort | uniq -c
}
```

## Pools

A route tier becomes a pool when it has a `pool` block: `{"initial": <n>, "min": <n>, "queue_ms": <ms>}`. Its entries, with their weights, are the pool's members, and they serve the model at the same time. Each member's `limits.concurrency` is its ceiling: bobr never lets more calls than that into it at once, and never learns a limit above it (256 when not set).

Tiers alone already give "fill one vendor, then spill to the next": put the vendors in two tiers. A pool gives "spread over these at once, by what each can take". Here `chat-1` spreads over `fake-a` and `fake-b`, gives `fake-b` twice the weight, and falls back to `fake-c`:

```yaml
kind: model
name: chat-1
spec:
  price:
    input: 1
    output: 2
  route:
    - pool:
        initial: 2      # a new member's limit before anything is learned; 0 or unset means 4
        min: 1          # the lowest a learned limit goes; 0 or unset means 1; not above initial
        queue_ms: 2000  # how long a call may wait when every member is full; 0 to 600000, default 0
      vendors:
        - vendor: fake-a
          vendor_model: m-1
          limits:
            concurrency: 16   # the ceiling; fake-a really takes 4, which bobr learns
        - vendor: fake-b
          vendor_model: m-1
          weight: 2
          limits:
            concurrency: 8
    - vendors:
        - vendor: fake-c
          vendor_model: m-1
  types:
    - chat
```

Budgets act on a pool like on any tier: a spent budget on one vendor takes that member out of the call's route, and the others share its calls ([Budgets](budgets.md#what-a-budget-is)).

## How to set one

There is no pool command: the pool is part of the model object. In the web app, Edit route on a model's page turns a tier into a pool and sets its three numbers. Read the route with `bobr get model`, then write it back with a `pool` block on the tier. A merge patch replaces the route whole, so the patch carries every tier. Changing a model's route needs the `change` role, and so does its pool:

```sh
bobr get model chat-1 --json | jq -c .spec.route
bobr set model chat-1 --note "spread chat-1 over fake-a and fake-b" --patch '{"route": [
  {"pool": {"initial": 2, "min": 1, "queue_ms": 2000},
   "vendors": [{"vendor": "fake-a", "vendor_model": "m-1", "limits": {"concurrency": 16}},
               {"vendor": "fake-b", "vendor_model": "m-1", "weight": 2, "limits": {"concurrency": 8}}]},
  {"vendors": [{"vendor": "fake-c", "vendor_model": "m-1"}]}]}'
```

```text
[{"vendors":[{"vendor":"fake-a","vendor_model":"m-1"},{"vendor":"fake-b","vendor_model":"m-1"}]},{"vendors":[{"vendor":"fake-c","vendor_model":"m-1"}]}]
model chat-1 is now version 2 (change 12)
```

## Spread, spill, wait

For each call, bobr looks at the pool's members:

- **Spill.** A member with as many calls in flight as its learned limit is skipped, and so is one cooling down after a vendor 429 with `Retry-After`.
- **Spread.** The rest get traffic by their free share, `(L - in flight) / L`, times their weight, where `L` is the member's learned limit.
- **Backstop.** The learned limits are written into the copy of the route the gate checks, so the gate holds each member to them too: its concurrency, and the learned requests and tokens per minute when the vendor stated them and they are not above a configured limit.
- **Wait.** When every member of a pool in the route's first tier is full, a call waits for a free slot, first come first served, up to `queue_ms`. It never waits past its own deadline, and at most 4 callers per slot of the pool wait; the rest go on at once. While every member is cooling down, every caller waits for the cool-down to end, since the tier as configured would only meet the open circuit. A caller whose `queue_ms` or deadline ends before the cool-down does goes on at once instead of waiting for nothing.
- **Empty tiers.** A tier left with no vendor for one call is passed over: a [hold](#holds), a spent budget that moves its vendor to the end of the route ([Budgets](budgets.md#what-a-budget-is)) or the call's [`max_input_tokens`](concepts/models-vendors-and-routes.md#leave-out-a-vendor-that-cannot-take-the-input) can leave one. The call waits on the first tier that still has a vendor, and a [`reserve_ms`](concepts/models-vendors-and-routes.md#keep-time-for-the-last-tier) keeps time for the last tier that still has one.
- **Go on.** When the members are still full, the tier goes on as configured, so the call is handled as it would be without the pool: the route moves on to the next tier when the tier fails.

A pool never makes a call fail that its route would have served without it. A call that fails on a pool tier before anything was sent to a member it skipped runs again, the last time on the route as configured. A call whose try got a vendor 429 with `Retry-After`, after every member got one, waits for the cool-down at the front of the queue and runs again, when the cool-down ends within its `queue_ms` and its deadline. So a pool absorbs a vendor's 429 instead of passing it on.

A pool frees a member's slot as its call ends, a moment before the gate frees its own, so a waiting call can take the slot and still be turned down for bobr's own limit (`limited`). That call runs again at the front of the queue while its `queue_ms` and its deadline last, instead of going on with the route as configured, which is just as full under load. The member sits out the next copies for the refusal's `Retry-After`, 20 ms at most, and then takes its full limit again.

A vendor whose `Retry-After` runs to minutes needs a `queue_ms` and deadlines that long. `queue_ms` goes up to 600000, the longest deadline a call takes. With a single member, a pool is a queue in front of one vendor: `initial` and `min` both at the member's `limits.concurrency` keep its limit where it is configured, and its callers wait out the vendor's cool-down, one trial first, instead of each getting the open circuit.

Load it with 30 calls at a time, three rounds of 120 calls:

```sh
for round in 1 2 3; do load 120 30; done
```

```text
    120 HTTP/1.1 200 OK
      7 X-Bobr-Vendor: fake-a
     36 X-Bobr-Vendor: fake-b
     77 X-Bobr-Vendor: fake-c
    120 HTTP/1.1 200 OK
     24 X-Bobr-Vendor: fake-a
     95 X-Bobr-Vendor: fake-b
      1 X-Bobr-Vendor: fake-c
    120 HTTP/1.1 200 OK
     32 X-Bobr-Vendor: fake-a
     88 X-Bobr-Vendor: fake-b
```

Every call succeeds. The first round starts cold: each member starts at its `initial` of 2, so most of the burst goes on to `fake-c` while the limits grow. By the third round the pool takes almost all of it, with `fake-b` taking more for its weight and its higher limit.

## Learned limits and where they come from

bobr keeps one learned limit per vendor credential and vendor model. A credential is a 16-character hash of the vendor's base URL and key (a tenant key's id for a tenant's own key); the key itself is never stored. Two projects on one vendor account therefore share one limit.

The limit `L` moves by these rules, at most one decrease a second whatever its cause:

| What happened | Change to `L` |
| -- | -- |
| a success while the member was at least half full | adds `1/L`, so `L` grows by about one per `L` successes; within 10 minutes of the last 429, near the level it came at, only `0.1/L` |
| the vendor answered 429 as a rate limit (not as a billing answer, see [Holds](#holds)) | times 0.7 |
| the vendor answered 503 or 529 (overloaded) | times 0.8 |
| a timeout, or a first token more than 3 times slower than the fastest of the last 5 minutes | times 0.9 |
| the vendor's headers say under 5% of the request quota is left | times 0.9 |
| bobr's own refusals (its limits, open circuit, budgets, privacy), a caller's cancel, a caller's bad request, a timeout the route chose: a cut by its `reserve_ms`, or by a stream's [`first_answer_ms`](concepts/models-vendors-and-routes.md#wait-for-the-answer-not-the-reasoning) | no change |

The first rule is the additive increase and multiplicative decrease (AIMD) of network congestion control. The slow growth near the last 429 is the idea of CUBIC, which probes slowly around the point where it last lost. bobr writes both from their descriptions; no code is ported.

**The vendor's own headers.** OpenAI's `x-ratelimit-*` headers and Anthropic's `anthropic-ratelimit-*` headers state the requests (RPM) and tokens (TPM) a minute the key may use. bobr splits them across the live bobr processes, never uses one above a configured limit, and drops a stated limit 10 minutes after the last header that stated it.

**Where each number comes from**, in `limits_source`:

- `vendor_header`: the vendor's headers stated a limit in the last 10 minutes;
- `learned`: the limit moved from where it started;
- `config`: the limit is where it started, from the pool's `initial`, and no header limit is live.

Each bobr process saves its limits every 30 seconds and when it shuts down. A restarted process starts from what was learned, and a new process starts at its share of what the live processes hold.

## Seeing them

`bobr capacity list` lists the pools' members, or with `--model` or `--vendor` one model's or one vendor's, with their learned limits, the last hour's 429s and share of tries, the billing holds, and the circuits open in the process that answered. After a few rounds of `load`, `fake-a` has found its real limit of about 4, and `fake-b`, held to its ceiling of 8, follows its headers:

```sh
sleep 30   # each process saves its limits every 30 seconds
bobr capacity list
bobr capacity list --vendor fake-a --json
```

```text
MODEL   VENDOR  VENDOR_MODEL  LIMIT             CEILING  IN_FLIGHT  RPM  TPM     SOURCE         429S_1H  SHARE  SAVED
chat-1  fake-a  m-1           3.86405236044169  16       0          0    0       learned        2        0.23   2026-11-26T13:38:28Z
chat-1  fake-b  m-1           8                 8        0          600  100000  vendor_header  0        0.77   2026-11-26T13:38:28Z
```

```json
{
  "members": [
    {
      "model": "chat-1",
      "vendor": "fake-a",
      "vendor_model": "m-1",
      "concurrency": 3.86405236044169,
      "ceiling": 16,
      "in_flight": 0,
      "rpm": 0,
      "tpm": 0,
      "limits_source": "learned",
      "last_rate_limit_at": "2026-11-26T13:37:59.575093Z",
      "share_last_hour": 0.22887323943661972,
      "rate_limits_last_hour": 2,
      "saved_at": "2026-11-26T13:38:28.018187Z"
    }
  ],
  "holds": [],
  "circuits": []
}
```

When bobr has stopped sending to a vendor that kept failing, a line follows for each open circuit: `vendor fake-a stopped for model chat-1 until 2026-11-26T13:39:00Z`, `vendor fake-a stopped for every model until ...` after a billing or key failure, or `vendor fake-a stopped for model chat-1, the next call tries it again` once its wait is over. Each process keeps its own circuits, so the list is the answering process's, and only the operator's key's circuits are listed.

The app shows the same on two pages, and reads it again every 30 seconds. A model's page (`#/models/<name>`) shows its route's part of it in the Load now table under the route, one row for each vendor: Route limits, what the route entry sets; Load now, the calls in flight against how many at once bobr has learned the vendor takes, such as 9 in flight of 24 learned, and, while bobr has stopped sending there, how long until it tries again; Limit a minute, the calls and tokens a minute bobr holds it to, such as 500 calls · 200,000 tokens a minute, with where that number came from (the vendor's headers, or the route) on a line under it; Last rate limit, when the vendor last answered 429 as a rate limit and how many times in the last hour (None recorded when bobr has neither: a restarted process forgets the time); and its hold. A note under the table says what Load now counts, and what Stopped, Trying again, Held and Not measured mean when a row shows them. A vendor's page (`#/vendors/<name>`) shows its part across models in its Limits and load card, the same columns for each route entry that names it, then the vendor's holds, each in one sentence: which key bobr skips, for how long, and why. Neither edits a limit: limits are set on each model's route. An admin releases a hold from the vendor's page, as below. The old address `#/capacity` opens the models list, or the model's or vendor's page when it names one.

When a vendor raises your limits, forget what bobr learned so it learns again from the pool's `initial`. It needs the `admin` role, is audited as kind `capacity`, and applies in every process:

```sh
bobr capacity reset --vendor fake-a --vendor-model m-1 --note "fake-a raised our limits"
```

```json
{
  "change": {
    "id": 13,
    "project": "demo",
    "kind": "capacity",
    "name": "fake-a",
    "version": 1,
    "before": [
      {
        "credential": "58c735c5cc6875b7",
        "vendor_model": "m-1",
        "node": "e8928fce6daa7cd0",
        "concurrency": 3.86405236044169,
        "rpm": 0,
        "tpm": 0,
        "in_flight": 0,
        "limits_source": "learned"
      }
    ],
    "reason": "fake-a raised our limits",
    "actor": "admin",
    "actor_kind": "key",
    "created_at": "2026-11-26T13:38:38.577447Z"
  }
}
```

The change keeps what was forgotten in `before`: one row per process and vendor model, named by its credential hash, never by the key. Leave out `--vendor-model` to forget every vendor model of the vendor.

## Holds

A vendor key that answers "out of money" is held for its project. That answer is error kind `billing`: for example a 402 (OpenRouter and DeepSeek answer it for no credit), an Anthropic 400 that says the credit balance is too low, or an OpenAI-compatible answer that says the account cannot pay. The `openai` adapter reads a 4xx as billing when its `error.code` is `insufficient_quota`, `billing_hard_limit_reached`, `billing_not_active`, `credit_balance_exhausted`, `organization_spend_limit_exceeded`, `project_spend_limit_exceeded`, `api_key_spend_limit_exceeded` or `organization_usage_limit_exceeded`, or when it has no `error.code` and its `error.type` is `insufficient_quota`. A 429 with no `error.code` at all is still billing when its message starts with "You have no credits remaining", in any case. Any code, a rate limit's or a number included, wins over the type and the message. "You exceeded your current quota" alone is not billing: Google's Gemini API says it for its per-minute rate limit, which a gateway in front of Gemini passes on, so such a 429 stays `rate_limit`. A stream's error event has no status: it is billing by the same codes and type, or, when it has no code, by the same message, and `server_error` otherwise (`refused` for a content filter). Each vendor adapter decides which of its answers are billing answers. While a key is held:

- every model's tries to that vendor with that key are skipped for 10 minutes, so the call goes to the next vendor of its route;
- one `vendor_billing` alert goes out per hour ([Budgets](budgets.md#alerts)), to every channel any budget of the project names;
- after the 10 minutes, one try goes through as a probe: a success ends the hold, another billing answer starts it again. A config change in the project also lets one probe through.

A hold is kept by project, vendor and key id: `""` for the operator's key, the tenant key's id for a tenant's own key ([Tenancy](tenancy.md#tenant-keys)). So one tenant's empty account does not hold the vendor for everyone. Every bobr process skips the key within 10 seconds. A call whose every route entry is held fails at once with 502 and code `billing`, and nothing is sent.

Make `fake-c` answer once as an empty account would. A model that tries `fake-c` first, then `fake-a`, shows the hold: the first call gets the billing answer and moves on to `fake-a`, and the second skips `fake-c`:

```sh
bobr model add solo-1 --tier fake-c=s-1 --tier fake-a=s-1 --price-input 1 --price-output 2
bobr op add drafts.solo --group drafts --model solo-1
curl -s -X POST "$FAKE_C/_fake/script" -d '[{"status": 429, "body": "{\"error\": {\"message\": \"You exceeded your current quota.\", \"type\": \"insufficient_quota\", \"code\": \"insufficient_quota\"}}"}]'; echo
for i in 1 2; do
  curl -sS -o /dev/null -D - "$BOBR_URL/v1/chat/completions" -H "Authorization: Bearer $CALL_KEY" \
    -H 'X-Bobr-Operation: drafts.solo' -H 'Content-Type: application/json' \
    -d '{"model": "solo-1", "messages": [{"role": "user", "content": "Write a line."}]}' | tr -d '\r' | grep -E '^HTTP|^X-Bobr-Vendor'
done
bobr capacity list --vendor fake-c
```

```text
{"queued":1}
HTTP/1.1 200 OK
X-Bobr-Vendor: fake-a
HTTP/1.1 200 OK
X-Bobr-Vendor: fake-a
no pool members
vendor fake-c held until 2026-11-26T13:48:38Z: billing
```

Once the account is paid, end the hold early. It needs the `admin` role and is audited as kind `hold`; add `--key-id <id>` for a tenant's key:

```sh
bobr capacity release --vendor fake-c --note "topped up"
```

```text
released the hold on vendor fake-c (change 16)
```

In the app, an admin clicks Release hold next to the hold on the vendor's page (`#/vendors/<name>`), with an optional note, and the hold leaves the page.

## Rate limits

Pools limit concurrent calls per vendor. To cap how often a tenant or another slice of your traffic calls, whatever vendor serves it, use a [rate limit](rate-limits.md).
