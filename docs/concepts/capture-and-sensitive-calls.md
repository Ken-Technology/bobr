---
test: demo
---

# Capture, sensitive and zero-retention calls

bobr can keep the text of a call, its request and its answer, next to the call's row, so you can read what a call sent when its answer looks wrong. This page shows when it keeps the text, how long, who may change that, and the two ways to make sure it keeps none: sensitive operations and zero-retention vendors.

## Capture

Capture is a setting, `capture`, that the project defaults, a group, an operation, a variant or an override can set, like any other setting (see [How a call is resolved](how-a-call-is-resolved.md)). Capture is on unless the resolved settings say `capture` false. While it is on, bobr stores the request and the answer of each call that succeeds, encrypted, for the project's `capture_days` (0 means 30 days), and the row says `has_capture` true. Any key with `read` can read a capture back with `bobr calls capture <call-id>`.

Only an admin changes a capture setting, at any level. Turn capture on for `support.triage` itself, so a project default of false cannot turn it off. `bobr op set` has no flag for it, so this uses the generic `bobr set`, which merges a JSON patch into the object's spec:

```sh test
bobr set operation support.triage --patch '{"settings": {"capture": true}}' --reason "docs: capture triage calls"
```

```text output
operation support.triage is now version <any> (change <any>)
```

Make a call, keep its id from the `X-Bobr-Call-Id` header, and read its capture. bobr stores the call's row and its capture a moment after the answer, so this waits for both:

```sh test
id=$(curl -sS -D - -o /dev/null "$BOBR_URL/v1/chat/completions" \
  -H "Authorization: Bearer $BOBR_KEY" -H "Content-Type: application/json" \
  -H "X-Bobr-Operation: support.triage" \
  -d '{"messages": [{"role": "user", "content": "I was charged twice this month."}]}' |
  tr -d '\r' | sed -n 's/^X-Bobr-Call-Id: //p')
for i in 1 2 3 4 5 6 7 8 9 10; do
  bobr calls show "$id" >/dev/null 2>&1 && bobr calls capture "$id" >/dev/null 2>&1 && break
  sleep 0.5
done
bobr calls capture "$id"
```

```text output
request:
...
response:
...
```

The capture holds the request bobr sent and the vendor's answer, with the keys bobr recognizes masked and each text cut to its first 2 MiB. It stays in bobr: read it there, and do not copy it into tickets, chats or docs.

A key with the `change` role may write operations, but not a write that changes a capture setting or the sensitive flag. Create one and try to turn capture off with it:

```sh test
editor_key=$(bobr key create editor-1 --role change --reason "docs: a change key" --json | jq -r .key)
```

```sh test exit=5
BOBR_KEY="$editor_key" bobr set operation support.triage --patch '{"settings": {"capture": false}}' --reason "docs: stop capture" --on-behalf-of OPS-3 --json
```

```text output
...
<any>"forbidden"<any>
...
```

bobr answered 403 `forbidden`, and the CLI exits 5. With `--json` the error goes to standard output as JSON; without it, to standard error. The same rule covers every level: a group's, a variant's and an override's capture settings, and the project's `capture_days`, are admin writes too.

The text of a span your app sends to `/otlp/v1/traces` follows the same rules: a model call's text is its call's capture, and another span's text is a capture under the span's id. It is stored a moment after ingest too, so for that moment `GET /admin/v1/traces/{trace_id}/spans/{span_id}` answers `text_format` `none` for a span whose `has_text` is true.

Capture off also keeps no free text in a span's attributes or names. An app can write user text into any attribute, such as a session title or a tool's argument, and can name a span, a trace, a tag or an event after the user's first message. So with capture off, a span keeps only the attributes, trace metadata and event attributes on the [capture-off allowlist](../traces.md#the-capture-off-allowlist), and only names that are name-shaped. It counts the others in `dropped_attributes`. Its other fields stay, so trace filters such as `agent:` still work. The project's `observability.traces.keep_attributes` adds names to the list.

Capture is decided for the whole trace: when it is off for any span of a trace, by the span's call, operation or tenant, it is off for every span of that trace, including spans that arrive later. So capture off on an operation or a tenant also covers the agent and tool spans around its calls, which SDKs send without the operation or the tenant. It also covers what arrived earlier: SDKs send a span when it ends, so the agent span that names the tenant often comes after the spans inside it. When it comes in, the spans bobr already stored of the trace lose what capture off would not have kept, and the text of those spans and of the trace's calls, gateway calls included, is deleted, with the trace's media and the reasons, comments and outputs of its eval scores and results. After that, every write of the trace's text checks it first: a gateway call made later in the trace keeps no text, a media upload is refused, and a score keeps no reason. Two requests of one trace at the same moment see each other's capture off ([Traces](../traces.md#privacy)). A big trace's earlier spans are cleaned in steps, within seconds: every write finds the trace capture off from the first step, though a reader can still see what is not cleaned yet. And a trace stays capture off as long as a span of it is stored capture off: a deletion of the trace, by retention or with `bobr traces delete`, and a span of it that comes in at the same moment wait for each other.

