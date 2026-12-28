---
test: none
---

# The inbox

The inbox is one list of what needs a person's decision in a project, and of what bobr did on its own. bobr fills it from what it already tracks: the catalog's review queue, the families that follow the latest version, price changes and new models at your vendors, retirements, failing vendor keys, budgets near their limit, firing alerts, undecided eval gates, judges that need labels, and settings that ask for a thinking level their model does not take. The web app shows it on its Inbox page; the CLI and the MCP tools read and act on the same list.

## What an item says

Each item has:

- `kind` and `group`: what it is about, and the group it shows under (`models`, `vendors`, `spend`, `quality` or `config`).
- `title`: one plain sentence, such as `fake-a lists small-1-1214, and no catalog model matches it.`
- `subject`: the one object it is about, such as a model, a vendor, a family or an alert, and `touches`: what acting on it would change, such as the operations that name a family. A `new_model` item touches nothing: adding the model changes no object that exists.
- `actions`: what you can do with it, the main one first.
- `id`: its key. The id says what changed, so it stays the same while the cause lasts, and a new change gets a new id.

## Kinds

| Kind | Group | Shows when | Actions |
| -- | -- | -- | -- |
| `price_change` | models | a vendor's price for a model in use changed | `apply_price`, `dismiss`, and `follow_price` when a person set the price |
| `new_version` | models | a vendor lists a newer version of a model in use | `review_switch`, `add_model`, `dismiss` |
| `new_model` | vendors | a vendor lists a model it did not list before | `add_model`, `dismiss` |
| `limits_change` | models | a model's context window, max output, tool use or structured output changed | `apply_limits`, `dismiss` |
| `retiring` | models | a model in use retires on a known date | `review_switch`, `dismiss` |
| `gone` | models | a vendor no longer lists a model in use | `review_switch`, `dismiss` |
| `catalog_review` | models | an item of the catalog's [review queue](catalog.md#the-review-queue) is open. An unmatched id is listed only when a route of the project sends it; the rest wait in the review queue and the inbox counts them in one line. An unmatched id a `new_model` or `new_version` item already names is left out. A shared catalog source a guard holds is one item in place of its guard items (see below) | `open`, `dismiss`; a held source's item offers `release_source` first, in the catalog admin project |
| `family_move` | models | a family set to follow the latest version moved on its own in the last 30 days, and is still on what it moved to | `undo` |
| `source_failing` | vendors | a catalog source or a vendor's list keeps failing | `open`, `dismiss` |
| `vendor_key` | vendors | a vendor answers bobr's calls with an authentication error | `open`, `dismiss` |
| `price_drift` | spend | what a vendor reports it charged drifts from its list price | `open`, `dismiss` |
| `budget` | spend | a budget is near or over its limit | `open`, `dismiss` |
| `alert` | quality | an alert is firing | `open`, `dismiss` |
| `eval_gate` | quality | an eval run's gate could not decide | `open`, `dismiss` |
| `judge_labels` | quality | a judge needs more labels before it can gate | `open`, `dismiss` |
| `thinking_level` | config | an operation or override asks for a thinking level its model does not take, as [the mismatch list](concepts/thinking-levels.md#settings-whose-model-lacks-their-level) shows, except a level it only inherits on a model with no thinking control; the title says what calls are sent instead | `fix_levels`, `dismiss` |

The actions above are an open item's. An item bobr applied on its own, or a person applied, offers `undo` in their place when it wrote a change, and keeps `review_switch` when it had it. A dismissed or undone item offers nothing.

The server carries out `apply_price`, `follow_price`, `add_model`, `apply_limits`, `release_source` and `undo` (`POST /admin/v1/inbox/act`) and `dismiss` (`POST /admin/v1/inbox/dismiss`), and the first four on many items at once (`POST /admin/v1/inbox/act-many`). The other three are the web app's: `open` opens the item's subject, `review_switch` opens Replace for the item's model, and `fix_levels` writes the nearest level the model takes in place of the one it lacks (see [Settings whose model lacks their level](concepts/thinking-levels.md#settings-whose-model-lacks-their-level)).

## States

A person sees three states:

- `open`: needs you.
- `auto_applied`: bobr applied it on its own, such as a family that moved to a newer version. The counts show the ones of the last 7 days.
- `dismissed`: a person dismissed it, or bobr did because it no longer applies, such as a price change a newer one replaced. bobr's own dismissal has no `resolved_by`.

The server keeps two more: `applied`, an item a person applied from the inbox, and `undone`, an applied item a person undid.

The counts cover the whole project, whatever `state` and `kind` a list asks for, and so do `review_unrouted`, the number of unmatched ids that wait in the review queue, and `review_unrouted_prices`, the number of held prices there at offers no model of the project uses (see below).

## Where items come from

Items of `price_change`, `new_version`, `new_model` and `limits_change` are stored when bobr detects them. Every other kind is derived: bobr computes it when the inbox is read, from the table that holds its cause (the review queue, the alerts, the budgets, the eval runs and the rest), at most every 20 seconds per project. A derived item shows while its cause lasts and leaves on its own when the cause ends: an alert that stops firing leaves the inbox. When one kind cannot be read, the list names it in `unavailable` and still answers every other kind. A list reads at most the newest 1,000 stored items of the state and kinds it asks for; `truncated` is true when it reached that. Asking for one `kind` lists more of that kind. Derived items are never cut.

A `catalog_review` item is an open item of the review queue, with one rule for an unmatched id (a vendor lists an id no catalog model matches): an unmatched id is listed only when a route of the project sends it, that is, a route entry at that vendor has it as its `vendor_model`. The rest wait in the review queue and the inbox counts them in one line: the list answers `review_unrouted`, how many there are, whatever `state`, `kind` and `limit` it asks for. Nothing routes to those ids, so no call is priced or described by them, and a vendor that lists hundreds of models the project does not use, such as a gateway, does not fill the inbox. Add a route entry that sends one of them and the inbox lists it within 20 seconds. An unmatched id a `new_model` or `new_version` item names is left out and not counted: that item is the one with the action. A `guard` item about one offer's price that a catalog source held (see [Guards](catalog.md#guards)) is listed only when a model of the project uses that offer: a route entry at a vendor bound to the offer's provider sends its id, or the base id of the project's live listing of it. It touches those models and reads like `The catalog source demo held a price: offer demo-a/swift-3 input price would change from $2.40 to $24.00: more than 3x. The catalog keeps the stored price until an admin accepts the new one.` The other held prices wait in the review queue, and the list answers `review_unrouted_prices`, how many there are.

A catalog source a guard holds is one `catalog_review` item, not one item per problem. A shared source is held when its newest run that ended `ok`, `not_modified` or `guarded` ended `guarded` and one of its open guard items holds a run; an item about one offer's price the run went on without, and a warning that a stored price was kept, do not. The item says since when the source has written nothing, how many problems hold it and of which kinds, what its last run would have written and what releasing it does, such as `The demo source has written nothing since 2026-11-24 because 2 problems hold it: 1 about the size of the run and 1 about prices out of range or moved more than 3x.` Its guard items stay open in the review queue, and its `source_failing` item leaves the inbox while it is held. In the catalog admin project it offers `release_source`: an admin there runs the source once without its guards and accepts every open guard item of it, as accepting one of them in the review queue does (see [Guards](catalog.md#guards)). A held price among them is written, and one that can no longer be written, such as a price that run no longer reads, is closed instead, with the reason. When the source has an open held price, the item's last sentence says so. Anyone else there is refused with `forbidden` (`releasing catalog source demo needs the admin role in project acme`). In any other project the item offers only `open` and `dismiss`, and its last sentence names the project whose admin can release it. When that run does not end `ok` or `not_modified`, nothing is accepted and the item stays. A release writes no registry change, so the item it applies offers no `undo`. While its run runs the inbox holds its one write for the project, so the catalog's inbox steps after that run (new prices, limits and versions) skip this project and do their work after the next run. A good run, then a new hold, is a new item.

A `price_drift` item is dated by bobr's first `price.drift` notice about that vendor, model and version in the last 30 days, or 7 days back when there is none, so it keeps its place in the newest-first list.

A `new_version` or `new_model` item closes once a model sends its id at its vendor: bobr dismisses it, as bobr, right after the vendor page, `bobr vendor add-models` or Replace adds that model, and at the next catalog run after any other edit. Until then, `add_model` on it answers `conflict` and names the model that sends the id. An item bobr closed this way opens again at the next catalog run once no model sends the id while the vendor still lists it, as after you undo the add. A `source_failing` item of a source or vendor list that never had a good run is dated by the first run of its failing streak.

## Dismiss and undo

Dismissing hides an item, all or none for up to 200 ids. It changes no config, so it writes no change row and takes no note. A dismissed item does not come back while its id lasts; a new change of the same cause gets a new id and shows. Restoring a dismissed item (`undo: true`, or `bobr inbox dismiss --undo`) opens a stored item again, and lets a derived item show again while its cause lasts. An item bobr closed itself, such as a price change a newer one replaced, cannot be restored: it no longer applies, and a restore answers `conflict`.

The inbox takes one write at a time per project: a dismiss, an action or a bulk apply waits up to 2 seconds for the one before it, then answers `conflict` (`busy: ...`). A dismiss of many items lands all or none, also when the database fails part way.

Acting on an item writes through the audited path, as any change to the registry does: it needs the `change` role (and `admin` where the object routes need it, such as for a locked family), and its change row says who and why. Over the API the note (`X-Bobr-Reason`) is optional on this route: with none, the change says what the action did, such as `apply the new fake-a price to small-1 (from the inbox)`.

- `apply_price` makes the item's new price what calls at its vendor bill on its model. A price a person set stays marked as set by a person. Other vendors' bills never change, and neither does a rate of its own at that vendor: an entry on the batch or flex lane, at a service tier or at fast speed keeps its price, since the new price is the vendor's standard one. Applying automatically does the same.
- `follow_price` does the same and marks the price as the catalog's, so the catalog keeps it current from now on.
- `apply_limits` writes the item's new context window, max output, tool use or structured output onto its model, in one change, such as `apply the new limits of small-1 (from the inbox)`.
- `add_model` adds the model the vendor lists. A newer version copies the model it replaces; its price is marked as copied until a catalog lists one. A new model takes the catalog's price, else the one its vendor's list gives; with neither it has no price until a catalog lists one, and until then its calls are recorded at no cost.
- `undo` reverts what an applied item changed, newest change first, each as a change marked as a revert. For a `family_move`, it moves the family back. An undone item never opens again. One change can apply several items (an automatic price change of one model at two vendors is one change): undoing one of them marks all of them undone. An item whose change was already reverted elsewhere, such as with `POST /admin/v1/changes/{id}/revert`, answers `conflict`: there is nothing to undo. A `family_move` leaves the inbox as soon as its move can no longer be undone (a newer move replaced it, or the family was put back elsewhere), so its undo answers `not_found`. An undo also answers `conflict` when something changed the object after the item's change and was not put back, such as a later price or limits change or a person's edit: writing back what the change replaced would undo that too. The answer names the newer change; undo that one first, or revert the item's change from History to undo both.

Applying many items at once (`POST /admin/v1/inbox/act-many`, up to 200) carries out each item's own action, one of `apply_price`, `follow_price`, `add_model` and `apply_limits`, as one change set: all of them or none, one entry in history and one undo. Every item is checked before anything is written, and two items that change the same object refuse the whole request, naming both. The note, when given, is the set's note and each change's reason. With only one object changed there is no set, and that item's own `undo` reverts it. Undoing the set (`POST /admin/v1/change-sets/{id}/revert`) puts the objects back; the items stay applied and do not come back to Needs you.

## In the web app

This section says what the web app shows of the inbox and what each button does.

The Inbox is the second entry of the sidebar, after Home, with the number of items that need you. The app opens on Home, which lists the three most urgent of them under **Needs you**, with their buttons: what fails now first, then the newest. The Inbox's tabs are **Needs you** (`open`), **Applied automatically** (counted over the last 7 days) and **Dismissed**. The switch under them shows every item (All) or one group at a time (Models, Vendors, Spend, Quality, Config), with a count each. **Add filter**, beside the switch, lists the kinds of the group picked and shows one kind of item; the address keeps it, such as `#/inbox?kind=price_change`, and the model and vendor pages link to the inbox that way. On a phone both are in the sheet that **Filters** opens. An open item whose calls fail now has a red mark, and its last line starts with what fails, in plain words: Calls failing on a refused vendor key, Firing on a firing alert. When the list holds the newest 1,000 stored items, a line under the toolbar says older ones are left out. **Rules** in the header opens Settings > Upstream changes. When a kind cannot be read, a line under the toolbar names it, and the rest still list. On Needs you, when unmatched ids that nothing routes to, or held prices at offers no model of the project uses, wait in the review queue, a line under the list says how many, such as `3 model ids at your vendors match no catalog model. Nothing of yours uses them, so they wait in the review queue.`, with a link to the review queue. Held prices join that line, such as `3 model ids at your vendors match no catalog model, and 2 catalog prices are held back. Nothing of yours uses them, so they wait in the review queue.` The count on the tab and on the switch leaves them out.

Each row says what changed, and on its last line its group and when. When acting on it reaches an object its sentence does not name, the row also says what it touches, such as the operations and groups that use the model. A price change says first, right under its sentence, what the new price changes in a week, such as `$12.24 less a week: last week's 2,904 calls would have cost $48.96 in place of $61.20.` Any other item about a model says, in the same place, how many operations run it and what their calls cost last week. Calls at an entry with a rate of its own, such as a batch price, keep their cost. A row also says when a retirement lands, when a newer version is only a guess from its name, when a price is not confirmed, when a new model has no price yet, and when a price was set by hand.

The buttons on a row are its actions:

- **Use this price**, **Always follow**, **Add model**, **Apply limits** and **Undo** carry out the server's actions, after a dialog that says what changes and takes an optional note. Next to Review switch, Add model reads **Add model only**. The toast that confirms an action has **Undo** when the action wrote a change. After **Add model only**, that toast also has **Review switch**.
- **Review switch** opens Replace with the item's model as the one to replace. A newer version comes chosen: the model bobr added, else its id at the vendor, which Replace adds as a model when you apply. A retirement's successor comes chosen when the project has it as a model; otherwise, as for a vendor that no longer lists an id, you pick the new model there. Nothing moves until you apply it.
- **Fix levels** sets each setting that asks for a thinking level its model lacks to the nearest level the model takes (`none` for a model with no thinking control), one change per object, after a dialog that lists them and takes an optional note.
- **Release**, on a held catalog source's item, runs that source once without its guards and accepts its guard items (a held price that can no longer be written is closed instead), after a dialog that says what its last run would have written, what release does, and that nothing is accepted when the run fails; it takes an optional note. Only an admin of the catalog admin project sees it.
- **Open model**, **Open vendor** and the other Open buttons open the item's subject: the model, the vendor, the operation, the family, the budget, the alert, the judge, the eval run, the review queue (a held source's item opens it at that source's guard items, **See what is held**), or Settings > Upstream changes for a failing source. A row with no other button that leads anywhere gets one.
- **Apply**, on the bar under the list once rows are ticked in Needs you, carries out each ticked item's first action when it is Use this price, Always follow, Add model or Apply limits, as one change set, after a review of what each object becomes and an optional note. The drawer says what each item's action does and names the ticked items it leaves out, those whose first action opens a page, is Fix levels or is Release; Apply is off when it would leave out every one. The toast that confirms it has **Undo**, which undoes the whole set.
- **Dismiss** hides the row. Tick several rows to dismiss them at once; the toast that confirms it has **Undo**, and the Dismissed tab has **Restore**, for one row or the ones ticked. A row bobr closed itself reads **Closed by bobr** and has no Restore.

The buttons that write need the `change` role, and so does Review switch, as Replace does. Someone with only `read` sees the inbox and the Open buttons.

## The CLI and the MCP tools

| Command | MCP tool | What it does |
| -- | -- | -- |
| `bobr inbox list` | `inbox_list` | the counts, then one line per item, newest first; `--state`, `--kind` (repeat for more), `--limit`, `--cursor`; prints a `review queue:` line when unmatched ids that nothing routes to, or held prices at offers no model uses, wait there, and a `cut:` line when the list holds the newest 1,000 stored items |
| `bobr inbox dismiss` | `inbox_dismiss` | dismiss items, all or none; `--id` (repeat for more) and `--undo` to restore |
| `bobr inbox apply <id>` | `inbox_apply` | apply a `price_change` item's new price |
| `bobr inbox follow-price <id>` | `inbox_follow_price` | apply a `price_change` item's new price and let the catalog keep it current; offered when a person set the price |
| `bobr inbox add-model <id>` | `inbox_add_model` | add the model a `new_version` or `new_model` item names |
| `bobr inbox apply-limits <id>` | `inbox_apply_limits` | apply a `limits_change` item's new limits to its model |
| `bobr inbox release <id>` | `inbox_release` | release a held catalog source's item: run the source once without its guards and accept its guard items; `admin` in the catalog admin project |
| `bobr inbox undo <id>` | `inbox_undo` | revert what an applied item changed |

The six commands that act are audited writes: each takes the note flag every write takes, `--on-behalf-of` and `--dry-run`.

```text
$ bobr inbox list
2 need you, 2 applied automatically this week
KIND            TITLE                                                                     ACTIONS               ID
price_change    fake-a lowered the price of small-1: input $3.00 -> $2.40 per 1M tokens.  apply_price, dismiss  price_change:small-1:fake-a:3f9a0c1b2d4e
catalog_review  fake-a lists small-1-1214, and no catalog model matches it.               open, dismiss         catalog_review:12
review queue: 12 unmatched ids that nothing routes to (bobr catalog review list)
```

The routes are `GET /admin/v1/inbox`, `POST /admin/v1/inbox/dismiss`, `POST /admin/v1/inbox/act` and `POST /admin/v1/inbox/act-many`; the API reference has their fields.
