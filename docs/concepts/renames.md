---
test: demo
---

# Renames

`bobr rename <kind> <name> <to>` renames an operation, a model, a prompt, a group, a vendor, a budget, an alert, a rate limit, a suite or a judge, and every place that names it, in one change set. The old name of an operation, a model or a prompt keeps answering calls, so the apps that send it keep working while you move them over.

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

## Many at once

`bobr rename-many <kind> --pair <name>=<to>`, with `--pair` once per object, renames many objects of one kind in one change set: each moves as `bobr rename` moves one, an object several of them rewrite is written once, and `bobr audit undo-set` puts every name back in one step. One rename that would be refused refuses them all, and nothing is written.

```sh
bobr rename-many operation --pair support.reply=help.reply --pair support.classify=help.classify --note "help desk names"
```

The route is `POST /admin/v1/renames` with `{"kind": "operation", "renames": [{"from": "support.reply", "to": "help.reply"}, {"from": "support.classify", "to": "help.classify"}]}`, at most 200 pairs, and the MCP tool is `rename_many`. A new name may not be one another rename of the list moves away from: rename in two steps. In the web app, tick rows on a list and pick Rename: Find and Replace with, Add a prefix and Add a suffix give every row its new name, a table shows each old name beside its new one with anything that stops it, and Review changes shows what the server will write. Keys and datasets rename one at a time.

## What moves with it

- **The object and its history.** Its versions continue under the new name: a rename of `support.triage` at version 3 makes `support.sort` version 4, every earlier change is listed under `support.sort`, and a prompt's pinned versions (`support/greeting@v2` renamed to `support/welcome@v2`) keep working. A prompt's labels move with it.
- **Every place that names it.** Each setting, model route, override, budget, rate limit, family, judge, suite, experiment and pick list that named the old name is rewritten to the new one, each as its own change in the set. `bobr refs <kind> <name>` lists those places before you rename.
- **Budgets keep counting.** A budget that counts the renamed operation, model, group or vendor remembers the old name in its `former_names`, so the calls made before the rename still count toward it. A `bucket_limits` entry for the old name, on a budget or rate limit split by that field, moves to the new name. Spend and the calls list follow the rename too, while the renamed object exists: once it is deleted, a new object may take the old name, and its spend is its own.
- **Alert filters.** An alert whose `where` names the renamed operation, model, group, vendor or prompt as an exact value of that key names the new one: `vendor:fake-a` becomes `vendor:fake-c`, and so do `vendor:fake-a,fake-b`, `-vendor:fake-a` and `op:support.reply` for an operation. A prompt's versions follow too: `prompt:support/greeting@3` and `prompt:support/greeting@*`. Other prefix values such as `vendor:fake-*`, and other keys such as `vendor_model:`, stay as written.
- **A prompt's lock.** An exact entry for the prompt in the settings' `prompts.locked` moves to the new name. A prefix entry such as `drafts/` stays as it is, so a prompt renamed out of a locked prefix is no longer locked by it.
- **Live state keyed by the name.** Model picks, the operation's active cache plan, its batch jobs and its eval datasets move to the new name, and the picks routes take an operation's or a group's old name as a call does, saying so in `X-Bobr-Renamed`. The call log, spans, captures, eval runs, verdicts, cached responses, cache predictions, review items and notices keep the name each was written with; the runs list filtered by an operation also lists the runs made under its former names, and shows each under the current name. A model's open price and limits items (a price change, one to a price you set by hand included, and a change to its limits or features) move to its new name, and so do a vendor's open new-model items. Any other open inbox item about a renamed model or vendor is dropped, and the next catalog or vendors run opens it again under the new name if it still finds the change: a newer version, or a catalog price or limit the model still differs from. A vendor rename drops the open price items at that vendor; one about a price you set by hand comes back only at the next change. Applied and dismissed items keep the old name as history.

## What each kind takes with it

- A **vendor** keeps its key: the key stays in the secret its `key_ref` names, and `key_ref` does not change, so `bobr vendor key rotate fake-c` still replaces it there. A vendor with tenant keys that are not revoked cannot be renamed, since each is sealed to the vendor's name: revoke them, rename, and add them again. Its learned capacity, billing holds, imported bills, catalog listings, revoked tenant keys, batches and cache calibrations move to the new name. Budgets that count it remember the old name. The old name answers nothing: a write that names it is refused like any unknown vendor.
- A **budget** keeps its spend. Right after the rename it shows what it had counted, and the recount job counts it again from the ledger under the new name. Names that start with `quota.` belong to quotas, which follow their caller or tenant: a quota's budget cannot be renamed, and no other budget can take such a name.
- An **alert** keeps its state and its event history.
- A **rate limit** is counted in each process. Its counters start empty under the new name, so for up to one minute after the rename it may let through up to one more minute of its `rpm`.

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

In the app, the page of an operation, a model or a vendor says in a toast what a rename from it did: with Undo all when the rename is a change set, or where its Revert is when it is a change made alone. After Undo all or Revert, from that toast or from the page's history, the page follows the object back to its old name. An address that names a former name opens the object under its name now and says so, and the page's Formerly row lists its former names.
