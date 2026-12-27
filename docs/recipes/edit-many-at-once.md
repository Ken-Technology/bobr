---
test: demo
---

# Edit many at once

Tick rows in a list of the app, pick an action from the bar at the foot of the list, fill in its drawer, read what the server will write, and apply it as one change set: one entry in history, undone in one step. This page walks through those steps, then lists what each list offers, how rename and quotas work there, and the same edit from a shell.

## You need

The demo stack of the [quickstart](../quickstart.md) with its app open at `$BOBR_URL`, signed in with the demo's admin key (`.bobr-demo/admin.key`). Most lists need the role `change` to tick rows, and Budgets, Tenants and the lists under Agents (Agents, API keys, People) need `admin`; with `read` the lists show no checkboxes. From a checkout of the repo:

```sh test setup
make build
export PATH="$PWD/bin:$PATH"
scripts/demo.sh up &&
  export BOBR_URL=http://127.0.0.1:8080 BOBR_KEY=$(cat .bobr-demo/admin.key) BOBR_FAKE_URL=http://127.0.0.1:9901
```

## 1. Tick the rows

Every list is the same table: a checkbox on each row, one in the header that ticks every row shown, and Shift+click to tick the run of rows from the last one you ticked. On Operations a row with the group's name heads each group's operations, and Shift+click runs across the groups. To tick one group, pick it under Group by in the toolbar and tick the box in the header. On a list with a filter, changing the filter clears what you ticked, so an action only reaches rows you can see.

## 2. Pick an action

With rows ticked, a bar at the foot of the list says how many (`4 selected`) and holds the list's actions, with Delete last, in red, and `Clear`. On Alerts, Tenants and the lists under Agents the bar is above the table. An action that cannot run on what you ticked is greyed, and its reason shows when you point at it: "Rename one at a time" with two keys ticked, or "Only keys have a role" with a person ticked on Agents > People.

## 3. Fill in the drawer

The action opens a drawer named for the action and what you ticked, such as `Change model · 4 operations`, with real fields: a model picker, a number, a choice. In the drawers that edit settings (Edit settings, Set limits) each field starts at "Leave as is", so only the fields you set change, and the rest of each object stays as it is.

## 4. Review what changes

`Review changes` asks the server for a dry run of the whole edit and shows its answer under What changes: each object by name, with a sentence for each field that changes. Under it:

- **Already as asked, left as is** names the objects the edit would not change.
- **Thinking levels the model lacks** lists each place that would ask for a thinking level its model does not have, with what a call sends instead.
- **bobr warns** lists the server's other warnings.

Warnings do not stop the edit. When the server refuses it, the drawer says why and nothing is written: the server's own message, the checks that refused it, or, when someone changed one of the objects after the list read it, a note to close the drawer and start over. `Back` returns to the fields.

## 5. Apply

Add a note for whoever reads the history if you like (`Note (optional)`), then press `Apply 4 changes`. Every change is written, or none is. The drawer closes and a toast says what was done. When the edit changed two or more objects, it adds "One entry in history." and, unless the edit has no undo (below), offers `Undo all 4` in the toast.

## 6. Undo from History

Settings > History (`#/history`) lists the project's changes, newest first, with each bulk edit as one row under its title; `Made by bobr` narrows it to what bobr changed on its own. A press on a row opens it beside the list, with every object's sentences, and `#/history?set=<id>` links to it.

`Undo` first asks the server what the undo would put back and lists it; one button then writes it all, as a new entry. When an object changed after the edit, the dialog names it and offers `Undo anyway`, which puts the objects back as they were before the edit and loses what changed since.

An object's own page lists its changes too. A change made in a bulk edit names the entry it is part of and offers `Undo all N` beside `Revert`, which reverts that one change alone.

Some writes have no one-step undo, and their drawers say so before you apply:

- Revoking a key, rotating a vendor's key, deleting datasets and changing a dataset's description cannot be undone. A description is put back by editing it again.
- A key's role change is changed back by hand, and History shows no Undo for it.
- A key or a dataset is renamed back to undo its rename.

## What each list offers

