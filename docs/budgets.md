---
test: none
---
# Budgets

A budget caps what one slice of your AI traffic spends: dollars, tokens or calls, over a day, a week, a month or a fixed period. It can count one number for everything it matches, or one per tenant, model, vendor, group or operation. When a bucket is spent, bobr moves the call to the next vendor of its route, or runs it on a cheaper model, or lets it go ahead and alerts you. Only a budget marked hard blocks a call. This page builds a small world on a local bobr with fake vendors and runs each feature in it.

Setting budgets on a deployed instance, with real limits, is a step whoever operates that instance takes there. Every vendor, model, tenant and amount on this page is invented, and the prices are high on purpose, so that a few calls move a budget.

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

Start three [fake vendors](fake-vendor.md): two that answer calls, and one that records the alerts a channel posts. Each prints `fake vendor at http://127.0.0.1:<port>`. Keep each address in a variable:

```sh
fakevendor -listen 127.0.0.1:0 -key sk-fake-a &   # fake-a
fakevendor -listen 127.0.0.1:0 -key sk-fake-b &   # fake-b
fakevendor -listen 127.0.0.1:0 &                  # hooks: a webhook receiver
FAKE_A=http://127.0.0.1:<port>                    # the address fake-a printed
FAKE_B=http://127.0.0.1:<port>
HOOKS=http://127.0.0.1:<port>
```

Add the two vendors, three models, a group with two operations, a webhook channel for alerts, a key for apps (role `call`), a key for an agent (role `change`), and a shell function `ask` that makes one chat call for a tenant and prints its status line, the headers this page reads and any error:

```sh
bobr vendor add fake-a --adapter openai --base-url "$FAKE_A/v1"
bobr vendor add fake-b --adapter openai --base-url "$FAKE_B/v1"
printf sk-fake-a | bobr vendor key set fake-a --value -
printf sk-fake-b | bobr vendor key set fake-b --value -
bobr model add chat-1 --tier fake-a=m-1 --tier fake-b=m-1 --price-input 1000 --price-output 2000
bobr model add tiny-1 --tier fake-a=t-1 --price-input 10 --price-output 20
bobr model add promo-1 --tier fake-a=p-1 --price-input 1000 --price-output 2000
bobr group add support --model chat-1
bobr op add support.reply --group support
bobr op add support.promo --group support --model promo-1
bobr channel set ops-hook --type webhook --url "$HOOKS/hook/ops-hook" --note "budget alerts to the ops webhook"
CALL_KEY=$(bobr key create app --role call --json | jq -r .key)
CHANGE_KEY=$(bobr key create agent --role change --json | jq -r .key)
ask() {
  curl -sS -D - "$BOBR_URL/v1/chat/completions" -H "Authorization: Bearer $CALL_KEY" \
    -H "X-Bobr-Operation: ${2:-support.reply}" -H "X-Bobr-Tenant: $1" -H 'Content-Type: application/json' \
    -d '{"model": "chat-1", "messages": [{"role": "user", "content": "Say hello."}]}' |
    tr -d '\r' | grep -E '^HTTP|^X-Bobr-(Model|Vendor|Budget)|^Retry-After|"error"'
}
```

The fake vendor reports 12 input and 5 output tokens on every answer, so a call on `chat-1` costs $0.022 and one on `tiny-1` $0.00022. Run the examples below in order: each builds on the ones before it.

## What a budget is

A budget counts one **metric** over a **window**:

- The metric is dollars (`usd`, the default), `tokens` or `calls`.
- The window is a `day`, a `week` (from Monday), a `month` (the default) or `total`: one period from `starts_at` on, which never resets. `total` requires `starts_at`, and no other window allows it. A window starts at 00:00 in the budget's `timezone`, an IANA name such as `Europe/Berlin` (default `UTC`).

It applies to any mix of vendor, model, group, operation, tenant, payer and caller. `match` selects rows: the values in one field are OR, the fields are AND, and a field left out matches everything. `exclude` takes rows back out, with the same fields.

