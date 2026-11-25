---
test: demo
---

# Operations, groups and variants

An operation is one named kind of AI call your app makes, like `support.triage`, and the registry holds its model and settings so your code does not. A group holds operations that share owners and settings, and variants split one operation's traffic between configs.

## Operations

Your app names the operation of each call in the `X-Bobr-Operation` header. The operation says:

- its group;
- its type: `chat`, `embedding`, `rerank`, `transcription`, `speech`, `image`, `video`, `ocr`, `evaluation` or `external`;
- whether it is `sensitive`: bobr then stores none of its text (see [Capture, sensitive and zero-retention calls](capture-and-sensitive-calls.md));
- its settings;
- its variants.

```sh test
bobr op show support.triage
```

```text output
operation support.triage, version <any>, updated by admin at <any>
{
  "group": "support",
  "type": "chat",
  "settings": {
    "model": "small-1",
    "thinking": "low"
  }
}
```

The `bobr op show`, `bobr op add` and `bobr op set` commands are the short forms for operations. The generic commands work on every kind of registry object, operations included: `bobr get operation support.triage` shows one, `bobr list operation` lists them, and `bobr set`, `bobr delete` and `bobr revert` change them.

## Settings

The settings are what a call runs with: `model`, `vendors` (the vendor order), `thinking`, `max_tokens`, `temperature`, `prompt`, `cache` and `capture`, plus `flex`, `privacy`, `picks` and `tenant_keys` for the features that use them. The project defaults, a group, an operation, a variant and an override can each set any of them, and the narrowest level that sets a field wins: [How a call is resolved](how-a-call-is-resolved.md) has the rules.

## Groups

A group holds operations that share owners and settings: `support` holds `support.triage`, and a setting on `support` applies to each of its operations that does not set it itself.

A call that names an operation bobr does not know still runs, on the model its request names (or the project default when it names none), and bobr registers the operation under the group `unsorted` with no settings. Until someone gives it a group and a model, each call keeps the model it asks for.

```sh test
curl -sS -o /dev/null "$BOBR_URL/v1/chat/completions" \
  -H "Authorization: Bearer $BOBR_KEY" -H "Content-Type: application/json" \
  -H "X-Bobr-Operation: support.summarize" \
  -d '{"model": "tiny-1", "messages": [{"role": "user", "content": "Sum up this ticket."}]}'
bobr list operation
```

```text output
NAME<any>
support.summarize<any>gateway
support.triage<any>admin
```

The gateway wrote `support.summarize`, and its change row says "registered by the first call that named it". A call with a run tag (`X-Bobr-Run`, for tests and evals) registers nothing, so an eval never adds operations.

## Variants

An operation with no variants has one, `default`, at weight 100. More variants split its traffic by weight: two at 50 each are an even A/B test. A variant has its own settings, which apply over the operation's.

bobr picks a variant for each call by weighted rendezvous hashing of the call's unit key, `X-Bobr-Unit` (a user or an account id, say). One unit gets the same variant on every call as long as the weights stay, and a weight change moves units only into or out of the variant whose weight changed. A call with no unit key gets a new draw each time. A variant at weight 0 gets no traffic from the draw.

Add a candidate variant, `cand-1`, that thinks harder, at weight 0:

```sh test
bobr apply examples/demo/cand-1.yaml --reason "docs: add a candidate"
```

```text output
updated operation support.triage to version <any> (change <any>)
  variants[0].name: (none) -> "default"
  variants[0].weight: (none) -> 100
  variants[1].name: (none) -> "cand-1"
  variants[1].settings.thinking: (none) -> "high"
  variants[1].weight: (none) -> 0
```

```sh test
bobr op show support.triage
```

```text output
operation support.triage, version <any>, updated by admin at <any>
{
  "group": "support",
  "type": "chat",
  "settings": {
    "model": "small-1",
    "thinking": "low"
  },
  "variants": [
    {
      "name": "default",
      "weight": 100
    },
    {
      "name": "cand-1",
      "weight": 0,
      "settings": {
        "thinking": "high"
      }
    }
  ]
}
```

Every unit still draws `default`:

```sh test
bobr resolve --op support.triage --unit user-42 --json | jq -r .variant
```

```text output
default
```

A caller can name a variant in `X-Bobr-Variant`. bobr runs that variant whatever its weight, weight 0 included, and says which variant ran in the `X-Bobr-Variant` answer header:

```sh test
curl -sS -D - -o /dev/null "$BOBR_URL/v1/chat/completions" \
  -H "Authorization: Bearer $BOBR_KEY" -H "Content-Type: application/json" \
  -H "X-Bobr-Operation: support.triage" -H "X-Bobr-Variant: cand-1" \
  -d '{"messages": [{"role": "user", "content": "I was charged twice this month."}]}' |
  tr -d '\r' | grep -i '^x-bobr-variant:'
```

```text output
X-Bobr-Variant: cand-1
```

Its row in the ledger carries `variant_forced` true, so a report can keep forced calls apart from drawn ones. The ledger writes the row a moment after the answer, so this waits for it:

```sh test
for i in 1 2 3 4 5 6 7 8 9 10; do
  row=$(bobr calls list --op support.triage --limit 1 --json | jq -c '.calls[0] // empty')
  [ -n "$row" ] && break
  sleep 0.5
done
echo "$row" | jq -r '.variant, .variant_forced'
```

```text output
cand-1
true
```

So you can try a candidate on inputs you choose before it gets any live traffic.

## Next

- [How a call is resolved](how-a-call-is-resolved.md): how the levels' settings merge into one config.
- [Switch a model safely](../recipes/switch-a-model-safely.md): move an operation to a new model step by step.
