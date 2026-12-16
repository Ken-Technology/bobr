---
test: demo
---

# Renames

`bobr rename <kind> <name> <to>` renames an operation, a model, a prompt or a group, and every place that names it, in one change set. The old name of an operation, a model or a prompt keeps answering calls, so the apps that send it keep working while you move them over.

Here a budget names operation `support.triage`, so the rename rewrites the budget too:

```sh test
bobr set budget triage-month --spec '{"match":{"operation":["support.triage"]},"limit":100}' --note "docs: a budget on triage" >/dev/null
bobr rename operation support.triage support.sort --note "docs: clearer name"
```

```text output
renamed operation support.triage to support.sort (change set <any>, 2 changes)
renamed operation support.triage to support.sort at version <any> (change <any>)
updated budget triage-month to version 2 (change <any>)
...
```

`--dry-run` shows the same lines and writes nothing. The route is `POST /admin/v1/objects/{kind}/{name}/rename` with `{"to": "<new name>"}`, and the MCP tool is `rename`.

## What moves with it

- **The object and its history.** Its versions continue under the new name: a rename of `support.triage` at version 3 makes `support.sort` version 4, every earlier change is listed under `support.sort`, and a prompt's pinned versions (`support/greeting@v2` renamed to `support/welcome@v2`) keep working. A prompt's labels move with it.
- **Every place that names it.** Each setting, override, budget, rate limit, family, judge, suite, experiment and pick list that named the old name is rewritten to the new one, each as its own change in the set. `bobr refs <kind> <name>` lists those places before you rename.
- **Budgets keep counting.** A budget that counts the renamed operation, model or group remembers the old name in its `former_names`, so the calls made before the rename still count toward it. A `bucket_limits` entry for the old name, on a budget or rate limit split by that field, moves to the new name. Spend and the calls list follow the rename too.
- **A prompt's lock.** An exact entry for the prompt in the settings' `prompts.locked` moves to the new name. A prefix entry such as `drafts/` stays as it is, so a prompt renamed out of a locked prefix is no longer locked by it.
- **Live state keyed by the name.** Model picks and the operation's active cache plan move to the new name. The call log, spans, captures, eval runs and cached responses keep the name each was written with, and an alert's `where` filter is text that is not rewritten: edit an alert that filters on the old name.

## What answers to the old name

A call or a prompt read that names the old name of an operation, a model or a prompt runs on the renamed object, and the answer says so:

```sh test
curl -sS -D - -o /dev/null "$BOBR_URL/v1/chat/completions" \
  -H "Authorization: Bearer $BOBR_KEY" -H "Content-Type: application/json" \
  -H "X-Bobr-Operation: support.triage" \
  -d '{"messages": [{"role": "user", "content": "I was charged twice this month."}]}' |
  tr -d '\r' | grep -E '^X-Bobr-Renamed:'
```

```text output
X-Bobr-Renamed: operation support.triage is now support.sort
```

The call is recorded under `support.sort`. The old name is never registered again, and no new object may take it while the renamed one exists, not even a family under a model's old name: calls to it run there. To use it for something else, rename the object back, or delete it first.

A rename is refused when the new name is taken: by a live object, by one that was deleted (its history keeps the name), or as a former name of another live object. Renaming an object back to one of its own former names is allowed. A prompt another prompt includes keeps its name until the include changes. A running experiment follows its operation to the new name and keeps running: it still tests the same operation, and every unit stays in its arm.

## Roles

Each write of the rename meets the rule a single write meets ([Roles and the audit trail](roles-and-the-audit-trail.md)). A `change` key may rename an operation, but when the rename rewrites a budget or the project settings, as it does above, the rename needs `admin`. The project setting `admin_only` is checked under both names: below `admin`, nothing moves out of a locked name or into one.

## One-time costs

Right after a rename, the response cache starts cold for that operation or model, a session pinned to a vendor is pinned again once, and the config changes, so eval results are not reused across the rename. Analytics keeps the old name on the hours before the rename until their window passes.

## Undo

To undo a rename, undo its change set: the object is renamed back, with its spec from before, and every place the rename rewrote is written back, in one new change set.

```sh test
set=$(bobr audit sets --limit 1 | awk 'NR == 2 { print $1 }')
bobr audit undo-set "$set" --note "docs: undo the rename" | head -2
```

```text output
undid change set <any> as change set <any> (2 changes)
renamed operation support.sort to support.triage at version <any> (change <any>)
```

A rename made alone, with nothing else naming the object, makes no set: `bobr audit revert <change id>` renames it back. A rename change that belongs to a set cannot be reverted on its own, since that would leave the places it rewrote behind.
