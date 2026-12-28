---
test: none
---

# The model catalog

This page is for the operator who sets up bobr's model catalog and wants to trust what it does, and for a coding agent before it touches a family. Every name, flag, route, default and message on it is the one the code has. The HTTP contract is [api/openapi.yaml](../api/openapi.yaml).

## Summary

This section says in one paragraph what the catalog and families are.

The catalog is bobr's record of the public facts about AI models: who made each one, when it came out, its limits, and what each vendor charges for it, plus the ids your own vendors serve today, each matched exactly to one of those models. A family names a model line, such as `acme/swift`, and the model of your project that runs it now. When a newer release of that line is out and a vendor already in the route serves it, a family that follows moves the operations that name it to the new release. Nothing moves without a change row, a message that prices the move, and a one-command revert; a move bobr makes by itself says why in the change's note, and a person's move carries the note they give.

## Two layers

This section shows what lives in the shared catalog, what lives in each project's registry, and why they are kept apart.

The catalog holds facts, not config. The registry holds config.

| Layer | Object | What it is | Scope | Example |
| -- | -- | -- | -- | -- |
| Catalog | Catalog model | One identity: lab, family, release date, status, limits, modalities | Server | `acme/swift-3`, family `acme/swift`, released 2026-11-20, `ga` |
| | Offer | One provider's exact id for an identity, with price, limits, thinking levels, status and dates | Server | provider `demo-a`, id `swift-3`, input 3, output 12 USD per million |
| | Catalog family | A lab's product line and size tier, members ordered by release date | Server | `acme/swift`: swift-1, swift-2, swift-3 |
| | Run | One fetch of one source | Server or project | `modelsdev`, run 41, `ok` |
| | Listing | One id one of the project's vendors lists today, and the identity it matched | Project | `fake-a` lists `swift-3` -> `acme/swift-3` |
| Registry | Model | Its `catalog` field names the identity it is; its `family` field names the family object it belongs to | Project | model `swift-3`, catalog `acme/swift-3`, family `swift` |
| | Vendor | Its `catalog` block: which catalog provider it is, how to list it, its id rules, and whether its prices come from the catalog | Project | `fake-a`: provider `demo-a` |
| | Family (kind `family`) | A catalog family, the model it runs now, whether it follows, whether it is locked | Project | `swift`: catalog family `acme/swift`, current `swift-3`, follow `latest` |
| | Catalog source (kind `catalog_source`) | A source's settings: kind, location, on or off, how often | The catalog admin project | `demo`: kind `file`, location `demo.yaml` |
| Records | Move | One family switch, with its predicted and later measured monthly change and its eval runs | Project | `swift`: swift-2 -> swift-3 |
| | Notice | One message to a person | Project | `family.moved` |
| | Review item | Something bobr would not decide alone | Server or project | `unmatched: fake-a/Swift-2` |

The catalog is shared by every project on the server. The registry is per project. Public facts are fetched once. What a project's vendors serve depends on that project's keys, so listings are per project.

Shared catalog config lives in the **catalog admin project**: the project `BOBR_CATALOG_ADMIN_PROJECT` names, else the oldest project. Its `catalog_source` objects are the source settings. A `catalog_source` object in any other project is ignored. Writing one, or accepting or rejecting a review item about shared data (such as a guarded run), needs `admin` in that project. Another project sees a source's mirror URL without its query, where a token may sit.

Catalog rows are not registry objects. Thousands of rows would load into every gateway snapshot, and every sync would write change rows. Only what changes a call goes through the audited registry: a model's price, a family's current model, and the source settings. The gateway never reads the catalog tables on the call path.

## Identities and exact matching

This section says how a vendor's listed id becomes an identity, and why bobr never guesses.

An identity is `<lab>/<model>`, such as `acme/swift-3`. Only a source that knows identities across vendors creates one: models.dev, catalog files, and the seed built from them. LiteLLM, OpenRouter, Vercel and vendor listings never create one. They attach facts to an offer that exists, or leave an id unmatched.

A listed id `L` on vendor `V` matches identity `I` only by one of these rules, tried in this order:

