---
test: demo
---
# The app

bobr's web app is built into the `bobr` binary and served at `/` of the bobr server, so there is nothing else to deploy. This page covers signing in, each screen in the navigation and what a person can do there, which role each action needs, and the phone layout.

## Open it

Open the server's URL in a browser. On the demo that is `$BOBR_URL`, and it answers:

```sh test
curl -fsS -o /dev/null -w '%{http_code}\n' "$BOBR_URL/"
```

```text output
200
```

The release archives and images carry the app. A binary you build from a checkout carries it only when you run `make web` (Node 24 and pnpm) before `make build`; without it, `/` shows a page that says so.

The app reads and writes through the same admin API as the [CLI](../cli.md) and the [MCP server](../mcp.md), with the same role checks and the same audit rows. It shows no data before you sign in.

## Sign in

The app signs in one of two ways, and `GET /healthz` says which (`sign_in`):

```sh test
curl -fsS "$BOBR_URL/healthz" | jq -r .sign_in
```

```text output
key
```

- **With a key** (`key`, the default and the demo's): paste a bobr API key with the role `read` or higher, such as the admin key `bobr init` printed. The browser keeps it for the tab, or on the device when you tick "Keep me signed in on this device". A `call` key cannot sign in.
- **With OpenID Connect** (`oidc`, when the server sets `BOBR_OIDC_ISSUER`, `BOBR_OIDC_CLIENT_ID` and `BOBR_PUBLIC_URL`, and optionally `BOBR_OIDC_CLIENT_SECRET` and `BOBR_OIDC_ALLOWED_DOMAINS`): "Continue with single sign-on" signs you in with your work account, as a member of the project. An admin adds members with a role first, by email or for a whole domain, with `bobr member set ana@example.com --role admin --note "first admin"`; until then nobody can sign in. In this mode the app takes no key. [Security](../run/security.md) covers setting it up.

The first row of the sidebar names the project, and its menu copies the name (Copy project name). The last row shows who you are and your role; its menu holds the light or dark theme and Sign out.

## Find your way

The sidebar lists nine sections in three groups, under a Search row:

- Home and Inbox. Inbox shows how many items need you.
- What the project is made of: Agents, Operations and Models.
- What it does: Calls, Monitoring, Evals and Spend.

Settings is the link at the sidebar's foot. A section opens on its first tab, and its other tabs are in the header beside its name:

| Section | Tabs |
| -- | -- |
| Home | Home (`#/home`), the page the app opens on |
| Inbox | Inbox (`#/inbox`) |
| Agents | Agents (`#/agents`); for an admin also API keys (`#/keys`) and People (`#/people`) |
| Operations | Operations (`#/operations`), Prompts (`#/prompts`), Experiments (`#/experiments`) |
| Models | Models (`#/models`), Vendors (`#/vendors`), Catalog (`#/catalog`) |
| Calls | Calls (`#/calls`), Traces (`#/traces`), Batch (`#/batch`), Cache (`#/cache`) |
| Monitoring | Dashboards (`#/dashboards`), Alerts (`#/alerts`) |
| Evals | Runs (`#/evals`), Suites (`#/suites`), Judges (`#/judges`), Labels (`#/labels`), Datasets (`#/datasets`) |
| Spend | Overview (`#/spend`), Budgets (`#/budgets`), Tenants (`#/tenants`) |

A line over the header says where you are: the project, the section, and on an object's page the list it came from, each a link. A tab with parts of its own, such as Prompts with its All prompts and Variables, shows them as a switch at the start of its toolbar.

Settings opens as a page of its own. The sidebar gives way to a menu that starts with Back to app and lists the pages under four headings: Project (General, Upstream changes, Export, History), Access (Members and roles), Notifications (Channels) and Integrations (Observability).

### Search

Search, the first row of the sidebar, opens with Ctrl+K, or Cmd+K on a Mac. With nothing typed it lists Recently viewed, the last eight pages you opened in this project, and then Pages, every tab you can see. Type to find a page or an object by name: an operation, a model, a vendor, a prompt or a budget, and for an admin an agent. The arrow keys move through the results, Enter opens one and Escape closes the search.

### Where the old places went

The app had six sections before; these are the places that moved:

| Before | Now |
| -- | -- |
| The app opened on Inbox | It opens on Home; Inbox is the second row of the sidebar |
| Spend > Keys and agents | Agents, with a tab each for Agents, API keys and People |
| Connect an agent, over the keys (`#/keys/connect`) | a flow of its own from the Agents tab (`#/agents?connect=`) |
| Calls > Analytics (`#/analytics`) | Monitoring > Dashboards: a chart opened large over a dashboard |
| Settings > Notifications > Alert rules | Monitoring > Alerts |
| Settings > Notifications > Channels (`#/observability/channels`) | Settings > Channels (`#/channels`) |
| Settings > Project, Access and Integrations | Settings > General, Members and roles, and Observability, at the addresses they had |
| Capacity (`#/capacity`) | the load is on the model and vendor pages |

An old address still opens the right place, so a link in a mail or a chat keeps working. `#/keys/connect` opens `#/agents?connect=`, and `#/observability/channels` opens `#/channels`. `#/analytics` opens Monitoring > Dashboards, and an address that named a measure there opens that chart large over the Overview dashboard, with its grouping, filter and dates. `#/capacity` opens a model's page with `?model=<name>`, a vendor's page with `?vendor=<name>`, Models > Vendors with `?view=vendor`, else Models > Models. Every other address stays where it was. The page of an operation, a model or a vendor opened under one of its former names moves to the name it has now, and says so.

## Home

Home (`#/home`) is one page of what to look at first:

- **Needs you** has the first three open items of the inbox, each with the buttons it has there, and a link to the rest.
- **Get started** is a checklist for a new project: Add a vendor key, Add a model, Send your first call, Connect an agent (for an admin), Set a budget and Run your first eval. A step that is done shows what was found, such as how many vendors the project has, and the others each open the place where the step is done. Once the project has calls the list folds to one row. Dismiss hides it, with an Undo, and it goes by itself when every step is done.
- **Last 24 hours** has four figures, Spend, Calls, Error rate and p95 latency, each against the 24 hours before. A figure opens its chart by operation on the dashboards.
- Four short lists of at most five rows, each with a link to the whole list: the agents and the operations by spend this week, the recent traces, and the budgets nearest their limit. Only an admin sees the agents.

## Send your first call

Send your first call is a sheet over the Calls page (`#/quickstart`). It opens from the step on Home, from Send a call in the header of Calls and Traces, and from the same button in those lists while they are empty.

1. **How you call**: curl, an SDK, or an agent. An agent goes to Connect an agent instead.
2. **Key**: an admin makes a key here (Create a key), and sees it once to copy. Anyone else is told to ask an admin for one and set it as `$BOBR_KEY`.
3. **Snippet**: the call, with the server's address, one of the project's models and the key filled in. Copy snippet copies it.
4. **First call**: the sheet checks every 3 seconds for a call. When one arrives it says so, and the button becomes Open the call.

[Quickstart](../quickstart.md) does the same from a terminal.

## How a list works

Every list in the app is built from the same parts, so what you learn on one works on the others. The table of screens below says which lists lack a part.

- **The toolbar** is the row over the list. It holds, in this order, what that list has of: the saved views, the time range, a switch between the list's parts or states, the search field, Add filter, and at the right the Columns and Row height menus.
- **Search** finds rows by the words you type. The same field takes typed filters: `model:large-1` keeps the rows with that value, `-model:large-1` leaves them out, and `model:large*` matches the start of a value. The Search help button beside the field lists the forms and the keys that list takes.
- **Add filter** builds the same filters from menus: pick a field, then a value. Each filter shows as a chip you can change or remove, and Clear all removes them.
- **The address keeps the search and the filter**, so a link to a list opens the same rows, and Back returns to the list as it was.
- **Saved views** are on Calls, Traces and a chart opened large on the dashboards. A view keeps the search, the filter and the range under a name. Open one from the first menu of the toolbar, and save the list as it is now with Save current as a view. After you change an open view the menu offers Save changes and Save as new. With the `change` role you can tick Shared, which gives the view to everyone in the project; otherwise it is yours.
- **Columns** hides and shows columns, and puts them back with Reset columns. **Row height** is Comfortable or Compact. The browser remembers both for each list.
- **Sorting**: a column head that sorts is a button.
- **The foot** of the list says how many rows it shows. A long list loads a page at a time, with Load more. An empty list says what would fill it and offers the one button that starts it; a filter that matches nothing offers Clear filters.
- **A row opens its object.** On most lists that is the object's own page. On Calls, Traces, Alerts and Cache the row opens beside the list, which stays where it was: J goes to the next row and K to the previous one, the panel's bar says which row it is ("2 of 14"), Copy link copies the address of that row, and Escape closes the panel. A trace also has a button for its full page. On a narrow window the panel covers the list.
- **With the keyboard**, the arrow keys move from row to row, and Enter or Space opens the row.
- **Many at once**: where your role allows it, each row has a tick box, and Shift with a click ticks the rows between. A bar under the list says how many are selected and offers what can be done to them together, such as Edit settings, Rename or Delete. An action opens a form, then the server's review of every object it changes, then writes. Two or more objects change as one change set: one entry in Settings > History, and the message that confirms it has one Undo for all of them ("Undo all 3"). A new filter clears the ticks, so an action reaches only rows you can see. [Edit many at once](../recipes/edit-many-at-once.md) walks through it.
- **On a phone** each row is two lines: its mark, its name and one figure at the right, then the other values, each after its column's name. A row holds at most six columns, and the column heads give way to one line with Select all and Sort.

## How an editor works

Creating and editing an object happens in a sheet that slides over the page, with the page still behind it.

- The sheet has one filled button. On a stored object it reads Review changes: the server checks the edit with a dry run and the sheet says in sentences what would change. The button then reads Save and the kind, such as Save budget, and Back returns to the form. On a new object the two steps read Review and create, then Create and the kind.
- The review step takes an optional note, kept with the change in the history.
- A save goes through only if the object is still at the version you opened. Otherwise the sheet says so and nothing is written.
- After a save the sheet closes and a short message at the foot of the screen confirms it, such as "Saved the budget `team-a`." A message with an Undo stays until you dismiss it; the others leave after four seconds.
- Closing a sheet with changes in it asks first.
- The sheet's More menu has Copy as JSON, read only, for people who script against the API, and for most kinds Delete. An experiment and a model have no Delete there: a model is deleted from the bar of the Models list.
- The fields are forms, never raw JSON. The one value written as JSON is a schema check's JSON Schema.

Revoking an API key or a tenant key, switching a tenant key's mode and deleting a pick are audited but final: nothing reverts them. A revoked API key's next request gets 401, and the project's last admin key cannot be revoked.

### Starting from a template

Where a new object has common shapes, its button first asks which one you want and then opens the form filled in for it. Every picker also has a card for an empty form.

| Button | It asks | Templates |
| -- | -- | -- |
| New operation | What should it do? | Chat reply, Classifier, Extraction, Embedding, Rerank, Agent step with thinking, Judge, or Empty operation |
| New alert (`#/alerts?new`) | What should the alert watch? | Error rate spike, Cost per hour over an amount, p95 latency over a time, A budget near its limit, A vendor failing, or Custom rule |
| New budget | What should it limit? | Project cap, watch only; Daily cap per operation, reroute; Monthly limit per tenant, block; Daily tokens per model, block; or Empty budget |
| New suite | What should it check? | Exact answers, Structured output, Judged quality with a gate, Agent trace limits, or Empty suite |
| New vendor | the provider | one card for each preset the server knows, or Empty vendor |
| Connect an agent (`#/agents?connect=`) | What is connecting? | one card for each agent client, an OpenAI-compatible SDK, or Just a key |

A template sets what the shape needs and leaves the rest to you. A new operation's template sets its type and settings, never its model or its group. A model has no template: Add a model, on the Models tab, opens the Catalog, where a model is added from its identity.

## The screens

Every screen reads with the role `read`, except the API keys and People tabs, which only an admin sees.

| Section > tab | What it shows | What you can do there |
| -- | -- | -- |
| Home | what needs you, the steps a new project has left, the last 24 hours and the top of four lists ([Home](#home)) | act on an inbox item; open a step of Get started, or hide the list; open a figure's chart or a list |
| Inbox | three lists, each a tab of the header with its count. Needs you is what needs a decision, newest first: what changed outside bobr (prices, newer versions, new models at a vendor, retirements, limits), thinking levels a model does not take, budgets near their limit, firing alerts, undecided eval gates, refused vendor keys and judges short of labels. Applied automatically is what bobr applied by itself under your rules, and Dismissed what was dismissed. A row starts with one mark, amber while it waits and red while its calls fail now, and ends with its group and its age. Under its sentence, an item names what acting on it touches and what last week's calls would have cost at the new price, and marks a guess, a price not confirmed, a price set by hand and when a retirement lands. Under the list, one line says how many model ids and catalog prices wait in the review queue. The sidebar shows how many items need you | filter by group with the switch (All, Models, Vendors, Spend, Quality, Config) or by kind with Add filter; the address keeps the tab, the group and the kind (`#/inbox?state=dismissed&group=models&kind=price_change`); open what an item is about; open the rules (Rules); a person with the change role applies a new price (Use this price), or applies it and follows the vendor's price from then on (Always follow); adds a model a vendor lists (Add model); applies new limits (Apply limits); sets each setting a thinking-level item names to a level its model takes (Fix levels), with an optional note; opens Replace a model for a newer version (Review switch); undoes what bobr or a person applied (each asks first in one sentence, with an optional note, and offers an undo right after); ticks items and applies each one's first action as one change set (Apply), after a review of each object, with one undo; dismisses one or many items, undoes a dismissal and restores a dismissed item (Restore); an admin releases a held catalog source (Release) |
| Agents > Agents, API keys, People | everything that can spend in the project, on three tabs, highest spend this month first. Agents has every live key made for an agent client or with a role above `call`, API keys every other live key, and People every person who made calls this month or in the last 7 days, bobr's own callers (`evals` and `catalog`) and every caller with a quota and no key. A key's row starts with its state (active, idle, stale, blocked by its quota, or unused), then its name, when it was last used (to about a minute; a key not used since the server started recording shows a dash), on Agents its client, its role (the tenant and grants it is bound to are in the role's hover), its spend this month, its quota with how much of it is used, a link to its budget, in red past its limit with what that does to the calls, its calls in the last 7 days, from spend by caller, and its error rate over them. When and by whom a key was created is a column to switch on. Revoked keys show only under Revoked, each with when and by whom it was revoked. Under the list, one line says how many of the rows listed spent how much this month and how many revoked keys are under Revoked; when a row has a quota, the next says that a quota counts only the calls the project pays for with its own vendor keys, in its own day or month, while Spend counts every call this month. Someone who is not an admin sees Agents only, with every caller and its spend. Never a key itself: bobr shows a key once, where it is made, and the name's hover has its first 12 characters | search a tab, and filter it by role, client, state, spend or calls; the address keeps the filter (`#/agents?role=admin`); switch between Live and Revoked (`#/agents?show=revoked`); sort by a column, hide columns and set the row height; a key's name opens its page (`#/agents/<name>`), and a person's name their calls this month on the Calls page; Connect an agent, in the header, opens the setup (`#/agents?connect=`); an admin makes a key of any role with New key, with a name, a role, a tenant for a `call` key and an optional note, and sees it once to copy; an admin ticks rows to set or remove their quota, change the role of many keys or revoke them, or ticks one key to rename it, each after a review of what changes |
| Agents > an agent's page | one key (`#/agents/<name>`): its state, its spend, calls, error rate and p95 latency over 7 days, where its spend and errors go, its recent traces, its quota and its key ([An agent's page](#an-agents-page)) | open its calls; an admin sets or removes its quota, changes its role, renames or revokes it |
| Operations > Operations | every operation in one list, by group, with a mark for its last 24 hours (serving, failing, or no calls), its model, the vendors its calls go to in route order, a grey chip for an A/B test or a sensitive operation, its calls, p95 and error rate over the last 24 hours and its cost over 7 days; its thinking level and its type are columns that start hidden. The foot of the list sums the rows shown. With one group in the address (`#/operations?group=support`), a line over the list names the group and what it sets | search by name, filter by group, type or model (Add filter, or typed as `group:support`; the address keeps it), pick a group from Groups, sort, and choose the columns and the row height; open one (`#/operations/support.reply`): its model, its thinking level in the vendor's words, with what each vendor is sent and a warning when the model lacks the level, its variants, its settings and where each comes from, privacy and picks, its overrides and what uses it, with its route and its changes each on a tab of their own; add a group (New group) or an operation (New operation), which starts from a template or an empty form; edit one (Edit), rename it (Rename) or delete it from the editor's More menu; edit a group or rename it from its line (Edit group, Rename group); add or edit an override (New override); revert a change on the Changes tab (Settings > History reverts the one that created it); edit the route of the model it runs (Edit route); tick operations to change their model, thinking or settings, move them to a group, rename or delete them |
| Operations > Prompts | two parts, switched at the start of the toolbar: All prompts (`#/prompts`), every prompt by name with its folder, its labels, newest version, last change, bindings and last 7 days of calls; and Variables (`#/prompt-variables`), every template variable across prompts with the prompts that use it, whether they leave it optional, its default and its description. A prompt's page has four tabs: Versions, Diff, Labels and Used by | search either list and narrow it with Add filter (Label, Type and Tag on All prompts; Label and Tag on Variables), and pick its columns and row height; open one: its versions, a diff of any two, its labels and bindings; move, promote or remove a label (Move a label, Promote, Remove), after the label's checks have run; edit a prompt (Edit, or New prompt for a new one) in the editor (`#/prompt-edit`): its template, variables, examples, description and tags, saved as the next version with Save; try it in the playground (Try, `#/playground`): up to four columns side by side, each a version, a label or a draft, run for real with Run as test spend, with the variables filled from an example or from a call (Load from call); download the variables as CSV (Download CSV); tick prompts to move a label, rename or delete them |
| Operations > Experiments | the A/B experiments (`#/experiments`), running ones first and drafts last, each with its state, its operation, its current phase with each variant's weight, how long it has run, its split check and the primary metric's change for each variant. An experiment's page has two tabs, Results and History | search the list and narrow it with Add filter (State, Operation); open one: its result in one sentence, what each variant ran, then its numbers by phase (the split check, the metrics, the guardrails and the newest replay), and under History how the primary metric moved hour by hour and a timeline; with the `change` role, ramp, stop or conclude it (Ramp, Stop, Conclude), each with an optional note; replay a phase on an eval suite (Replay); create one (New experiment), edit a draft or a running one (Edit) in a form, or start a draft (Start), after a review of the shares and what starts |
| Models > Models | every model, with its types, its price per 1M tokens in and out: its own, else what its route vendors bill (also when each has its own), as a range when they differ; a price the plan pays reads Included; under the price, how it is kept (follows vendor prices, set by hand, partly set by hand, or Price not confirmed for a copied one); its route, each vendor a tag that opens the vendor, tier by tier; and each model's upstream state (up to date, a newer version, its price changed, retiring or retired), as a mark before the name and in words | narrow the list with the Types switch, the search field (a model's name, catalog id or aliases) and Add filter (by vendor); the address keeps the filter (`#/models?type=chat&vendor=fake-a`); hide columns and set the row height; Add a model opens the Catalog, where a model is added; open one (`#/models/large-1`): its upstream state beside its name and, when it needs a look, in an amber line with Review switch for a newer version and Open in inbox while an item waits, its price and where it comes from (its own, else the first route vendor with one), its thinking levels with how many operations use each, its route with the price each vendor bills, each route vendor's live load next to its limits, with whether bobr has stopped sending to it now and for how long, and when bobr stops sending to a vendor that keeps failing, its capabilities, the catalog's facts for the identity it names, every place that names it, operations first (Used by), its last 7 days of calls and spend, and its history; with the `change` role: edit it (Edit): its types, family, capabilities and price; rename or duplicate it from the page's More menu, or replace it everywhere (Replace everywhere); edit its route in a form (Edit route): its tiers in order; each vendor's lane (live, flex or batch), weight, limits and timeout; under an entry's More, its service tier, failure rules, stream waits, retry time, token limits, thinking level, temperature, speed, rate limit and call type, and its own price, capabilities, dialect, privacy claim and prompt cache rules; whether a tier shares its load as a pool; its aliases and the time kept for its last tier; revert a change from its history; tick models to replace them (Replace with...), change their vendors, set their limits, choose whether their prices follow the vendor's, rename or delete them |
| Models > Vendors | the list (`#/vendors`): each vendor with a mark for how the last check of its model list went, its adapter and the host of its base URL, the secret its key comes from and how many extra headers it sends (header values are never shown), the privacy it declares, what bobr does with its price changes, the last upstream change bobr saw there, with what became of it, and how many of the project's models route to it, a link to those models. A vendor's page (`#/vendors/fake-a`) shows its calls and spend of the last 7 days, how bobr connects to it, how its prices are set and what bobr does when it changes a price (its own rule or the project's), with how many of its price changes wait in the inbox, the limits and live load of every model that routes to it, with whether bobr has stopped sending that model's calls there now, and its billing holds ([Capacity](../capacity.md)), the models it lists, each new, in use, available, with a changed price, retiring or gone, with its price and context at the vendor, or why bobr does not list them, every place that names it (Used by), and its history | search the list by name or base URL, filter it by adapter (Add filter, or `adapter:mapped` typed in the search field; the address keeps both), and choose its columns and row height; open one. An admin adds a vendor with New vendor, which offers the server's presets as cards (Start from a preset) and Empty vendor beside them; edits a vendor (Edit) and its privacy (Privacy) from a row's menu or its page (Edit vendor); edits a mapped vendor's call mapping (Mapping) and runs its samples against the unsaved form (Run samples); deletes a vendor from the form's More menu; releases a billing hold from its page (Release hold), with an optional note; sets its price rule (Change), with an optional note; and rotates its key or renames it from its page's menu. Someone with the change role picks ids and adds them as models, after a review of what is created, and narrows the listed models with Show. Tick vendors to set the limits of the models that route to them (Set limits), and an admin also sets their price setting (Price setting), rotates one vendor's key (Rotate key) or renames them (Rename) |
| Models > Catalog | three parts, switched at the start of the toolbar: Identities (`#/catalog`), every model identity bobr knows with its status, family, release date and context, under a line that says what changed in the catalog since last week; an identity's page (`#/catalog/acme/swift-3`) has its facts, what each vendor offers it for, its family in release order and the project's models that are it; Families (`#/families`), each family with its state, the catalog family it follows, the model it runs, whether it follows and what comes next; and Review (`#/review`), the review queue, open items first, and under Retiring the project's models that retire within 30 days, 90 days or a year, with what names each ([The catalog](../catalog.md)) | search each list and narrow it with Add filter; the address keeps the filter; with the `change` role, add an identity to the project from its page (Add to project), with the vendors that list it as first choice or fallback; create a family (New family), follow, move and revert one (Move, Revert), where a locked family needs an admin; reject a review item (Reject) or reopen a rejected one (Reopen); an admin accepts a review item, with a button that says what accepting does (Map this id, Write this price, Run without guards, Keep as is); each decision takes an optional note |
| Models > Replace a model | a page, not a tab (`#/replace`), opened from a model's page (Replace everywhere, or Review switch on a newer version), the Models bar's Replace with... or the inbox's Review switch, in three steps: the old and new models compared (price, context, thinking levels and vendors), every place that names the old one with a checkbox, grouped by what holds it, with what it becomes, and the server's review. Until a new model is picked, it lists the places and Apply stays off | with the `change` role, pick the new model or type a new name, which bobr adds with the old model's route, limits and price settings; untick the places to leave, and pick a thinking level where the new model lacks the old one; move the ticked places to the new model as one change set (Apply), with an optional note, then undo it from the page or History (a move of one object is a plain change, reverted on its own). The old model stays ([Replace a model everywhere](../recipes/replace-a-model-everywhere.md)) |
| Calls > Calls | every call through the gateway, newest first, under its day, its vendor attempts grouped under it: its status, operation, start time, duration, tokens, cost, model, vendor, caller, tier and attempt count | open a saved view or save the list as one; pick the time range; show all calls or only the failed ones; search by operation, model or caller, or type terms such as `vendor:fake-a` or `tier:0`; add a filter (Add filter); hide columns and change the row height; a call id typed in the search opens that call; open a call beside the list (`#/calls/<call_id>`): its attempts, each with the thinking level it asked for and was sent; its captured text as Input and Output when capture kept some and the call was not sensitive; and under Attributes the route it took, drawn as the model page draws a route, with what each vendor's tries came to, its tokens and cost and a link to its trace; under Feedback its scores, and with the `change` role Add to dataset; move to the previous or next call, and copy a link to it (Copy link) |
| Calls > Traces | every trace, newest first, with its status, name, start, duration, cost and steps; Sessions (`#/traces/sessions`) and Users (`#/traces/users`) are the same traces by session and by user ([Traces](#traces)) | open a saved view, pick the range, search and filter; open a trace beside the list (`#/traces?peek=<trace_id>`) or on its own page (`#/traces/t/<trace_id>`); open a session or a user; with the `change` role, comment on a trace, add it to a dataset or send it to be labelled |
| Calls > Batch | two parts, switched in the toolbar: Jobs, the batch jobs newest first, with each job's state, operation, rows done, lanes, cost, savings, deadline and time left; and Targets, what bobr measured about each route entry a job can go to, such as `fake-a@batch`, or the priors it plans with until it has 10 samples ([Batch](../batch.md)). A job's page (`#/batch/<id>`) shows what it cost against running every row on sync, its rows by state, how its chunks ran against the deadline and its events | search and filter them: jobs by state and operation, targets by model, vendor, lane and source; hide columns and change the row height; open a job, and from its page its calls (Calls of this job). The app only reads here: jobs are made with `bobr batch submit`, the API or an SDK |
| Calls > Cache | two parts, switched in the toolbar: Responses, what the response cache saved, over the whole project and by operation (calls, hits, misses, bypasses, hit rate and what was saved); and Prompt cache, the operations by prompt cache tier, with the share of each prompt bobr predicted the vendor's cache would read and the share it read | pick the window; search and filter the operations; sort Responses by a column; hide columns and change the row height; open an operation beside the list: on Responses its calls by cache status day by day and why calls bypassed the cache, and with the `change` role purge its stored answers (Check, then Purge), with an optional note; on Prompt cache its read share day by day, its plan's levers and their history, the vendor's fit and its recent misses |
| Monitoring > Dashboards | seven dashboards that come with bobr, Overview, Cost and tokens, Latency, Errors, Vendors, Cache and Agents, and the ones the project made, each a page of figures and charts over one time range ([Dashboards](#dashboards)) | pick the range, group every chart by operation, model, vendor or caller, and filter; open a chart large (`?chart=<key>`); make a dashboard (New dashboard) and add charts to it (Add chart) |
| Monitoring > Alerts | the project's alerts and their state, the firing ones counted on the tab | search and filter them by state, metric, channel or severity; open an alert beside the list (`#/alerts/<name>`): its rule, a 24-hour chart against its threshold and its events; mute, disable or edit it. A person who may change alerts adds one with New alert, from a template or a custom rule, and ticks alerts to edit their channels, severity, mute and on or off, rename or delete them |
| Evals > Runs | the recent runs of every kind, newest first, 50 at a time, with each run's suite, operation, kind, result, cost and status, and when it started; a filter by suite, operation, kind (by the words the Kind column shows) and status that lives in the address (`#/evals?operation=support.reply`); a run's page (`#/evals/runs/<id>`) leads with its result for every candidate, then what was tested, the results by check and its cases, each opening in place, then the numbers, and a running run's page follows it until it ends ([Evals](../evals.md#in-the-app)). Verdict drift opens from the header (`#/drift`): for an evaluation operation, each question's daily value per vendor against its baseline, with the days each flag fell on | add a filter (Add filter), hide columns and change the row height; open a run from its row; on a run's page, show all cases or only the changed, the failed or the ones with an error; with the `change` role, start a run (Start a run), after a preview of what it will test; stop a running or paused run (Stop); run a finished run of a suite again (Run again); rescore a done or stopped run (Rescore), after a preview of what it will score; make a passed candidate the operation's default (Make it the default), after a review; tick cases on a run's page to ask people to label them (Ask people to label) or add them to another dataset (Add to a dataset). On Verdict drift, pick the operation, the question, the days, the fewest answers and the threshold; the address keeps them |
| Evals > Suites | every suite with the operation it tests, its dataset, its checks, its last result (passed, failed or undecided, with its score), the trend of its runs and its judges; a suite's name opens its runs; a filter by operation, dataset and text that lives in the address | search the list, add a filter, hide columns and change the row height; with the `change` role, start a run of a suite (Start a run, in its row); create a suite (New suite), from a template (Exact answers, Structured output, Judged quality with a gate, Agent trace limits) or empty (Empty suite), or edit one (Edit) in a form: what it tests, its checks as cards and its bar in sentences; delete one from the form's More menu; a schema check's JSON Schema is the one value written as JSON; tick suites to set how many times each case runs and their spend cap (Edit settings), rename or delete them |
| Evals > Judges, Labels, Datasets | the judges and their calibration, filtered by kind, status, rubric and text; a judge's page leads with whether its scores count and why, with the next step, then what it judges (its rubric's questions and choices, its model, the suites that use it), where it disagreed with people on its newest calibration and its recent verdicts, with its statistics under The numbers ([Evals](../evals.md#a-judges-page)); the label queues, one per rubric, with how many answers are left to label and done and the judges that still need labels; the datasets with their kind, their operation and their counts of cases, filtered by kind, operation and text, and a dataset's page with its cases, the held-out ones marked | label answers, from a judge's page in its rubric's queue (Label answers) or from Labels, one answer at a time: the number keys mark, Enter goes to the next and S skips; with the `change` role, create a judge (New judge), edit or delete one from its page (Edit judge) and calibrate it (Calibrate), create a rubric (New rubric, on Labels) and edit one from its label queue or a judge's page (Edit rubric); create a dataset (New dataset) and add cases to it from a file (Add from a file); tick judges to edit their model, max tokens and temperature (Edit settings), rename or delete them; tick datasets to give them one description (Edit description) or delete them, all or none, or tick one to rename it |
{{Spend > Overview}}
| Spend > Budgets | every budget with its state, what it counts, its window, how much of it is used and whether it blocks, reroutes or only watches, the ones that block first; a split budget shows its spend across its buckets; a budget's page shows what it counts, its burn chart, its buckets and its alerts ([Budgets](../budgets.md)) | show one state (All, Blocking, Over, Alert, Catching up, OK), search by name or by what a budget counts, and filter by type, window, unit, vendor, model, operation, group, tenant or caller; the address keeps them (`#/budgets?type=hard`); hide columns and set the row height; an admin adds a budget (New budget), from a template or empty, and edits or deletes one in a form, from the list or a budget's page; an admin ticks budgets to edit their limit, window, alert and what happens when spent, rename or delete them |
| Spend > Tenants | every tenant seen in the ledger in the last 30 days, or with a key, a stored pick or a quota, with its spend by who paid and its quota, how many keys it has and how many of them fail, and how many picks it has and how many are stale | filter them by tenant (`#/tenants?q=tenant-a`); sort by a column; open one (`#/tenants/tenant-a`): its quota, its keys, stored picks, the overrides that name it and its spend; switch a key's mode, revoke a key, delete a pick; an admin ticks tenants to set or remove their quota, or does so on a tenant's page (Set quota, Remove quota) |
| Settings > General | the project's defaults, how long captured text is kept and the change webhook | an admin edits the settings (Edit), in one form with the rest of the project's settings |
| Settings > Upstream changes | what bobr does with each kind of change it finds upstream (a price, a newer version, a new model, a change of limits): apply it automatically, ask in the inbox, or ignore it, for the project and per vendor; retirements always show, and a price set by hand always asks; how many changes of each kind it saw in the last 30 days, each count a link to those items in the inbox; a line when no vendor follows catalog prices, with where to change that; and where bobr looks: each vendor's own model list and the public catalogs, with each one's last check | an admin changes a rule, with an optional note; an admin sets a vendor's own rules; an admin of the catalog admin project turns a source on or off, with an optional note; anyone with the change role checks one source, every vendor or everything now (Check now, Check everything now) |
| Settings > Export | what the project's registry holds, kind by kind, and every prompt variable | download the registry as the YAML file `bobr export` writes (Download registry), and the prompt variables as CSV (Download prompt variables) |
| Settings > History | the project's changes, newest first, 50 at a time, under a line that says what Revert does, each entry reading who and when, its note, then the change (the catalog's name links to Settings > Upstream changes), each change set as one entry that opens to every object's change in sentences; a filter for the changes bobr made itself (`#/history?actor=upstream`) | undo a change set in one step, after reading what the undo puts back (Undo anyway when an object changed since); revert a change made alone, after reading what the revert writes (it says so when the object changed since, and has no Revert for a reader or for a change bobr never reverts); changes made alone, side by side, by one actor on one behalf with one note in one minute show who and the note once, each with its own Revert; a set already undone links the set that undid it and has no Undo, nor has a set that holds a change bobr never reverts |
| Settings > Members and roles | the members, each an email or anyone at a domain, with their roles; on a server that signs in with keys only, a note that the members apply once single sign-on is set up. API keys and connected agents are under Agents > API keys | an admin edits the members (Edit), and the operations and groups only an admin may change, in the same editor as the settings |
| Settings > Channels | where notifications go: each channel with whether it is on, and where health notifications go. The alert rules that send to them are Monitoring > Alerts | an admin sends a test to a channel (Send test), adds one (New channel), edits and deletes channels, and picks where health notifications go |
| Settings > Observability | two parts: Exporters, where bobr sends each call as spans, with each exporter's health today, and the trace link; and Ingest, what apps that skip the gateway send it, with where to send spans, today's counts and the operations it did not know | an admin sends a test to an exporter (Send test), adds, edits and deletes them (New exporter), sets the trace link and edits the ingest settings; a person with the `change` role registers an operation ingest saw (Register) |

The Calls and trace lists write times in UTC, the zone their filters read a date in, and say so: a column's head ends in "(UTC)", and a time on its own ends in "UTC" or says so in its tooltip. A batch job's page writes local time. Route tiers count from 0 on every screen, as in a filter (`tier:0`), the CLI (`--tier`) and the API, so a route's first tier is tier 0.

Rename changes the name everywhere it is used, for one row or many rows of one list at once (find and replace, or a prefix or a suffix), as one change set; keys and datasets rename one at a time. [Replace a model everywhere](../recipes/replace-a-model-everywhere.md) moves every place that names a model.

## Traces

Calls > Traces (`#/traces`) lists the traces of the range, the last 24 hours unless you pick another. The switch in its toolbar goes to Sessions and Users. The search field looks in a trace's name; on a server with full-text search on, its menu also searches the text, the input or the output. Add filter has the status, cost, duration, tokens, tool, user, session, tag, environment, operation, model, agent and step of a trace, among others. A trace that had a failed step and went on is marked Recovered, in amber.

**A trace beside the list** (`#/traces?peek=<trace_id>`) keeps the list in view. Its steps are at the left, as a tree, a timeline or a graph. A step opens at the right with its Input, Output, Attributes and Feedback, each as rendered text or as JSON. The bar has the trace's status, name, id and start, the previous and next trace, a menu to open its user or its session, Copy link and the button for the full page.

**The trace page** (`#/traces/t/<trace_id>`) is the same trace with the whole width: its totals in one line, then its steps as Tree, Timeline, Step totals or Graph, with a step open beside them. The address keeps the view, the step and the tab, so a link opens the same step. Its header has Copy link, Add trace to dataset and Send to labels.

A session's page (`#/traces/sessions/<id>`) and a user's page (`#/traces/users/<id>`) list their traces. [Traces](../traces.md) covers what a trace holds and how to send one.

## Dashboards

Monitoring > Dashboards (`#/dashboards`) opens on Overview. The row under the header switches between the dashboards (`#/dashboards/<name>`). Each has one bar that applies to every chart on it: the range (the last 24 hours, 7 days or 30 days; 7 days at first), Group by (Nothing, Operation, Model, Vendor or Caller) and Add filter. The address keeps all three.

**A chart opened large.** The button at a chart's corner opens it over the dashboard (`?chart=<key>`): the plot, then Series, a table of every line with its total, its total in the window before and the change between them. Two switches set what it compares with (Window before, or Week earlier) and how it is ordered (Value, or Change). Under it are the calls behind the chart, with a link to the whole list. The bar copies a link to the chart and closes it.

**A chart of your own choosing.** A chart can also be described by the address alone: one metric by one grouping, such as error rate by vendor (`#/dashboards?range=24h&measure=error_rate&by=vendor`). It opens large in the same way, with a toolbar of its own: Views, the metric, the grouping and Add filter. Views saves the chart under a name and opens a saved one, as a list's saved views do. This is what the Analytics page was, and where Home's figures and old `#/analytics` links lead.

**A dashboard of your own.** New dashboard, at the end of the row of dashboards, asks for a name and whether everyone in the project sees it. Add chart opens a sheet: start from a saved view or pick a metric, a grouping and a filter, choose how it is drawn (Line, Bar list, Number or Table), its title and its width, and see a preview before you add it. A chart's menu has Edit chart, Move earlier, Move later and Remove chart. A dashboard holds at most 24 charts. Delete dashboard is in the menu beside its name, and the message that confirms it has an Undo.

## Alerts

Monitoring > Alerts (`#/alerts`) lists the project's alerts with each one's status, rule, scope, current value, channels and last change. The tab shows how many are firing, and the foot of the list how many are firing, muted and off.

- **Open one** beside the list (`#/alerts/<name>`): its rule in a sentence, the last 24 hours as a chart against its threshold, and its events. From there you mute it for 1, 4 or 24 hours, unmute it, disable or enable it, and edit it.
- **New alert** opens the templates (`#/alerts?new`), then a sheet for the one you picked: a name, the metric, the rule as a sentence you fill in, what it compares with, where it sends, and a preview of the last 24 hours against the threshold. A budget near its limit is set on the budget, so that card opens Spend > Budgets.
- **Tick alerts** to edit their channels, severity, mute and on or off together, to rename them or to delete them.

Alerts need the `change` role. Where an alert sends is a channel, and an admin sets those up under Settings > Channels. [Observability](../observability.md) lists the metrics.

## An agent's page

Agents > Agents lists every key made for an agent client or with a role above `call`. A key's name opens its page (`#/agents/<name>`):

- The header has its name, the first characters of its key, and its state: active, idle with when it was last used, stale, blocked by its quota, or unused.
- Four figures over 7 days: spend, calls, error rate and p95 latency.
- Three charts: spend by day, calls by operation and errors by vendor.
- Its recent traces, with a link to its calls.
- Two cards: Quota, with a link to its budget, and Key, with its prefix and when it was created, last used and revoked.

The header's menu opens its calls. For an admin it also has what the list's bar has: Set quota, Remove quota, Change role, Rename and Revoke.

**Connect an agent**, in the header of the Agents tabs, sets up a new one (`#/agents?connect=`). Pick what is connecting, and a sheet walks through it: the role the agent gets, a name and its key, the config to paste into the client, the skills, and a first call. The last step waits for the key to be used and says when it was. [Give an agent access](../recipes/give-an-agent-access.md) has the same steps from a terminal.

## Roles

The app calls the same admin API as the CLI, so your role decides what succeeds, and the app hides the buttons your role cannot use:

- `read` reads every screen but the API keys and People tabs, captured text included. On Agents it sees every caller and its spend.
- `change` also edits operations, groups, overrides, models, families, prompts, experiments and alerts, and reverts their changes. It acts on inbox items, starts and stops eval runs, creates and edits eval suites, judges, rubrics and datasets, calibrates judges, checks upstream sources, registers an operation ingest saw, shares a saved view and undoes a change set.
- `admin` also edits vendors, budgets and quotas, the project's settings and members, the upstream rules, the observability exporters and channels (sending a test to one included), and tenant keys (a `change` key with the grant `tenant_keys` may too). Only an admin sees the API keys and People tabs, makes keys and revokes them, as the API lets only an admin list and revoke them. Only an admin can move a prompt label past a failed check, accept a review item or delete a labels dataset.

A bulk edit needs the role each of its objects needs: the app shows no tick boxes to `read` (nor, on Budgets, the Agents tabs and Tenants, to `change`), and the server refuses the whole edit, writing nothing, when one object needs a role you lack.

The server still decides each write: a change to an operation's sensitive flag or a capture setting needs `admin` whoever makes it, and the app shows the refusal. [Roles and the audit trail](../concepts/roles-and-the-audit-trail.md) has the whole table.

## On a phone

On a narrow screen the sidebar becomes a bar at the bottom. It holds Home, Inbox, Calls and Agents, then More. More opens a sheet with Search, the other sections and Settings, then the theme and Sign out. While Inbox has open items, a dot marks it on the bar. Escape closes the sheet and only it, so a call or trace open under it stays open. A section's tabs take their own line under its title and scroll sideways. Settings shows one row over its page, Back to app and a menu of its pages, and no bar at the bottom.

Every list becomes two-line rows, as [How a list works](#how-a-list-works) describes, so nothing scrolls sideways: a call is its status, its operation and its start time, then its duration, its cost and its vendor. A row that opens beside its list covers the whole screen on a phone, with a button back to the list, and its Copy link moves into a menu. Send a call is not in the header of Calls and Traces on a phone; it stays in their empty lists and on Home.

On Agents, API keys and People, each key or person is a two-line row: its name, with its spend this month on the right, and under it when it was last used, its client, its role, its quota (the bar over the amount), its calls in the last 7 days and its error rate, each after its name. An admin ticks a row by the box at its top left.

## Try it without a server

A checkout runs the whole app on made-up data, with no bobr server: `pnpm demo` in `web/`, then `http://127.0.0.1:5173/`. Two switches in the address, before the `#`, change what it shows:

| Switch | What it does |
| -- | -- |
| `?theme=light`, `?theme=dark` | the theme, whatever the browser prefers |
| `?fixture=signed-out` | the sign-in page of a server with single sign-on |
| `?fixture=key` | the sign-in page of a server that signs in with a key |
| `?fixture=empty` | a project with nothing in it yet: every list empty, Home on Get started |

With no `?fixture=` the demo is signed in as an admin of a project with data. `http://127.0.0.1:5173/?theme=dark&fixture=empty#/calls` is the empty Calls list in the dark theme.

[Web app screens](../web.md) is for contributors: how a screen becomes a tab of a section, the parts every list and editor is built from, the page that shows those parts (`#/kit`), and how an address that moves redirects.
