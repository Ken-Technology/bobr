---
test: demo
---

# When the gateway is down

When an SDK cannot reach the bobr gateway, it can call the operation's first vendor directly, with your app's own vendor key, and report the call to the ledger once bobr answers again. This page gives the rules every SDK follows: when it falls back, where the direct call goes, and what it records.

## When the gateway is down

The gateway is down only when a request to bobr gets no HTTP answer (the connection is refused or reset, the name does not resolve, TLS fails), or gets a 502, 503 or 504 answer without an `X-Bobr-Call-Id` header: a proxy in front of bobr answered, or bobr could not check the key because its database is down.

Nothing else counts. An error bobr sent carries `X-Bobr-Call-Id` and is final: bobr already walked the route. A 401 is your key's problem, not an outage. A timeout is never a fallback either, because the gateway may still be calling the vendor. So a call never runs twice, and never bills twice.

## The config an SDK keeps

To call a vendor itself, an SDK needs what bobr would have used: the model, the first vendor of its route, that vendor's endpoint and the settings. It keeps the last config bobr resolved for each operation, tenant, entity and variant, and refreshes it in the background after successful calls, never slowing one down. It reads it from `GET /admin/v1/resolve`, the same config `bobr resolve` shows:

```sh test
bobr resolve --op support.triage
```

```text output
operation support.triage
group support
variant default
model small-1 (version <any>)
thinking low
max tokens (not set)
config hash <any>
vendors fake-a
```

The SDK asks with `fallback=true`, or with `variant=<name>` when the call names a variant. It never sends a unit key, so it gets the operation's stable variant, never the A/B arm one unit drew: an outage runs the config most traffic runs. Any `call` key may read it:

```sh test
curl -sS "$BOBR_URL/admin/v1/resolve?operation=support.triage&type=chat&fallback=true" \
  -H "Authorization: Bearer $BOBR_KEY" |
  jq '{variant, first: .model.route[0].vendors[0], endpoint: .vendors[.model.route[0].vendors[0].vendor]}'
```

```text output
{
  "variant": "default",
  "first": {
    "vendor": "fake-a",
    "vendor_model": "small-1"
  },
  "endpoint": {
    "adapter": "openai",
    "base_url": "<any>/v1"
  }
}
```

The config holds no key, neither bobr's nor a vendor's. With a config file, an SDK writes the configs it holds there after every change (mode 0600), so an app that starts while bobr is down still has them. On Unix it ignores a file that its group or other users may read, write or run, since a planted `base_url` could receive your vendor key.

## The direct call

While the gateway is down, the SDK calls the first vendor of the cached config, `model.route[0].vendors[0]`, with the app's own key for that vendor, and only when every one of these holds:

- it holds a config for the call's operation, tenant, entity and variant;
- the config does not say `no_direct_fallback`: bobr sets it when a rule could not hold outside the gateway: a privacy requirement, an enforced hard budget that can match the call, or a route entry that runs on a tenant's own vendor key;
- the vendor's base URL is `https`, or `http` to a loopback address (`localhost`, `127.0.0.0/8` or `::1`): a vendor key never travels over plain http to another host;
- the vendor uses the `openai` adapter;
- the app holds a key for that vendor.

Otherwise the call fails with `gateway_unreachable` and nothing is sent. The direct call sends the registry's model id for that vendor and the config's settings, which win over the caller's, as they do in the gateway. Its answer says `via` `direct` instead of `gateway`.

## The row it reports

Each direct call queues one ledger row, ok or failed: `source` `ingest`, `trusted` false, priced from the price in the config it ran on. After its next successful answer from bobr, the SDK posts the queue to `POST /v1/ledger/calls`, oldest first, and a row it sends twice is stored once. A failed post keeps the rows queued and never fails a call. With a config file, the queue is kept next to it in `<config path>.queue`, so the rows survive a restart while bobr is down. bobr prices these rows again from its own price table when they arrive ([The ledger](the-ledger.md)).

## In your app

Give the client the keys of the vendors it may call directly and a config file. In TypeScript:

```ts
import { Bobr } from "@bobr-ai/sdk";

const bobr = new Bobr({
  vendorKeys: { "fake-a": process.env.FAKE_A_KEY! },
  configPath: "/var/lib/my-app/bobr-config.json",
});

const res = await bobr.call({
  operation: "support.triage",
  messages: [{ role: "user", content: "I was charged twice this month." }],
});
console.log(res.via); // "gateway", or "direct" while bobr is down
```

In Python:

```python
import os

import bobr

client = bobr.Client(
    vendor_keys={"fake-a": os.environ["FAKE_A_KEY"]},
    config_path="/var/lib/my-app/bobr-config.json",
)
res = client.call("support.triage", [{"role": "user", "content": "I was charged twice this month."}])
print(res.via)  # "gateway", or "direct" while bobr is down
```

The Python, TypeScript and C# SDKs all make the direct call. This block plays an outage in Python: one client resolves the config while bobr is up and writes it to the config file, then a second client on the same file finds bobr down (nothing listens on port 1) and calls the vendor itself. Its row waits in the queue:

```python test
import os
import tempfile

import bobr

config = os.path.join(tempfile.mkdtemp(), "bobr-config.json")
keys = {"fake-a": "sk-demo"}  # the demo's key for its fake vendor
messages = [{"role": "user", "content": "I was charged twice this month."}]

with bobr.Client(vendor_keys=keys, config_path=config) as up:
    print(f"via={up.call('support.triage', messages).via}")

with bobr.Client(url="http://127.0.0.1:1", vendor_keys=keys, config_path=config) as down:
    res = down.call("support.triage", messages)
    print(f"via={res.via} vendor={res.vendor} pending={down.flush()}")
```

```text output
via=gateway
via=direct vendor=fake-a pending=1
```

The [Python SDK](../surfaces/sdk-python.md#when-bobr-is-down) page has the client's options for it.

Give each process its own config path: processes that share one overwrite each other's files. The SDKs' shared test cases prove these rules against a gateway that is down, and the recipe [Survive a gateway outage](../recipes/survive-a-gateway-outage.md) walks through one.

## Next

- [The ledger](the-ledger.md): what happens to the rows an SDK reports.
- [Python SDK](../surfaces/sdk-python.md) and [TypeScript SDK](../surfaces/sdk-typescript.md): every option of the clients.
