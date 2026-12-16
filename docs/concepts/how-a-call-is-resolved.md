---
test: demo
---

# How a call is resolved

Before each call, bobr merges the settings of every level that applies to it, from the project defaults down to the overrides for one tenant, into one resolved config: the model, its vendors and the settings the call runs with. This page gives the order, the merge rules, and the headers that tell your app what ran.

## The order

The settings of one call merge from the widest level to the narrowest:

1. the project defaults (the project settings' `defaults`);
2. the operation's group;
3. the operation;
4. the variant the call runs (see [Operations, groups and variants](operations-groups-and-variants.md));
5. the overrides that match the call, from the widest to the narrowest.

A field a narrower level sets replaces the wider one whole: a group's `cache` policy is not merged field by field with the operation's, the operation's replaces it. A field a level leaves unset keeps the wider one's. One more rule: a level that sets a different `model` and no `vendors` drops the vendor order it inherited, because that order belonged to the other model. And a `privacy` requirement only ever narrows, so a narrower level cannot drop a wider one's.

The model a request names counts only for an operation bobr does not know yet, or one still in the group `unsorted`: then it comes right after the group. For any other operation the registry decides: a request's `model` counts only when no level sets one.

See what a call of `support.triage` would run with:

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

## Overrides

An override applies settings to one tenant or one entity, or to both, as the call names them in `X-Bobr-Tenant` and `X-Bobr-Entity`. It targets one operation, one group, or, with neither, every operation of the project. Pin tenant `t1` to `small-2` on `support.triage`:

```sh test
bobr override add pin-t1 --tenant t1 --op support.triage --model small-2 --note "docs: pin one tenant"
```

```text output
override pin-t1 is now version 1 (change <any>)
warn: thinking_level: override pin-t1 takes thinking low from operation support.triage, but model small-2 has no thinking control: no level is sent
```

The override takes its level from the operation, `low`, which `small-2` does not have: the write saves and warns that no level is sent ([Thinking levels](thinking-levels.md#a-level-the-model-does-not-have)). Its calls now resolve to `small-2`, and every other tenant's stay on `small-1`:

```sh test
bobr resolve --op support.triage --tenant t1
bobr resolve --op support.triage --tenant t2 | grep '^model'
```

```text output
operation support.triage
group support
variant default
model small-2 (version <any>)
thinking low
max tokens (not set)
config hash <any>
vendors fake-a
model small-1 (version <any>)
```

When several overrides match a call, the narrower one wins: an entity's beats a tenant's, both together beat either, and for the same tenant and entity an operation's beats a group's, which beats one across the project. `bobr override list` shows them all, and `bobr override delete` removes one (a change you can revert, like every other).

## The resolved config

The result is a resolved config: the merged settings, the model with its effective route, each route vendor's endpoint, and a config hash, the first 16 hex characters of its SHA-256. Two calls with the same hash ran with the same config, and any change to the resolved config, a new model version included, gives a new hash. Every row in the [ledger](the-ledger.md) records the hash of the config it ran with, so you can tell which calls ran before a change and which after. `bobr resolve --json` prints the whole config; SDKs read the same config from `GET /admin/v1/resolve` (see [When the gateway is down](when-the-gateway-is-down.md)).

## What ran

Every answer of the gateway tells your app what ran, in its headers:

| Header | What it holds |
| -- | -- |
| `X-Bobr-Call-Id` | the call's id, to look it up with `bobr calls show` |
| `X-Bobr-Vendor` | the vendor that answered |
| `X-Bobr-Model` | bobr's name of the model that ran |
| `X-Bobr-Variant` | the variant that ran |
| `X-Bobr-Cost` | the cost in USD; absent on a streamed answer, whose headers go out before the cost is known |
| `X-Bobr-Fell-Back` | `true` when the call took more than one attempt: an earlier one failed, and a later one, on another vendor or the same one again, answered |

A call as tenant `t1`:

```sh test
curl -sS -D - -o /dev/null "$BOBR_URL/v1/chat/completions" \
  -H "Authorization: Bearer $BOBR_KEY" -H "Content-Type: application/json" \
  -H "X-Bobr-Operation: support.triage" -H "X-Bobr-Tenant: t1" \
  -d '{"messages": [{"role": "user", "content": "I was charged twice this month."}]}' |
  tr -d '\r' | grep -E '^X-Bobr-(Call-Id|Cost|Model|Variant|Vendor):'
```

```text output
X-Bobr-Call-Id: <any>
X-Bobr-Cost: <any>
X-Bobr-Model: small-2
X-Bobr-Variant: default
X-Bobr-Vendor: fake-a
```

When the registry's thinking level replaces a different one the request asked for, the answer also carries `X-Bobr-Thinking-Override`, with both levels.

## Former names

When an operation, a model or a prompt is renamed ([Renames](renames.md)), calls and prompt reads that still use the old name keep working: they run on the current name, and the answer carries `X-Bobr-Renamed: operation support.reply is now support.answer`, one value for each former name the request used. A former model name takes an `@level` suffix as the current one does. The ledger, the budgets and the cache see the current name, and a former operation name is never registered again as a new operation. A name a live object holds always means that object: a former name counts only while no live object of its kind has it. Other kinds, such as groups and vendors, never answer to a former name in a call; the picks routes take a group's former name as they take an operation's ([Stored picks](../tenancy.md#stored-picks)).

`GET /admin/v1/objects/{kind}/{name}` and the list of a kind show each object's `former_names`. A read of a former name answers 404 and names what it was renamed to.

Right after a rename the response cache starts cold for that operation or model, a session pinned to a vendor is pinned again once, and the call's config hash changes, so eval results are not reused across the rename: each of them is keyed by the name.

## Next

- [Pin a tenant](../recipes/pin-a-tenant.md): an override for one customer, step by step.
- [Models, vendors and routes](models-vendors-and-routes.md): what the gateway does with the route it resolved.
