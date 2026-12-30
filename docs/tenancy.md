---
test: none
---
# Tenancy: privacy, picks and tenant keys

Three features let one bobr serve many customers of your product, each with its own rules. **Privacy routing** sends a call only to a vendor that meets what the call requires: zero data retention, no training on the prompt, or a region. **Picks** let a caller choose a model from a list the operation's owner allows. **Tenant keys** let a customer (a tenant) bring its own vendor key, so its calls run on that key and the ledger says the tenant paid. A project setting, **`admin_only`**, locks chosen operations so that only an admin may change them. This page builds a small world on a local bobr with fake vendors and runs each feature in it.

Declaring a real vendor's privacy claims with evidence (from research, with the source and the date checked), and copying a customer's own vendor keys into an instance, are steps whoever operates a deployed instance takes there. Every vendor, key and piece of evidence on this page is invented.

## Try it with fake vendors

Build bobr and run it on an empty database of your own, as under [The binary](../README.md#the-binary):

```sh
make build
export PATH="$PWD/bin:$PATH"
export BOBR_DATABASE_URL='postgres://bobr:bobr@127.0.0.1:5432/bobr?sslmode=disable'
export BOBR_MASTER_KEY=$(openssl rand -base64 32)
export BOBR_URL=http://127.0.0.1:8080
BOBR_LISTEN=127.0.0.1:8080 bobr serve &
until curl -sf "$BOBR_URL/healthz" > /dev/null; do sleep 0.2; done   # wait until bobr answers
bobr init --project demo
```

Start four [fake vendors](fake-vendor.md). Each prints `fake vendor at http://127.0.0.1:<port>`. Keep each address in a variable:

```sh
fakevendor -listen 127.0.0.1:0 -key sk-fake-a &             # fake-a: claims nothing
fakevendor -listen 127.0.0.1:0 &                            # fake-z: zero retention on the account, EU
fakevendor -listen 127.0.0.1:0 &                            # fake-r: zero retention on request, US
fakevendor -listen 127.0.0.1:0 -keys op-k,acme-1,acme-2 &   # fake-k: the operator's key and two tenant keys
FAKE_A=http://127.0.0.1:<port>                              # the address fake-a printed
FAKE_Z=http://127.0.0.1:<port>
FAKE_R=http://127.0.0.1:<port>
FAKE_K=http://127.0.0.1:<port>
```

Add the vendors with the operator's keys, six models and a group:

```sh
bobr vendor add fake-a --adapter openai --base-url "$FAKE_A/v1"
bobr vendor add fake-z --adapter openai --base-url "$FAKE_Z/v1"
bobr vendor add fake-r --adapter openai --base-url "$FAKE_R/v1"
bobr vendor add fake-k --adapter openai --base-url "$FAKE_K/v1"
printf sk-fake-a | bobr vendor key set fake-a --value -
printf op-z | bobr vendor key set fake-z --value -
printf op-r | bobr vendor key set fake-r --value -
printf op-k | bobr vendor key set fake-k --value -
bobr model add small-1 --tier fake-a
bobr model add private-1 --tier fake-a --tier fake-z
bobr model add mixed-1 --tier fake-a --tier fake-r
bobr model add alt-1 --tier fake-a
bobr model add own-1 --tier fake-k
bobr model add byok-1 --tier fake-k --tier fake-a --price-input 1 --price-output 2
bobr group add support --model small-1
```

Give `fake-z` and `fake-r` their privacy claims, which the next sections explain:

```sh
bobr set vendor fake-z --patch '{"privacy":{"zdr":"account","no_training":"account","regions":["eu-west-1"],"evidence":"DPA of 2026-01-10, section 4"}}' --note "signed DPA"
bobr set vendor fake-r --patch '{"privacy":{"zdr":"request","no_training":"request","regions":["us"],"request":{"body":{"zdr":true,"data_collection":"deny"}}}}' --note "zero retention on request"
```

Add four operations, a key for apps (role `call`), a key for an agent (role `change`), and a shell function `ask` that makes one chat call and prints its status line, the headers this page reads and any error:

```sh
bobr op add support.private --group support --model private-1
bobr op add support.mixed --group support --model mixed-1
bobr op add support.pickable --group support --pick alt-1 --pick own-1=own-key
bobr op add support.byok --group support --model byok-1
CALL_KEY=$(bobr key create app --role call --json | jq -r .key)
CHANGE_KEY=$(bobr key create agent --role change --json | jq -r .key)
ask() {
  curl -sS -D - "$BOBR_URL/v1/chat/completions" -H "Authorization: Bearer $CALL_KEY" \
    -H 'Content-Type: application/json' "$@" \
    -d '{"model": "small-1", "messages": [{"role": "user", "content": "Say hello."}]}' |
    grep -E '^HTTP|^X-Bobr-Vendor|^X-Bobr-Model|^X-Bobr-Payer|^X-Bobr-Privacy|^X-Bobr-Fell-Back|"error"'
}
```

Run the examples below in order: each builds on the ones before it. A call's row reaches the ledger up to 200 ms after its answer, so an example that reads a row right after a call waits a second first.

## Overview

- **Privacy routing.** A call, an operation or a tenant can require zero data retention (`zdr`), no training on the prompt (`no-training`) and the regions the serving vendor may be in. Each vendor declares what it offers, with evidence. bobr drops each vendor that falls short. When none is left, the call fails closed: nothing is sent. The ledger row records the requirement and that it was met.
- **Picks.** An operation's owner lists the models a caller may pick. A caller picks one for one call (`X-Bobr-Pick`) or stores a pick for a tenant or an entity. A pick outside the list is refused. A model can be "own key only".
- **Tenant keys.** A tenant brings its own key for a vendor. Its calls run on that key, and the ledger says the tenant paid. Each key's mode says what happens when it fails: `fallback` (the default) moves the call to the operator's key, `exclusive` never does. An operation's `tenant_keys` setting can require a tenant key or ignore tenant keys.
- **`admin_only`.** A project setting that lists operations and groups only an admin may change.

All three run after the registry resolves the call (project, group, operation, variant, overrides; see [How a call is resolved](concepts/how-a-call-is-resolved.md)) and before any vendor is called, in this order: the pick, then the tenant keys, then the privacy filter. With no vendor left, the call is refused. These steps read only bobr's in-memory copy of the config: no database read and no network call. A call that would then run on a tenant key makes one database read: bobr checks that the key is still live, so a revoke stops it on every bobr process at once ([When a tenant's key fails](#when-a-tenants-key-fails)). A call on the operator's keys only makes none.

`bobr resolve` shows what a call would run on, without making it. `--tenant`, `--pick` and `--privacy` stand for `X-Bobr-Tenant`, `X-Bobr-Pick` and `X-Bobr-Privacy`. Its output lists the vendors left, marks one that gets a request claim's fields with `(request fields)`, and gives one `dropped` line per vendor left out, with the reason. `--json` holds the same list in `dropped`. `--explain` asks for that list, which is always there, so it changes nothing.

```sh
bobr resolve --op support.private --privacy zdr --explain
bobr resolve --op support.mixed --privacy zdr | tail -2
```

```text
operation support.private
group support
variant default
model private-1 (version 1)
thinking (not set)
max tokens (not set)
config hash fe995440b88cf155
vendors fake-z
dropped fake-a: zdr: not declared
vendors fake-r (request fields)
dropped fake-a: zdr: not declared
```

The sections below use it to show why a vendor was dropped.

## Privacy claims on vendors

A vendor declares what it offers in `privacy`: `zdr`, `no_training`, `regions`, `evidence` and `request` (with `headers` and `body`). `zdr` and `no_training` each take one of three levels:

| Level | Means |
| -- | -- |
| `""` | not offered |
| `account` | the operator's account with the vendor has it, for every call |
| `request` | the vendor offers it per call, when the request asks for it |

**An `account` claim needs `evidence`:** free text that names the source and the date it was checked (a contract and its section, the vendor's published terms, a console setting), or says the claim is assumed and not proven. Anyone with an admin key may make the claim, an agent that researched the vendor included, and the change row records who did. bobr cannot check a vendor's claim. It records who claimed what, when and why, and it never infers a claim from a name, a URL or a catalog. A claim without evidence is refused:

```sh
bobr set vendor fake-a --patch '{"privacy": {"zdr": "account"}}' --note "zero retention"
```

```text
error: invalid: invalid vendor spec: privacy.evidence: is required when a claim is account: name the source and the date checked, such as a contract and its section, or say it is assumed and not proven
```

It exits 5, and nothing is written.

**A `request` claim needs `request.headers` or `request.body`.** bobr adds those headers and top-level body fields to the vendor request only on a call that needs that property and that this vendor serves. `fake-r` claims `zdr` on request, so a `zdr` call it serves carries `"zdr": true` and `"data_collection": "deny"` in its body, and other calls do not ([What happens on a call](#what-happens-on-a-call) shows both). It works only on a vendor whose adapter sends request fields: `openai`, `anthropic`, `mapped`, `wire` and `deepgram` do, and no other adapter does yet. `deepgram` sends the body fields as query parameters, since Deepgram takes its options in the query: a Deepgram vendor whose operator has their own evidence that Deepgram's `mip_opt_out` option keeps a request out of its model training can declare it as a claim, and `mip_opt_out=true` then goes only on the calls that need `no-training`, while a static `query` of `mip_opt_out=true` sends it on every call. A static `query` that sets the same parameter to another value fails such a call closed:

```sh
bobr set vendor dg --patch '{"privacy":{"no_training":"request","request":{"body":{"mip_opt_out":true}}}}' --note "mip_opt_out on request"
```

**A field the request already writes.** A claim's body field that the body bobr built also holds must hold the same JSON value; another fails the call closed, with error kind `privacy`: nothing is sent, the attempt's row is `refused`, and the route tries its next vendor. An image call through `openai` merges one level deeper: where the body and the claim both hold an object under the same key, the two merge key by key, recursively, so a gateway's no-training switch and a model maker's image options can share one `providerOptions` object (the `image_options` [dialect](adapters/dialects-and-presets.md#dialects)). A vendor whose claim is

```yaml
request:
  body:
    providerOptions:
      gateway:
        disallowPromptTraining: true
```

sends an animated GIF call with `"providerOptions": {"gateway": {"disallowPromptTraining": true}, "openai": {"outputFormat": "gif"}}`. Every leaf of the claim is sent, and a leaf both hold must still be the same value, so a claim of `providerOptions.openai.outputFormat: png` refuses that call:

```text
bobr: the request writes providerOptions.openai.outputFormat, which a privacy claim sets to another value: the call was not sent
```

On `openai`, an image call's optional fields, `output_compression`, `moderation` and `style` (or `providerOptions.<maker>.outputCompression`, `.moderation` and `.style`) and `user`, are the exception: when a claim sets one, the claim's value is sent and the caller's is left out, so the call is neither refused nor sent the caller's value ([Images](adapters/types.md#image-output-options)). That rule is `openai`'s alone: `mapped` compares those fields as it does every other, so a mapping that writes `req.user` to a `user` the claim sets to another value is refused. Every other call type compares a top-level field whole.

A route entry's own `body` fields merge with a claim's in the same way, key by key, before the request is built: a value both set differently refuses the attempt with kind `privacy`, and nothing is sent ([Send a host's own options at one entry](concepts/models-vendors-and-routes.md#send-a-hosts-own-options-at-one-entry)).

On a [realtime socket](realtime.md#privacy), bobr sends a `request` claim's body fields as query parameters, or at the top level of the voice agent's first message, its `Settings`, and refuses or closes the socket rather than relay it without them.

A `request` claim on a vendor of another adapter is refused when it is written:

```sh
bobr set vendor fake-g --spec "{\"adapter\": \"gemini\", \"base_url\": \"$FAKE_A/v1beta\", \"privacy\": {\"zdr\": \"request\", \"request\": {\"headers\": {\"X-Zero-Retention\": \"on\"}}}}" --note "try a request claim" --dry-run
```

```text
error: invalid: vendor fake-g: a request claim needs adapter gemini to send request fields, and it does not declare that
```

**Regions** are lowercase labels (`a-z`, `0-9` and single dashes), at most 16 per vendor. A required label matches a vendor label equal to it, or starting with it and a dash: `eu` matches `eu-west-1`. A vendor that declares several regions meets a region requirement only when every one of them is allowed. A vendor that declares none never meets one.

Set claims with the generic `bobr set vendor <name> --patch`, as above. Every vendor write needs `admin`, and each one is audited:

```sh
bobr audit list --kind vendor --limit 2
```

```text
ID  WHEN                  KIND    NAME    VERSION  ACTOR  NOTE
18  2026-11-25T23:47:10Z  vendor  fake-r  2        admin  zero retention on request
17  2026-11-25T23:47:10Z  vendor  fake-z  2        admin  signed DPA
next page: --cursor 17
```

**A route entry may override its vendor's claims for one model.** Say `fake-a` serves `mixed-1` from an EU deployment. Read the route, then write it back whole with the entry's own `privacy`: a merge patch replaces an array whole, so the patch carries every entry. Any route-entry claim needs `admin`, so the `change` key is refused:

```sh
bobr get model mixed-1 --json | jq -c .spec.route
P='{"route": [{"vendors": [{"vendor": "fake-a", "vendor_model": "mixed-1", "privacy": {"regions": ["eu-central-1"]}}]}, {"vendors": [{"vendor": "fake-r", "vendor_model": "mixed-1"}]}]}'
BOBR_KEY=$CHANGE_KEY bobr set model mixed-1 --patch "$P" --note "fake-a serves mixed-1 from its EU deployment" --on-behalf-of OPS-4
bobr set model mixed-1 --patch "$P" --note "fake-a serves mixed-1 from its EU deployment"
bobr resolve --op support.mixed --privacy region=eu | tail -2
```

```text
[{"vendors":[{"vendor":"fake-a","vendor_model":"mixed-1"}]},{"vendors":[{"vendor":"fake-r","vendor_model":"mixed-1"}]}]
error: forbidden: this change to model mixed-1 needs the admin role
model mixed-1 is now version 2 (change 25)
vendors fake-a
dropped fake-r: region: us is not in eu
```

Like any registry write, it can be undone. Undo it now, since the next sections expect `mixed-1` as it was:

```sh
bobr revert model mixed-1 --note "back to the vendors' own claims"
```

In a registry file (`bobr export`, `bobr apply`), a vendor with every claim looks like this:

```yaml
kind: vendor
name: fake-y
spec:
  adapter: openai                  # openai, anthropic, mapped, wire and deepgram send request fields
  base_url: http://127.0.0.1:9901/v1
  key_ref: fake-y                  # the stored key: bobr vendor key set fake-y --value -
  privacy:
    zdr: account                   # "" (not offered), account (every call on the operator's account) or request
    no_training: request           # offered per call: bobr sends the request fields below when a call needs it
    regions:                       # where the vendor processes data; lowercase labels, at most 16
      - eu-west-1
      - eu-central-1
    evidence: "DPA of 2026-01-10, section 4; checked 2026-01-12"   # required when a claim is account
    request:                       # added only to a call that relies on a request claim
      headers:
        X-Data-Policy: no-training
      body:
        data_collection: deny      # a top-level field of the request body
```

## Privacy requirements

A requirement comes from three sources, merged so that each can only narrow it.

**Project, group, operation and variant.** `privacy` in their settings. The flag `--privacy` takes the header form and `none` clears it. It works on `bobr op set`, `bobr op add`, `bobr group add` and `bobr override add`:

```sh
bobr op set support.private --privacy zdr --note "support.private keeps no data at the vendor"
```

The project's default goes in its settings. In this world the [write-time check](#checked-when-written) refuses one that requires `zdr`, because `support.byok` and `support.pickable` have no vendor that keeps no data:

```sh
bobr set settings project --patch '{"defaults": {"privacy": {"zdr": true}}}' --note "every call keeps no data"
```

```text
error: invalid: operation support.byok requires zdr; model byok-1 has no vendor that meets it: fake-k (zdr: not declared), fake-a (zdr: not declared); operation support.pickable requires zdr; model small-1 has no vendor that meets it: fake-a (zdr: not declared)
```

**A tenant or an entity.** An override with `privacy`. An override may name no operation and no group, so it applies to the tenant across the project:

```sh
bobr override add eu-tenant --tenant t-eu --privacy region=eu --note "t-eu stays in the EU"
```

**One call.** The header `X-Bobr-Privacy: zdr, no-training, region=eu`, or `privacy` in the native body (`POST /v1/calls`), as `{"zdr": true, "no_training": true, "regions": ["eu"]}`. The header is a comma-separated list of `zdr`, `no-training` and `region=<label>`, at most 16 items. Repeat `region=` for several allowed regions. An unknown item is 400 `invalid`, never ignored: a typo must not turn a requirement off.

**Narrowing.** The booleans are ORed, and two region lists intersect. A call to `support.private` (which requires `zdr`) for `t-eu` (which requires `region=eu`) requires both:

```sh
ask -H 'X-Bobr-Operation: support.private' -H 'X-Bobr-Tenant: t-eu'
```

```text
HTTP/1.1 200 OK
X-Bobr-Model: private-1
X-Bobr-Payer: operator
X-Bobr-Privacy: zdr, region=eu
X-Bobr-Vendor: fake-z
```

Two region lists with nothing in common give `region=none`, which no vendor meets, so the call fails closed:

```sh
bobr resolve --op support.private --tenant t-eu --privacy region=us
```

```text
error: privacy_unmet: no vendor of model private-1 meets zdr, region=none: fake-a (zdr: not declared), fake-z (region: eu-west-1 is not in none)
```

So an override cannot drop an operation's `zdr`. To loosen a requirement, an admin changes the level that set it.

**Who may.** A `change` key may add or narrow a requirement. Removing or widening one needs `admin`; below it, the write is 403 `forbidden` (CLI exit 5):

```sh
BOBR_KEY=$CHANGE_KEY bobr op set support.private --privacy none --note "drop zdr" --on-behalf-of OPS-4
```

```text
error: forbidden: this change to operation support.private needs the admin role
```

## What happens on a call

bobr checks each route entry against the requirement: with the entry's own claims, else its vendor's. An entry on a tenant key uses the tenant key's own claims plus the vendor's `request` claims, never the vendor's `account` claims, which describe the operator's account ([The tenant's own claims](#the-tenants-own-claims)). Each entry that falls short is dropped with a reason, such as `zdr: not declared` or `region: us is not in eu`.

A served call answers `X-Bobr-Privacy` with the requirement it met, streamed answers included. `support.private` goes to `fake-z`, and `fake-a` gets nothing:

```sh
ask -H 'X-Bobr-Operation: support.private' -H 'X-Bobr-Privacy: zdr'
curl -s "$FAKE_A/_fake/requests?path=/v1/chat/completions" | jq .count
sleep 1
bobr calls list --op support.private --limit 1 --json | jq -c '.calls[0] | {vendor, privacy, privacy_met, sensitive}'
```

```text
HTTP/1.1 200 OK
X-Bobr-Model: private-1
X-Bobr-Payer: operator
X-Bobr-Privacy: zdr
X-Bobr-Vendor: fake-z
0
{"vendor":"fake-z","privacy":"zdr","privacy_met":true,"sensitive":true}
```

The row's `privacy` is the requirement in header form, with its items in a fixed order (`zdr, no-training, region=eu`); it is `""`, left out of the JSON, for none. `privacy_met` is true for an attempt sent to an entry that met it. It is false, and left out too, on every row without a requirement and on a row with status `refused` (nothing was sent), so read it only where `privacy` is set and the status is not `refused`.

A streamed answer carries `X-Bobr-Privacy` as well. It leaves out `X-Bobr-Payer` ([Who paid](#who-paid)):

```sh
curl -sS -D - -o /dev/null "$BOBR_URL/v1/chat/completions" -H "Authorization: Bearer $CALL_KEY" \
  -H 'Content-Type: application/json' -H 'X-Bobr-Operation: support.private' -H 'X-Bobr-Privacy: zdr' \
  -d '{"model": "small-1", "stream": true, "messages": [{"role": "user", "content": "Say hello."}]}' |
  grep -E '^HTTP|^X-Bobr-Vendor|^X-Bobr-Payer|^X-Bobr-Privacy'
```

```text
HTTP/1.1 200 OK
X-Bobr-Privacy: zdr
X-Bobr-Vendor: fake-z
```

`fake-r` offers zero retention on request. A call that needs it gets the claim's fields in its body. A call that `fake-r` serves for another reason, here its region, does not:

```sh
ask -H 'X-Bobr-Operation: support.mixed' -H 'X-Bobr-Privacy: zdr, no-training'
curl -s "$FAKE_R/_fake/requests?path=/v1/chat/completions" | jq -c '.requests[-1].body'
ask -H 'X-Bobr-Operation: support.mixed' -H 'X-Bobr-Privacy: region=us'
curl -s "$FAKE_R/_fake/requests?path=/v1/chat/completions" | jq -c '.requests[-1].body'
```

```text
HTTP/1.1 200 OK
X-Bobr-Model: mixed-1
X-Bobr-Payer: operator
X-Bobr-Privacy: zdr, no-training
X-Bobr-Vendor: fake-r
{"data_collection":"deny","messages":[{"role":"user","content":"Say hello."}],"model":"mixed-1","zdr":true}
HTTP/1.1 200 OK
X-Bobr-Model: mixed-1
X-Bobr-Payer: operator
X-Bobr-Privacy: region=us
X-Bobr-Vendor: fake-r
{"messages":[{"role":"user","content":"Say hello."}],"model":"mixed-1"}
```

**No entry left** is HTTP 400 with `error.code` `privacy_unmet`. The message names the requirement and each vendor with its reason, never a key or a prompt. Nothing is sent, and the call writes one row with status `refused` and error kind `privacy`. Neither fake vendor gets a request: `fake-a` still has none, and `fake-r` still has the two from above:

```sh
ask -H 'X-Bobr-Operation: support.mixed' -H 'X-Bobr-Privacy: region=eu'
curl -s "$FAKE_A/_fake/requests?path=/v1/chat/completions" | jq .count
curl -s "$FAKE_R/_fake/requests?path=/v1/chat/completions" | jq .count
bobr resolve --op support.mixed --privacy region=eu --explain
```

```text
HTTP/1.1 400 Bad Request
{"error":{"message":"privacy: no vendor of model mixed-1 meets region=eu: fake-a (region: none declared), fake-r (region: us is not in eu)","type":"invalid_request_error","param":null,"code":"privacy_unmet"}}
0
2
error: privacy_unmet: no vendor of model mixed-1 meets region=eu: fake-a (region: none declared), fake-r (region: us is not in eu)
```

`bobr resolve` exits 5 there. A bad item is 400 `invalid`:

```sh
ask -H 'X-Bobr-Operation: support.mixed' -H 'X-Bobr-Privacy: zdr, bogus'
```

```text
HTTP/1.1 400 Bad Request
{"error":{"message":"X-Bobr-Privacy: unknown item \"bogus\"; items are zdr, no-training and region=\u003clabel\u003e","type":"invalid_request_error","param":null,"code":"invalid"}}
```

**A `zdr` call is treated as sensitive** ([Capture, sensitive and zero-retention calls](concepts/capture-and-sensitive-calls.md)): no capture, no response cache, no text in logs or spans, and no prompt-cache markers that bobr adds itself. Markers the caller wrote pass through. Keyed fingerprints with no text, such as the config hash, are kept. A call that requires only `no-training` or a region is not made sensitive.

**The SDKs' direct fallback is off** for a call with a requirement. Its resolve answer says `no_direct_fallback`, so while bobr is down such a call fails instead of going straight to a vendor ([When the gateway is down](concepts/when-the-gateway-is-down.md)):

```sh
bobr resolve --op support.mixed --privacy no-training --json | jq -c '{sensitive, no_direct_fallback}'
```

```text
{"sensitive":false,"no_direct_fallback":true}
```

## Checked when written

A write to a vendor, a model, a group, an operation or the project's settings that would leave a project, group, operation or variant requirement with no vendor in the operation's route that meets it is refused: 400 `invalid`, CLI exit 5, and nothing is written.

```sh
bobr op set support.private --model alt-1 --note "try alt-1"
bobr get operation support.private --json | jq -c .spec.settings
```

```text
error: invalid: operation support.private requires zdr; model alt-1 has no vendor that meets it: fake-a (zdr: not declared)
{"model":"private-1","privacy":{"zdr":true}}
```

Tenant overrides and per-call requirements cannot be checked when written: an override applies across operations, and a call's own requirement arrives with the call. They fail closed per call.

### bobr privacy check

`bobr privacy check` lists every requirement in the config with the vendors that meet it, and every pair of an override and an operation that no vendor meets. `--op` keeps one operation and its variants, `--tenant` the overrides of one tenant. Its route is `GET /admin/v1/privacy/check` (role `read`), and over MCP it is the tool `privacy_check`. `eu-tenant` reaches every operation, and only `support.private` has a vendor in the EU:

```sh
bobr privacy check
bobr privacy check --json
```

```text
operation support.private: zdr, met by fake-z
eu-tenant: support.byok needs region=eu; no vendor meets it: fake-k (region: none declared); fake-a (region: none declared)
eu-tenant: support.mixed needs region=eu; no vendor meets it: fake-a (region: none declared); fake-r (region: us is not in eu)
eu-tenant: support.pickable needs region=eu; no vendor meets it: fake-a (region: none declared)
1 requirements, 3 unmet
{
  "requirements": [
    {
      "scope": "operation support.private",
      "need": "zdr",
      "met_by": [
        "fake-z"
      ]
    }
  ],
  "unmet": [
    {
      "override": "eu-tenant",
      "operation": "support.byok",
      "need": "region=eu",
      "reasons": [
        "fake-k (region: none declared)",
        "fake-a (region: none declared)"
      ]
    },
    // two more pairs: support.mixed and support.pickable
  ],
  "skipped": []
}
```

It exits 0 when every requirement is met and 7 when one is not: the CLI's code for a check that ran and failed. It exits 8 only on an answer the CLI cannot read, one with no `unmet` list, so a script never passes on it. Any other failure keeps the CLI's own codes ([Exit codes](cli.md#exit-codes)). These two lines stop a deploy script while a requirement is unmet. Put them in the script, not in your shell, where `exit` would close it:

```sh
bobr privacy check --op support.mixed
if [ $? -eq 7 ]; then echo "stop: a privacy requirement has no vendor that meets it" >&2; exit 1; fi
```

Delete the override, and the check passes:

```sh
bobr delete override eu-tenant --note "t-eu leaves the EU-only plan"
bobr privacy check; echo "exit $?"
```

```text
override eu-tenant was deleted (change 29)
operation support.private: zdr, met by fake-z
1 requirements, 0 unmet
exit 0
```

An object stored in a form the server cannot read, such as one a newer bobr wrote before a rollback, is left out of the registry the server holds, and its privacy requirement still applies. bobr reads that requirement from the object on its own (with an override's tenant, entity, operation and group) and narrows every call the object reaches. When even that part cannot be read, each call the object could reach is refused with 503 `unavailable`, and nothing is sent. `bobr privacy check` lists such objects under `skipped`, one line each in the text form, and exits 7 while there are any. Fix the object (`bobr get` shows it as stored) or delete it to clear it.

## Picks

### The allow-list

`settings.picks.models` lists the models a caller may pick, each as `{model, own_key}`. It sits on a project, a group, an operation, a variant or an override. The operation's own model is always allowed. Unset, it inherits; a list with no models turns picks off at that scope. It holds at most 50 models, and each must exist and serve the operation's type: a write that breaks this is refused. `own_key: true` means the model may be picked only when the call runs on the tenant's own key.

The flags on `bobr op add`, `bobr op set`, `bobr group add` and `bobr override add` are `--pick MODEL` or `--pick MODEL=own-key` (repeat it; it replaces the list) and `--no-picks`. Editing an allow-list needs `change`, like any model switch.

```sh
bobr op set support.pickable --pick alt-1 --pick no-such-1 --note "add no-such-1" --dry-run
```

```text
error: invalid: operation support.pickable: settings.picks: model no-such-1 is not registered
```

In a registry file, `support.pickable` reads:

```yaml
kind: operation
name: support.pickable
spec:
  group: support
  type: chat
  settings:
    picks:
      models:
        - model: alt-1
        - model: own-1
          own_key: true    # only when the call runs on the tenant's own key
```

### A pick for one call

A call picks with the header `X-Bobr-Pick: alt-1`, or `pick` in the native body. A model's [alias](concepts/models-vendors-and-routes.md#aliases) picks that model too, in any case, and may end in `@<level>` to set the call's thinking level. bobr does not read the OpenAI body's `model` as a pick, since every OpenAI client sends one, and it does not pick through `X-Bobr-Variant`, since a variant is an experiment arm. Picking needs only `call`.

```sh
ask -H 'X-Bobr-Operation: support.pickable' -H 'X-Bobr-Pick: alt-1'
ask -H 'X-Bobr-Operation: support.pickable' -H 'X-Bobr-Pick: byok-1'
ask -H 'X-Bobr-Operation: support.private' -H 'X-Bobr-Pick: alt-1'
ask -H 'X-Bobr-Operation: support.pickable' -H 'X-Bobr-Tenant: t1' -H 'X-Bobr-Pick: own-1'
```

```text
HTTP/1.1 200 OK
X-Bobr-Model: alt-1
X-Bobr-Payer: operator
X-Bobr-Vendor: fake-a
HTTP/1.1 400 Bad Request
{"error":{"message":"model byok-1 is not allowed for operation support.pickable; allowed: small-1, alt-1, own-1","type":"invalid_request_error","param":null,"code":"pick_not_allowed"}}
HTTP/1.1 400 Bad Request
{"error":{"message":"operation support.private allows no picks","type":"invalid_request_error","param":null,"code":"pick_not_allowed"}}
HTTP/1.1 400 Bad Request
{"error":{"message":"model own-1 runs only on the tenant's own key, and the tenant has none for fake-k","type":"invalid_request_error","param":null,"code":"tenant_key_required"}}
```

| Pick | Allowed now | Result |
| -- | -- | -- |
| Per call | Yes | The picked model serves; the row's `picked` is its name |
| Per call | No | 400 `pick_not_allowed`, listing the allowed models ("operation support.private allows no picks" when there are none). Nothing is sent; the row is `refused` |
| Per call, `own_key` model | The tenant has no key for any vendor of it | 400 `tenant_key_required` |
| Stored | Yes | The picked model serves; `picked` is its name |
| Stored | No longer (the list changed, or the key was revoked) | The operation's model serves; `picked` keeps the stored model's name. Never refused |

A value that cannot be a model name or alias, such as one with a space or a suffix that is not `@<level>`, is 400 `invalid` ("X-Bobr-Pick must be a model name or alias"); a well-formed name no model holds is 400 `pick_not_allowed`. A pick never weakens privacy: a picked model with no vendor that meets the requirement fails with `privacy_unmet`, and bobr does not swap in another model:

```sh
bobr resolve --op support.pickable --pick alt-1 --privacy zdr
```

```text
error: privacy_unmet: no vendor of model alt-1 meets zdr: fake-a (zdr: not declared)
```

A pick also keeps a vendor out of some calls. Add a second model whose route leaves that vendor out, list it in the operation's `picks`, and send `X-Bobr-Pick` with it on the calls that must not reach the vendor. It works on every route, `/v1/evaluations` included.

### Stored picks

A stored pick remembers a choice for a tenant, an entity or both, on an operation or a group. It names exactly one of `operation` and `group`, at least one of `tenant` and `entity`, and a `model` that is in the effective allow-list when written. The commands are `bobr pick set`, `bobr pick list` and `bobr pick delete`, each with `--op` or `--group`, `--tenant` and `--entity`; their routes are `PUT`, `GET` and `DELETE /admin/v1/picks`. They need only `call`: a stored pick gives no more power than a per-call pick. After an operation or a group is [renamed](concepts/renames.md), the three routes take its old name as a call does: they act on the current name, and the answer says so in `X-Bobr-Renamed`.

```sh
BOBR_KEY=$CALL_KEY bobr pick set --op support.pickable --tenant t2 --model alt-1
BOBR_KEY=$CALL_KEY bobr pick set --op support.pickable --tenant t2 --model byok-1
ask -H 'X-Bobr-Operation: support.pickable' -H 'X-Bobr-Tenant: t2'
```

```text
Set pick: operation support.pickable, tenant t2 picks alt-1.
error: pick_not_allowed: model byok-1 is not allowed for operation support.pickable; allowed: small-1, alt-1, own-1
HTTP/1.1 200 OK
X-Bobr-Model: alt-1
X-Bobr-Payer: operator
X-Bobr-Vendor: fake-a
```

Which pick wins: the per-call pick, else the narrowest stored pick (tenant and entity, then entity, then tenant; at each, an operation over a group). Picks apply after overrides. When the list drops the stored model, the pick goes stale: the operation's model serves, the call never fails, and the row shows `picked` different from `model`:

```sh
BOBR_KEY=$CHANGE_KEY bobr op set support.pickable --pick own-1=own-key --note "alt-1 leaves the list" --on-behalf-of OPS-4
ask -H 'X-Bobr-Operation: support.pickable' -H 'X-Bobr-Tenant: t2'
sleep 1
bobr calls list --op support.pickable --tenant t2 --limit 1 --json | jq -c '.calls[0] | {model, picked}'
```

```text
operation support.pickable is now version 2 (change 31)
HTTP/1.1 200 OK
X-Bobr-Model: small-1
X-Bobr-Payer: operator
X-Bobr-Vendor: fake-a
{"model":"small-1","picked":"alt-1"}
```

A project holds at most 10,000 stored picks (409 `conflict` past that). Each write is audited as kind `pick`, and it is not revertible: set it again instead. Stored picks are not registry objects, so `bobr export` and `bobr apply` do not carry them.

```sh
bobr audit list --kind pick
bobr audit revert "$(bobr audit list --kind pick --limit 1 --json | jq '.changes[0].id')" --note "undo"
```

```text
ID  WHEN                  KIND  NAME                                  VERSION  ACTOR  NOTE
30  2026-11-25T23:47:39Z  pick  operation=support.pickable tenant=t2  1        app    -
error: invalid: a pick change cannot be reverted
```

Put `alt-1` back on the list, and `t2`'s pick serves again:

```sh
BOBR_KEY=$CHANGE_KEY bobr op set support.pickable --pick alt-1 --pick own-1=own-key --note "alt-1 is back" --on-behalf-of OPS-4
```

### Forcing a model

An override that must set a model whatever the tenant picked also turns picks off with `--no-picks`. Then `t2`'s stored pick is stale, and a per-call pick is refused:

```sh
bobr override add t2-pinned --tenant t2 --op support.pickable --model small-1 --no-picks --note "t2 stays on small-1 during its trial"
ask -H 'X-Bobr-Operation: support.pickable' -H 'X-Bobr-Tenant: t2'
ask -H 'X-Bobr-Operation: support.pickable' -H 'X-Bobr-Tenant: t2' -H 'X-Bobr-Pick: alt-1'
BOBR_KEY=$CALL_KEY bobr pick delete --op support.pickable --tenant t2
```

```text
override t2-pinned is now version 1 (change 33)
HTTP/1.1 200 OK
X-Bobr-Model: small-1
X-Bobr-Payer: operator
X-Bobr-Vendor: fake-a
HTTP/1.1 400 Bad Request
{"error":{"message":"operation support.pickable allows no picks","type":"invalid_request_error","param":null,"code":"pick_not_allowed"}}
Deleted pick: operation support.pickable, tenant t2 no longer picks alt-1.
```

## Tenant keys

A tenant key is one tenant's own key for one vendor: one per project, tenant and vendor. It uses the vendor object's base URL, adapter and headers; only the credential differs, and a tenant never sets a base URL. Pipe the key in on standard input from a variable or a secret store, so it stays out of the process list and your shell history. Here the variable holds invented keys:

```sh
TENANT_VENDOR_KEY=acme-0     # a key fake-k does not accept
printf '%s' "$TENANT_VENDOR_KEY" | bobr tenant-key set acme fake-k --value -
TENANT_VENDOR_KEY=acme-1
printf '%s' "$TENANT_VENDOR_KEY" | bobr tenant-key set acme fake-k --value -
```

```text
error: invalid: fake-k refused this key (401)
Set tenant key tk_3bwf6ypvevxmnrjjylsqtbxiwy for acme on fake-k: hint me-1, verified ok, mode fallback.
```

It prints the key's id (`tk_...`), its hint (the last 4 characters) and its mode, never the key. Its flags are `--value -`, `--no-verify`, `--mode fallback|exclusive`, `--zdr account`, `--no-training account`, `--region` (repeat it) and `--evidence`. It is a CLI command only, never an MCP tool: a key typed into an agent ends up in its transcript. Its route is `PUT /admin/v1/tenants/{tenant}/keys/{vendor}` with `{key, verify, privacy, mode}`.

**Checked when set.** bobr lists models at the vendor with the key: `GET {base_url}/models` (`{base_url}/v1/models` for an `anthropic` vendor, whose base URL has no `/v1`) with the vendor's key header and a 10-second timeout. A 2xx answer stores it with `verified: ok`. A 401 or 403 refuses it, as above: 400 `invalid`, nothing stored. Anything else (no list route, a redirect, a 429 or 5xx, a timeout) stores it with `verified: unverified`, and the answer says so. It never sends a completion, so the check costs nothing. `--no-verify` skips it.

`verified: ok` proves only that the vendor's model list answered 2xx to the key, not that a call on it will work: a vendor whose list is public answers 2xx to any key. A vendor that answers a bad key with 400, not 401 or 403, gets it stored as `unverified`, not refused. The key's first calls are the real check, and its health in `bobr tenant-key list` shows how they went.

`acme`'s calls now run on its key, and the answer says the tenant paid:

```sh
ask -H 'X-Bobr-Operation: support.byok' -H 'X-Bobr-Tenant: acme'
curl -s "$FAKE_K/_fake/requests?path=/v1/chat/completions" | jq -r '.requests[-1].headers.Authorization'
```

```text
HTTP/1.1 200 OK
X-Bobr-Model: byok-1
X-Bobr-Payer: tenant
X-Bobr-Vendor: fake-k
Bearer acme-1
```

**Replace, revoke and list.** Setting a new key replaces the old one: the old row is revoked and the new one gets a new id, so each ledger row points at the exact key that served it. `bobr tenant-key revoke <tenant> <vendor>` revokes the key and shreds the stored value ([When a tenant's key fails](#when-a-tenants-key-fails) runs it). `bobr tenant-key list` shows each live key's vendor, id, hint, `verified`, mode and when it was set, and its health from the ledger: the last successful call, the last error kind and time, and the calls in the last 30 days. `--json` also holds its claims (`privacy`) and who set it (`created_by`). Give it a tenant, or none for the whole project, and `--vendor` to keep one vendor.

```sh
sleep 1   # the health columns read the ledger, which trails the call above by a moment
bobr tenant-key list acme
bobr tenant-key list acme --json | grep -q acme-1 && echo "key shown" || echo "key not shown"
```

```text
TENANT  VENDOR  ID                             HINT  VERIFIED  MODE      CREATED               LAST_OK               LAST_ERROR  CALLS_30D
acme    fake-k  tk_3bwf6ypvevxmnrjjylsqtbxiwy  me-1  ok        fallback  2026-11-25T23:47:46Z  2026-11-25T23:47:47Z  -           1
key not shown
```

**Write-only.** No route, log line, span, error, webhook body, export or screen shows a key after it is set. Each key is sealed under its own purpose and bound to its project, tenant, vendor and id, so a sealed value copied to another row does not open.

**Who may.** Setting, revoking and changing the mode need `admin`, or a key with the grant `tenant_keys`. Listing needs `read`, or a key bound to that tenant. A key decides where a tenant's prompts go, so a plain `call` key cannot set one.

Each set, mode change and revoke is audited as kind `tenant_key` (`bobr audit list --kind tenant_key`), with the id, tenant, vendor, hint and mode, never the key. It is not revertible. A project holds at most 10,000 live keys, each at most 4 KB of printable ASCII (409 `conflict` over either cap).

### The tenant's own claims

A tenant may declare its own account's privacy claims on its key, with evidence. The vendor's `account` claims never apply to a tenant key, since they describe the operator's account; its `request` claims do. Set `acme-1` again with a claim: it gets a new id, and a `zdr` call for `acme` runs on its key while every other entry is dropped. A tenant with no key has no vendor that keeps no data:

```sh
printf '%s' "$TENANT_VENDOR_KEY" | bobr tenant-key set acme fake-k --value - --zdr account --evidence "acme's contract with fake-k of 2026-02-01, section 7; assumed, not checked by us"
bobr resolve --op support.byok --tenant acme --privacy zdr --json | jq -c '[.model.route[].vendors[] | {vendor, credential}], .dropped'
bobr resolve --op support.byok --tenant t1 --privacy zdr
```

```text
Set tenant key tk_4jrgwietghuymh2ht5mlqauly4 for acme on fake-k: hint me-1, verified ok, mode fallback.
[{"vendor":"fake-k","credential":"tk_4jrgwietghuymh2ht5mlqauly4"}]
[{"vendor":"fake-k","reason":"zdr: not declared"},{"vendor":"fake-a","reason":"zdr: not declared"}]
error: privacy_unmet: no vendor of model byok-1 meets zdr: fake-k (zdr: not declared), fake-a (zdr: not declared)
```

### The key's mode and the tenant_keys setting

Two things decide whether a tenant's call may reach the operator's key. The first is the key's own mode, the tenant's choice for that vendor. A product shows it as a switch in each integration's settings, "use the operator's key when mine fails", on by default:

| Key mode | When the tenant's key fails (or its circuit is open) |
| -- | -- |
| `fallback` (default) | The call moves on to the operator's entries of the same model's route, in route order, on the operator's keys (another vendor that serves the model included). The operator pays for that attempt, and the call is marked `fell_back`. A model that none of the operator's vendors serves has no fallback: the call ends with the tenant key's error |
| `exclusive` | The call ends with 502 `tenant_key_rejected`: the tenant's key or an error |

Set it with the key (`--mode`). A set without `--mode` keeps the mode of the key it replaces. Change it on a live key with `bobr tenant-key mode <tenant> <vendor> fallback|exclusive` (route `PATCH /admin/v1/tenants/{tenant}/keys/{vendor}` with `{mode}`, MCP tool `tenant_key_mode`): same id, one audited change.

Give `acme` a key the vendor refuses, in `exclusive` mode, clear `fake-a`'s request log, and call twice. The first call reaches `fake-k` and is refused; the second finds the key's circuit open and does not reach the vendor. `fake-a` gets nothing, and another tenant's call still runs on the operator's key:

```sh
TENANT_VENDOR_KEY=acme-dead
printf '%s' "$TENANT_VENDOR_KEY" | bobr tenant-key set acme fake-k --value - --no-verify --mode exclusive
curl -s -X POST "$FAKE_A/_fake/reset" > /dev/null
ask -H 'X-Bobr-Operation: support.byok' -H 'X-Bobr-Tenant: acme'
ask -H 'X-Bobr-Operation: support.byok' -H 'X-Bobr-Tenant: acme'
curl -s "$FAKE_A/_fake/requests?path=/v1/chat/completions" | jq .count
ask -H 'X-Bobr-Operation: support.byok' -H 'X-Bobr-Tenant: t1'
curl -s "$FAKE_K/_fake/requests?path=/v1/chat/completions" | jq -r '.requests[-1].headers.Authorization'
sleep 1
bobr tenant-key list acme
```

```text
Set tenant key tk_s2ls377gixfbfwtmeykezrzlsq for acme on fake-k: hint dead, verified unverified, mode exclusive.
HTTP/1.1 502 Bad Gateway
X-Bobr-Model: byok-1
X-Bobr-Payer: tenant
X-Bobr-Vendor: fake-k
{"error":{"message":"the tenant's key for fake-k was refused by the vendor (auth)","type":"server_error","param":null,"code":"tenant_key_rejected"}}
HTTP/1.1 502 Bad Gateway
X-Bobr-Model: byok-1
X-Bobr-Payer: tenant
X-Bobr-Vendor: fake-k
{"error":{"message":"the tenant's key for fake-k was refused by the vendor (circuit_open)","type":"server_error","param":null,"code":"tenant_key_rejected"}}
0
HTTP/1.1 200 OK
X-Bobr-Model: byok-1
X-Bobr-Payer: operator
X-Bobr-Vendor: fake-k
Bearer op-k
TENANT  VENDOR  ID                             HINT  VERIFIED    MODE       CREATED               LAST_OK  LAST_ERROR                         CALLS_30D
acme    fake-k  tk_s2ls377gixfbfwtmeykezrzlsq  dead  unverified  exclusive  2026-11-25T23:47:50Z  -        circuit_open 2026-11-25T23:47:50Z  2
```

The mode is the tenant's choice, so a `change` key cannot switch it. As admin, switch it to `fallback`: the next call skips the open circuit and runs on the operator's key, marked as fallen back:

```sh
BOBR_KEY=$CHANGE_KEY bobr tenant-key mode acme fake-k fallback --note "acme turned fallback on" --on-behalf-of OPS-4
bobr tenant-key mode acme fake-k fallback --note "acme turned fallback on"
ask -H 'X-Bobr-Operation: support.byok' -H 'X-Bobr-Tenant: acme'
sleep 1
bobr calls list --op support.byok --tenant acme --limit 2 --json | jq -c '.calls[] | {attempt, status, error_kind, payer, fell_back}'
```

```text
error: forbidden: setting a tenant key, changing its mode or revoking it needs the admin role or the tenant_keys grant
Tenant key tk_s2ls377gixfbfwtmeykezrzlsq for acme on fake-k is now in mode fallback.
HTTP/1.1 200 OK
X-Bobr-Fell-Back: true
X-Bobr-Model: byok-1
X-Bobr-Payer: operator
X-Bobr-Vendor: fake-k
{"attempt":2,"status":"ok","error_kind":null,"payer":"operator","fell_back":true}
{"attempt":1,"status":"error","error_kind":"circuit_open","payer":"tenant","fell_back":null}
```

The second thing is the operation's setting `tenant_keys`, on a project, group, operation, variant or override (`--tenant-keys use|required|off`):

| Setting | The tenant has a live key for a vendor in the route | It has none |
| -- | -- | -- |
| `use` (default) | The tenant-key entries first, in route order; then the whole operator route when every tenant key in the route is `fallback`. When one is `exclusive`, nothing more: the operator's entries are dropped with "operator key not used: tenant has its own key" | The route as is, on the operator's keys |
| `required` | Only the tenant-key entries, whatever their mode | 400 `tenant_key_required` |
| `off` | The route as is: tenant keys are ignored | The route as is |

Setting `tenant_keys` needs `change`. To require a customer's own key on every call, add an override for that tenant with no operation and `--tenant-keys required`. A pick of an `own_key` model behaves as `required` for that call, whatever the setting and the key's mode. A call for a tenant with a key has `no_direct_fallback`, like a privacy call.

A tenant key never changes a call's config hash: bobr hashes the route as it would run on the operator's keys, so a key, its rotation or its claims never split a config. In a [batch job](cli.md#batch-jobs), a vendor batch runs on the operator's key. So a row whose call runs only on the tenant's own key (an `exclusive` key, or `required`) never goes to a vendor batch: the plan puts it on sync with the note `privacy_unmet`. With every key in the route in `fallback` mode, the row may go to a vendor batch, which the operator pays for.

```sh
BOBR_KEY=$CHANGE_KEY bobr op set support.byok --tenant-keys required --note "support.byok runs only on customer keys" --on-behalf-of OPS-4
ask -H 'X-Bobr-Operation: support.byok' -H 'X-Bobr-Tenant: t1'
bobr resolve --op support.byok --tenant acme | tail -3
```

```text
operation support.byok is now version 2 (change 39)
HTTP/1.1 400 Bad Request
{"error":{"message":"operation support.byok requires the tenant's own key, and the tenant has none for fake-k, fake-a","type":"invalid_request_error","param":null,"code":"tenant_key_required"}}
vendors fake-k
dropped fake-k: operator key not used: tenant has its own key
dropped fake-a: operator key not used: tenant has its own key
```

Give `acme` a working key again. It keeps the mode of the key it replaces:

```sh
TENANT_VENDOR_KEY=acme-2
printf '%s' "$TENANT_VENDOR_KEY" | bobr tenant-key set acme fake-k --value -
ask -H 'X-Bobr-Operation: support.byok' -H 'X-Bobr-Tenant: acme'
```

```text
Set tenant key tk_6t6baf2zw7vsrz6ldo35yxljni for acme on fake-k: hint me-2, verified ok, mode fallback.
HTTP/1.1 200 OK
X-Bobr-Model: byok-1
X-Bobr-Payer: tenant
X-Bobr-Vendor: fake-k
```

### Who paid

Each row has `payer` (`operator` or `tenant`) and `tenant_key_id`, and so does each attempt of the native answer. A non-streamed answer has `X-Bobr-Payer`. A streamed one leaves it out, because its headers go out before any attempt ends. The cost is still priced from the price table, so spend splits by payer:

```sh
sleep 1   # the ledger trails the call above by a moment
bobr calls list --payer tenant
bobr spend --by payer --op support.byok --json | jq -c '.rows[] | {key, calls, cost_usd, errors}'
bobr spend --by tenant --payer tenant --json | jq -c '.rows[] | {key, calls}'
```

```text
STARTED               OPERATION     MODEL   VENDOR  STATUS  IN  OUT  COST
2026-11-25T23:47:56Z  support.byok  byok-1  fake-k  ok      12  5    0.000022
2026-11-25T23:47:52Z  support.byok  byok-1  fake-k  error   0   0    0
2026-11-25T23:47:50Z  support.byok  byok-1  fake-k  error   0   0    0
2026-11-25T23:47:50Z  support.byok  byok-1  fake-k  error   0   0    0
2026-11-25T23:47:47Z  support.byok  byok-1  fake-k  ok      12  5    0.000022
{"key":"operator","calls":3,"cost_usd":0.000044,"errors":1}
{"key":"tenant","calls":5,"cost_usd":0.000044,"errors":3}
{"key":"acme","calls":5}
```

### When a tenant's key fails

The breaker and the account circuit are kept per credential. An `auth` or `billing` answer on a tenant's key opens the circuit for that key only: the operator's key and every other tenant keep working on that vendor, as `t1`'s call above did. When nothing follows the tenant's key (an `exclusive` key, or `required`), the call ends with 502 `tenant_key_rejected` and a fixed message, "the tenant's key for fake-k was refused by the vendor (auth)". It is never retried on the operator's key. While that account circuit is open, the next call answers the same code without reaching the vendor (the row's error kind is `circuit_open`, and the message ends in `(circuit_open)`). After the cool-down, one call probes the key.

A breaker that server errors or timeouts opened on a tenant's key is the vendor's trouble, not the key's: while it is open, the call answers 503 `circuit_open` with `Retry-After`, retryable, as on the operator's key.

bobr never disables a key by itself. A key that cannot be read (a bad sealed value, a missing master key) fails that attempt with `server_error`, "bobr: the tenant key could not be read", and then follows the key's mode and the operation's setting. Telling the tenant that its key failed is the product's job: it reads key health from `bobr tenant-key list` or its route, `GET /admin/v1/tenants/{tenant}/keys`.

To stop a tenant's calls on a key, revoke it. Once the revoke answers, no call that starts after it runs on the key, on any bobr process on the same database, with no wait for a registry poll, as long as the database answers: each process holds the tenant keys in memory, and before a call runs on one, it checks that key against the database. The call goes where it would go if the tenant had no key for that vendor, as on the process that answered the revoke: with `tenant_keys` `use`, on the operator's key, whatever the key's mode was; with `required`, refused. A key that `bobr tenant-key set` replaced stops on every process at once the same way, and the next call runs on the new key, with its mode, never on the operator's key. The process that answers a revoke or a replace drops the old key from its memory before it reloads, with the new key in its place after a replace, so it never uses the old key again, even when that reload fails.

What the revoke cannot stop, and what an outage changes:

- **A call already running.** An attempt already sent on the key runs to its end. A later attempt the call was still to make on the key, such as a retry or one waiting in a pool's queue, is not sent once its process knows of the revoke or the replace: at once on the process that answered it or that has checked the key since, else at its next registry poll, within a few seconds. That attempt fails with `server_error`, "bobr: the tenant key was revoked", and the call follows the key's mode, as the call resolved it: a `fallback` key moves it to the operator's entries. An `exclusive` key ends it with that server error, by design: the tenant chose that its calls never run on the operator's key, so bobr sends the rest of that call on neither the revoked key nor the operator's. The client can retry; a call that starts after the revoke goes where the revoke sends it.
- **A database that does not answer.** When the check fails, or the database does not answer it within a second, the call runs on the keys its process holds, so an outage does not stop calls, the process logs a warning at most once a minute, and for the next 2 seconds it makes no check. A key the process has found revoked is never used again, outage or not, and a new key it has found in a replaced key's place stays, even when a registry reload that read the database before the replace lands later. A key revoked on another process that this one has not checked since can still serve calls here until a check answers again ([Two processes on one database](run/two-processes.md#how-the-two-work-on-one-database)).

Here `support.byok` requires a tenant key, so `acme`'s next call is refused:

```sh
bobr tenant-key revoke acme fake-k --note "acme closed its fake-k account"
bobr tenant-key list acme
ask -H 'X-Bobr-Operation: support.byok' -H 'X-Bobr-Tenant: acme'
bobr audit list --kind tenant_key --limit 2
```

```text
Revoked tenant key tk_6t6baf2zw7vsrz6ldo35yxljni for acme on fake-k.
no tenant keys
HTTP/1.1 400 Bad Request
{"error":{"message":"operation support.byok requires the tenant's own key, and the tenant has none for fake-k, fake-a","type":"invalid_request_error","param":null,"code":"tenant_key_required"}}
ID  WHEN                  KIND        NAME         VERSION  ACTOR  NOTE
41  2026-11-25T23:47:58Z  tenant_key  acme/fake-k  6        admin  acme closed its fake-k account
40  2026-11-25T23:47:56Z  tenant_key  acme/fake-k  5        admin  -
next page: --cursor 40
```

## Keys bound to a tenant

A product that lets each customer call bobr from its own servers hands out one key per customer, bound to that customer's tenant:

```sh
ACME_APP_KEY=$(bobr key create acme-app --role call --tenant acme --grant tenant_keys --note "acme calls bobr from its own servers" --json | jq -r .key)
```

This key calls only as tenant `acme`: a call with no tenant gets `acme`, and a call for another tenant is 403 `forbidden`. It sets keys and picks only for `acme`. It reaches only the call routes, `GET /v1/models`, `GET /admin/v1/resolve`, the budget check (`GET /admin/v1/budget-check`, for its own tenant), the picks routes and its own tenant's key routes; every other route is 403, `/mcp` and `POST /v1/ledger/calls` included. Grants go only on `call` and `change` keys, and only an admin creates keys.

```sh
printf '%s' "$TENANT_VENDOR_KEY" | BOBR_KEY=$ACME_APP_KEY bobr tenant-key set beta fake-k --value -
printf '%s' "$TENANT_VENDOR_KEY" | BOBR_KEY=$ACME_APP_KEY bobr tenant-key set acme fake-k --value - --mode exclusive --note "acme connected fake-k"
BOBR_KEY=$ACME_APP_KEY bobr pick set --op support.pickable --model alt-1 --note "acme prefers alt-1"
CALL_KEY=$ACME_APP_KEY ask -H 'X-Bobr-Operation: support.byok'
CALL_KEY=$ACME_APP_KEY ask -H 'X-Bobr-Operation: support.byok' -H 'X-Bobr-Tenant: other'
curl -sS -X POST "$BOBR_URL/v1/ledger/calls" -H "Authorization: Bearer $ACME_APP_KEY" -d '{}'
sleep 1
bobr calls list --op support.byok --limit 2 --json | jq -c '.calls[] | {tenant, caller, status}'
```

```text
error: forbidden: this key may act only for the tenant it is bound to
Set tenant key tk_64frrwoetsyql7ewy4g4jptxxi for acme on fake-k: hint me-2, verified ok, mode exclusive.
Set pick: operation support.pickable, tenant acme picks alt-1.
HTTP/1.1 200 OK
X-Bobr-Model: byok-1
X-Bobr-Payer: tenant
X-Bobr-Vendor: fake-k
HTTP/1.1 403 Forbidden
{"error":{"message":"this key may act only for the tenant it is bound to","type":"invalid_request_error","param":null,"code":"forbidden"}}
{"error":{"code":"forbidden","message":"a key bound to a tenant may not use this route"}}
{"tenant":"acme","caller":"acme-app","status":"refused"}
{"tenant":"acme","caller":"acme-app","status":"ok"}
```

The refused call is recorded for `acme`, the key's tenant, never for the tenant it named.

## Operations only admins change

The project setting `admin_only` lists operation and group names, each a valid object name, at most 200. A name that matches nothing is allowed, so an operation can be locked before it exists. Every settings write needs `admin`. Set it with a patch, and clear it with `{"admin_only": null}`:

```sh
bobr set settings project --patch '{"admin_only": ["support.private"]}' --note "only admins change support.private"
```

Below `admin`, a write (put, patch, delete, revert, and each object of `bobr apply`) answers 403 `forbidden`, with a message that names the object and the setting, when it touches:

- a listed operation, or an operation whose group is listed, before or after the write;
- a listed group;
- an override that reaches a listed operation: it names a listed operation, an operation in a listed group, a listed group, or a group that holds a listed operation, before or after the write;
- while the list is not empty, any override that names no operation and no group, since it applies to every operation.

```sh
BOBR_KEY=$CHANGE_KEY bobr op set support.private --privacy zdr,no-training --note "add no-training" --on-behalf-of OPS-4
BOBR_KEY=$CHANGE_KEY bobr override add t3-small --tenant t3 --model small-1 --note "t3 runs small-1" --on-behalf-of OPS-4
BOBR_KEY=$CHANGE_KEY bobr override add t3-support --tenant t3 --group support --model small-1 --note "t3 runs small-1" --on-behalf-of OPS-4
BOBR_KEY=$CHANGE_KEY bobr op set support.mixed --privacy no-training --note "support.mixed never trains" --on-behalf-of OPS-4
```

```text
error: forbidden: operation support.private is admin-only (project setting admin_only)
error: forbidden: override t3-small applies to every operation, and the project has admin-only operations (project setting admin_only)
error: forbidden: override t3-support reaches group support, which holds admin-only operation support.private (project setting admin_only)
operation support.mixed is now version 2 (change 46)
```

It does not lock the model and vendor objects an operation names: vendor writes already need `admin`, and a model write is the model's owner's call. Nor does it lock a group because it holds a listed operation: a `change` key may still edit group `support`, and `support.private` inherits each setting it does not set itself. To lock what an operation inherits, list its group too, or set those fields on the operation. Clear it when you are done:

```sh
bobr set settings project --patch '{"admin_only": null}' --note "unlock support.private"
```

## Deleting a tenant's data

When a customer leaves, or asks for its data to be erased, an admin deletes everything its tenant owns in the project. Count it first with `--dry-run`, then delete it with a note that says why:

```sh
bobr tenant delete acme --dry-run
bobr tenant delete acme --note "acme closed its account" --on-behalf-of OPS-9
```

```text
Would delete the data of tenant acme:
  calls            3
  captures         4
  scores           5
  traces           1
  spans            2
  tenant_keys      1
  picks            1
Deleted the data of tenant acme (change 52):
  calls            3
  captures         4
  scores           5
  traces           1
  spans            2
  tenant_keys      1
  picks            1
```

The delete is `DELETE /admin/v1/tenants/{tenant}/data`, and `--json` prints its answer: the tenant, `dry_run`, the `change_id`, `counts`, which holds every kind below with its count, 0 included, and on a real run `complete` and `remaining` (below). To keep the tenant's ledger rows as usage records, add `--keep-usage` ([Keeping the usage](#keeping-the-usage)). What a tenant owns, every query held to the project and the tenant:

| Kind | What goes |
| -- | -- |
| Ledger rows | every attempt of its calls (`calls.tenant`), with their captured text, prompt-prefix records and eval verdicts, and the scores, label items and eval results on them. The hourly rollups and trace summaries they were summed in are computed again without them |
| Traces | a trace whose summary, a span or a call names the tenant, and none of which names another tenant, goes whole, as `bobr traces delete` deletes one: spans, comments, media, scores, label items, eval results and text. Of a trace that also holds another tenant's spans or calls, only the tenant's own spans (with their text, media, scores and comments) and calls go |
| Sessions | the scores, comments, label items and eval results on a session one of its calls or traces carries, when nothing of another tenant carries it: no call, trace or span, and no result of an eval run another tenant's import named. Session ids are the app's own strings, so two tenants can share one; such a session stays, and a result of another tenant's import never goes with a session. Each batch decides it again, so a session another tenant joins while the delete runs stays |
| Imported feedback | the eval runs an import tagged with the tenant (`bobr eval import --tenant`), the runs made from them, their results, and the scores and label items on those results |
| Rows that name it | A/B outcomes, prompt archive versions, archived A/B experiments with their readouts and assignments, stored picks, tenant keys (live and revoked) and response cache entries |
| Batch rows | its rows of [batch jobs](cli.md#batch-jobs) (`batch_rows.tenant`), with their request and result: those that have ended (succeeded, failed or canceled), and those still queued, which it cancels first so the job never sends them, as a job's cancel does. Their bytes come off the job's stored bytes, and the job's counts move the queued ones to canceled; its other counts, its total and its totals stay, since they hold no one's content. A row still running stays until it ends: its vendor batch may still answer it. So does every row of the tenant in a job with a vendor batch that has not ended (one still running, cancelled early or abandoned), until that batch ends, and at most 7 days and 6 hours after it was sent: a billed answer that comes late is recorded against its row. Of those rows, the ones that have ended lose their request and result at once, and their bytes come off the job's; a later run of the delete takes the rest of each. A queued row of such a job is still canceled |

The tenant's keys and picks go first, before any data: its next call runs on the operator's key, or is refused if its operation needs the tenant's own key, on every process at once. Some things stay, since no column ties them to one tenant: eval cases made from its calls, eval runs that name no tenant (only their results on the tenant's calls, traces and sessions go), keys bound to the tenant (revoke them with `bobr key revoke`), and A/B reports already stored. A call that comes in after the delete starts the tenant's data again.

To finish a tenant, stop its traffic and revoke the keys bound to it, wait a minute so queued captures and SDK span exports land, then delete. The order matters: a capture is written off the call path, up to 30 seconds after its call, and one that lands after the delete removed its call has nothing left that ties it to the tenant, so no later delete finds it. The delete's last step looks for what of the tenant is left: ledger rows, its spans in traces not summed up yet, eval runs that name it, its tenant keys, picks, cache entries and batch rows. `complete` is true when it found none of those. A batch row still running, or a row of a job with a vendor batch that has not ended, keeps it false: run the delete again once those have ended. It does not look at captures, trace summaries, or spans of traces summed up since they came. When it is false, `remaining` counts what came in while the delete ran, and the CLI prints it: stop what still sends and run the delete again until it answers `complete`. An eval result or label item written on the tenant's calls after the delete started can stay.

Budgets count a call when it is written, so the deleted spend stays in a budget's counter until a recount: the daily check finds the counter above the ledger and recounts, and `bobr budget recount` does it now ([Budgets](budgets.md)). The hourly rollups are computed again without the deleted rows, so spend and analytics drop for those hours.

It runs in batches, each its own short transaction that reads and deletes its rows by an index or by id: a large tenant cannot time it out. The batches that delete data take no project lock, so captures and cache fills of other tenants never wait for them; a batch of traces locks only those traces. Only the first transaction (the started change, the keys and picks) and the last (the cache purge and the done change) take the project's change lock, as every change does, for one short transaction each. Once started it runs to its end, even if the client goes away. Run it again and it deletes nothing and counts 0; after an error it deletes what is left. A dry run only reads: it counts each kind by the rules the delete deletes by, each count in a read-only transaction of its own, takes none of the delete's locks and writes nothing. Its counts are what a delete started then would remove. It still reads every kind of a large tenant, for seconds, so run it off-peak.

Each delete writes `tenant_deletion` changes named by the tenant, with who ran it, for whom and why: one with `"stage": "started"` before anything is deleted, and one with `"stage": "done"`, the counts, `"remaining"` and `"complete"` (true when nothing of the tenant was left) at the end. A delete that keeps usage says `"keep": "usage"` on each. A delete that stops on an error writes one with `"stage": "stopped"`, `"complete": false` and what it deleted. The done and stopped changes name their run's started change in `"started_change"`, so overlapping runs and reruns pair up. A started change with neither after it means the process stopped mid-run: run the delete again. `bobr audit list --kind tenant_deletion` lists them. The cache purge also writes a `cache` change named `tenant:<tenant>`. None can be reverted.

To delete only the feedback of one conversation, delete a session's scores. It deletes the scores on the session itself (when nothing of another tenant carries it, as above), on the tenant's calls in the session, and on the session's traces that are the tenant's alone; a trace whose summary puts it in another session is that session's, so its scores stay. It also deletes the session's results in the runs an import tagged with the tenant, and in the runs made from them, with their scores and label items: a result's output is the conversation's text. Calls and traces stay:

```sh
bobr tenant delete-session-scores acme chat-42 --note "acme user asked to remove their ratings"
```

```text
Deleted 2 scores of session chat-42 of tenant acme (change 53).
```

It is `DELETE /admin/v1/tenants/{tenant}/sessions/{session}/scores`, in one transaction, and writes a `tenant_deletion` change that names the session. Its dry run only reads. An import names each result's session with a json mapping's `session_id` ([Evals](evals.md)); the results of an import without one carry no session, so they go only with the whole tenant.

Both need an `admin` key, or a `call` or `change` key with the grant `tenant_data`, and a note, unless `--dry-run`. The grant lets the backend that erases a customer on request do it without an admin key. The delete removes the tenant's own vendor keys too, so a key with the grant can also remove those. A key bound to a tenant cannot carry the grant (`bobr key create` refuses it with 400) and reaches neither route, whatever grant it has, so a tenant cannot delete its own or another tenant's data. Both are CLI only, never MCP tools: deleting a customer's data cannot be undone, so it is a step a person or a backend takes, never an agent.

### Keeping the usage

A deployment that bills or limits by the ledger needs the tenant's spend to stay after its data is erased: its month-to-date usage, the budgets and quotas that counted it, and the cost history. `--keep-usage` (`keep=usage` on the route) keeps the tenant's ledger rows as usage records, with only the numbers, and deletes everything else as above:

```sh
bobr tenant delete acme --keep-usage --dry-run
bobr tenant delete acme --keep-usage --note "acme asked to be erased; keep its usage for billing"
```

```text
Would delete the data of tenant acme, keeping its usage rows:
  kept_calls       3
  captures         4
  scores           5
  traces           1
  spans            2
  tenant_keys      1
  picks            1
```

Every row of the tenant stays, and every column that can hold the tenant's content or point at it is cleared. What hangs on the rows still goes: their captured text, prompt-prefix records, verdicts, and the scores, label items and eval results on them. No hour is marked dirty for the kept rows and no column the hourly rollups group by is cleared, so the spend report, budgets, quotas, capacity, the usage sums, the hourly rollups and the ledger's list and sums answer the same totals for the tenant after the delete as before it, now or computed again later.

| Columns | Kept or cleared | Why |
| -- | -- | -- |
| `id`, `call_id`, `attempt` | kept | bobr's own ids: the row's key, which keeps a replayed write from storing the row twice, and the call that spend and budgets count once |
| `project`, `tenant`, `started_at` | kept | whose usage it is and when: every spend, budget, quota and limit read selects by them |
| `operation`, `grp`, `variant`, `type`, `model`, `model_version`, `family`, `catalog_model`, `vendor`, `vendor_model`, `tier`, `fell_back`, `lane`, `job_id` | kept | what ran and on which route: the keys of spend, budgets, capacity, the rollups and the usage sums. `job_id` is bobr's id of a batch job |
| `status`, `error_kind`, `http_status`, `finish_reason` | kept | the outcome, as fixed values: failed attempts, rate limits and wasted cost |
| `input_tokens`, `cache_read_tokens`, `cache_write_tokens`, `cache_write_long_tokens`, `reasoning_tokens`, `output_tokens`, `audio_input_tokens`, `image_input_tokens`, `audio_output_tokens`, `image_output_tokens`, `units`, `unit_kind`, `units_counted`, `dimensions` | kept | the usage that is billed and limited |
| `cost_usd`, `vendor_cost_usd`, `cost_source`, `saved_usd` | kept | the cost, where it came from, and what a cache hit saved |
| `latency_ms`, `ttft_ms`, `stream` | kept | numbers the rollups and capacity read |
| `cache_status`, `cache_reason`, `cache_plan_id` | kept | what the response and prompt caches did, as bobr's values and ids; the cache stats read them |
| `cache_hit_of` | kept when it holds a call id, else cleared to `''` | on a cache hit, bobr's id of the call whose answer was served, from which the cache stats sum the time saved; any other text, which only an app's posted row can hold, goes |
| `thinking_asked`, `thinking_sent`, `thinking_caller`, `schema_mode` | kept | fixed levels and modes the request asked for |
| `prompt_name`, `prompt_version`, `config_hash`, `picked`, `budget_action`, `budget_name`, `left_out` | kept | the registry's names of a prompt, a model and a budget, and bobr's own text, which prompt stats and budgets read |
| `caller`, `payer`, `trusted`, `source` | kept | who made and paid for the call: budgets and quotas match on `caller` and `payer`, and `trusted` and `source` decide what counts |
| `run` | kept | the eval run or climb the call belongs to, as the operator tags it in `X-Bobr-Run`: spend by run, the rollups' tagged split and the usage sums, which count production traffic (an empty `run`) only, read it |
| `privacy`, `privacy_met`, `sensitive` | kept | the call's privacy requirement and flags, which still guard what is shown of the row |
| `session_id` | cleared to `''` | the app's session: an end user's conversation |
| `trace_id`, `parent_span_id` | cleared to `''` | the link to the trace and the caller's span, whose text goes |
| `entity`, `unit_key` | cleared to `''` | the app's ids of an end user or account (`X-Bobr-Entity`, `X-Bobr-Unit`) |
| `external_id` | cleared to null | the app's own id of a row it posted, or an exported span's trace and span ids |
| `error_message` | cleared to `''` | the vendor's message, which can echo the request |
| `has_capture` | cleared to false | the call's text goes |
| `tenant_key_id` | cleared to `''` | the tenant key the attempt went out with, which the delete removes, or any text an app posted; only the key health check reads it, by the ids of live keys, and no spend, budget or quota groups by it |
| `usage_raw` | cleared to null | the vendor's usage object as sent, or any object an app posted; the tokens are in their own columns and no read sums it |
| `facts` | cleared, but for the keys `bridge` and `declined`, with no value | the adapter's facts, such as a voice or a language, or any an app posted; the usage sums read only whether those two keys are there |
| `experiment` | cleared to `''` | the A/B experiment the call was drawn for. With its unit and its outcomes gone, a kept call would count in its arm as a unit of its own with no outcome, and skew the arm's rates; with no experiment it leaves the A/B reports, as a deleted row does |
| `variant_forced` | set to true | marks the call as one whose variant was not drawn, which no A/B read counts, so it also leaves the A/B planner's baseline, which reads calls in any experiment or none. `variant` stays, so spend by variant is unchanged |

The answer says `"keep": "usage"`, on a dry run too, and `counts.kept_calls` counts the kept rows; `counts.calls` is 0. An older bobr ignores `keep` and deletes the rows, so a client that must keep usage checks that a dry run echoes `"keep": "usage"` before it deletes. Any other value of `keep` is refused with 400. `complete` is true when nothing of the tenant is left but its kept usage rows: `remaining.calls` counts the tenant's rows that still hold content, such as a call written after the delete passed its time. Each run reads every one of the tenant's rows, so a rerun deletes what landed on them since, such as a capture that was queued, keeps the same rows, deletes nothing else, and rewrites no row.

What changes is only what read the cleared columns: the tenant's rows no longer show in a session, a trace or a text search, and the A/B reports and the A/B planner no longer count them, exactly as after a delete without `keep`. Spend by experiment moves those rows to no experiment (the `''` key), while every total, spend by any other key and the spend total included, stays the same. Another tenant's trace that held the tenant's spans or calls is summed again without them. A row an app posts again after the delete, with a kept row's old `external_id`, is stored as a second row, since that id is gone, and spend then counts both: an app that posts rows should not post a deleted tenant's rows again.

On a row an app posts (`POST /v1/ledger/calls`, or an admin import), `caller`, `run`, `prompt_name`, `job_id`, `budget_name`, `picked`, `family`, `catalog_model`, `vendor_model`, `config_hash`, `cache_reason` and `privacy` are text the app chose. `keep=usage` keeps them, since spend, budgets and quotas group by them, so an app should never put an end user's text in them.

The clearing update writes columns that `calls` indexes (`session_id`, `trace_id`, `external_id`, `tenant_key_id`, `experiment`), so each kept row writes new entries in every index of `calls` and leaves a dead row version for vacuum to remove. For a tenant with millions of rows, run the delete off-peak.

With or without `--keep-usage`, the delete also reads every batch row of the project's jobs to find the tenant's, since `batch_rows` has no index on the tenant: once to delete them, one job at a time so it holds one job's row keys at most, and once more to count what is left (a dry run reads them once). It takes no lock while it reads, but in a project with millions of batch rows each read takes seconds to minutes of I/O, so run the delete off-peak there. The fix is an index on `batch_rows (tenant, job_id, seq)`, which bobr does not have yet.

## Roles

| What | Role |
| -- | -- |
| A call with a pick or a privacy requirement | `call` |
| Set, list or delete a stored pick | `call` |
| Add or narrow a requirement, edit an allow-list (agents included), set `tenant_keys` | `change` |
| Remove or widen a requirement, any route-entry claim, a vendor's claims, `admin_only` and what it locks | `admin` |
| Set or revoke a tenant key, or change its mode | `admin`, or a key with the grant `tenant_keys` |
| Delete a tenant's data, or the scores of one of its sessions | `admin`, or a key with the grant `tenant_data`; never a key bound to a tenant |
| List tenant keys | `read`, or a key bound to that tenant |

An agent over MCP goes through the same server checks ([MCP server](mcp.md)): the client decides nothing. Every write tool also takes an optional `note` that says why, as `--note` does on the CLI. Here the `change` key stores a pick for `t4` over MCP, on standard input:

```sh
pick_over_mcp() {
  echo '{"jsonrpc": "2.0", "id": 1, "method": "tools/call", "params": {"name": "pick_set", "arguments": '"$1"', "_meta": {"io.modelcontextprotocol/protocolVersion": "2026-07-28", "io.modelcontextprotocol/clientCapabilities": {}}}}' |
    BOBR_KEY=$CHANGE_KEY bobr mcp | jq -c '.result.content[0].text | fromjson | .error // {kind: .change.kind, name: .change.name}'
}
pick_over_mcp '{"op": "support.pickable", "tenant": "t4", "model": "small-1", "note": "t4 asked for small-1"}'
```

```text
{"kind":"pick","name":"operation=support.pickable tenant=t4"}
```

## Errors

| `error.code` | HTTP | When | CLI exit |
| -- | -- | -- | -- |
| `privacy_unmet` | 400 | no vendor of the route meets the call's requirement | 5 |
| `pick_not_allowed` | 400 | the pick is not in the effective allow-list | 5 |
| `tenant_key_required` | 400 | the call must run on the tenant's own key, and it has none | 5 |
| `tenant_key_rejected` | 502 | the tenant's key was refused (`auth`, `billing`) or the circuit such an answer opened is open, and nothing follows it | 6 |
| `invalid` | 400 | a bad `X-Bobr-Privacy` or `X-Bobr-Pick`, a claim without evidence, a write that leaves a requirement unmet, a key the vendor refused | 5 |
| `forbidden` | 403 | a loosening below `admin`, `admin_only`, a tenant-bound key outside its tenant or routes | 5 |
| `conflict` | 409 | a cap: stored picks, live tenant keys, a key's size | 5 |

The SDKs treat the first four as final: never retried, never sent directly to a vendor.

## From an app

The TypeScript and C# SDKs send `pick` and `privacy` as call options and read `payer` and `privacy` from the answer. See "Picks, privacy and tenant keys" in the [TypeScript SDK](../sdk/typescript/README.md#picks-privacy-and-tenant-keys) and the [C# SDK](../sdk/csharp/README.md#picks-privacy-and-tenant-keys).

## In the app

The Tenants screen (`#/tenants`) lists every tenant seen in the last 30 days or holding a key, a stored pick or a quota, with its spend split by who paid, its quota, its keys (and how many fail) and its picks (and how many are stale). A tenant's page shows its quota, which an admin sets or removes there, and its keys with their claims and health, and lets an admin or a user with the grant `tenant_keys` revoke a key or switch its mode; it never sets a key. The Vendors screen shows each vendor's privacy claims as badges, and an admin edits them. An operation's page has a "Privacy and picks" card with the requirement in words and the level that sets each part, the allow-list, the `tenant_keys` setting and the vendors that qualify (the privacy check), which a `change` user edits. In Calls, a row paid by a tenant's key and a stale pick are marked, and an opened call says its privacy requirement and whether it was met.
