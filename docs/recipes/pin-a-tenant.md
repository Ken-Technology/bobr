---
test: demo
---

# Pin a tenant

Run one customer's calls of an operation on another model, while every other customer stays where they are. An override does it in bobr, so the app sends the same calls as before.

## You need

The demo stack of the [quickstart](../quickstart.md), and curl and jq. From a checkout of the repo:

```sh test setup
make build
export PATH="$PWD/bin:$PATH"
scripts/demo.sh up &&
  export BOBR_URL=http://127.0.0.1:8080 BOBR_KEY=$(cat .bobr-demo/admin.key) BOBR_FAKE_URL=http://127.0.0.1:9901
```

## 1. Add an override for tenant t1

A tenant is the customer a call is for: the app names it in the `X-Bobr-Tenant` header. An override holds settings for one tenant, on one operation here. It takes the same settings flags as `bobr op set`, such as `--model`, `--thinking`, `--max-tokens` and `--temperature`:

```sh test
bobr override add t1-small-2 --tenant t1 --op support.triage --model small-2 --note "t1 needs the bigger model" --on-behalf-of OPS-3
```

```text output
override t1-small-2 is now version <any> (change <any>)
warn: thinking_level: override t1-small-2 takes thinking low from operation support.triage, but model small-2 has no thinking control: no level is sent
```

The override saves. Its warning says what the switch does to thinking: `t1`'s calls still ask for the operation's `low`, and `small-2` has no thinking levels, so it is sent none.

## 2. Resolve with and without the tenant

`bobr resolve` shows what a call would run with, without making one. Tenant `t1` gets `small-2`, and a call with no tenant stays on `small-1`:

```sh test
bobr resolve --op support.triage --tenant t1 --json | jq -r .model_name
bobr resolve --op support.triage --json | jq -r .model_name
```

```text output
small-2
small-1
```

## 3. Check real calls

A call for tenant `t1` runs on `small-2`:

```sh test
curl -sS -D - -o /dev/null "$BOBR_URL/v1/chat/completions" \
  -H "Authorization: Bearer $BOBR_KEY" -H "Content-Type: application/json" \
  -H "X-Bobr-Operation: support.triage" -H "X-Bobr-Tenant: t1" \
  -d '{"model": "small-1", "messages": [{"role": "user", "content": "I was charged twice this month."}]}' |
  grep -i '^x-bobr-model'
```

```text output
X-Bobr-Model: small-2
```

The same call without the tenant runs on `small-1`:

```sh test
curl -sS -D - -o /dev/null "$BOBR_URL/v1/chat/completions" \
  -H "Authorization: Bearer $BOBR_KEY" -H "Content-Type: application/json" \
  -H "X-Bobr-Operation: support.triage" \
  -d '{"model": "small-1", "messages": [{"role": "user", "content": "I was charged twice this month."}]}' |
  grep -i '^x-bobr-model'
```

```text output
X-Bobr-Model: small-1
```

## 4. List the overrides

An override changes calls while the operation itself stays as it was, so when one tenant's calls look different, look here. The list shows each override, whom it applies to and what it sets:

```sh test
bobr override list
```

```text output
NAME        TENANT  ENTITY  APPLIES TO                SETTINGS
t1-small-2  t1              operation support.triage  {"model":"small-2"}
```

An override can be narrower or wider than this one. `--entity` in place of `--tenant` pins the calls that name that entity, the thing a call is about, in the `X-Bobr-Entity` header. `--group` in place of `--op` applies to every operation of the group, and with neither, the override applies across the project.

## Undo

Delete the override, and tenant `t1` is back on `small-1`:

```sh test
bobr override delete t1-small-2 --note "t1 is back on the default"
bobr resolve --op support.triage --tenant t1 --json | jq -r .model_name
```

```text output
override t1-small-2 was deleted (change <any>)
small-1
```

## See also

- [How a call is resolved](../concepts/how-a-call-is-resolved.md): the order in which levels and overrides merge.
- [Switch a model safely](switch-a-model-safely.md): move every tenant at once.
- [Operations, groups and variants](../concepts/operations-groups-and-variants.md): the levels an override sits on.
