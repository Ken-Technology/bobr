---
test: demo
---

# Switch a model safely

Move an operation to another model with a dry run first, a note on the change, a check that calls really moved, and a one-line way back. Your app does not change and does not redeploy.

## You need

The demo stack of the [quickstart](../quickstart.md), and curl and jq. From a checkout of the repo:

```sh test setup
make build
export PATH="$PWD/bin:$PATH"
scripts/demo.sh up &&
  export BOBR_URL=http://127.0.0.1:8080 BOBR_KEY=$(cat .bobr-demo/admin.key) BOBR_FAKE_URL=http://127.0.0.1:9901
```

## 1. Read where the operation is now

Look before you change: the operation's model, and its recent calls with their cost. The demo is fresh, so the list may be empty here; on your own bobr it shows what the switch will touch:

```sh test
bobr op show support.triage --json | jq -r .spec.settings.model
bobr calls list --op support.triage --limit 5
```

```text output
small-1
STARTED<any>COST
...
```

An operation can ask for an eval before its model changes, with its `eval_gate` setting. Read it from the operation, else from its group, else from the project defaults; unset in all three means `off`:

```sh test
gate=$(bobr op show support.triage --json | jq -r '.spec.settings.eval_gate // empty')
group=$(bobr op show support.triage --json | jq -r '.spec.group // empty')
if [ -z "$gate" ] && [ -n "$group" ]; then
  gate=$(bobr get group "$group" --json | jq -r '.spec.settings.eval_gate // empty')
fi
[ -n "$gate" ] || gate=$(bobr get settings --json | jq -r '.spec.defaults.eval_gate // empty')
echo "eval gate: ${gate:-off}"
```

```text output
eval gate: off
```

With `required`, switch only after an eval of the new model passes ([Run an eval](run-an-eval.md)). With `advisory`, an eval is advised and the choice is yours. The demo sets no gate.

## 2. Dry run

`--dry-run` checks the change and shows what it would write, and writes nothing. The change id is 0 because no change was stored. `--note` says why (it is optional), and `--on-behalf-of` names the issue or person you do it for; both go on the change. `small-2` has no thinking levels, so the switch clears the operation's level with `--thinking ''`; without it bobr refuses the switch and names the levels the model has:

```sh test
bobr op set support.triage --model small-2 --thinking '' --note "try small-2 on triage" --on-behalf-of OPS-1 --dry-run --json |
  jq -r '"change \(.change.id): \(.change.before.settings.model) -> \(.object.spec.settings.model)"'
bobr op show support.triage --json | jq -r .spec.settings.model
```

```text output
change 0: small-1 -> small-2
small-1
```

## 3. Switch

The same command without `--dry-run` writes it. Keep the change's id, to find it in the audit trail:

```sh test
change=$(bobr op set support.triage --model small-2 --thinking '' --note "try small-2 on triage" --on-behalf-of OPS-1 --json | jq -r .change.id)
echo "change $change"
```

```text output
change <any>
```

## 4. Check a real call

A config check is not a call. Make one and read the model that served it from the `X-Bobr-Model` header. The body still says `small-1`: the registry decides, not the app.

```sh test
curl -sS -D - -o /dev/null "$BOBR_URL/v1/chat/completions" \
  -H "Authorization: Bearer $BOBR_KEY" -H "Content-Type: application/json" \
  -H "X-Bobr-Operation: support.triage" \
  -d '{"model": "small-1", "messages": [{"role": "user", "content": "I was charged twice this month."}]}' |
  grep -i '^x-bobr-model'
```

```text output
X-Bobr-Model: small-2
```

## 5. Read the audit row

Every change to the config is stored with who made it, when and why. The newest comes first:

```sh test
bobr audit list --kind operation --name support.triage
```

```text output
ID<any>NOTE
<any>try small-2 on triage
<any>demo setup
...
```

## 6. Revert

When the new model does worse, undo the operation's newest change, with a note too. The operation is back on `small-1` for the next call:

```sh test
bobr op revert support.triage --note "small-2 costs too much for triage" --on-behalf-of OPS-1
bobr op show support.triage --json | jq -r .spec.settings.model
```

```text output
operation support.triage is now version <any> (change <any>)
small-1
```

To undo one change by its id, even when it is not the newest, run `bobr audit revert "$change" --note "<why>"` with the id step 3 kept: it writes the object back as it was before that change.

## Undo

Step 6 put the operation back on `small-1`. Nothing else changed.

This recipe moves every call at once. To send a share of the calls to the new model first and compare, see [Upgrade a model](upgrade-a-model.md).

## See also

- [Upgrade a model](upgrade-a-model.md): a canary before the switch.
- [Pin a tenant](pin-a-tenant.md): switch the model for one customer only.
- [Roles and the audit trail](../concepts/roles-and-the-audit-trail.md): who may change what, and how changes are kept.