**Caller.** `caller` is the key or the person that made the call: an API key's name, or a person's email when they call from the app (the ledger's `caller`). bobr does not check that a caller exists. A budget cannot split by caller; give each caller its own budget, as a [quota](#quotas) does. When a key is renamed, every budget that names it is rewritten and keeps counting its earlier calls; see [Renaming a key](concepts/projects-and-keys.md#renaming-a-key).

**Buckets.** `split_by` names zero, one or two of `vendor`, `model`, `group`, `operation` and `tenant`. The budget then keeps one bucket per value, named like `tenant=t1`, or `tenant=t1,vendor=fake-a` with two dimensions. A call with no tenant falls in the bucket `tenant=`. With no `split_by` there is one bucket. `limit` is per bucket. `bucket_limits` gives some values their own limit: it needs exactly one `split_by` dimension and holds at most 1,000 values.

**What happens as a bucket fills.**

- At 80% of its limit, or at each fraction in `alert_at` (at most 5), it alerts.
- When it is spent, a call moves to the next vendor of its route that the budget leaves open. A vendor a soft budget has spent is not dropped: it moves to the end of the route, so a call whose other vendors all fail still goes there, marked `over`.
- With no vendor left, the call runs on the cheaper model the budget or the operation names ([The cheaper model at 100%](#the-cheaper-model-at-100)).
- With no cheaper model, the call goes ahead and an alert is sent. Only a budget marked `hard: true` blocks it instead.

`mode: observe` makes a budget count and alert only: it never changes a call. `fail` says what a budget does when bobr cannot read its state: `open` lets the call through, `closed` treats the bucket as spent. `""` (the default) means open for a soft budget and closed for a hard one.

**The fields.** Every field of a budget's spec, with its default. This is also the form `bobr export` writes and `bobr apply` reads ([The registry in git](recipes/the-registry-in-git.md)):

```yaml
kind: budget
name: support-tenants
spec:
  match: {group: [support]}          # every field optional; values in a field are OR, fields are AND
  exclude: {vendor: [fake-b]}        # rows that match here never count, such as a vendor paid apart
  # match: {caller: [ci-bot]}        # caller: the key or person that made the call
  split_by: [tenant]                 # zero, one or two of: vendor, model, group, operation, tenant
  metric: usd                        # usd (default) | tokens | calls
  limit: 300                         # per bucket, in the metric's unit; above 0
  bucket_limits: {t-big: 2000}       # exceptions by value, only with one split_by dimension, at most 1,000
  window: month                      # day | week (from Monday) | month (default) | total
  timezone: UTC                      # an IANA name, default UTC; windows start at 00:00 there
  # starts_at: 2026-11-01T00:00:00Z  # window total only, and required there
  alert_at: [0.5, 0.8]               # fractions in (0, 1], low to high, at most 5; empty means [0.8]
  notify: [ops-hook]                 # channel names, at most 5; empty: alerts are kept and shown only
  hard: false                        # true: block a call when its bucket is spent; not with mode observe
  mode: enforce                      # enforce (default) | observe: alerts only, never changes a call
  fail: ""                           # "" means open for soft, closed for hard; or open | closed
  switch_to: ""                      # a model; when spent with no vendor left, calls run on it
  exempt:                            # models that do not count until a date; at most 20 entries
    - {models: [promo-1], until: "2030-01-01T00:00:00Z"}
  # former_names: {model: {chat-0: chat-1}}  # renames it counts across; a rename writes it, see Renames
  note: "per-customer cap"           # free text
```

## Write a budget

A budget is a registry object of kind `budget`. You write it with the commands that work on any kind ([CLI](cli.md)). `--spec` writes the whole spec, and `--expected-version 0` refuses when the budget already exists:

```sh
bobr set budget support-tenants --expected-version 0 --note "cap each support customer" \
  --spec '{"match": {"group": ["support"]}, "exclude": {"vendor": ["fake-b"]}, "split_by": ["tenant"], "limit": 300, "bucket_limits": {"t-big": 2000}, "alert_at": [0.5, 0.8], "notify": ["ops-hook"], "exempt": [{"models": ["promo-1"], "until": "2030-01-01T00:00:00Z"}], "note": "per-customer cap"}'
```

```text
budget support-tenants is now version 1 (change 15)
```

`--patch` merges a JSON merge patch into it. A key of `bucket_limits` is the value of the one `split_by` dimension, `t1`, not the bucket name `tenant=t1`, and `null` clears one. bobr cannot catch that mistake for you: it takes `tenant=t1` as the limit of a tenant of that name.

```sh
bobr set budget support-tenants --patch '{"limit": 400}' --note "a bigger plan for everyone"
bobr set budget support-tenants --patch '{"bucket_limits": {"t1": 2000, "t-big": null}}' --note "t1 moved to the big plan"
bobr get budget support-tenants
bobr list budget
bobr revert budget support-tenants --note "t1 stays on the plan for now"
```

`bobr get budget` prints the spec as written, without its defaults. `bobr delete budget <name>` deletes one, and `bobr revert` brings it back. A project holds at most 1,000 budgets.

**Who may write.** Every write needs the `admin` role. A `change` key, which agents hold, can read, explain, preview, check and list alerts, and is refused on every write with 403 `forbidden` (exit 5):

```sh
BOBR_KEY=$CHANGE_KEY bobr set budget support-tenants --patch '{"limit": 1000}' --note "more room" --on-behalf-of OPS-4
```

```text
error: forbidden: this change to budget support-tenants needs the admin role
```

Every write is audited. `bobr audit list --kind budget` lists the changes, with who made them and why.

**A key that sets one budget's bucket limits.** This is the one exception to "every write needs admin". An admin gives a `call` or `change` key the grant `budget-limits:<budget>`. That key may then set or clear that one budget's `bucket_limits`, and nothing else. With `split_by: [tenant]`, a key in `bucket_limits` is the tenant id as the app sends it in `X-Bobr-Tenant`. Any other field, any other budget, a write of the whole spec, a delete and a revert are refused with 403 `forbidden` (exit 5), and a key bound to a tenant cannot use the grant. The change row names the key: `actor` is its name and `actor_kind` is `key`. Reading the bucket back takes a key with the role `read` or more: `GET /admin/v1/budgets/ai-allowance?bucket=tenant%3Dacme`, which `bobr budget show ai-allowance --bucket tenant=acme` sends. A typical use is an app that sells AI credits per customer and sets each customer's limit when the customer's plan changes:

```sh
bobr set budget ai-allowance --spec '{"split_by": ["tenant"], "limit": 50, "note": "AI credits per customer"}' --note "AI credits per customer"
LIMITS_KEY=$(bobr key create acme-limits --role call --grant budget-limits:ai-allowance --json | jq -r .key)
BOBR_KEY=$LIMITS_KEY bobr set budget ai-allowance --patch '{"bucket_limits": {"acme": 80}}' --note "plan change"
BOBR_KEY=$LIMITS_KEY bobr set budget ai-allowance --patch '{"limit": 80}' --note "plan change"
bobr budget show ai-allowance --bucket tenant=acme
```

```text
budget ai-allowance is now version 1 (change 19)
budget ai-allowance is now version 2 (change 21)
error: forbidden: this change to budget ai-allowance needs the admin role
budget ai-allowance: counting
bucket tenant=acme: spent 0 of 80 usd (0%)
window month from 2026-11-01T00:00:00Z, resets 2026-12-01T00:00:00Z

BUCKET       SPENT  LIMIT  USED  STATE
tenant=acme  0      80     0%    ok
untrusted spend: 0 usd from rows apps posted, which never count
```

The new budget reads `counting` for its first seconds, until it has counted the window so far.

Rate limits have the same grant for their per-tenant rates, `rate-limits:<name>`: see [Setting limits from your app](rate-limits.md#setting-limits-from-your-app).

**When a change applies.** A change to `limit`, `bucket_limits`, `alert_at`, `notify`, `hard`, `mode`, `fail`, `switch_to` or `note` applies at once and keeps the count, with no recount. A change to `match`, `exclude`, `split_by`, `metric`, `window`, `timezone`, `starts_at`, `exempt` or `former_names` starts a recount: the budget reads `counting` for a few seconds, then holds the whole window so far. So a budget created mid-month counts the month so far.

## What counts

A ledger row counts toward a budget when:

- it is trusted: written by the gateway, or imported by an admin with `bobr ledger import`;
- it matches `match` and not `exclude`;
- it started in the budget's current window.

Rows other apps post to `/v1/ledger/calls` ([Report calls from other apps](recipes/report-calls-from-other-apps.md)) are untrusted and never count. `bobr budget show` reports their spend apart, so you see what bypassed bobr. Make three calls, and post one row as an app that called the vendor itself would:

```sh
ask t1; ask t2; ask t1
curl -sS "$BOBR_URL/v1/ledger/calls" -H "Authorization: Bearer $CALL_KEY" -H 'Content-Type: application/json' \
  -d '{"calls": [{"external_id": "other-app-1", "started_at": "'"$(date -u +%FT%TZ)"'", "operation": "support.reply", "model": "chat-1", "vendor": "fake-a", "status": "ok", "usage": {"input_tokens": 1200, "output_tokens": 300}, "tenant": "t1"}]}'
sleep 3
bobr budget show support-tenants
```

```text
...
{"inserted":1,"skipped":0}
budget support-tenants: ok
spent 0.066, limit 400 usd per bucket (fullest bucket at 0%)
window month from 2026-11-01T00:00:00Z, resets 2026-12-01T00:00:00Z

BUCKET     SPENT  LIMIT  USED  STATE
tenant=t1  0.044  400    0%    ok
tenant=t2  0.022  400    0%    ok

forecast: bucket tenant=t1 runs out 2126-11-02T13:36:52Z, at 0.006286 usd a day
untrusted spend: 1.8 usd from rows apps posted, which never count
```

The posted row is priced from bobr's own price table ($1.80 for 1,200 input and 300 output tokens on `chat-1`), and none of it reaches the buckets.

**Who paid.** A call paid with a tenant's own vendor key ([Tenancy](tenancy.md#tenant-keys)) has the payer `tenant`. It counts only toward a budget whose `match.payer` names `tenant`. A budget with no `payer` counts only the rows the operator paid for (`operator`). To watch what tenants spend on their own keys:

```sh
bobr set budget tenant-paid --spec '{"match": {"payer": ["tenant"]}, "split_by": ["tenant"], "limit": 100, "mode": "observe"}' --note "watch what tenants spend on their own keys"
```

**The metric.** What one row adds:

| Metric | Adds |
| -- | -- |
| `usd` | the row's cost |
| `tokens` | its input, cache read, cache write, long cache write, reasoning and output tokens |
| `calls` | 1 for each attempt sent to a vendor; a response-cache hit adds nothing |

**Names that must exist.** Every vendor, model, group and operation a budget names must exist, except the group `unsorted`. So must the model in a budget's `switch_to` and in an operation's `budget_model`. A write that names a missing one is refused, naming it, and deleting an object a budget names is refused, naming the budget. Tenant, payer and caller values are not checked against anything that exists (a tenant or caller value is at most 128 printable characters with no comma, and a payer is `operator` or `tenant`), and neither are the channel names in `notify`.

```sh
bobr delete model promo-1 --note "the promotion is over"
```

```text
error: conflict: model promo-1 is still used by budget support-tenants, operation support.promo
```

**Models exempt until a date.** `exempt` lists models that do not count until a date, such as a model a vendor gives free during a trial: `[{"models": ["promo-1"], "until": "<RFC 3339 time>"}]`, at most 20 entries of at most 50 models each. A row is left out of the budget when its model is listed and it started before `until`. The budget lets a call on such a model through, adds nothing to its spend and takes none of its actions: no reroute, switch, block or alert. Other budgets count the call as usual. The row keeps its real cost. When no other budget acted on the call, the row has `budget_action` `exempt` and `budget_name` the budget, so `budget_action = 'exempt'` finds those calls. The model checked is the one the call ran on, after a switch to a cheaper model.

```sh
ask t8 support.promo
```

```text
HTTP/1.1 200 OK
X-Bobr-Budget: name="support-tenants", bucket="tenant=t8", used=0.0, remaining=400.0, resets=1796083200, action=exempt
X-Bobr-Model: promo-1
X-Bobr-Vendor: fake-a
```

Each model of an entry must exist, and `until` must be in the future when the entry is written. After `until` the model counts again, and `bobr get budget` marks the entry `(expired)`. Adding an entry also takes back the window's earlier rows on those models: the budget recounts. Set the list with `--patch '{"exempt": [...]}'`, which replaces it whole, and clear it with `--patch '{"exempt": null}'`.

Removing an entry, or clearing the list, recounts as well: the window's rows on those models from before `until` count again, which can spend a hard budget at once. An expired entry still keeps those rows out, so when a trial ends, leave its entry in place until the window has reset.

## Renames

When an operation, a model, a vendor, a group or an API key is renamed ([Renames](concepts/renames.md)), each budget that counts it gets a `former_names` entry (a key under `caller`), so the calls made before the rename keep counting: `{"match": {"model": ["small-2"]}, "former_names": {"model": {"small-1": "small-2"}}}` counts the calls of `small-1` and `small-2`, and a budget split by model has one bucket, `model=small-2`. Adding the entry recounts the window once. Spend and the calls list follow renames the same way.

The ledger keeps the name each call was made with, and bobr never rewrites it: a row's vendor, model, group, operation and caller are read as their current names before `match`, `exclude`, `exempt` and `split_by` see them. `former_names` maps a field (`vendor`, `model`, `group`, `operation` or `caller`) to former name -> current name, at most 1,000 names in all. A former name need not exist any more. A name is either former or current within a field, never both: a second rename of `small-2` to `small-3` makes both `small-1` and `small-2` lead to `small-3`. A budget with no `former_names` counts as it always did.

`GET /admin/v1/spend` sums a former name's rows into its current name's row when it groups by operation, model, vendor, group or caller, and its `group`, `operation` and `caller` filters match the former name's rows too. The calls list's `operation`, `group`, `model` and `vendor` filters do the same, and each row still shows the name it was written with. A former name that a live object of the same kind holds again belongs to that object, as a call to it does, so its rows stay its own. The charts of Monitoring > Dashboards keep the names as written until their window passes.

## Pair a split budget with an unsplit one

A split budget caps each value, not the total. 300 per tenant with 50 tenants is up to 15,000. To cap the total too, add a budget with no split over the same calls:

```sh
bobr set budget support-all --spec '{"match": {"group": ["support"]}, "limit": 2000, "notify": ["ops-hook"], "note": "the whole group"}' --note "cap the support group as a whole"
bobr budget list
```

```text
NAME             STATE     SPENT  LIMIT  METRIC  WINDOW  MODE     BUCKETS
ai-allowance     ok        0.088  50     usd     month   enforce  3
support-all      counting  0      2000   usd     month   enforce  1
support-tenants  ok        0.066  400    usd     month   enforce  2
tenant-paid      counting  0      100    usd     month   observe  0
```

A bucket value is at most 128 printable characters, with no comma, though `X-Bobr-Tenant` takes up to 256 bytes. A call with a longer or odd value falls in no bucket of that budget: a soft budget counts nothing for it and sends one `unbucketed` alert, and a hard budget refuses the call, with the same alert, and `bobr budget check` answers `would admit: no` for it. A budget keeps at most 100,000 buckets per window. Past that, a new value counts in no bucket, and the same rule applies: a soft budget alerts once, and a hard budget refuses the call. So neither a long tenant id nor spraying new ones can dodge a per-tenant cap.

## Hard budgets

A hard budget refuses a call when its bucket is spent on every vendor the call could use. Here each trial tenant gets two calls a day:

```sh
bobr set budget trial-calls --spec '{"match": {"tenant": ["trial-1", "trial-2"]}, "split_by": ["tenant"], "metric": "calls", "limit": 2, "window": "day", "hard": true, "notify": ["ops-hook"]}' --note "two calls a day per trial tenant"
sleep 3   # a new budget reads counting for a moment
ask trial-1; ask trial-1; ask trial-1
```

```text
budget trial-calls is now version 1 (change 24)
HTTP/1.1 200 OK
X-Bobr-Model: chat-1
X-Bobr-Vendor: fake-a
HTTP/1.1 200 OK
X-Bobr-Model: chat-1
X-Bobr-Vendor: fake-a
HTTP/1.1 429 Too Many Requests
Retry-After: 37385
X-Bobr-Budget: name="trial-calls", bucket="tenant=trial-1", used=1.0, remaining=0.0, resets=1795737600, action=blocked
X-Bobr-Model: chat-1
X-Bobr-Vendor: fake-a
{"error":{"message":"vendor fake-a: budget: budget trial-calls is spent for bucket tenant=trial-1","type":"insufficient_quota","param":null,"code":"budget_exceeded"}}
```

A blocked call answers HTTP 429 with `error.code` `budget_exceeded`. The OpenAI format also sets `error.type` `insufficient_quota`. The Anthropic format, which has no code, sets `error.type` `rate_limit_error`. `Retry-After` is the seconds until the window resets (none for `total`). The call writes one ledger row with error kind `budget` and `budget_action` `blocked`, and sends nothing to a vendor.

**The `X-Bobr-Budget` header.** A call that a budget acted on carries the header, for the budget closest to its limit:

```text
X-Bobr-Budget: name="trial-calls", bucket="tenant=trial-1", used=1.0, remaining=0.0, resets=1795737600, action=blocked
```

| Field | Meaning |
| -- | -- |
| `name` | the budget |
| `bucket` | its bucket; left out for a budget with no split |
| `used` | the share of the limit used: `0.83` is 83% |
| `remaining` | what is left in the bucket, in its metric |
| `resets` | when the window resets, in Unix seconds; left out for `total` |
| `action` | `rerouted` (moved to another vendor), `switched` (run on a cheaper model), `over` (went ahead past a soft limit), `blocked` or `exempt` |

**Holds and leases.** Before it sends a try, a hard budget holds what the try is expected to cost: the 95th percentile of what the last similar tries cost or, while fewer than 5 are known, the price table's worst case (the request's input tokens at the input price, plus its max tokens at the output price, 4,096 when nothing sets a maximum). A try whose hold does not fit in what is left is refused. So a hard bucket can refuse a little before it reaches its limit, and a hard dollar budget whose limit is below one call's worst case refuses its first calls. Set quota says so when you pick Block calls with such a limit, and names the models it hits. With `metric: calls` each try holds exactly 1. These holds reserve part of a budget; they are not the [billing holds](capacity.md#holds) that take a vendor key out of use when its account runs out of money.

The holds come from leases, so a call rarely waits on the database. Each bobr process holds a lease on each hard bucket it uses: a slice of what is left, which it renews every 10 seconds. Two processes can therefore miss the limit a little either way, and `bobr budget show` prints both bounds for a hard budget:

```sh
bobr budget show trial-calls --json | jq .bounds
```

```text
{
  "in_flight": 0,
  "overshoot_estimate": 0,
  "early_refusal_max": 2
}
```

- `overshoot_estimate`: how far over the limit the bucket may go. It is the tries in flight across the processes times the spread of what tries cost (the 99th less the 95th percentile of the last 200).
- `early_refusal_max`: the largest sum of unused live leases on one bucket, this process's own included, as each lease last renewed. A process can refuse a call early by up to that much.

**When the state cannot be read.** A hard budget fails closed by default: while bobr cannot read its state, it refuses the calls it covers. Set `fail: open` on a hard budget whose outage would cost more than an overspend. A call that needs a new lease, as the first call on a bucket does, waits up to 5 seconds for the database before it counts the state as unavailable, so a busy database or a recount of the project's budgets delays the call instead of refusing it. A database that reports an error refuses it at once.

**No direct fallback.** An operation that an enforced hard budget can match loses the SDKs' "call the vendor directly" fallback (`no_direct_fallback`, see [When the gateway is down](concepts/when-the-gateway-is-down.md)), because a direct call would bypass the cap. So that operation fails while bobr is down:

```sh
bobr resolve --op support.reply --json | jq .no_direct_fallback
```

```text
true
```

**Check before you queue work.** `bobr budget check --op <op> --tenant <tenant>` (the tenant is optional) tells an app how much is left and whether a call would be admitted now. Apps call it with their `call` key at `GET /admin/v1/budget-check?operation=<op>&tenant=<tenant>`. The key that asks is the caller, so a budget on a caller answers for that key's own calls; `GET /admin/v1/resolve` reads the caller the same way. It reads the counted spend, holds nothing and writes nothing:

```sh
BOBR_KEY=$CALL_KEY bobr budget check --op support.reply --tenant trial-1
```

```text
would admit: no
BUDGET           BUCKET          SPENT  LIMIT  REMAINING  HARD  MODE     ADMIT
ai-allowance     tenant=trial-1  0.044  50     49.956     no    enforce  yes
support-all      (all)           0.132  2000   1999.868   no    enforce  yes
support-tenants  tenant=trial-1  0.044  400    399.956    no    enforce  yes
trial-calls      tenant=trial-1  2      2      0          yes   enforce  no
```

## The cheaper model at 100%

A budget's `switch_to`, or else the operation's `budget_model`, names a model that calls run on once the budget is spent and no vendor of the route is left. Setting an operation's `budget_model` needs the `admin` role:

```sh
bobr set operation support.promo --patch '{"budget_model": "tiny-1"}' --note "the cheaper model when a budget is spent"
```

- The model needs no evals unless a suite sets a quality floor on the operation: then the model must clear it first (see [Quality floor](evals.md#quality-floor)). bobr asks about each operation and switch model once a minute, and about a new one within 2 seconds, so a new budget or switch model switches within seconds.
- Every spent budget that covers every entry of the call's route must name the same model, or nothing switches.
- A switched call answers 200, with `X-Bobr-Model` naming the cheaper model and `action=switched` in `X-Bobr-Budget`. One `switched` alert goes out per bucket and window.
- The budgets that switched the call keep counting it, but never block it. Every other budget acts on the cheaper model's calls as usual.
- A switch never turns a call into a block: when another budget blocks the cheaper model's route, the call keeps its model and is treated as before.
- `switch_to` is refused with `mode: observe`, and on a budget on a vendor or a payer (in `match`, `exclude` or `split_by`).
- A call that sends its own settings, such as an eval run's candidate, never switches.

To cap the cheaper model too, add a hard budget on that model, split by tenant for a per-customer cap. Here each customer gets two calls of the support group on `chat-1`, then up to $1 on `tiny-1`:

```sh
bobr set budget support-credits --spec '{"match": {"group": ["support"]}, "split_by": ["tenant"], "metric": "calls", "limit": 2, "hard": true, "switch_to": "tiny-1", "notify": ["ops-hook"]}' --note "support credits per customer"
bobr set budget tiny-credits --spec '{"match": {"model": ["tiny-1"]}, "split_by": ["tenant"], "limit": 1, "hard": true}' --note "cap the cheaper model per customer"
sleep 3
ask acme; ask acme
sleep 3   # the switch reads the counted spend, which trails the calls by a moment
ask acme
```

```text
budget support-credits is now version 1 (change 26)
budget tiny-credits is now version 1 (change 27)
HTTP/1.1 200 OK
X-Bobr-Model: chat-1
X-Bobr-Vendor: fake-a
HTTP/1.1 200 OK
X-Bobr-Model: chat-1
X-Bobr-Vendor: fake-a
HTTP/1.1 200 OK
X-Bobr-Budget: name="support-credits", bucket="tenant=acme", used=1.0, remaining=0.0, resets=1796083200, action=switched
X-Bobr-Model: tiny-1
X-Bobr-Vendor: fake-a
```

The switch reads the counted spend: it starts once a bucket's counted spend reaches its limit. The counted spend trails the calls by a second or two, and a hard budget refuses a try whose hold does not fit in what is left ([Hard budgets](#hard-budgets)). So a call in that gap can be blocked rather than switched, and a hard `usd` bucket usually blocks its last calls before its counted spend reaches the limit, so it never switches. Give a hard budget that switches `metric: calls`, as here, or make it soft.

## Quotas

A quota is a budget limited to one caller (the key or the person that made a call) or one tenant. `bobr quota set` writes one budget for each caller and tenant you name, all in one change set, so each has its own limit and its own bar on the budgets page. Either every budget is written or none is, and each budget's change in history carries the change set's id (`change_set`). Here two keys, `ci-bot` and `nightly-job`, get $50 a month each:

```sh
bobr quota set --caller ci-bot --caller nightly-job --limit-usd 50 --window month --at-limit block --note "a monthly cap per key"
bobr quota list
```

```text
quota.caller.ci-bot: caller ci-bot, 50 usd a month, block at the limit; spent 12.5 so far (25%)
quota.caller.nightly-job: caller nightly-job, 50 usd a month, block at the limit; spent 0 so far (0%)
change set 7: Set quota for 2 callers
BUDGET                    FOR                 LIMIT_USD  WINDOW  AT_LIMIT  SPENT_USD  USED
quota.caller.ci-bot       caller ci-bot       50         month   block     12.5       25%
quota.caller.nightly-job  caller nightly-job  50         month   block     0          0%
```

`--tenant` names a tenant the same way, and one write may name both, up to 1,000 callers and tenants in all. `--window` is `day` or `month` (the default). `--alert-at` is the share of the quota that alerts, above 0 and below 1 (default 0.8). `--at-limit` says what the quota does once spent, and sets these budget fields:

| `--at-limit` | Budget fields | At the limit |
| -- | -- | -- |
| `block` | `hard: true` | the call is refused with 429 `budget_exceeded` ([Hard budgets](#hard-budgets)) |
| `switch` | `switch_to`, the model `--switch-to` names | the call runs on that cheaper model ([The cheaper model at 100%](#the-cheaper-model-at-100)) |
| `alert` | `mode: observe` | the call goes ahead, and the quota alerts |

Each quota's budget matches its one caller or tenant and nothing else, with no `exclude` or `split_by`, in dollars. Its name is `quota.caller.<slug>` or `quota.tenant.<slug>`: the slug is the name in lowercase, with each run of other characters than `a-z` and `0-9` turned into one `-`, at most 48 characters. When the slug differs from the name, a dot and the first 8 hex characters of the name's SHA-256 follow, so `ops@acme.example` gets `quota.caller.ops-acme-example.<8 hex>` and two names never share a budget.

- `--dry-run` shows what each caller or tenant has spent so far this window, and that share of the new quota, and writes nothing. The spend is the trusted calls the operator paid for, as the budget counts them, with the calls a renamed key made under its old name when its quota moved with it.
- A quota names a key by its current name: a key's former name is refused, naming the key it is now.
- bobr's own work calls under two callers of its own, `evals` (online evals, drift checks, calibrations) and `catalog` (catalog probes). A quota on either caps that work, and no key may take either name.
- Setting a quota again rewrites its limit, window, alert and action, and keeps the budget's `notify`, `note`, `timezone`, `fail` and `exempt`.
- A quota is a budget: `bobr budget show`, alerts, explain and the budget pages all work on it. A budget whose name starts with `quota.` keeps a quota's shape: a write that gives it a `split_by`, a second caller, a week window, a second alert point, or Block with a cheaper model is refused, and so is any other budget that takes such a name. A budget written under such a name before this rule, already out of that shape, may still be written as it is. Such a budget in a file applied to another project is refused there: rename it in the file first, or give it a quota's shape.
- To remove a quota, choose Remove quota on Agents (any of its tabs, or a key's page), Spend > Tenants or a tenant's page, or delete its budget: `bobr delete budget quota.caller.ci-bot`. There is no quota delete route.
- Renaming a key moves its quota: `bobr key rename` deletes `quota.caller.ci-bot` and writes the same quota as `quota.caller.ci-runner`, which keeps counting the calls made as `ci-bot`.
- Writing a quota needs the `admin` role, as every budget write does. The routes are `GET /admin/v1/quotas` and `PUT /admin/v1/quotas`, and the MCP tools `quota_list` and `quota_set`.

## Alerts

Each alert fires once per crossing: per bucket, window and fraction. It is claimed in the database before it is sent, so two bobr processes never send it twice.

| Kind | Fires when | Severity |
| -- | -- | -- |
| `threshold` | a bucket's counted spend reaches one of the `alert_at` fractions of its limit | `warning` |
| `exhausted` | a bucket's counted spend reaches its limit | `warning` |
| `over` | a call goes ahead past a soft budget's limit, with no vendor left | `warning` |
| `blocked` | a hard budget refuses a call | `critical` |
| `switched` | a spent bucket's first call runs on the cheaper model | `warning` |
| `forecast` | the [forecast](#forecast) says a bucket runs out before its window ends | `info` |
| `unbucketed` | a call fell in no bucket: its value was too long or odd, or the budget has 100,000 buckets | `warning` |
| `vendor_billing` | a vendor key answered that its account is out of money ([Capacity](capacity.md#holds)) | `critical` |

**Delivery.** An alert goes to the project's notification channels that its budget names in `notify`, each once. With none named, it is kept and shown in the app and by `bobr budget alerts`. A `vendor_billing` alert belongs to no budget: it goes to every channel that any budget of the project names, each once. A send that fails is recorded on the alert (`delivery_error`) and not retried by budgets: the channel retries on its own.

Channels are a project setting, which an admin sets with [`bobr channel set`](reference/cli.md#bobr-channel-set) (`--type webhook` or `slack`), lists with `bobr channel list` and tries with `bobr channel test` ([Channels](observability.md#channels)). A webhook channel can sign each post with `--secret <name>`, which names a secret stored first with `bobr secret set <name> --value -`, not the secret's value. While that secret cannot be read, each send fails with a `delivery_error` that says so. A name in `notify` that no channel has fails each send with a `delivery_error` naming the missing channel.

```sh
sleep 5   # the alerts job runs every 5 seconds
bobr budget alerts
```

```text
ID  FIRED                 BUDGET           BUCKET          KIND       FRACTION  DELIVERED
10  2026-11-26T13:37:02Z  support-credits  tenant=acme     switched             2026-11-26T13:37:02Z
...
5   2026-11-26T13:37:02Z  support-credits  tenant=acme     exhausted            2026-11-26T13:37:02Z
4   2026-11-26T13:37:02Z  support-credits  tenant=acme     threshold  0.8       2026-11-26T13:37:02Z
3   2026-11-26T13:36:55Z  trial-calls      tenant=trial-1  blocked              2026-11-26T13:36:57Z
2   2026-11-26T13:36:57Z  trial-calls      tenant=trial-1  exhausted            2026-11-26T13:36:57Z
1   2026-11-26T13:36:57Z  trial-calls      tenant=trial-1  threshold  0.8       2026-11-26T13:36:57Z
```

`bobr budget alerts --budget <budget> --kind <kind>` narrows the list. **The payload.** A channel gets a notification with `kind` `budget`, a one-line `title`, a plain `text`, `severity`, `at`, `link` (`#/budget/<name>`, or `#/vendors/<vendor>` for `vendor_billing`) and `data`, the alert as JSON. This is the `blocked` alert the hooks fake vendor got:

```sh
curl -s "$HOOKS/_fake/requests?path=/hook/ops-hook" | jq '.requests[].body | select(.data.kind == "blocked")'
```

```json
{
  "kind": "budget",
  "title": "Budget trial-calls: tenant=trial-1 blocked a call",
  "text": "Budget trial-calls has spent 2 calls of 2 calls for tenant=trial-1, in the day starting 2026-11-26 00:00 UTC. This hard budget refuses calls until the window resets.",
  "severity": "critical",
  "at": "2026-11-26T13:36:55.967788175Z",
  "link": "#/budget/trial-calls",
  "data": {
    "id": 3,
    "project": "demo",
    "budget": "trial-calls",
    "def_hash": "880368cbd40128d37c99eb03fd97167c1ebbce5c9ed63669f52756753110c44d",
    "bucket": "tenant=trial-1",
    "window_start": "2026-11-26T00:00:00Z",
    "kind": "blocked",
    "fraction": 0,
    "spent": 2,
    "limit": 2,
    "metric": "calls",
    "mode": "enforce",
    "fired_at": "2026-11-26T13:36:55.967788175Z"
  }
}
```

No notification carries request text, keys or headers: only names, buckets, numbers and dates.

## Forecast

`bobr budget show` gives each bucket a run-out date (`forecast.runs_out_at` in `--json`). It takes the bucket's spend over the last 7 days, or since the window began when that is shorter, but at least the last 24 hours, as a rate per day, and draws a straight line. The budget sends one `forecast` alert per bucket and window when the run-out comes before the window ends (for `total`: within 7 days).

```sh
bobr budget show support-tenants --json | jq '.forecast'
```

```json
{
  "bucket": "tenant=acme",
  "spent": 0.04422,
  "remaining": 399.95578,
  "rate_per_day": 0.006317142857142856,
  "since": "2026-11-19T13:37:07.340219049Z",
  "runs_out_at": "2126-11-02T13:37:07.340219049Z",
  "runs_out_in_window": false
}
```

## Explain, drift and recount

`bobr budget explain <name>` prints one sentence on what the budget counts, the SQL over the `calls` table that computes it, the budget's counter, the ledger's sum and their difference, the drift:

```sh
bobr budget explain support-tenants | head -3
```

```text
dollars of calls through bobr in group support except vendor fake-b, split by tenant, month of November 2026, UTC
counter 0.15422  ledger 0.15422  drift 0
```

Anyone with read access to the database can run the SQL:

```sh
psql "$BOBR_DATABASE_URL" -c "$(bobr budget explain support-tenants --json | jq -r .sql)"
```

```text
  spent
---------
 0.15422
(1 row)
```

A daily check compares each budget's counter with the ledger for the current window and the last closed one, and recounts on any drift. `bobr budget recount <name> --note <why>` (admin) recounts the current window now:

```sh
bobr budget recount support-tenants --note "check after a ledger import"
```

```text
recounted budget support-tenants, definition aa98d5099d0b994e79bdb0a2af12329fdba612506f1c718623854130138c0c8e
```

## Preview

`bobr budget preview --spec '<json>'` replays a budget that is not saved over the ledger's current and previous windows. For each bucket it gives the spend, when each `alert_at` and the limit would have been reached, and how many calls came after the limit: a hard budget would have blocked them, and a soft one rerouted them, marked them over, or switched them when it has a cheaper model. It reads at most 93 days back, and each step runs at most 10 seconds:

```sh
bobr budget preview --spec '{"match": {"group": ["support"]}, "split_by": ["tenant"], "limit": 0.03, "alert_at": [0.5]}'
```

```text
current window from 2026-11-01T00:00:00Z to 2026-12-01T00:00:00Z
  tenant=acme  spent 0.04422 of 0.03  0.5 at 2026-11-26T13:36:59Z  exhausted at 2026-11-26T13:36:59Z  calls after the limit 1
  tenant=t1  spent 0.044 of 0.03  0.5 at 2026-11-26T13:36:49Z  exhausted at 2026-11-26T13:36:49Z  calls after the limit 0
  tenant=t2  spent 0.022 of 0.03  0.5 at 2026-11-26T13:36:49Z  calls after the limit 0
  tenant=t8  spent 0.022 of 0.03  0.5 at 2026-11-26T13:36:52Z  calls after the limit 0
  tenant=trial-1  spent 0.044 of 0.03  0.5 at 2026-11-26T13:36:55Z  exhausted at 2026-11-26T13:36:55Z  calls after the limit 0
previous window from 2026-10-01T00:00:00Z to 2026-11-01T00:00:00Z
  no spend
A hard budget would have blocked the calls after the limit; a soft one rerouted them or marked them over.
```

`acme`'s third call, the one on `tiny-1`, came after the limit. `--json` adds each bucket's burn: the spend at the end of each day.

## Spend by tenant and variant

`bobr spend` sums the ledger by any of its dimensions. For budgets, the useful ones are `--by tenant`, `--by variant`, `--by payer` and `--by caller`, and `--tenant <tenant>` keeps one tenant's calls:

```sh
bobr spend --by tenant
bobr spend --by variant
bobr spend --by payer
bobr spend --by caller
bobr spend --by operation --tenant t1
```

```text
KEY      CALLS  COST_USD  WASTED_USD  UNPRICED  IN    CACHE_READ  CACHE_WRITE  CACHE_WRITE_LONG  REASONING  OUT  ERRORS
acme     3      0.044220  0.000000    0         36    0           0            0                 0          15   0
t1       3      1.844000  0.000000    0         1224  0           0            0                 0          310  0
t2       1      0.022000  0.000000    0         12    0           0            0                 0          5    0
t8       1      0.022000  0.000000    0         12    0           0            0                 0          5    0
trial-1  3      0.044000  0.000000    0         24    0           0            0                 0          10   1
TOTAL    11     1.976220  0.000000    0         1308  0           0            0                 0          345  1
...
```

`bobr spend` sums every row, trusted or not: `t1` holds the row the other app posted. `--trusted true` keeps only the rows bobr wrote or an admin imported.

`--by caller` sums by the key or person that made each call; `--caller <name>` keeps one caller's calls.

## Vendor bills

Import what each vendor billed per day from a CSV file, with the header `vendor,day,amount_usd` and one row per vendor and UTC day. It needs the `admin` role, replaces the bill of the same vendor and day, and is audited as kind `bills`:

```sh
cat > bills.csv <<EOF
vendor,day,amount_usd
fake-a,$(date -u +%F),0.40
fake-b,$(date -u +%F),0.05
EOF
bobr bills import bills.csv --note "this month's invoices"
bobr bills reconcile
```

```text
imported 2 bills (change 28)
VENDOR  DAY         LEDGER (TRUSTED)  LEDGER    BILLED    DIFF       DIFF %   FLAG
fake-a  2026-11-26  0.176220          1.976220  0.400000  -1.576220  -79.76%  !
fake-b  2026-11-26  0.000000          0.000000  0.050000  0.050000   100.00%  !
2 of 2 days differ by more than 5%
```

Here the row the other app posted is in `LEDGER` but not in `LEDGER (TRUSTED)`. `bobr bills reconcile` compares, per vendor and UTC day, the ledger's trusted cost, all of its cost and the billed amount, and flags a day whose difference is over the tolerance. The difference is the bill less the cost of every ledger row the operator paid for, trusted or not: the vendor bills every call made with its key, including the direct calls an SDK made while bobr was down, whose rows arrive untrusted. A call made with a tenant's own vendor key (payer `tenant`) is on the tenant's bill from that vendor, not yours, so neither ledger column counts it. The share is the difference over the larger of the two. A day with ledger rows and no bill is not flagged. By default it covers the 31 days up to today; `--since` and `--until` (UTC days, `YYYY-MM-DD`) change that, `--vendor` keeps one vendor, and `--tolerance` sets the share a difference may reach before it is flagged (default `0.05`).

## In the app

Budgets (`#/budgets`) lists every budget with its state, spend and buckets. Each row names what the budget counts and its window ("Each month"). Its state reads Blocking, in red, for a spent hard budget with no `switch_to`: a call it counts is refused when no vendor it leaves open and no cheaper model can take it. Any other spent budget reads Over, not blocking, in amber; one whose window is being counted again (`counting`) reads Catching up. The mark at the start of a row carries the state, and the row's bar is tinted only past the first alert mark. Under the list, What the marks and the bars mean opens one sentence for each state shown, and one that says a tick on a bar marks where the budget alerts. A budget the forecast says runs out shows the date after what it spent, on the line under its bar (Runs out Dec 20), and a spent hard budget that counts only some callers says whose calls it blocks. A caller a budget names opens that caller's calls this month. A name too long for its column takes a second line. Each budget's page (`#/budget/<name>`) names a caller as a link to all of that caller's calls, and shows what it counts, its burn chart, its buckets, its alerts, the explain against the ledger, a hard budget's bounds and the spend that bypassed it. An admin creates a budget with New budget, on the list, and edits one with Edit, on its page. New budget first asks what it should limit: a template fills the form, and Empty budget leaves it empty. Both open the budget form: what it counts (with the former names a rename left, see [Renames](#renames)), the limit (and own limits for a budget that counts separately), the window, the alerts, what happens when it is spent, the exemptions and a note. Above the form, the budget reads in a few sentences. Review changes (Review and create for a new budget) checks the change with a dry run and says it in words, says when saving starts a recount, and shows what the budget would have done in its current and previous window, beside what it does as it is. A note for the change history is optional. Delete budget is in the form's More menu, which can also copy the stored budget as JSON for the API. A vendor's holds, and the button that releases one, are on the vendor's page (`#/vendors/<vendor>`), described in [Capacity](capacity.md).