| List | Actions in the bar | Role |
| -- | -- | -- |
| Operations | Change model, Set thinking, Edit settings (max tokens, temperature, eval gate), Move to group, Rename, Delete | `change` |
| Prompts | Move a label (to each prompt's newest version, or remove it), Rename, Delete | `change` |
| Models | Replace with..., Change vendors, Set limits, Follow vendor prices (or Set by hand), Rename, Delete | `change` |
| Vendors | Set limits (of the models that route to them); Price setting, Rotate key (one vendor at a time), Rename | `change` for Set limits, `admin` for the rest |
| Agents, API keys, People | Set quota; for keys also Change role, Rename, Revoke | `admin` |
| Tenants | Set quota | `admin` |
| Budgets | Edit settings (limit, when it starts over, alert at, when it is spent, cheaper model), Rename, Delete. A quota's budget keeps its name | `admin` |
| Alerts | Edit settings (add or remove a channel, severity, mute, on or off), Rename, Delete | `change` |
| Suites | Edit settings (repeats, spend cap), Rename, Delete | `change` |
| Judges | Edit settings (model, max tokens, temperature), Rename, Delete. A changed judge gets a new version, which starts uncalibrated | `change` |
| Datasets | Edit description (one description for every ticked dataset; empty clears it), Rename (one dataset at a time), Delete. A labels dataset keeps its name and its description, and only an admin deletes one | `change` |

Replace with... opens a page of its own: [Replace a model everywhere](replace-a-model-everywhere.md).

## Rename

Rename takes one object, from the bar with one row ticked, or from the page of an operation, a model or a vendor, or with Rename group on Operations when the list shows one group, or many rows of one list at once: Find and Replace with, a prefix or a suffix, and a table of each new name, applied as one change set with one Undo. Keys and datasets rename one at a time. It changes the name everywhere it is used, in the same step: renaming a model rewrites every operation, override, budget and judge that names it, and the review lists each one. For an operation, a model or a prompt, the old name keeps answering calls, so no caller breaks. Spend and budgets keep counting across the rename: a budget that counts the object remembers its old name, and a key's quota moves with the key. The charts of Monitoring > Dashboards keep the old name on the hours before the rename until their window passes.

A rename that rewrites other objects is one change set and undoes in one step. [Renames](../concepts/renames.md) has the rules, and what answers to the old name.

## Quotas

A quota is a budget limited to one caller (a key, an agent or a person) or one tenant. Tick them on the lists under Agents (Agents, API keys, People) or on Spend > Tenants and choose Set quota: one drawer sets the quota in dollars, per day or per month, the share that alerts, and what happens at the limit (Block calls, Switch to a cheaper model or Only alert), for each one you ticked. Switch to lists the models that answer chat calls, the cheapest first, with their prices. When one has already spent past the alert share of the new quota, the review says so, as in "Already spent $412.06 this month, 82% of the new quota." When one has already spent past the new quota, the review says what starts when you apply, as in "Already spent $4,041.74 this month, over the new quota of $5: once it applies, its calls are refused until the month starts over." A quota past its limit shows in red with what it does. On Tenants it reads Blocking, Switched to a model, or Over, alerting only. On the lists under Agents its line ends in blocked, switched or over, and the cell opens its budget.

Each quota is a budget of its own on Spend > Budgets, and the Quota column of those lists shows how much of it is used. Edit settings on Budgets changes only a quota's limit: its window, alert and action change with Set quota. To remove a quota, tick its rows and choose Remove quota, or use Remove quota on a tenant's page. To see who spends, break Spend > Overview down by Caller (`#/spend?by=caller`). [Budgets](../budgets.md#quotas) has what a quota counts and `bobr quota set`.

## The same from a shell

Each action writes through the admin API, so a script can do the same. A bulk edit is `bobr audit write-set` with the writes as JSON, here the input price of two models. With `--dry-run` it prints what each object would become and writes nothing:

```sh test
bobr audit write-set - --dry-run <<'EOF'
{"title": "Raise two input prices", "writes": [
  {"kind": "model", "name": "tiny-1", "patch": {"price": {"input": 0.12}}},
  {"kind": "model", "name": "judge-1", "patch": {"price": {"input": 1.2}}}
]}
EOF
```

```text output
would update model tiny-1 to version <any>
  price.input: 0.1 -> 0.12
would update model judge-1 to version <any>
  price.input: 1 -> 1.2
dry run: change set "Raise two input prices" would hold 2 changes; nothing was written
```

Without `--dry-run` it writes them as one change set. `bobr audit sets` lists the change sets, `bobr audit undo-set` undoes one, `bobr rename` renames an object, `bobr rename-many` many of one kind, `bobr dataset rename` a dataset, and `bobr quota set` sets quotas. [Roles and the audit trail](../concepts/roles-and-the-audit-trail.md#change-sets) has the details.

## See also

- [Replace a model everywhere](replace-a-model-everywhere.md): move every place that names a model in one step.
- [The app](../surfaces/app.md): each screen and the role it needs.
- [Renames](../concepts/renames.md): what a rename moves, and what answers to the old name.
- [Budgets](../budgets.md): what a budget, and so a quota, counts.
