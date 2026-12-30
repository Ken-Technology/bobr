---
test: none
---

# Upstream changes

This page is for the operator who wants bobr to keep up with what vendors and the catalog change: new prices, newer versions, new models, new limits and retirements. It says where bobr reads them, what it does with each kind, how to set that per project and per vendor, and the commands and MCP tools that show it.

## Sources and their status

This section lists where bobr finds upstream changes and how to see that each source works.

| Source | What it can tell |
| -- | -- |
| Each vendor's own model list | The ids it serves: a new id, an id that is gone. Ids only |
| models.dev, LiteLLM | Prices, limits, features and retire dates per model and vendor |
| OpenRouter (off unless an admin turns it on) | The prices of its own offers, and expiry dates |
| Vercel (off unless an admin turns it on) | Release dates and prices, as a cross-check only |
| A catalog file | Your own models, offers and prices |

bobr lists the models of every vendor on the `openai` adapter whose key goes in a header, and of each vendor bound to the catalog that a lister serves: the one named like its adapter (`openai`, `anthropic`), or the one its `catalog.list` names. A vendor on an adapter no lister serves is not listed, even with a `catalog` block, and its list never shows as failing; it opts in with `{"catalog": {"list": "openai"}}` when it serves that list, and `{"catalog": {"list": "off"}}` turns any vendor's list off. [The model catalog](catalog.md#sources) says what each source gives and how often it runs.

`bobr catalog source list` shows each source, how its last run ended and when. Each listed vendor keeps its own status: `bobr catalog source list --json` shows it under the `vendors` source, as `vendors: [{"vendor", "last_run", "last_ok_at", "failures", "last_error", "listed"}]`.

**Check now.** `bobr catalog sync --source vendors` lists every vendor of the project at once; `bobr catalog sync` runs every source that is on. A source runs at most once a minute: a sync sooner answers `limited`.