| Rule | Matches when |
| -- | -- |
| Person | `V.catalog.map[L] = I`, set by an admin, and the catalog has `I` |
| Offer | an offer (V's provider, `L`) exists and is linked to `I` (by models.dev's host file `base_model`, a catalog file, or a vendor's own `canonical_id` equal to `I`) |
| Template | one of `V.catalog.templates`, with `I`'s model id in place of `{model}`, gives exactly `L`, `I`'s lab is in the template's `labs`, and exactly one identity renders to `L` (for vendors that serve lab ids verbatim or with a fixed prefix or suffix) |

The listing records the rule that matched as `matched_by`: `person`, `offer` or `template`. A lister may report two ids for one entry: the id the route sends, and the base id the rules match (an Azure-style deployment and its base model). The listing then keeps both, as `vendor_model` and `base_id`.

Ids are compared byte for byte. There is never case folding, edit distance, a dropped date or suffix, dots read as dashes, or a regex family. An id ending in `-latest` (in any case) is refused with reason `moving alias`, because its target changes without notice. The sources skip such entries too: an OpenRouter entry with `alias_target` or an id starting with `~`, and a LiteLLM row with `alias_of`.

An id no rule matches becomes an `unmatched` review item, with reason `no rule matched` (or `moving alias`, or `map names <identity>, which is not in the catalog`). When you list the queue, a loose suggester adds up to three likely identities to each open `unmatched` item that is not a moving alias. It compares ids lower-cased, with dots read as dashes and one trailing date or version stamp dropped (`-2026-06-11`, `-20260611`, `-0611`, `-001`, `-v2`). It ranks identities offered by the vendor's provider first, then the newest release. A suggestion is never a link and is never stored: a person accepts it, and the accept writes `V.catalog.map`.

When two sources link one offer to two identities, the higher-ranked link wins (person, then catalog file, then models.dev, then a vendor's own canonical id) and a `conflict` review item opens. A vendor's canonical id that disagrees with a stored link is the exception: it comes from one project's vendor listing, so the stored link is kept and no item opens, and a server-wide item never shows one project's listing.

Why no near match: a near match bills a call at another model's price and routes it on another model's limits. bobr also never registers a model on the first call that names it. `bobr model import` does that on purpose.

## Sources

This section lists where the catalog's facts come from, how often each source runs, and what a run does and never does.

| Source | Gives | Creates identities | Default | Every | Data license |
| -- | -- | -- | -- | -- | -- |
| `seed` | A snapshot of models.dev and LiteLLM embedded in the binary at release | yes (models.dev part) | on | only into an empty catalog (`bobr catalog source list` shows `1h`, which the seed does not use) | MIT, kept in [NOTICE](../NOTICE) |
| `modelsdev` | `https://models.dev/api.json`: identities, families, offers per host, prices with cache, reasoning levels, status | yes | on | 6 h | MIT |
| `litellm` | `https://raw.githubusercontent.com/BerriAI/litellm/main/model_prices_and_context_window.json`: deprecation date, successor, limits, cross-checks | no | on | 6 h | MIT (never anything under `litellm/enterprise/`) |
| `openrouter` | `https://openrouter.ai/api/v1/models`: expiry dates, the prices of its own offers (provider `openrouter`), cross-checks | no | off | 6 h | Their terms: fetched, never shipped |
| `vercel` | `https://ai-gateway.vercel.sh/v1/models`: release dates, prices, cross-checks | no | off | 6 h | Their terms: fetched, never shipped |
| `file` | YAML under `BOBR_CATALOG_DIR`: your own identities and offers (a private vendor, a fine-tune, a negotiated price list) | yes | when added | 6 h | Yours |
| `vendors` | Each project vendor's list endpoint, with its key, through its lister | no | on | 1 h, per project | - |

OpenRouter and Vercel are off. An admin turns them on per instance after reading their terms. Vercel is a cross-check only; OpenRouter also prices its own offers (see [Prices and limits kept current](#prices-and-limits-kept-current)). A `catalog_source` object in the catalog admin project changes a built-in source (`enabled`, `every_seconds`, at least 60, or a mirror URL in `location`) or adds a `file` source. `bobr catalog source enable <name>` and `bobr catalog source disable <name>` write that object through `PUT /admin/v1/catalog/sources/{name}`, so they work on a built-in source that has no object yet:

```sh
bobr catalog source enable openrouter --note "cross-check prices, terms read"
bobr catalog source list
```

In the app, Turn on and Turn off in the menu of a source's row under Settings > Upstream changes write the same object; only an admin of the catalog admin project sees that menu.

`bobr catalog source list` shows how each source's last run ended under `LAST RUN` (`last_status` in the API). `bobr catalog status` shows a source whose last run was `guarded` as `guarded`, even when an earlier run was good.

**How a run works.** The job `catalog.fetch` looks every minute, in one process at a time, for sources that are due. Each source keeps a fixed slot: its interval plus a small wait below a tenth of it. Fetch state (ETag, Last-Modified, the last good run, failures in a row, the last error) lives in a table, not in the object, so a fetch writes no change row. A run fetches with `If-None-Match` and `If-Modified-Since`, stores the SHA-256 of what it got, and writes its batch in one transaction or not at all. Only one run of a source happens at a time, across all bobr processes. A sync that meets a running source lists it under `running`. A run ends `ok`, `failed`, `guarded`, `dry_run` or `not_modified` (it is `running` until then). An `ok` run may have held some prices one by one (see [Guards](#guards)): `counts.prices_held` says how many. After a run that ends `ok`, its follow-up steps (the planner, newer versions, new models at a vendor) run for each project it touched, one pass per project at a time across all bobr processes: a pass waits up to 10 minutes for another to end, then goes on.

**Manual sync.** `bobr catalog sync` runs every source that is on, the project's `vendors` last, never `seed`. `--source` names one source, and repeats for several. A source that ran less than a minute ago answers 429 `limited` with `Retry-After`:

```text
{
  "error": {
    "code": "limited",
    "message": "catalog source vendors ran less than a minute ago; try again in 54s"
  }
}
```

`--dry-run` fetches and diffs, and writes nothing.

**Fetch rules.** A public source fetches only the URL its settings name: the built-in one or the mirror an admin set. A vendor list goes only to that vendor's own base URL. A redirect is followed only to the same host, never from https to http, and at most three times. A body is capped at 32 MB for a public catalog and 5 MB for a listing, and a fetch times out after 20 seconds.

**Failure.** A source that fails keeps its last good data. Three failed runs in a row, or 24 hours without a good run (twice the source's interval, when that is longer), send one `catalog.stale` (to the catalog admin project for a shared source, to the project for its `vendors`). A sync never stops the server from starting and never touches a call.

**Nothing is deleted.** A model or offer missing from a source keeps its row. A vendor listing that leaves out an id twice in a row marks it `gone_since`, with `gone_reason` `listing`. A public source's offer keeps the facts the source leaves empty: models.dev gives no retire dates, so it never clears the one LiteLLM filled. A catalog file's offer is what the file says.

**Offline.** With `BOBR_CATALOG_OFFLINE` set to true, no public source is fetched: `bobr catalog status` and `bobr catalog source list` show them skipped as `offline`, and a sync of one is refused. The seed fetches nothing, so it still loads. The job `catalog.seed` loads it a minute after the server starts (or a minute after the first project is made) into a catalog that holds no model, and `ready` turns true then. A catalog that already holds a model, from a file source say, is never seeded. The seed waits while a `modelsdev` run is running, so it never writes its snapshot over that run's data. A seed run that fails is tried again 2 minutes after it started, then after twice as long for each failure in a row, at most an hour.

**The seed.** `make seed` fetches models.dev's `api.json` and LiteLLM's `model_prices_and_context_window.json`, gzips them into `internal/modelcat/seed/`, writes the day into `date.txt` there, and checks they parse. Each seed price has that day as its `as_of`. The release workflow runs it, so each release embeds a fresh seed. bobr itself never fetches the seed. [NOTICE](../NOTICE) names both files and their MIT licenses.

## A private catalog file

This section shows how to add your own identities and offers.

Mount a folder at `BOBR_CATALOG_DIR` (an absolute path; `compose.yaml` mounts `./catalog` at `/catalog`, read-only). Put a YAML file in it, then add it as a source in the catalog admin project:

```sh
cp testdata/catalog/demo-v1.yaml catalog/demo.yaml
bobr set catalog_source demo --spec '{"kind": "file", "location": "demo.yaml"}' --note "our negotiated price list"
bobr catalog sync --source demo
```

The location is a relative path with no `..`. A path that leaves the folder, by `..` or by a symlink, is refused:

```text
error: invalid: invalid catalog_source spec: location: must be a relative path inside BOBR_CATALOG_DIR, with no .., got "../x.yaml"
```

A file is checked whole: one wrong field refuses the file and names the field. A file that has not changed since its last good run ends `not_modified`. With `BOBR_CATALOG_DIR` unset, no file source can run. [catalog-file.md](catalog-file.md) has the format.

## Vendor bindings and listings

This section shows how a vendor is tied to the catalog, and how to see what it serves.

A vendor's `catalog` block:

| Field | What it is |
| -- | -- |
| `provider` | The catalog provider whose offers this vendor serves, such as `demo-a` |
| `list` | The lister: `""` the one named like the vendor's adapter, `off` none, any other value a registered lister. `openai` (`GET <base_url>/models`) and `anthropic` (`GET <base_url>/v1/models`, page by page) ship. A write that names another is refused: `catalog.list names opnai, which is not a lister; the listers are anthropic, openai, or off` |
| `prices` | `""` or `catalog`: its prices may come from the catalog. `manual`: they are never written |
| `templates` | Id rules, each `labs` and a `template` that holds `{model}` once, such as `acme-{model}` |
| `map` | Listed id to identity, set by a person; it wins over every other rule. At most 1,000 entries |

Writing it needs `admin`, as every vendor write does: it sets prices and what a vendor serves. Use the generic commands:

```sh
bobr set vendor fake-a --patch '{"catalog": {"provider": "demo-a", "prices": "catalog"}}' --note "bind fake-a to the catalog"
bobr set vendor fake-a --patch '{"catalog": {"map": {"Swift-2": "acme/swift-2"}}}' --note "Swift-2 is acme/swift-2"
```

The second is a JSON merge patch: it adds one map entry and keeps the others. `bobr catalog listings` shows what matched, `--vendor` narrows it to one vendor and `--unmatched` to the ids no rule matched:

```text
VENDOR  ID       IDENTITY      MATCHED BY  GONE
fake-a  swift-1  acme/swift-1  offer       -
fake-a  swift-2  acme/swift-2  offer       -
```

In the app, a vendor's page (`#/vendors/<name>`) shows the vendor's ids as [What a vendor lists](upstream.md#what-a-vendor-lists) says, and adds models from them; the identity each id matched is in `bobr catalog listings`. Its Prices card says the `catalog` block in words.

A vendor key goes only to that vendor's base URL, the way its calls send it, and no error text holds it. A vendor whose secret is not a header key (another auth mode, a service account), or that is on a platform, is not listed: its secret is never sent as a key. A vendor whose list fails is counted in the run's `failed_vendors`, and its listings stay as they were.

**Vendors with no catalog block.** The `vendors` source also lists each vendor on the `openai` adapter that has no `catalog` block, when its key goes in a header, so its own list says which ids it serves. A vendor's list gives ids only. They are stored as listings matched to no identity: `bobr catalog listings --vendor fake-a` shows them, `--unmatched` includes them, and they open no review item. So a vendor on the `openai` adapter whose `catalog` block is taken away keeps its listings, matched to no identity from its next list on: the family planner no longer counts it as serving them. Like any listing, one whose calls keep failing `unavailable` is marked gone and sends `model.gone` (see [Retirement, gone and drift](#retirement-gone-and-drift)). A vendor on another adapter is listed only when it has a `catalog` block and a lister serves it: the one named like its adapter (`anthropic`), or the one its `list` names, so `{"catalog": {"list": "openai"}}` lists it with the `openai` lister. A vendor whose adapter no lister serves and whose block names no `list`, such as one that only sets prices, is not listed: it never counts in `failed_vendors` and opens no inbox item, and an item its list opened before goes away. `{"catalog": {"list": "off"}}` stops the listing of any vendor. When a vendor with no catalog block fails, the run counts it in `failed_vendors` but does not fail: only a run in which a bound vendor failed and none listed does.

**Each vendor's status.** Each vendor the source lists keeps its own state: when its list was last tried, when it last listed, its failures in a row, its last error, and how many ids it lists now. `GET /admin/v1/catalog/sources` (`bobr catalog source list --json`) shows them under the `vendors` source's `vendors`:

```json
"vendors": [
  {"vendor": "fake-a", "last_run": "2026-11-20T09:30:00Z", "last_ok_at": "2026-11-20T09:30:00Z", "failures": 0, "last_error": "", "listed": 2},
  {"vendor": "fake-c", "last_run": "2026-11-20T09:30:00Z", "failures": 1, "last_error": "GET https://fake-c.example.com/v1/models: HTTP 401", "listed": 0}
]
```

To check every vendor now, run `bobr catalog sync --source vendors`: it lists all of the project's vendors at once.

**New models at a vendor.** After each check of the vendors' lists that ends `ok`, an id a vendor listed for the first time since the last such check gets a `new_model` inbox item (an id first listed during a check that failed is new at the next good one), unless a route already sends it at that vendor or a `new_version` item names it (a newer version of a model in use is one item, not two). A vendor's first list is its baseline: nothing on it counts as new, so adding a vendor or binding one to the catalog floods nothing. The rule `new_model` (on the settings' `catalog.upstream`, or on the vendor's `upstream`) decides what happens: `ask`, the default, opens the item with Add model; `auto` adds the id as a model built from the catalog (one route entry at that vendor, the catalog's price, else the price the vendor's list gives, else none) and lists it as applied with an undo; `ignore` does nothing. A gateway that lists hundreds of ids is best set to ignore new models on the vendor, so its new ids stay out of the inbox:

```sh
bobr set vendor fake-c --patch '{"upstream": {"new_model": "ignore"}}' --note "a gateway lists every model"
```

## Upstream rules

This section says what bobr does with each kind of change it finds upstream, and where you set it.

Four kinds of change take a rule:

| Kind | What changed |
| -- | -- |
| `price_change` | A vendor's price for a model in use |
| `new_version` | A vendor lists a newer version of a model in use |
| `new_model` | A vendor lists a model it did not list before |
| `limits_change` | A model's context window or max output, or a feature such as tool use |

Each rule is one of:

- `ask`: the change waits in the inbox, and nothing changes until a person applies it.
- `auto`: bobr applies it as an audited change, and lists it with an undo.
- `ignore`: bobr does nothing.

The project's rules are `catalog.upstream` in its settings. A vendor's own `upstream` block overrides any of them for changes at that vendor. A kind the vendor leaves unset takes the project's rule, and a kind neither sets is `ask`, in a new project and an old one alike. Retirements and ids a vendor no longer lists have no rule: they always show. A price set by hand always asks, whatever the rule. A change of a feature always asks too, since applying it could change what a saved call does. An automatic rule never moves an operation to another model.

```sh
bobr set settings --patch '{"catalog": {"upstream": {"price_change": "auto"}}}' --note "prices follow the vendors"
bobr set vendor fake-b --patch '{"upstream": {"price_change": "ask"}}' --note "ask before fake-b's prices change"
```

Writing either needs `admin`, as every settings and vendor write does.

Which rules the catalog reads today:

- `price_change`: yes, after every catalog run: see [Prices and limits kept current](#prices-and-limits-kept-current).
- `limits_change`: yes, after every catalog run: see [Prices and limits kept current](#prices-and-limits-kept-current).
- `new_version`: yes, after every catalog run: see [Retirement, gone and drift](#retirement-gone-and-drift).
- `new_model`: yes, after every check of the vendors' lists: see [Vendor bindings and listings](#vendor-bindings-and-listings).

[Upstream changes](upstream.md) shows each model's state, the last 30 days and the commands that read and set these rules: `bobr upstream rules` and `bobr upstream set`.

## Guards

This section says what stops a bad batch before it is written.

Guards check a shared source's batch before anything is written. Vendor lists have no guards. A price the Price unit or the Disagreement guard refuses holds that offer's price, not the run: the run writes the rest of its batch and ends `ok` with `counts.prices_held`, the offer keeps its stored price (an offer the run creates gets none), and one `guard` item per held offer says so. Any other problem holds the whole run, and so do refused prices that are more than a tenth of the offer prices the run writes: a unit mix-up or a broken column moves most prices at once, while an honest run moves a few. A run held whole writes nothing, keeps the last good data and ends `guarded`. It opens one `guard` review item per problem, and a `catalog.guarded` notice goes to the catalog admin project.

| Guard | Trips when | Holds |
| -- | -- | -- |
| Empty or shrunk | The batch is empty, or has fewer than 80% of the source's last good count of models or offers | The run |
| Churn | More than 10 models created, 10 models gone, or 15 models and offers changed in one run of a public source (not its first run). The cap on changes is 1% of the batch's offers when that is more than 15. A price whose `as_of` alone moved is no change, and neither is a held price, as it is not written | The run |
| Price unit | A token price outside 0.001 to 1,000 USD per million, or more than 3x up or down from the value the source last wrote. A price equal to the stored one is no change. Only a price the run writes is checked: a higher-ranked link (a catalog file's) keeps its price. A source's first good run checks the range only, so a price is never measured against the seed's | That price; the run when more than a tenth of its prices |
| Disagreement | Two sources differ by more than 25% on the same offer's price | That price; the run when more than a tenth of its prices |

A disagreement on a price the run does not write, such as LiteLLM's (an attach-only source writes no price), OpenRouter's on an offer a catalog file linked, or models.dev's on an offer a catalog file linked or OpenRouter priced, does not stop the run: the stored price stays, and the run opens a `guard` item that says so.

The notice reads like this:

```text
Catalog source demo was guarded: run 41 wrote nothing, and the catalog keeps its last good data.
- the source shrank from 4 to 2 models and from 8 to 4 offers, below 80% of its last good run 40
Each problem is an open guard item (bobr catalog review list). Accepting one, as admin in the catalog admin project, runs the source again without its guards.
```

A run that held prices one by one sends `catalog.guarded` when it opened a new item, such as:

```text
Catalog source demo held 1 price: run 42 wrote the rest of its batch, and each held offer keeps its stored price.
- offer demo-a/swift-3 price.input would change from 2.4 to 24: more than 3x
Each held price is an open guard item (bobr catalog review list). Accepting one, as admin in the catalog admin project, writes that price.
```

When refused prices hold the whole run, its notice says so before its last line, such as `The price guards refused 3 of the 20 offer prices this run writes, more than a tenth, so they hold the whole run.`

Accepting a `guard` item runs its source again with the guards skipped, then accepts every open guard item of that source. It needs `admin` in the catalog admin project. The items are accepted when that run ends `ok` or `not_modified`; any other end, `failed` say, leaves them open. That run settles the source's open held prices (details `scope` `price`) while it still holds the source. A held price counts as read again when the run read the same price for its offer (its `as_of` aside), or ended `not_modified` and so read what held it. Read again, its item is accepted once the offer has that price: the run's own write usually gave it that price, and then nothing more is written; otherwise the price is written as accepting the item alone writes it, one catalog change recorded under the run that held it. Any other held price is not written, and its item is closed (`closed`, by `catalog`) with the reason, such as `run 41 of source demo read another price for offer fake-a/small-1, so its held price was not written`. The other reasons say that the run does not read the offer, that the offer's stored price changed since the run that held it, or that the offer no longer exists. Accepting a held price's item (details `scope` `price`) runs nothing: it writes that one price to its offer as one catalog change, recorded under the run that held it, and accepts the item. When the offer's stored price changed since (its `as_of` aside), nothing is written, it answers `conflict` and the item stays open: reject it. A later run that ends `ok` and reads the same value leaves the held price's open item as it is (the day a price was read, `as_of`, aside); one that reads another refused value closes it (`closed`, by `catalog`) and opens a new one; one that no longer refuses the price closes its item. A run held whole changes no held item. A run with its guards on that ends `ok` closes every open guard item of its source it no longer finds. Models that follow the catalog's price take an accepted price after the next good catalog run.

## The review queue

This section lists what bobr will not decide alone, and how a person decides it.

Each open item also shows in [the inbox](inbox.md) as a `catalog_review` item, except that the inbox lists only the `unmatched` ids a route of the project sends and counts the rest in one line. Dismissing an item there hides it from the inbox only; the item stays open here. A shared source a guard holds shows there as one item in place of its guard items, with Release for an admin of the catalog admin project; its See what is held button lists only that source's guard items here (`#/review?source=demo`; the list takes `source`).

| Kind | Opens when | Scope |
| -- | -- | -- |
| `unmatched` | A vendor lists an id no rule matched, or a moving alias | Project |
| `conflict` | Two sources link one offer to two identities | Server |
| `guard` | A run tripped a guard, a guard held one offer's price, or a source disagreed on a price the run kept | Server |
| `hold` | A family's newer member would break a call through the family, or its model name is taken | Project |
| `tie` | Two newer members of a family share a release date, or one shares the current model's | Project |
| `probe` | Three probes of a family's candidate failed in a row | Project |

There is at most one open item per kind and subject. An item is `open`, `accepted`, `rejected` or `closed` (bobr closed it).

- `bobr catalog review list` lists open items. `--status` takes `open` (the default), `accepted`, `rejected`, `closed` or `all`, and `--kind` one kind.
- The list (`GET /admin/v1/catalog/review`) gives each item `sentence`, the sentence the inbox shows for it, and each `unmatched` item `routed`: true when a route of the caller's project sends the id at that vendor, false when none does.
- `bobr catalog review accept <id> --identity acme/swift-2` (`admin`) does what an item proposes. An `unmatched` item takes the identity and writes the vendor's `map` in one audited vendor write. A `guard` item runs its source again; a held price's writes that price. Any other kind is only closed. A moving alias cannot be mapped: reject it.
- `bobr catalog review reject <id>` (`change`) closes an item and changes nothing else.
- An item about shared data (`conflict`, `guard`) needs `admin` in the catalog admin project to accept or reject.

A run that opened items sends one `review.opened` notice per project, never one per item: a vendors run's to its project; a shared source's to each project whose items it opened (the family planner opens `hold`, `tie` and `probe` items in every project), and the catalog admin project's also counts the server's items. A guarded run sends `catalog.guarded` instead. A run that held a price under a new item sends both: `review.opened` counts the item, `catalog.guarded` says what was held.

```text
Run 3 of source vendors opened 3 review items: 3 unmatched.
See them: bobr catalog review list
```

A rejected `unmatched` item stays rejected. A later sync that meets the same project, vendor and id opens no item and sends no `review.opened`, so a person does not reject the same id every hour. `bobr catalog review reject <id> --undo` (`change`) reopens it, and it is then an open item like any other. In the app, Reopen on the rejected item does the same, for the `change` role. A rejected item of any other kind, such as `guard`, `hold` or `probe`, opens again as a new item when its cause is seen again, because it reports a state that can come back. A new listed id is a new subject and opens its own item.

## Families and following

This section explains the family object and the one rule that decides whether an operation follows.

A family object looks like this:

```json
{"catalog_family": "acme/swift", "current": "swift-2", "follow": "latest", "locked": false}
```

- `follow` is `latest` or `off`; `""` is `off`.
- `current` names a model of the project, which then cannot be deleted while the family names it.
- `locked: true` lets only `admin` write, move or revert it. The planner still follows it.

**The one rule for following.** `settings.model`, at any level (project defaults, group, operation, variant, override, or a run's override), names a model or a family. Naming the family follows it. Naming a model pins it. A model and a family may not share a live name in a project:

```text
error: conflict: model swift: a family named swift exists; a model and a family cannot share a name
```

A family still named by settings cannot be deleted. A write whose settings name a family is checked against the family's current model (vendor orders, operation types). A vendor order on a family stays valid after other writes too: moving the family to a model whose route lacks an ordered vendor, or dropping that vendor from the current model's route, is refused, as for settings that name the model.

**Embeddings never follow.** A write that makes an embedding operation name a family is refused, and such a call answers 400 `invalid`, because vectors from two models do not compare:

```text
error: invalid: operation emb.search: embedding operations name a model, not a family
```

**What a call shows.** `X-Bobr-Model` names the served model. The call row's `family` and `catalog_model` columns, and `GET /admin/v1/resolve` (`model.family`), carry the family. There is no family header.

Write a family with the generic commands:

```sh
bobr set family swift --spec '{"catalog_family": "acme/swift", "current": "swift-2", "follow": "latest"}' --note "follow the swift line"
bobr set family swift --patch '{"follow": "off"}' --note "hold swift on swift-2 for the launch"
bobr list family
bobr get family swift
```

Why a family object and not a moving alias: a move is one write with a note and one revert, and one operation can pin while another follows.

## Moves

This section says when the planner moves a family, what it builds, and how to undo a move.

After each run that ends `ok`, for each project and each family that follows, one family at a time, the planner takes the newest member of the catalog family that passes these gates:

1. **Status.** It has status `ga`. A preview, deprecated or retired member never moves an operation.
2. **Newer.** It was released after the current model's identity. Never a downgrade. A member released the same day is a `tie` item.
3. **Served.** At least one vendor in the current model's route lists it now. Never another vendor of the project.
4. **Not moved to before.** The family never moved to it, so after a revert the planner does not move back by itself.
5. **Capability.** It keeps every call through the family working: each operation type used, tools, JSON schema and streaming the current model has, a context window at least the 30-day 99th percentile of the family's input tokens, and every vendor order that applies names only vendors that serve it, in the route of the model the family would move to. A loss is a `hold` item and a `family.held` notice.
6. **Probe.** After the model is built, it answers one probe call through the gateway: the fixed text "Reply with OK.", operation `bobr.probe`, run tag `catalog-probe-<UTC date>` (kept out of production spend, and out of every [rate limit](rate-limits.md)), at most 16 output tokens, capture off, on the first route vendor that serves it. A call that answers (status `ok`) passes and counts for 24 hours. A probe runs at most once per vendor and model per UTC day, and 20 per project per UTC day. A failure holds the move to the next run; three in a row open a `probe` item. `settings.catalog.probe: false` turns the probe off for a project.

A newer member that is not served yet, or that would lose a capability, shows on `bobr family status <name>` as `waiting` with its reason, with one `family.waiting` or `family.held` notice the first time:

```text
swift waits for acme/swift-3: no vendor in swift-2's route serves it.
```

```text
swift stays on swift-2: <reason>.
Calls through swift would fail on acme/swift-3, so bobr holds the move. The hold is open in the review queue: bobr catalog review list --kind hold
To move anyway: bobr family move swift --to acme/swift-3 --note "<why>"
```

**Building the model.** If a model whose `catalog` is the candidate exists, it is used as it is: a person's config wins. Otherwise bobr writes one named after the identity's model id. A name taken by another model or by a family is a `hold`. The new model copies the types and the route of the current model, tier by tier, with each vendor's listed id, and keeps each entry's weight, limits, failure rules, service tier, lane and request caps (`max_tokens`, which the new model's max output lowers when it is smaller, and `reasoning`, which the new model's thinking levels map; a `reasoning` whose thinking budget on the new model is at or above the entry's `max_tokens` is left out, as a write would refuse it). An entry's own `capabilities` and `no_temperature` are not copied, so the new model's capabilities decide whether a call at it sends a temperature. A vendor that does not serve it yet is left out. Its thinking levels are those every route vendor's offer accepts. Tools, JSON schema, streaming and prompt cache come from the catalog, else from the current model. The context window and max output are the smallest the route's offers give, else the identity's, else the current model's.

Prices per vendor:

- the offer's price when the vendor's prices may come from the catalog (`source: catalog`, with `source_url` and `as_of`);
- else the vendor's listed price (`source: listing`);
- else, and always for a vendor whose `catalog.prices` is `manual`, the current model's price marked `source: carried`. The message calls it unknown. Once a catalog lists a price for it, the vendor's `price_change` rule decides whether it is applied.

The catalog's price is the standard one, so a flex, batch or service-tier entry with a price of its own carries that price (`source: carried`). A [fast](concepts/models-vendors-and-routes.md#fast-mode) entry is copied as a standard one, with no `speed` and no price of its own: the new model's fast mode and its rate are not known, so neither is carried.

**The move.** One write of the family's `current` with actor `catalog`, actor kind `system`, and a note such as `follow latest: acme/swift-3 served by fake-a since 2026-11-26 10:13 UTC`. The built model is its own audited write before it, with a note such as `build acme/swift-3 for family swift: served by fake-a`. Calls switch within seconds. A move record keeps the predicted change, and a `family.moved` notice goes out.

**Catch-up.** When a vendor of the old route starts serving the new model, bobr puts it back where the old route had it, in one model write by actor `catalog`, with no new move and no notice. A build leaves out the old model's `reserve_ms` when the new route has only one sync tier, since a reserve needs two; when catch-up gives the route a second sync tier back, the same write puts that `reserve_ms` back too. It does this only for a model the planner built, and only while no person has edited it since.

**Revert and manual move.**

- `bobr family revert <name>` sets `current` back to the model before the last move, marks the move `reverted` and sends `family.reverted`. The model it leaves is kept. With `--expected-move <id>` (an id `bobr family moves` lists), a family whose last move is another one, because a newer move landed or that one is reverted already, answers `conflict` and nothing changes. The app's Revert panel sends the move it shows.
- `bobr family move <name> --to <model>` moves now, to a model of the project or a catalog identity. It skips gates 2 to 5 and prints what they would have held. Gate 1 still refuses a member that is not `ga`, and a move whose new model's route lacks a vendor that a vendor order on the family names is refused, because the store refuses that write. It builds the model when needed, keeps the probe, and sends the same message, with trigger `person`.
- Both need `change`, or `admin` on a locked family, and take an optional `--note`.
- Both answer, a dry run too, each setting the write leaves asking for a thinking level the family's new model lacks, under `warnings` (`thinking_level`, as any write's warnings: [Thinking levels](concepts/thinking-levels.md)); the CLI prints each as a `warn:` line. The app's Move panel shows them first: **Review move** runs the move as a dry run, then **Move** moves. A catalog identity whose model is not built yet cannot be dry-run, so the panel says so and **Move** builds it and moves. The Revert panel lists them when it opens.
- `bobr revert family <name>` (the generic revert of the last change row) also works, and gate 4 keeps the planner from moving back.
- A direct write of the family object records no move and sends no notice.

```text
$ bobr family move swift --to swift-3 --note "try it" --dry-run
Dry run: swift would move to swift-3.
The catalog would have held it:
  swift moved to acme/swift-3 before
```

**Operations that pin never move.** The message lists them and the retirement map shows them. There is no canary: an operation that must not move at once names a model, and the eval report and the 7-day measure tell its owner when to move it.

**Failures.** The planner works one family at a time: an error on one is logged and the next goes on. A version conflict (someone wrote the family meanwhile) skips the family until the next run.

## The message

This section shows what a move costs before and after it happens, and the exact text a move sends.

**The estimate.** It reads the last 30 days of the family's production rows on the old model: status `ok`, trusted, from the gateway, no run tag, paid by the operator. It sums tokens per class and units per operation and vendor, and prices each sum at the old and the new price of the same vendor. A vendor that does not serve the new model is priced at the new route's first vendor, with a `Note:` line saying so. The sums are scaled to 30 days from the days since the first such row (at least 1). It assumes the same tokens per call and says so. Tenant-paid calls are left out and counted. No calls gives "Monthly change unknown: no calls in 30 days."

`bobr catalog estimate --from M --to M` asks the same before any switch, both models of the project. `--family` keeps only the rows of one family:

```text
$ bobr catalog estimate --from swift-2 --to swift-3 --family swift
swift-2 -> swift-3: +$0.0192 a month (+50%)
old $0.0384 a month, new $0.0576 a month
basis: 20 calls over 1 day on 1 operation
```

The `family.moved` text, as the walkthrough below printed it (amounts under $1 have four decimals, $1 and over two):

```text
swift moved from swift-2 to swift-3 (acme/swift-3, released 2026-11-20).
Served by fake-a since 2026-11-26 10:13 UTC. fake-b does not serve it yet; it joins the route when it does.
Price per million tokens on fake-a: input $2 -> $3, output $8 -> $12.
Expected monthly change: +$0.0192 (+50%), from 20 calls over 1 day on 1 operation, assuming the same tokens per call.
Moved: support.reply. Pinned, not moved: support.pinned (swift-2).
Eval: support.reply has no test set.
Undo: bobr family revert swift --note "<why>"
```

**Seven days later.** The job `catalog.measure` runs each hour. For each move made 7 days ago or more and not reverted, it sends `family.measured`: the new model's real cost and tokens per call over those 7 days against the old model's 30 days before the move, measured against the prediction.

**The eval report.** After a move, each moved operation whose default suite (`default: true`, see [Suites and scorers](evals.md#suites-and-scorers)) exists gets a compare: a run of that suite with baseline `model:<old>` and candidate `model:<new>`, both on the stable variant's settings. An operation with no default suite reads "has no test set", as above. The message says what happened, one `Eval:` line per moved operation:

```text
Eval: running on support.reply (3 cases, cap $5.00).
Eval: support.triage has no test set.
Eval: support.summary not run: move evals reached this month's cap of $100.00.
```

The runs go under the project's test spend caps (`tests.run_cap_usd`, 5 USD a run, and `tests.daily_cap_usd`, 50 USD a day, in a new project; see [Test spend caps](evals.md#test-spend-caps)). A run that reaches the daily cap pauses and resumes the next UTC day. On top of them, the project's move evals spend at most `catalog.eval_monthly_cap_usd` in one UTC calendar month (0 means 100 USD). Before each compare, bobr adds up what this month's move evals hold: the spend of each compare that ended, and the cap of each one still running or lost. It starts the compare only while that is below the monthly cap, and the run's cap is the smallest of `tests.run_cap_usd`, the suite's `cap_usd` and what is left, so one move never spends past the cap. The sum is not locked: two moves at the same moment can each start evals for the room left, so the month can end up to that room over. A move starts at most 20 runs.

The move never waits for a compare, and a compare that cannot start never stops it: its line says why. The job `catalog.evals` reads the running compares each minute, in one process at a time, and sends `family.eval_reported` for each that ended: both models' scores with the interval, cost per call and p50 latency, the spend and the gate's answer. A report never moves or reverts anything by itself:

```text
swift eval on support.reply ended: swift-2 against swift-3 (run 41).
swift-2: score 0.82 (0.71 to 0.90), $0.0012 per call, p50 840 ms.
swift-3: score 0.86 (0.76 to 0.93), $0.0018 per call, p50 910 ms.
Spend: $0.0123. Gate: pass.
This report does not move or revert swift. Undo the move: bobr family revert swift --note "<why>"
```

## Notices

This section lists the notices, how to read them, and how they reach a person.

A family the catalog moved on its own also shows in [the inbox](inbox.md) as a `family_move` item, applied automatically, with undo, while that move can still be undone: no newer move replaced it and the family is still on what it moved to.

The types:

| Type | When |
| -- | -- |
| `family.moved` | A family moved |
| `family.reverted` | A family was moved back |
| `family.waiting` | A newer member is not served yet |
| `family.held` | A newer member would break a call |
| `family.eval_reported` | A move's eval run ended |
| `family.measured` | Seven days after a move |
| `price.changed` | The catalog changed a registry model's price |
| `price.drift` | A vendor billed off its listed price |
| `model.retiring` | A model retires in 30, 7 or 1 days |
| `model.gone` | A vendor stopped serving a model |
| `catalog.guarded` | A run tripped a guard and wrote nothing, or held prices one by one and wrote the rest |
| `catalog.stale` | A source has failed or gone without a good run |
| `review.opened` | A run opened review items |

Each notice is a row. Read them with `bobr notice list` (`--type`, `--since` an RFC 3339 time, `--limit`, `--cursor`) and `bobr notice show <id>`, the MCP tools `notice_list` and `notice_show`, or, for a family's own notices, on its page in the app. A notice never holds call text.

```text
ID  WHEN                  TYPE            SUBJECT                    DELIVERY
3   2026-11-26T10:13:42Z  family.moved    family:swift               off
2   2026-11-26T10:13:07Z  family.waiting  family:swift:acme/swift-3  off
1   2026-11-26T10:12:36Z  review.opened   run:3                      off
```

The project setting `catalog.notify` names the channels a notice goes to, at most 20. With none, the notice is only kept (delivery `off`). Notices about shared data go to the catalog admin project.

```sh
bobr set settings --patch '{"catalog": {"notify": ["ops"]}}' --note "catalog notices to the ops channel"
```

The job `catalog.notices` runs every 10 seconds and sends each channel one notification:

- kind `catalog`;
- title the first line of the text, and the plain text;
- severity `warning` for `family.held`, `price.drift`, `model.retiring`, `model.gone`, `catalog.guarded` and `catalog.stale`, `info` for the rest;
- the time;
- a link to the app page under `BOBR_PUBLIC_URL`: `/#/families/<name>` for `family.*`, `/#/review` for `review.opened` and `catalog.guarded`, `/#/catalog` for the rest; empty when `BOBR_PUBLIC_URL` is unset;
- the notice's id, type, subject and data as JSON.

Each channel's delivery is kept on the row: `pending`, `sent` or `failed`, with attempts and the last error. The row's own `delivery` is `off`, `pending`, `sent` or `failed`. A channel that does not exist is recorded `failed` and not retried. Any other error retries after 1 minute, doubling to 1 hour, until 24 hours after the notice. An undelivered notice stays readable.

**Channels.** A server has the channels its admins make: none at first. `bobr channel set <name> --type webhook --url <url>` posts signed JSON to a webhook (`--secret` names the secret that signs each post, sent as `X-Bobr-Signature`). `--type slack` posts to a Slack incoming webhook, whose URL always lives in a secret named by `--url-secret`. `bobr channel test <name>` sends one test notification, `bobr channel list` lists them, and `bobr channel delete <name>` removes one. The same channels carry alert, budget and health notifications.

## Prices and limits kept current

This section says which registry prices the catalog may change, when it asks first, and which it never touches.

After a run that ends `ok` (not a dry run), the facts pass looks at each registry model with `catalog` set. For each route entry whose vendor's offer, or listing, has a price, it compares that price with what the entry bills at: the entry's own price, else the model's. When an amount or the unit kind differs, the project's [upstream rule](#upstream-rules) `price_change` for that vendor decides:

- `auto`: the price is written, in one audited model write per model, and the inbox lists it as applied automatically, with an undo.
- `ask`: nothing is written. The inbox shows the change with Use this price and Dismiss, and the price changes only when a person applies it. A newer price at the same vendor replaces the older item, so only the newest can be applied.
- `ignore`: nothing happens.

When only the `source` differs, as for a `carried` price that a catalog now lists at the same amounts, the bill stays the same, so nothing asks: under `auto` and `ask` alike, one audited model write marks the price with its new source, with no inbox item and no notice. Under `ignore` the price stays as it is.

An unset rule is `ask`, in every project. A project whose prices followed the catalog on their own before sees each change in the inbox until it sets the rule to `auto`:

```sh
bobr set settings project --patch '{"catalog": {"upstream": {"price_change": "auto"}}}' --note "prices follow the catalog"
```

What becomes of each kind of price:

- A price whose `source` is `catalog` or `listing` follows the rule.
- A `carried` price, copied from another model and not confirmed, follows the rule once a catalog lists a price for it. Its item says a catalog now lists the price.
- A price with no source or `source: manual` is a person's and is never written. When a run changes its offer's price, the inbox asks, whatever the rule, with Use this price, Dismiss and Always follow.
- A price of a vendor whose `catalog.prices` is `manual` is never written and asks nothing.
- A route entry's own price on the batch or flex lane, at a service tier or at [fast](concepts/models-vendors-and-routes.md#fast-mode) speed is a rate of its own. The catalog gives one standard price, so that price is never written and asks nothing, and Use this price leaves it as it is.

A price change at one vendor changes only that vendor's bill: another vendor that was billed at the model's price keeps its old price as its own. Each entry's price is read from its own vendor's offer or listing. A change is stored once: the same price fetched again changes nothing, a price a person dismissed or undid does not come back while no other price is applied for that model and vendor, and a different price is a new item. A price that comes back after another price was applied, or after bobr dismissed its item because a newer price replaced it or the entry came to bill it, counts as a new change: it gets an item of its own, applied or waiting as the rule says, and the earlier item stays as it was. Setting a rule to `auto` does not apply the items already waiting: apply them in the inbox.

`context_window` and `max_output_tokens` follow the [upstream rule](#upstream-rules) `limits_change`, for models with a price whose `source` is `catalog` or `listing`. The new value is the smallest the route's offers give, else the identity's, and the rule is that of the vendor whose offer gives it (the project's when the identity gives it): `auto` writes it and the inbox lists it as applied automatically, with an undo; `ask` writes nothing and the inbox shows it with Apply limits and Dismiss; `ignore` does nothing. One item holds every limit of the model that changed, such as "fake-a raised the context window of small-1 from 128,000 to 200,000 tokens." Unset is `ask` here too. A project that wants limits to follow on their own, as they did before, sets:

```sh
bobr set settings project --patch '{"catalog": {"upstream": {"limits_change": "auto"}}}' --note "limits follow the catalog"
```

Tool use and structured output are never changed on their own. When a run changes what an offer of the route lists and the model no longer matches its offers, the inbox asks with Apply limits and Dismiss, whatever the rule but `ignore`, for example "fake-a no longer lists tool use for small-1." Thinking levels are not changed. A change is stored once: the same change fetched again adds nothing, and a change a person dismissed or undid does not come back while no other change of that limit or feature is applied. A change that comes back after another one was applied, such as a context window that went back and then out again, is a new change with an item of its own. An item waiting in the inbox stays until a person applies or dismisses it, even when the catalog changes again: applying it writes its own values.

Models made before the catalog have no source and keep their prices and limits, until they are imported or a person sets a price's `source` to `catalog`.

Each write is one audited model write (actor `catalog`, actor kind `system`, a note such as `catalog facts from <source URL>: ...` that names what changed). Later call rows carry the new model version, `bobr price history` shows it and a revert undoes it. A change of an amount that is written sends a `price.changed` notice; a change of limits alone, and a change that waits in the inbox, send none.

**OpenRouter's prices.** With the `openrouter` source on, each run writes OpenRouter's price onto every offer of provider `openrouter` that exists, marked `source: listing` and stamped with where and when it was read (`source_url` is the list's location without its query, `as_of` the run's day), unless a catalog file or a person linked that offer. It never prices an offer of another provider. So only a route entry at a vendor whose `catalog.provider` is `openrouter` follows it, as that vendor's `price_change` rule says: a model that `fake-a` also serves keeps `fake-a`'s price. Once OpenRouter has priced an offer, models.dev no longer changes that offer's price, so the two never flip it back and forth; a catalog file still does. Turning the source off keeps the last price it wrote. The guards check these prices like any price a run writes: the first time, a price more than 25% off the one models.dev stored holds that price with a `guard` item to accept; after that, a move of more than 3x up or down does. Where the source already ran before it wrote prices, its first run that writes them changes every offer it prices, so with many `openrouter` offers that run also trips the churn guard, once.

Two commands bind a model on purpose:

- `bobr model import <name> <lab/model> --tier V[,V]... --note "..."` creates a model from an identity. Each vendor must list it. Each vendor's id, price and capabilities come from the catalog and its listing. In the app, an identity's page has an Add to project button that does the same: a name, which of the project's vendors that list it serve it first and which are fallbacks, and an optional note. It then opens the new model's page.
- `bobr model add <name> --tier <tier> --catalog <lab/model>` binds one by hand. Its prices stay the person's.

Tiered prices a source gives (such as long context, or audio) are kept in the catalog's facts. A registry price stays one flat price per vendor.

## Retirement, gone and drift

This section covers models that are about to stop working, ones that already did, and vendors that bill off their list price.

Every offer carries `status`, `deprecated_at`, `retires_at`, `successor` and `source_url`.

**Retiring.** `bobr catalog retiring` (`--within-days N`, 1 to 3650, default 90) lists each registry model whose identity, or an offer of it at a route vendor's provider, retires within N days. For each: the date and days left, every object that names it, its 30-day calls and spend, and the member of its catalog family to move to, with the expected monthly change. That member is the `successor` an offer of the retiring identity names, when a route vendor serves it; else the family's newest `ga` member a route vendor serves that keeps the model's capabilities as the capability hold checks them. The `model.retiring` text says which rule picked it. `model.retiring` goes out at 30, 7 and 1 days, once each per retire date.

```text
no model retires within 90 days
```

**Gone.** Within the last 24 hours, five attempts in a row with error kind `unavailable` on one vendor and vendor model, across at least two calls and ten minutes, mark the listing gone (reason `ledger`) and send `model.gone`. Only rows bobr wrote count. An attempt bobr never sent, such as an adapter's refusal of a call it cannot serve as asked (status `refused`) or an open circuit, neither counts nor breaks the run. Nor does a vendor's 400 that it does not take a field the caller set, such as an image call's `aspect_ratio` (the fact `declined`): the caller's request chose it. Nothing else changes: a followed family whose current model is gone everywhere moves at the next run if a newer member is served. A call bobr makes on that vendor and vendor model that ends `ok` after the mark clears it at the next run. When the vendor's list leaves the id out twice in a row, reason `listing` replaces `ledger`, and only a list that has the id again clears it.

**Newer versions.** After each catalog run, bobr looks at every route entry of a model in use (one an operation, variant, override, group, the project's defaults or a family names). When the vendor lists a newer version of the entry's id, the inbox gets a `new_version` item. The newer id is the successor the vendor's own list names, else the successor the catalog names for that offer, when the vendor lists it; else a guess from the name: the same id with a greater stamp of the same form, such as `small-1-1214` next to `small-1-1017`, or `embed-1-v10` next to `embed-1-v2`. A guess is marked as one: a four-digit stamp such as `1214` may be a month and day, and those cannot be ordered across a year end. The rule `new_version` (on the settings' `catalog.upstream`, or on the vendor's `upstream`) decides what happens: `ask`, the default, opens the item with Review switch and Add model only; `auto` adds the newer version as a model of its own, copied from the one in use with the new id at that vendor, and lists it as applied with an undo; `ignore` does nothing. Its price is the catalog's when the catalog lists one, else the old model's, marked not confirmed. Each vendor, newer id and model gets one item, ever: a dismissed item does not come back, and once the newer version was added, bobr does not add or offer it again at any vendor of the model's route after a person undoes the add or deletes the model. Nothing that uses the old model moves: switching is always a person's decision.

**Drift.** `bobr catalog drift` (`--days N`, 1 to 90, default 7) compares the cost a vendor reported with the cost at the row's price, per vendor, model and model version, over production rows. A ratio outside 0.9 to 1.1 over at least 10 calls sends `price.drift`, at most weekly per vendor and model. Drift reads costs and token sums only and never writes a price.

Today three adapters fill a vendor-reported cost: `openai` on a vendor whose `dialect` sets `cost_field: openrouter` (it asks the host for its cost and reads `usage.cost`), `mapped` when its usage mapping gives `vendor_cost_usd`, and `wire` when the vendor's usage carries `vendor_cost_usd`. Until a vendor reports one, drift has no rows and says so:

```text
no vendor reported a cost in the last 7 days; drift needs a vendor that reports the cost of each call
```

## Commands and roles

This section lists every catalog, family and notice command, with the role it needs.

| Command | What it does | Role |
| -- | -- | -- |
| `bobr catalog status` | Each source's state, and whether the catalog is ready | `read` |
| `bobr catalog search <text>` | Search identities (`--lab`, `--family`, `--provider`, `--status`) | `read` |
| `bobr catalog show <identity>` | One identity, its offers, its family and the project's models that are it | `read` |
| `bobr catalog sync` | Run sources now (`--source`, repeatable) | `change` |
| `bobr catalog source list` | The sources, their settings and their last runs | `read` |
| `bobr catalog source enable <name>` | Turn a source on for every project | `admin` in the catalog admin project |
| `bobr catalog source disable <name>` | Turn a source off for every project | `admin` in the catalog admin project |
| `bobr catalog listings` | What the project's vendors list (`--vendor`, `--unmatched`) | `read` |
| `bobr catalog diff` | Each field a run changed (`--since`, `--run`, `--limit`) | `read` |
| `bobr catalog runs` | The runs, newest first (`--source`) | `read` |
| `bobr catalog review list` | The review queue (`--status`, `--kind`) | `read` |
| `bobr catalog review accept <id>` | Accept an item (`--identity` for an unmatched id) | `admin` |
| `bobr catalog review reject <id>` | Reject an item, or `--undo` a rejected unmatched one | `change` |
| `bobr catalog retiring` | The retirement map (`--within-days`) | `read` |
| `bobr catalog estimate --from <model> --to <model>` | The expected monthly change of a switch (`--family`) | `read` |
| `bobr catalog drift` | Vendor-reported cost against bobr's price (`--days`) | `read` |
| `bobr upstream models` | Each model's upstream state and how its price is kept | `read` |
| `bobr upstream stats` | The last 30 days of upstream changes per kind | `read` |
| `bobr upstream rules` | The project's upstream rules and each vendor's overrides | `read` |
| `bobr upstream set <kind> <rule>` | Set one upstream rule, for the project or one vendor (`--vendor`) | `admin` |
| `bobr vendor models <vendor>` | The ids a vendor lists, their status, price and context window | `read` |
| `bobr vendor add-models <vendor> --id <id>` | Models from ids a vendor lists (`--from`, `--name`) | `change` |
| `bobr family status <name>` | Where a family stands | `read` |
| `bobr family moves <name>` | A family's moves, newest first | `read` |
| `bobr family move <name> --to <model>` | Move a family now | `change`, `admin` when locked |
| `bobr family revert <name>` | Move a family back from its last move | `change`, `admin` when locked |
| `bobr notice list` | The project's notices (`--type`, `--since`) | `read` |
| `bobr notice show <id>` | One notice and its delivery | `read` |
| `bobr model import <name> <identity> --tier <tier>` | A model from an identity | `change` |

The generic commands work on families, catalog source objects and vendor bindings, with the examples above:

```sh
bobr get family swift
bobr list catalog_source
bobr set family swift --patch '{"follow": "off"}' --note "hold swift on swift-2"
bobr delete family swift --note "no longer used"
bobr revert family swift --note "undo the last write"
```

`bobr revert family swift` reverts the last change row of the family, whatever wrote it. `bobr family revert swift` reverts the last move.

A built-in source has no `catalog_source` object until a write makes one, so `bobr set catalog_source openrouter --patch ...` answers `not_found` for it. Turn it on or off with `bobr catalog source enable` or `disable`, which write the object (see [Sources](#sources)).

Every write takes `--note`, `--on-behalf-of` and `--dry-run`. Every command takes `--json` and `--curl`. Each is also an MCP tool, named by its words joined with `_`: `catalog_sync`, `family_move`, `notice_list`. See [cli.md](cli.md) and [mcp.md](mcp.md).

Roles, in short:

- Shared catalog writes (source settings, accepting or rejecting a `guard` or `conflict` item) need `admin` in the catalog admin project.
- Vendor bindings and maps, the `settings` object, and accepting any review item need `admin`.
- Moves, reverts, follow switches, syncs and imports need `change`, or `admin` on a locked family.
- Everything else needs `read`.

## For coding agents

This section is addressed to you, an agent about to act on a family.

- Read `bobr family status <name>` and `bobr catalog estimate --from <model> --to <model>` before you act.
- Ask a person before you move or revert a family that serves production traffic, unless this instance's own instructions say otherwise. The server's role and lock checks decide either way.
- Never accept a guard or a review item without a person.
- To stop an operation from moving, pin it to a model: `bobr op set <operation> --model <model> --note "<why>"`.

The tool summaries, as `bobr schema` gives them:

- `family_move`: "Move a family to another model now. Ask a person before you move a family that serves production traffic, unless this instance's own instructions say otherwise."
- `family_revert`: "Move a family back to the model it ran before its last move, and keep the catalog from moving it forward again by itself. Ask a person before you revert a family that serves production traffic, unless this instance's own instructions say otherwise."

## Settings

This section lists the environment variables and project settings the catalog reads.

| Variable | Default | What it does |
| -- | -- | -- |
| `BOBR_CATALOG_DIR` | unset: no file source can run | The folder file sources read, an absolute path. `compose.yaml` sets `/catalog` |
| `BOBR_CATALOG_ADMIN_PROJECT` | unset: the oldest project | The catalog admin project, a project name |
| `BOBR_CATALOG_OFFLINE` | false | true fetches no public catalog; the embedded seed still loads |
| `BOBR_PUBLIC_URL` | unset: notices carry no link | The app's address, for the link in each notice |

| Project setting | Default | What it does |
| -- | -- | -- |
| `catalog.probe` | unset, which is true | false: a move sends no probe |
| `catalog.notify` | none: notices are only kept | The channels notices go to, at most 20 |
| `catalog.eval_monthly_cap_usd` | 0, which means 100 USD a month | The most the project's move evals spend in one UTC calendar month. Two moves at the same moment can each start evals for the room left, so the month can end up to that room over |
| `catalog.upstream` | unset: every kind is `ask` | The project's [upstream rules](#upstream-rules): `price_change`, `new_version`, `new_model` and `limits_change`, each `ask`, `auto` or `ignore`. A vendor's `upstream` block overrides them for its own changes |

A settings write needs `admin`.

## Safety and cost

This section lists what the catalog never spends, stores or does.

- Sync makes no paid call: list endpoints and public catalogs are free. The only call a move makes is the probe, at most 20 per project per day.
- Fetched data is untrusted: strict decoding, capped lengths, and never rendered as HTML.
- The probe sends a fixed text. The estimator, the measure and drift read only token sums and costs. The catalog stores no call text and never samples a sensitive or zero-retention call.
- Each move, built model, price change and catch-up is an audited registry write, and an undelivered notice stays readable.

bobr never:

- adds a vendor to a route that the current route does not have;
- links by a near match, or creates an identity from a source without one;
- writes a person's price;
- deletes a registry object or a catalog row;
- moves by itself to a preview, an older model, a model the family moved to before, or one whose probe failed;
- moves an operation that names a model, or an embedding operation.

## Walk through it

This section runs the catalog end to end against a local server and two fake vendors. The outputs are real, trimmed.

**Setup.** Build with `make build`, then start two fake vendors ([fake-vendor.md](fake-vendor.md)) and a server with public fetches off. `-listen 127.0.0.1:0` picks a free port: read it from the line each fake prints. `sk-fake-a` and `sk-fake-b` are the fakes' fixed test keys, not real ones.

```sh
export PATH="$PWD/bin:$PATH"   # so bobr below is the one make build made
bin/fakevendor -listen 127.0.0.1:0 -key sk-fake-a &   # fake vendor at http://127.0.0.1:44545
bin/fakevendor -listen 127.0.0.1:0 -key sk-fake-b &   # fake vendor at http://127.0.0.1:39169
FAKE_A=http://127.0.0.1:44545 FAKE_B=http://127.0.0.1:39169
mkdir -p catalog
BOBR_DATABASE_URL='postgres://postgres:bobr@127.0.0.1:5432/catalog_docs?sslmode=disable' \
  BOBR_MASTER_KEY="$(openssl rand -base64 32)" BOBR_LISTEN=127.0.0.1:8080 \
  BOBR_CATALOG_DIR="$PWD/catalog" BOBR_CATALOG_OFFLINE=true bin/bobr serve &
export BOBR_URL=http://127.0.0.1:8080
```

Then a project, the two vendors, a group, an operation and a key for the app. Each vendor key goes in on standard input:

```sh
bobr init --project demo
bobr vendor add fake-a --adapter openai --base-url "$FAKE_A/v1" --note demo
printf sk-fake-a | bobr vendor key set fake-a --value -
bobr vendor add fake-b --adapter anthropic --base-url "$FAKE_B" --note demo
printf sk-fake-b | bobr vendor key set fake-b --value -
bobr group add support --note demo
bobr op add support.reply --group support --note demo
bobr key create app --role call
```

Keep the key `bobr key create` prints once in `BOBR_CALL_KEY`, as the README's first call does.

```text
SOURCE      STATE             LAST OK
seed        never             -
modelsdev   skipped: offline  -
litellm     skipped: offline  -
openrouter  skipped: offline  -
vercel      skipped: offline  -
vendors     never             -
Catalog: 0 models, 0 offers. Ready: no (offline)
```

That is `bobr catalog status` before step 1. The file in step 1 fills the catalog before the seed's first round, so the seed never loads here.

**1. Load a catalog file.**

```sh
cp testdata/catalog/demo-v1.yaml catalog/demo.yaml
bobr set catalog_source demo --spec '{"kind": "file", "location": "demo.yaml"}' --note demo
bobr catalog sync --source demo --json
bobr catalog show acme/swift-2 --json
```

```json
{
  "runs": [
    {
      "id": 1,
      "source": "demo",
      "project": "",
      "status": "ok",
      "payload_sha256": "39fcef8b2bd64988344081b49aafef4ed661290d11a9c212e150bd00c138012e",
      "counts": {"missing": 0, "models": 2, "models_changed": 0, "models_created": 2,
                 "offers": 4, "offers_changed": 0, "offers_created": 4, "unattached": 0}
    }
  ],
  "moves": [],
  "notices": [],
  "running": []
}
```

```json
{
  "model": {"id": "acme/swift-2", "family": "acme/swift", "release_date": "2026-06-01", "status": "ga", "source": "file"},
  "offers": [
    {"provider": "demo-a", "provider_model": "swift-2", "model_id": "acme/swift-2", "linked_by": "file",
     "price": {"input": 2, "output": 8, "source_url": "https://example.com/acme/catalog", "as_of": "2026-11-26"}},
    {"provider": "demo-b", "provider_model": "swift-2", "model_id": "acme/swift-2", "linked_by": "file",
     "price": {"input": 2, "output": 8, "source_url": "https://example.com/acme/catalog", "as_of": "2026-11-26"}}
  ],
  "members": [{"id": "acme/swift-1"}, {"id": "acme/swift-2"}],
  "registry_models": []
}
```

**2. Bind the vendors.** fake-a lists two ids; fake-b lists none yet.

```sh
bobr set vendor fake-a --patch '{"catalog": {"provider": "demo-a"}}' --note demo
bobr set vendor fake-b --patch '{"catalog": {"provider": "demo-b"}}' --note demo
curl -X PUT "$FAKE_A/_fake/models" -d '[{"id":"swift-1"},{"id":"swift-2"}]'
bobr catalog sync --source vendors --json
bobr catalog listings --vendor fake-a --json
```

```json
{
  "listings": [
    {"project": "demo", "vendor": "fake-a", "vendor_model": "swift-1", "model_id": "acme/swift-1", "matched_by": "offer", "missed": 0},
    {"project": "demo", "vendor": "fake-a", "vendor_model": "swift-2", "model_id": "acme/swift-2", "matched_by": "offer", "missed": 0}
  ]
}
```

**3. Never a near match.** A minute after the last vendors sync (sooner answers 429 `limited`):

```sh
curl -X PUT "$FAKE_A/_fake/models" \
  -d '[{"id":"swift-1"},{"id":"swift-2"},{"id":"Swift-2"},{"id":"swift-2-0611"},{"id":"swift-latest"}]'
bobr catalog sync --source vendors --json
bobr catalog review list
```

The run counts `"listings": 5, "matched": 2, "unmatched": 3` and sends one `review.opened`. `acme/swift-2` still has its two offers.

```text
ID  KIND       SUBJECT              STATUS  NOTE
3   unmatched  fake-a/swift-latest  open    moving alias
2   unmatched  fake-a/swift-2-0611  open    suggest: acme/swift-2
1   unmatched  fake-a/Swift-2       open    suggest: acme/swift-2
```

**4. Follow a family.** `support.reply` names the family and follows it. `support.pinned` names the model and pins it.

```sh
bobr model add swift-2 --tier fake-a=swift-2 --tier fake-b=swift-2 --catalog acme/swift-2 \
  --price-input 2 --price-output 8 --thinking-levels low,medium,high --note demo
bobr set family swift --spec '{"catalog_family": "acme/swift", "current": "swift-2", "follow": "latest"}' --note demo
bobr op set support.reply --model swift --note "follow swift"
bobr op add support.pinned --group support --model swift-2 --note demo
```

Then 20 calls to `support.reply` and 5 to `support.pinned` with the app key, each like this:

```sh
curl http://127.0.0.1:8080/v1/chat/completions \
  -H "Authorization: Bearer $BOBR_CALL_KEY" -H 'X-Bobr-Operation: support.reply' \
  -H 'Content-Type: application/json' -d '{"messages": [{"role": "user", "content": "Say hello."}]}'
```

A `support.reply` row has `"model": "swift-2"`, `"family": "swift"` and `"catalog_model": "acme/swift-2"`. A `support.pinned` row has no family. `bobr family status swift --json`:

```json
{
  "name": "swift",
  "catalog_family": "acme/swift",
  "follow": "latest",
  "current": "swift-2",
  "newest_served": "acme/swift-2",
  "waiting": null,
  "skipped": []
}
```

**5. A release no route vendor serves.**

```sh
cp testdata/catalog/demo-v2.yaml catalog/demo.yaml
bobr catalog sync --source demo
bobr family status swift --json
```

```text
run 4 demo: ok models 3, models_created 1, offers 6, offers_created 2
```

`swift` stays on `swift-2`, with `"waiting": {"model": "acme/swift-3", "reason": "no vendor in swift-2's route serves it"}`, and one `family.waiting` notice: `swift waits for acme/swift-3: no vendor in swift-2's route serves it.`

**6. The move.**

```sh
curl -X PUT "$FAKE_A/_fake/models" -d '[{"id":"swift-1"},{"id":"swift-2"},{"id":"swift-3"}]'
bobr catalog sync --source vendors --json
bobr calls list --op bobr.probe
bobr audit list --limit 2
```

The sync answers one move, with `"predicted": {"delta_monthly_usd": 0.0192, "delta_percent": 50, "basis": "20 calls over 1 day on 1 operation"}`, and the `family.moved` notice whose text is the one in [The message](#the-message). One probe ran first, and the model and the move were written by `catalog`, actor kind `system`:

```text
STARTED               OPERATION   MODEL    VENDOR  STATUS  IN  OUT  COST
2026-11-26T10:13:42Z  bobr.probe  swift-3  fake-a  ok      12  5    0.000096

ID  WHEN                  KIND       NAME            VERSION  ACTOR    NOTE
17  2026-11-26T10:13:42Z  family     swift           2        catalog  follow latest: acme/swift-3 served by fake-a since 2026-11-26 10:13 UTC
16  2026-11-26T10:13:42Z  model      swift-3         1        catalog  build acme/swift-3 for family swift: served by fake-a
```

The built `swift-3` routes to fake-a only (fake-b does not list it yet), at the catalog's price: `{"input": 3, "output": 12, "source": "catalog", "source_url": "https://example.com/acme/catalog", "as_of": "2026-11-26"}`. The next `support.reply` call answers `X-Bobr-Model: swift-3`.

**7. Revert.**

```sh
bobr family revert swift --note "test revert"
bobr notice show 4
```

```text
swift moved back from swift-3 to swift-2 (move 1 reverted).

swift moved back from swift-3 to swift-2.
Reverted by admin: test revert
The catalog will not move swift to acme/swift-3 again by itself. To move it there: bobr family move swift --to swift-3 --note "<why>"
```

After another vendors sync, `bobr family status swift` still reads:

```text
family swift: current swift-2, follow latest, catalog family acme/swift
newest served: acme/swift-3
waiting: nothing
skipped: acme/swift-3
```

That sync also marks the three ids from step 3 gone (`gone 3`): fake-a has left them out of two lists in a row.

## The app

This section says what the catalog's screens show. [web.md](web.md) lists every screen.

- **`#/catalog`** (Models > Catalog, Identities): what changed in the last week, then every identity, searched and filtered by lab, family, provider and status. A row also says what the project has of the identity: its vendors whose own list holds it, its model of it and that model's own price. One identity's page shows its facts, every vendor's offer side by side (USD per 1M tokens), its family's timeline in release order, and the project's models that are it. Someone with the `change` role adds it to the project from there with Add to project: a name (the identity's model part to start), each project vendor that lists it now as first choice, fallback or not used, and an optional note. The button is off when no vendor of the project lists it.
- **`#/families`** (Models > Families): each family with its catalog family, the model it runs, the follow switch, and what comes next (its newest served member, or why a newer one waits). A column's header sorts the list, and the address keeps the order (`#/families?order=follow`). Someone with the `change` role adds one with New family: a name, the catalog family it follows (`lab/line`), the model it runs now, and whether it follows each new release; the review says the change in words before it is saved. One family's page (`#/families/<name>`) shows where it stands and the timeline of its moves with the message each sent. Move is the page's button, Revert the last move is under More, and the follow switch is on the page; each opens a dialog with an optional note.
- **`#/upstream`** (Settings > Upstream changes), under Where bobr looks: each vendor's list and each source with its last check. Someone with the `change` role runs a sync there with Check now, as `bobr catalog sync` does, on one source, on `vendors`, or on everything.
- **`#/review`** (Models > Review): the review queue and the retirement map. Each item is a row drawn as the inbox draws one: a mark, amber while the item waits and red while its test calls fail, then one sentence, the inbox's words for it, and a last line with its kind, what it is about, such as Family swift or Source demo, size check (the stored key is its tooltip), and its age. One of an item's buttons says what accepting it does: Map this id, Write this price, Run without guards, Keep the current model for a held or tied family and for failing test calls, or Keep this link for a conflict; the last two kinds of button close the item and change nothing else. The other says what rejecting it does, so the two never read as one choice: Reject this id, Keep the current price for a guard about a price, Reject the change for any other guard, and Dismiss where accepting already changes nothing. Every row has an outlined button first and a quiet grey one after it, and the outlined one is the action that puts nothing at risk: accepting, on every item but a guard. Accepting a guard item skips a guard, so there the button that keeps what is stored (Keep the current price, Reject the change) is the outlined one and comes first, and Write this price or Run without guards is the quiet one; where the price would change more than 10 times, the form that skips the guard warns how far it would move. A button opens its form under the row, one form at a time; the form takes the keyboard, and Escape closes it. The Show switch at the top shows Open, All, or Retiring, the retirement map (`#/review?status=all`, `#/review?view=retiring`), and counts the open items and, once All was read, every item. The map picks its window (30 days, 90 days or a year) and sorts from a column's header; the address keeps both (`&within=30`, `&order=-spend`). A model that retires within a month is amber, however soon: nothing on the map is red. An admin accepts and an editor rejects; a moving alias offers only Reject; an editor reopens a rejected unmatched id with Reopen. An unmatched id says whether a route of the project sends it. Every value of an item came from outside bobr, so it is shown as text: a vendor, a family, a model or a catalog identity the item holds links to its page, and an id is in the code font. `#/review?source=<name>` shows only that source's guard items, with Show all to go back.
