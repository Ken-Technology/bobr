---
test: demo
---

# Models, vendors and routes

A vendor is an API bobr calls, and a model is one model identity that one or more vendors serve, with its price and its route: the vendors to try, in order. This page shows how bobr stores them and how the gateway walks a route when a vendor fails.

## Vendors

A vendor says how to reach one API:

- `adapter`: the wire format, `openai` for an OpenAI-compatible API or `anthropic` for Anthropic's;
- `base_url`: where to send requests;
- `key_header`: the header that carries the vendor key, when it is not the adapter's own (`Authorization: Bearer <key>` for `openai`, `x-api-key: <key>` for `anthropic`);
- `headers`: extra headers sent on every request. Any key with `read` can see them, so a vendor key never goes there;
- `key_ref`: the name of the secret that holds the vendor key.

```sh test
bobr get vendor fake-a
```

```text output
vendor fake-a, version <any>, updated by admin at <any>
{
  "adapter": "openai",
  "base_url": "<any>/v1",
  "key_ref": "fake-a"
}
```

The vendor names its key's secret, never the key. An admin stores the key, encrypted, from standard input so it stays out of shell history:

```sh
printf '%s' "$VENDOR_KEY" | bobr vendor key set fake-a --value - --reason "new vendor key"
```

bobr never shows a stored key again. Setting a key is a CLI command only: no MCP tool takes a key, so an agent cannot set or read one.

## Models

A model is one model identity across vendors. Its spec holds:

- `types`: the operation types it serves, such as `chat`;
- `capabilities`: what it can do, such as the thinking levels it accepts;
- `price`: USD per million tokens, for `input`, `output`, `cache_read` and `cache_write` (and a few more, in the [registry reference](../reference/registry.md));
- `route`: the vendors that serve it.

```sh test
bobr get model small-1
```

```text output
model small-1, version <any>, updated by admin at <any>
{
  "types": [
    "chat"
  ],
  "capabilities": {
    "thinking_levels": [
      "low",
      "high"
    ]
  },
  "price": {
    "input": 1,
    "output": 2
  },
  "route": [
    {
      "vendors": [
        {
          "vendor": "fake-a",
          "vendor_model": "small-1"
        }
      ]
    }
  ]
}
```

```sh test
bobr list model
```

```text output
NAME<any>
judge-1<any>
small-1<any>
small-2<any>
tiny-1<any>
```

## Routes

A route is a list of tiers, and each tier a list of vendors. Each route vendor names the `vendor` and its own id for the model, `vendor_model`, since two vendors rarely call one model by the same name. A route vendor can also carry its own `price` (which replaces the model's), `limits` (concurrency, requests and tokens per minute), `timeout_ms` for one attempt, a `weight` that shares a tier's traffic, `on`, its own rule for each failure kind, and `no_temperature`, which drops the call's temperature at this entry (`true`) or keeps it (`false`) whatever the capabilities say. Unset, the entry's `capabilities.no_temperature` decides when the entry sets `capabilities`, else the model's.

A model on two vendors, with a second tier to fall back to, could look like this:

```yaml
kind: model
name: small-1
spec:
  types: [chat]
  price: {input: 1, output: 2}
  route:
    - vendors:
        - {vendor: fake-a, vendor_model: small-1, weight: 3}
        - {vendor: fake-b, vendor_model: acme-small-1, weight: 1, timeout_ms: 20000}
    - vendors:
        - {vendor: fake-c, vendor_model: small-1-latest}
```

The gateway walks the route in order. Inside a tier it draws a vendor it has not tried yet, by weight. When an attempt fails, the failure kind decides what comes next, by the route vendor's `on` rule, else by bobr's defaults:

| Failure kind | Default |
| -- | -- |
| `rate_limit`, `server_error`, `timeout`, `empty_output`, `bad_output`, `billing`, `auth`, `context_length`, `unavailable`, `expired` (a vendor batch ended without answering), and the kinds bobr refuses before sending: `circuit_open`, `limited`, `budget`, `privacy` | try another vendor of the tier, then the next tier |
| `refused`, `bad_request`, `canceled` | stop: another vendor would answer the same |

An `on` rule can also say `retry` (the same vendor again, honoring `Retry-After`) or `next_tier`. Every attempt is its own row in the [ledger](the-ledger.md), and an answer that needed more than one carries `X-Bobr-Fell-Back: true`.

An operation can pick and order vendors of its model's route for itself: the `vendors` setting (`bobr op set support.triage --vendors fake-b,fake-a`) makes the route those vendors, in that order, one per tier, each with its route entry's own vendor model, price and rules. A name that is not in the model's route is refused when you write it.

## Prices

The gateway prices every call from the model's price, or the route vendor's when it has one, at the version of the model the call ran on. A route vendor's price replaces the model's whole, so a model can have no price of its own and still bill every call at its vendors' prices. The web app's model page shows the price each route vendor bills, and a model with no price of its own takes its first route vendor's price on its Price card and the range of its route's prices in the models list. The models list also shows the route's prices for a model whose every route vendor has a price of its own, since no call bills the model's. A price changes only through a registry write, so each change is audited and revertible like any other. `bobr price show` reads the current price and every route vendor's own:

```sh test
bobr price show small-1
```

```text output
model small-1, version <any>
price: input 1, output 2
```

`bobr price set small-1 --input 1.5 --reason "new list price"` writes a new one, and `bobr price history small-1` lists the versions of the model whose price changed, newest first, with who changed it and why:

```sh test
bobr price set small-1 --input 1.5 --source-url https://example.com/prices --as-of 2026-11-01 --reason "docs: a new list price"
bobr price history small-1
```

```text output
model small-1 is now version <any> (change <any>)
version <any>  admin  docs: a new list price
  price: input 1.5, output 2; as of 2026-11-01; source https://example.com/prices
version <any>  admin  demo setup
  price: input 1, output 2
```

## Next

- [How a call is resolved](how-a-call-is-resolved.md): how an operation's settings pick the model and its vendors.
- [Fall back across vendors](../recipes/fall-back-across-vendors.md): a route with a second vendor, step by step.
