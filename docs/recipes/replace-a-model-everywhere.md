---
test: demo
---

# Replace a model everywhere

Move every place that names a model to another model in one step: the operations that run it, their variants and overrides, group and project defaults, budget rules, rate limits, pick lists, families and judges. bobr compares the two models, lists each place with a checkbox, proposes a thinking level where the old one does not exist on the new model, and applies the move all at once, as one change set that undoes in one step when it changes two or more objects. The old model stays, unused, so you can switch back.

To move one operation with a canary first, use [Upgrade a model](upgrade-a-model.md). Use this page once the choice is made and every place should follow.

## You need

The demo stack of the [quickstart](../quickstart.md) with its app open at `$BOBR_URL`, signed in with the role `change` or `admin`, such as the demo's admin key (`.bobr-demo/admin.key`). From a checkout of the repo:

```sh test setup
make build
export PATH="$PWD/bin:$PATH"
scripts/demo.sh up &&
  export BOBR_URL=http://127.0.0.1:8080 BOBR_KEY=$(cat .bobr-demo/admin.key) BOBR_FAKE_URL=http://127.0.0.1:9901
```

The demo runs `support.triage` on `small-1` with thinking `low`. This page shows what moving it to `small-2`, which has no thinking levels, would write, and changes nothing.

## 1. See where a model is used

A model's page has a Used by card: every place that names the model, grouped by what holds it (Operations, Variants, Group defaults, Project settings, Overrides, Budgets, Rate limits, Families, Judges, Suites, Experiments, Models, Alerts), each group's first 14 rows, then `Show N more`. Each row ends in how that place uses the model, such as "default for its operations" or "switches to it when spent". A group or project default says which operations take their model from it, as in "`support.triage` takes its model from here." The pages of a vendor, an operation, a prompt and a judge have the same card for what names them.

`bobr refs` lists the same places from a shell. Both read the route `GET /admin/v1/objects/{kind}/{name}/references`:

```sh test
bobr refs model small-1
```

```text output
OBJECT                    FIELD  ID
operation support.triage  model  operation/support.triage#/settings/model
```

## 2. Open Replace

Replace is a page of its own (`#/replace`), and it needs the role `change`. Three ways lead there:

- `Replace everywhere`, under More in the header of a model's page;
- Models: tick one or more models, then `Replace with...` in the bar;
- the inbox's `Review switch`, on a model that is retiring, gone from its vendor or has a newer version. A newer version comes chosen as the new model, and so does a retiring model's successor when the project has it ([The inbox](../inbox.md)).

## 3. Pick the new model

The first card, Replace with, picks the new model: one in the project, or a new name. Until you pick one, steps 2 and 3 wait, greyed: step 2 lists every place that names the old model, each with what it is ("Default for its operations", "Switched to when the budget runs out"), and step 3's Apply is off, with "Pick a model first." beside it. It then compares the old and the new on price per 1M tokens (every price its route bills, as a range when they differ), context (its catalog identity's when the model sets none), thinking levels and vendors by tier, and marks what is the same; a fact neither side knows is never marked the same. When the new model is not in the project yet, bobr adds it with the old one's route, limits and price settings, and asks each vendor whose id for the old model was the old model's own name for the new name: give another id on the model's page if a vendor calls it something else. The card says which vendors before anything is written. `Duplicate` on a model's page makes such a copy on its own, under the name you give it.

## 4. Choose the places

The second card, What changes, lists every place that names the old model, by what holds it (Operations, Variants, Overrides, Budgets, Rate limits, Judges, Group defaults, Project default, Families), each row with a checkbox, where the place names the model, and the model now and after. Every place starts ticked but two kinds: an operation that takes its model from a group or project default, which moves with that default (tick it to give it the new model as its own), and a place the new model cannot take, whose row says why. Untick a place to leave it on the old model.

Where a place's thinking level does not exist on the new model, its row says what bobr proposes, with a picker of the new model's levels when it has any. A place whose own vendor order the new model's route lacks is flagged on its row, as in "Its vendor order leaves out `fake-b`".

## 5. Apply and undo

The third card, Apply, sums up the move: the model it adds, if any, the places it points at the new model, and that the old model stays. Under it come the server's warnings, under Thinking levels the model lacks and bobr warns, and `What each object becomes` unfolds the server's dry run object by object. Add a note if you like, then apply (the button counts the changes, as in `Apply 3 changes`): every place moves, or none does. Apply writes what the preview showed: when a place changed since the preview, it writes nothing and the page reads the places again. When the server would refuse the move, a red line under the note starts `Cannot apply:` and says why, and Apply stays off. One such case is an operation left out that takes its model from a default you move, when its own vendor order names a vendor the new model is not routed to: its row says so, and you tick it too, so it keeps only the vendors that fit, or untick its default.

The page then says how many changes were applied, with `See calls on the new model`. A move that changed two or more objects is one change set: the page offers `Undo all N`, as in `Undo all 2`, and links to its one entry in Settings > History, and the undo first lists what it puts back, as in History, then moves every place back in one step. A move that changed only one object, as on the demo, is a plain change, not a change set: the page names the object whose history holds it and offers no Undo, and `bobr audit revert <change id>` puts it back.

Replace never deletes the old model: it stays in the project, unused, so you can switch back. Delete it from Models once nothing needs it.

## The same from a shell

`bobr model replace` takes the same choices. With `--dry-run` it prints the two models, the places and the notes, and writes nothing. On the demo, `small-2` takes no thinking level, so the operation's `low` is left out:

```sh test
bobr model replace small-1 --with small-2 --dry-run
```

```text output
dry run: replacing small-1 with small-2 would change 1 object; nothing was written
small-1: 1/2 USD per million tokens in/out; context unknown; thinking low, high; vendors fake-a
small-2: 8/16 USD per million tokens in/out; context unknown; thinking none; vendors fake-a
PLACE                                     FIELD  CHANGE  THINKING
operation/support.triage#/settings/model  model  swap    low -> none
note: operation/support.triage#/settings/model: small-2 takes no thinking level: thinking is left out here
```

The first column is each place's id. `--only` with a place id moves only the places you name (without it, every place but the operations that follow a default), and `--thinking` with `<place id>=<level>` writes another level than the proposed one. A `--with` model the project lacks is added as a copy of the first model replaced, so the operation keeps `low`:

```sh test
bobr model replace small-1 --with small-3 --dry-run
```

```text output
dry run: replacing small-1 with small-3 would change 2 objects; nothing was written
small-1: 1/2 USD per million tokens in/out; context unknown; thinking low, high; vendors fake-a
small-3: 1/2 USD per million tokens in/out; context unknown; thinking low, high; vendors fake-a; added as a copy of small-1
PLACE                                     FIELD  CHANGE  THINKING
operation/support.triage#/settings/model  model  swap    low
warn: fake-a is asked for small-3, the new name, in place of small-1: give its id for small-3 as the vendor model if fake-a calls it something else
```

`bobr model duplicate small-1 --to small-3` makes the same copy on its own. Without `--dry-run`, `bobr model replace` writes the changes all at once: two or more as one change set, which `bobr audit undo-set` undoes, and a single one, as on the demo, as a plain change, which `bobr audit revert` undoes.

## See also

- [Upgrade a model](upgrade-a-model.md): move one operation with a canary, then switch.
- [Edit many at once](edit-many-at-once.md): bulk edits, history and undo.
- [Models, vendors and routes](../concepts/models-vendors-and-routes.md): what a model's route holds.
- [Thinking levels](../concepts/thinking-levels.md): which level a model takes, and what a call sends.