## Sensitive operations

An operation with `sensitive` true is never stored, whatever else is set: no capture, no response cache, no text in logs or spans. Its rows keep the counts, the cost and the error kind, never an error message that could quote the text: the only message they keep is bobr's own fixed text on an attempt the model's [`reserve_ms`](models-vendors-and-routes.md#keep-time-for-the-last-tier) skipped or cut. An admin sets the flag with `bobr op add --sensitive` or `bobr op set --sensitive`, and clears it with `--sensitive=false`:

```sh test
bobr op set support.triage --sensitive --reason "docs: triage reads account details"
```

```text output
operation support.triage is now version <any> (change <any>)
```

The same write deletes the text bobr already kept for the operation: its captures and its response cache entries. The call captured above has no capture now, and clearing the flag later does not bring it back:

```sh test exit=5
bobr calls capture "$id"
```

bobr writes a call's capture and cache entry a moment after the answer, and each write checks the flag as stored at that moment. So a call still running when the flag is set stores no text either, in whichever bobr process runs it.

`capture` is still true on the operation, and still nothing is kept:

```sh test
id=$(curl -sS -D - -o /dev/null "$BOBR_URL/v1/chat/completions" \
  -H "Authorization: Bearer $BOBR_KEY" -H "Content-Type: application/json" \
  -H "X-Bobr-Operation: support.triage" \
  -d '{"messages": [{"role": "user", "content": "I was charged twice this month."}]}' |
  tr -d '\r' | sed -n 's/^X-Bobr-Call-Id: //p')
for i in 1 2 3 4 5 6 7 8 9 10; do
  row=$(bobr calls show "$id" --json 2>/dev/null | jq -c '.attempts[0] // empty')
  [ -n "$row" ] && break
  sleep 0.5
done
echo "$row" | jq -c '{sensitive, has_capture: (.has_capture // false)}'
```

```text output
{"sensitive":true,"has_capture":false}
```

```sh test exit=5
bobr calls capture "$id"
```

There is one written exception. A vendor batch job of a sensitive operation must hand the vendor its text, so bobr stores the job's rows sealed and deletes their text at the first read of the results, and the vendor keeps the text for its batch window.

## Zero-retention calls

A privacy requirement says what a vendor must offer before a call may go to it. `zdr` asks for zero data retention: the vendor keeps nothing of the call. Set it with `--privacy zdr` on `bobr op add`, `bobr op set` or `bobr override add` (`privacy` in the settings), and a call can add it to its own config too. Each vendor of the route that does not claim zero retention is dropped for that call. With none left, bobr refuses the call with `privacy_unmet` and sends nothing, and a write that would leave an operation no vendor is refused at once:

```sh test exit=5
bobr op add support.reply --group support --model small-1 --privacy zdr --reason "docs: replies keep nothing"
```

A claim lives on the vendor, or on one entry of a model's route, as `privacy`. `zdr` is `account` when the vendor keeps nothing for every call on the account, or `request` when it does so only for requests that carry certain fields, which the claim lists and bobr then adds to each such request. An `account` claim needs `evidence`: the source of the claim and the date someone checked it, such as a contract's section, or a plain statement that it is assumed and not proven. Making a claim is an admin write, and its change row records who made it, when and why:

```sh test
bobr set vendor fake-a --reason "docs: zero retention in the vendor contract" \
  --patch '{"privacy": {"zdr": "account", "evidence": "vendor contract, section 4, checked 2026-11-01"}}'
bobr audit list --kind vendor --name fake-a --limit 1
```

```text output
vendor fake-a is now version <any> (change <any>)
ID<any>ACTOR<any>REASON
<any>vendor<any>fake-a<any>admin<any>docs: zero retention in the vendor contract
...
```

Now the operation can require it:

```sh test
bobr op add support.reply --group support --model small-1 --privacy zdr --reason "docs: replies keep nothing"
bobr resolve --op support.reply --json | jq -c '{privacy: .settings.privacy, sensitive, no_direct_fallback}'
```

```text output
operation support.reply is now version 1 (change <any>)
{"privacy":{"zdr":true},"sensitive":true,"no_direct_fallback":true}
```

A call that requires `zdr` is also sensitive: bobr stores none of its text either. And an SDK never calls a vendor directly for it while the gateway is down (`no_direct_fallback`), since the requirement could not be checked there. A requirement only narrows from wider levels to narrower ones, and a write that loosens one, or changes a vendor's claim, needs the `admin` role.

## Next

- [Sensitive operations](../recipes/sensitive-operations.md): mark an operation sensitive and check that nothing is kept.
- [Roles and the audit trail](roles-and-the-audit-trail.md): who may write what, and the trail every write leaves.