The web app shows the same under **Where bobr looks** ([In the web app](#in-the-web-app)).

## Rules

This section says what bobr does with each kind of change, and where you set it.

Each kind takes one rule: `ask` (the change waits in the inbox, and nothing changes until a person acts), `auto` (bobr applies it as an audited change and lists it with an undo), or `ignore` (bobr does nothing). A kind no one set is `ask`, in a new project and an old one alike.

| Kind | What changed | What `auto` does |
| -- | -- | -- |
| `price_change` | A vendor's price for a model you send there | Writes the new price for that vendor's route entry only; what calls at other vendors bill stays |
| `new_version` | A vendor lists a newer version of a model you use | Adds the newer version as a model of its own, copied from the one in use with the new id at that vendor, as `bobr vendor add-models --from` does: at the catalog's price, else the old model's, marked not confirmed. [Newer versions](catalog.md#retirement-gone-and-drift) says how bobr finds one |
| `new_model` | A vendor lists an id it did not list before | Adds a model for the id, built from the catalog, as `bobr vendor add-models` without `--from` does |
| `limits_change` | A model's context window or max output, or a feature such as tool use | Writes the new context window and max output, as [Prices and limits kept current](catalog.md#prices-and-limits-kept-current) says. A change of tool use or structured output always asks |

`ignore` on `price_change` leaves the price as it is; on `new_version` and `new_model` it keeps that vendor's newer versions or new ids out of the inbox.

Some things hold whatever the rule:

- A price set by hand always asks, even under `ignore`: when the catalog's price for it moves, the change waits in the inbox.
- An automatic rule never moves an operation to another model. It writes a price or adds a model, and every operation keeps its model.
- Retirements and ids a vendor no longer lists have no rule: they always show.
- The first list bobr reads from a vendor opens no `new_model` item, so turning a vendor on floods nothing. For a gateway vendor, which lists hundreds of ids, set `new_model` to `ignore` for that vendor.

The project's rules are `catalog.upstream` in its settings. A vendor's own `upstream` overrides any kind for changes at that vendor; a kind it leaves out takes the project's rule:

```sh
bobr upstream set price_change auto
bobr upstream set new_model ignore --vendor fake-b
bobr upstream rules
```

```text
SCOPE          PRICE_CHANGE  NEW_VERSION  NEW_MODEL  LIMITS_CHANGE
project        auto          ask          ask        ask
vendor fake-b  -             -            ignore     -
```

A `-` takes the project's rule. `default` removes a setting: `bobr upstream set new_model default --vendor fake-b` gives `fake-b` the project's rule for new models again, and `bobr upstream set price_change default` makes the project ask again. A kind or rule other than these is refused before anything is sent.

Each `upstream set` is one audited merge patch of the settings object or the vendor, so it needs `admin`, takes `--note` (optional), `--on-behalf-of` and `--dry-run`, and shows in the change history. [Upstream rules](catalog.md#upstream-rules) lists which rules the catalog reads today.

The web app sets the same rules in Settings > Upstream changes ([In the web app](#in-the-web-app)).

## Each model's state

This section says how to see which models are behind.

`bobr upstream models` gives each model one state, the first that holds: `retiring` (with its retire date, within 90 days, while something names it, as the inbox lists retirements), `newer_version` (a vendor lists a newer version: its id. It stays after the newer version is added as a model, by bobr or a person, until nothing names this model any more: the operations moved), `price_changed` (a price change waits in the inbox), or `up_to_date`. PRICE says how the price billed for calls at the model's first route entry is kept: `follows` a vendor (the catalog's price, or the price the vendor's list gives), `not confirmed at` a vendor (copied from another model until a catalog lists one), `set by hand`, or `-` (none).

```text
MODEL         STATE          PRICE                    NEWER/RETIRES
large-1       price_changed  follows fake-a           -
small-1       up_to_date     set by hand              -
small-1-1017  newer_version  not confirmed at fake-b  small-1-1214
```

The JSON (`--json`, or `upstream_models`) also gives `vendor`, the vendor of the newer id, and `new_model`, the model that already sends it, if any. `item_id` is the inbox item that waits for a decision, empty once the newer version was added. The web app's model page opens Replace from them ([In the web app](#in-the-web-app)).

`bobr upstream stats` counts, per kind, the inbox items opened or acted on in the last 30 days (SEEN), each once by where it stands now: still waiting for a decision, applied by a person, applied by bobr by itself (AUTO), dismissed by a person, closed by bobr itself because it no longer asks anything (BY_BOBR: a model already sends the id, or a newer change replaced it), or undone. An item opened earlier and dismissed in the window counts too.

```text
Last 30 days:
KIND           SEEN  WAITING  APPLIED  AUTO  DISMISSED  BY_BOBR  UNDONE
price_change   5     1        1        1     1          0        1
new_version    2     0        0        0     0          2        0
new_model      1     0        0        1     0          0        0
limits_change  0     0        0        0     0          0        0
```

## What a vendor lists

This section says how to see a vendor's ids and add models from them.

`bobr vendor models fake-a` lists every id the vendor lists or listed, with the model that sends it there, its status (`new` in its first 7 days, `in_use`, `available`, `price_changed`, `retiring`, `gone`), the catalog's price and its context window. A vendor bobr never listed prints `fake-a has not been listed yet.` An id reads `retiring` when a model something names sends it and the catalog's offer or the vendor's list names a retire date at most 90 days away, past dates included, and `price_changed` while a price change for that model at this vendor waits in the inbox: the rules `bobr upstream models` uses.

```text
ID            MODEL    STATUS  PRICE              CONTEXT
small-1-1017  small-1  in_use  input 1, output 4  128000
small-1-1214  -        new     -                  -
```

A vendor bobr does not list prints why, before any id it listed earlier, and the vendor's page says the same. For fake-b, on the anthropic adapter with no catalog block:

```text
bobr does not list fake-b: it has no catalog block; add one to list it.
```

`bobr vendor add-models fake-a --id small-1-1214` adds a model for an id, built from the catalog: one route entry at the vendor, at the catalog's price, else the price the vendor's list gives. `--from small-1` copies that model instead (its types, capabilities and route), sending the new id at this vendor; another vendor of its route stays only when it lists the same id. `--id` repeats, for up to 50 ids, all added or none; two or more are one change set, one entry in history, which `bobr audit undo-set` undoes in one step; `--name` names the model when there is one `--id`. A price copied from `--from` shows as not confirmed until a catalog lists one:

```text
MODEL         ID            PRICE
small-1-1214  small-1-1214  not confirmed
```

Adding models needs `change`, and takes `--note`, `--on-behalf-of` and `--dry-run`. Adding an id closes the inbox item that offered it; undoing the add opens it again at the next catalog run. An id a model already sends at the vendor is refused: a second model would send the same id.

A vendor's page in the web app shows the same list and adds models from it ([In the web app](#in-the-web-app)).

## In the web app

This section says where the web app shows upstream changes and where you set what bobr does with them.

**Settings > Upstream changes** (`#/upstream`) has three parts:

- **What to do when something changes**: one row per kind (a price change, a newer version, a new model, a change of limits) with Apply automatically, Ask me in the inbox or Ignore, and what bobr saw of that kind in the last 30 days: how many, and how many wait, were applied, applied automatically, dismissed, closed by bobr or undone, as `bobr upstream stats` counts them; a count with a tab in the inbox (waiting, applied automatically, dismissed, closed by bobr) links to that tab, filtered to the kind. A change of rule asks first and takes an optional note. Retirements and models a vendor no longer lists have no rule: they always show. When the project has vendors and none follows catalog prices (none is bound to the catalog, or each bound one has its prices set by hand or ignores price changes), a line under the table says so and links to Models > Vendors.
- **Per vendor**: each vendor's own rules. A cell that follows the project's rule reads Same as project, with that rule in its tooltip; a vendor's own rule reads in full, in a heavier weight. **Edit** sets a vendor's rule for any kind, or puts it back on the project's; for Price changes it also offers By hand. A vendor with no `catalog` block reads Ignored: no catalog price under Price changes, and one set by hand reads By hand, both in the text color: bobr writes no price there and asks nothing, whatever rule the vendor stores.
- **Where bobr looks**: each vendor's own model list, with how many ids it lists and its last check, and each public catalog or file, with what it gives, how often it runs and its last check. A failed check shows its reason, and a vendor whose list failed links to its page. **Check now** on a row runs that source, **Check now** in the Your vendors' lists heading reads every vendor's list at once, and **Check everything now** runs every source that is on. A check asks no note, since it changes no config. An admin of the catalog admin project turns a source on or off with **Turn on** or **Turn off** in the menu at the end of its row, or of the Your vendors' lists heading, after a confirmation with an optional note; it is on or off for every project on the server. A source that is off reads Off under Last check. The snapshot, which loads once, has no menu, and others see none. `bobr catalog source enable` and `disable` do the same ([The model catalog](catalog.md#sources)).

On **Models > Vendors**, tick vendors and pick **Price setting** to give them one rule for price changes at once, hand them back to the project's rule, or set their prices **By hand** (`catalog.prices: manual`): bobr then never writes a catalog price for them and asks nothing. By hand leaves a vendor with no `catalog` block as it is, since it takes no catalog price; picking a rule takes a vendor off By hand.

The inbox's **Rules** button opens this page, and so does an inbox item about a failing source.

The **Models** list has an Upstream column with each model's state: Up to date, Newer version, Price changed, or Retiring with its date (Retired once the date has passed). A model's page says the state beside its name, and a state that needs a look also in an amber line above its Price card, such as "A newer version of `small-1` is out: `small-1-1214` at `fake-b`."; an up to date model's page has no such line. On a newer version, someone with the `change` role gets **Review switch**: it opens Replace from that model to the model that already sends the newer id, or else to the vendor's id, which Replace adds. **Open in inbox** shows while an item waits for a decision, and for a retirement; it opens the inbox on that kind of item.

A model whose price was copied from another model when it was added shows **Price not confirmed** under its price in the list and on its page's Price card, until a catalog's price replaces it.

The **Vendors** list (Models > Vendors) has two columns from the same data. **Your models** counts the project's models whose route names the vendor, in any tier and lane. The count opens the Models list filtered to the vendor. **Last change** is the newest price change, newer version, new model or change of limits bobr saw at the vendor, with how long ago and what became of it: Needs you, Applied, Applied automatically, Dismissed (by a person), Closed by bobr or Undone. A change that waits is a link that opens the inbox on that kind of item, and the row's mark is amber while it waits; when the words after the vendor's name do not say the wait already, the amber mark and Needs you stand before the change. Hover it for the item's sentence. A vendor bobr saw nothing at reads Nothing seen yet. The list reads it from `GET /admin/v1/upstream/vendors` (`read`).

A vendor's page (`#/vendors/<name>`) lists every id the vendor lists, under Models `<vendor>` lists, with the model that sends it, where the project stands with it (New, In use, Available, Price changed, Retiring, Gone), its price and context at the vendor, and when bobr first saw it. The Show switch in the card's header filters it by All, New, Not in this project, In this project or Gone. Tick ids and **Add N to project** makes a model of each: you can name it (blank makes a name from the id) and copy an existing model's route, or copy none to build it from the catalog. **Review changes** lists what Add creates and marks each price that is not confirmed, then **Add model** (or **Add N models**) adds them all or none. A toast after Add says what it made; two or more models are one entry in history, with **Undo all N** in the toast. Its **Prices** card ends with what bobr does when this vendor changes a price, its own rule or the project's, with **Change** (a rule, the project's rule, or By hand), a link to all the rules, and how many of this vendor's price changes wait in the inbox, as a link to the inbox's price changes. A vendor with no `catalog` block, or with its prices set by hand, reads Nothing happens and says why.

When the last checks of a vendor's model list failed, its page says so above that list: how many failed in a row and why, and when the last good one was, with a link to **Where bobr looks**. A refused key reads as such, with its HTTP code; any other HTTP answer reads as a list that could not be read.

Changing a rule needs the `admin` role. The three Check buttons and Add need `change`.

## For coding agents

This section lists the MCP tools, one per command.

| Command | MCP tool | Role |
| -- | -- | -- |
| `bobr upstream models` | `upstream_models` | `read` |
| `bobr upstream stats` | `upstream_stats` | `read` |
| `bobr upstream rules` | `upstream_rules` | `read` |
| `bobr upstream set` | `upstream_set` | `admin` |
| `bobr vendor models` | `vendor_models` | `read` |
| `bobr vendor add-models` | `vendor_add_models` | `change` |

`upstream_rules` answers the rules alone, `{"project": {"price_change": "auto", ...}, "vendors": [{"vendor": "fake-b", "new_model": "ignore"}]}`: the project's rule for every kind, and each vendor with only the kinds it overrides. `bobr upstream rules --json` prints the registry export it reads them from. `vendor_add_models` takes `id` as an array of strings.

Ask a person before you set a rule to `auto`: from then on bobr applies that kind of change by itself.
