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

The footer of the sidebar shows who you are and your role, the light or dark theme, and Sign out.

## The screens

The sidebar lists six sections, Inbox, Spend, Operations, Models, Evals and Calls, with Settings as the fixed link at its foot; Settings' tabs end with History. Each section opens on a header with its tabs, and a tab with parts of its own shows them as a second row under the header. Every screen reads with the role `read`; on Keys and agents, only an admin sees which callers are API keys and agents.

| Section > tab | What it shows | What you can do there |
| -- | -- | -- |
| Inbox | one list of what needs a decision, newest first: what changed outside bobr (prices, newer versions, new models at a vendor, retirements, limits), thinking levels a model does not take, budgets near their limit, firing alerts, undecided eval gates, refused vendor keys and judges short of labels; what bobr applied by itself under your rules; and what was dismissed. Under its sentence, an item names what acting on it touches and what last week's calls would have cost at the new price, and marks a guess, a price not confirmed, a price set by hand and when a retirement lands. It is the page the app opens on, and the sidebar shows how many items need you | filter by group; open what an item is about; a person with the change role applies a new price, or applies it and follows the vendor's price from then on; adds a model a vendor lists; applies new limits; undoes what bobr or a person applied (each asks first in one sentence, with an optional note, and offers an undo right after); dismisses one or many items, undoes a dismissal and restores a dismissed item |
| Spend > Overview | this month's spend against the same days of last month, day by day | move between months; break the spend down by group, operation, model, vendor, tenant, caller (the key or person that made the call) or variant |
| Spend > Budgets | every budget with its state, spend and buckets; a budget's page shows what it counts, its burn chart, its buckets and its alerts ([Budgets](../budgets.md)) | an admin adds a budget (New budget), and edits or deletes one in a form, from the list or a budget's page; an admin ticks budgets to edit their limit, window, alert and what happens when spent, rename one or delete them |
| Spend > Keys and agents | one table of everything that can spend in the project, highest spend this month first: every live key and every person who made calls this month or in the last 7 days. Each row has its kind (API key for a `call` key, agent for any other key, person for a caller whose name matches no key), the key's role with the tenant and grants it is bound to, its spend this month, its quota with how much of it is used, and its calls in the last 7 days, from spend by caller, when and by whom a key was created, and when each key was last used (to about a minute, newest first from its header; a key not used since the server started recording, and a person, show a dash). A filter narrows it to API keys, agents, people, or the revoked keys, which show only under Revoked, each with when and by whom it was revoked. Someone who is not an admin sees the callers and their spend only. Never a key itself: bobr shows a key once, where it is made, and the name's hover has its first 12 characters | Connect an agent, in the header, opens the setup over the table (`#/keys/connect`): the MCP URL, the setup for each agent client, the skills, and for an admin a card that makes the agent's `change` key; an admin makes a key of any role with New key, with a name, a role, a tenant for a `call` key and an optional note, and sees it once to copy; an admin ticks rows to set their quota, change the role of many keys or revoke them, or ticks one key to rename it, each after a review of what changes. A key made in the app, with `bobr key create` or through the API is listed in the table |
| Spend > Tenants | every tenant seen in the ledger in the last 30 days, or with a key or a stored pick, with its spend by who paid and its quota | open one: its keys, stored picks, the overrides that name it and its spend; switch a key's mode, revoke a key, delete a pick; an admin ticks tenants to set their quota |
| Operations > Operations | every operation, by group, with its model, thinking level and A/B tests | open one: its model, its thinking level in the vendor's words, with what each vendor is sent and a warning when the model lacks the level, its variants, overrides, privacy and picks, its route, and its changes; add an operation or a group, edit one or its group, rename a group from its card, delete one, add or edit an override, revert a change; edit the route of the model it runs; tick operations to change their model, thinking or settings, move them to a group, rename one or delete them |
| Operations > Prompts | two parts: Prompts, every prompt by name with its folder, its labels, newest version, bindings and last 7 days of calls; and Variables, every template variable across prompts with the prompts that use it, required or optional, and its default | open one: its versions, a diff of any two, its labels and bindings; move, promote or remove a label; edit a prompt and try it in the playground; download the variables as CSV; tick prompts to move a label, rename one or delete them |
| Operations > Experiments | the A/B experiments | open one: its result in one sentence, what each variant ran, then its numbers by phase; ramp, stop or conclude it |
| Models > Models | every model, with its price: its own, else what its route vendors bill (also when each has its own), as a range when they differ; a price the plan pays reads Included; and each model's upstream state (up to date, a newer version, its price changed, retiring or retired) | open one: its upstream state with a link to the inbox, its price and where it comes from (its own, else the first route vendor with one), its thinking levels with how many operations use each, its route with the price each vendor bills, each route vendor's live load next to its limits and when bobr stops sending to a vendor that keeps failing, its capabilities, the catalog's facts for the identity it names, every place that names it, operations first (Used by), its last 7 days of calls and spend, and its history; edit it; rename, duplicate or replace it everywhere; edit its route in a form: its tiers in order; each vendor's lane (live, flex or batch), weight, limits, timeout and failure rules; under an entry's More, its stream waits, retry time, token limits, thinking level, temperature, speed, rate limit and call type, and its own price, capabilities, dialect, privacy claim and prompt cache rules; whether a tier shares its load as a pool; its aliases and the time kept for its last tier; tick models to replace them, change their vendors, set their limits, choose whether their prices follow the vendor's, rename one or delete them |
| Models > Vendors | each vendor's base URL and the secret its key comes from; header values are never shown | open one: how bobr connects to it, the limits and live load of every model that routes to it with its billing holds ([Capacity](../capacity.md)), the models it lists, each new, in use, available, with a changed price, retiring or gone, with its price and context at the vendor, or why bobr does not list them, how its prices are set and what bobr does when it changes a price (its own rule or the project's), with how many of its price changes wait in the inbox, and its history; add a vendor (New vendor) or start one from a preset; edit a vendor and its privacy, from the list or its page; edit a mapped vendor's call mapping and run its samples against the unsaved form; an admin releases a billing hold from its page, with an optional note; an admin sets its price rule; someone with the change role picks ids and adds them as models, after a review of what is created; tick vendors to set the limits of the models that route to them, and an admin also sets their price setting, rotates one vendor's key or renames one |
| Models > Catalog | three parts: Identities, every model identity bobr knows and what each vendor offers it for; Families; and Review, the review queue ([The catalog](../catalog.md)) | add an identity to the project from its page, with the vendors that list it as first choice or fallback; follow, move and revert a family; accept or reject a review item |
| Models > Replace a model | a page, not a tab (`#/replace`), opened from a model's page, its Used by card, the Models bar's Replace with... or the inbox's Review switch: the old and new models compared, every place that names the old one with a checkbox, and the server's review | with the `change` role, move the ticked places to the new model as one change set, then undo it from the page or History (a move of one object is a plain change, reverted on its own). The old model stays ([Replace a model everywhere](../recipes/replace-a-model-everywhere.md)) |
| Evals > Runs | the recent runs of every kind, newest first, 50 at a time, with each run's suite, operation, kind, result, cost and status, and a filter by suite, operation, kind and status that lives in the address; a run's page leads with its result for every candidate, then what was tested, the results by check and its cases, each opening in place, then the numbers ([Evals](../evals.md#in-the-app)). Verdict drift opens from here | with the `change` role, start a run (Start a run), after a preview of what it will test; stop a running or paused run (Stop); run a finished run of a suite again (Run again); rescore a done or stopped run (Rescore), after a preview of what it will score |
| Evals > Suites | every suite with the operation it tests, its dataset, its checks, its last result (passed, failed or undecided, with its score), the trend of its runs and its judges; a suite's name opens its runs | with the `change` role, start a run of a suite; create a suite (New suite) or edit one (Edit) in a form: what it tests, its checks as cards and its bar in sentences; delete one from the form's More menu; a schema check's JSON Schema is the one value written as JSON; tick suites to set how many times each case runs and their spend cap, rename one or delete them |
| Evals > Judges, Labels, Datasets | the judges and their calibration; a judge's page leads with whether its scores count and why, with the next step, then what it judges (its rubric's questions and choices, its model, the suites that use it), where it disagreed with people on its newest calibration and its recent verdicts, with its statistics under The numbers ([Evals](../evals.md#a-judges-page)); the label queues; the datasets and their cases | label answers, from a judge's page in its rubric's queue; with the `change` role, calibrate a judge from its page (Calibrate), create a rubric (New rubric, on Labels) and edit one from its label queue or a judge's page (Edit rubric); add cases to a dataset; tick judges to edit their model, max tokens and temperature, rename one or delete them; tick one dataset to rename or delete it |
| Calls > Calls | every call through the gateway, newest first, its vendor attempts grouped under it | filter the list; open a call: its attempts on a timeline, its tokens and cost, and its captured text when capture kept some and the call was not sensitive |
| Calls > Traces | traces, sessions and users ([Traces](../traces.md)) | filter them; open a trace, a session or a user |
| Calls > Analytics | one measure broken down by one dimension over a time range: a chart of the top series and a table | pick the measure, the dimension and the range; the view lives in the address, so a link to it opens the same view |
| Calls > Batch | two parts: Jobs, the batch jobs newest first; and Targets, what bobr measured about each route entry a job can go to ([Batch](../batch.md)) | filter them; open a job |
| Calls > Cache | two parts: Responses, what the response cache saved; and Prompt cache, the operations by prompt cache tier | pick the window; open an operation |
| Settings > Project | the project's defaults, how long captured text is kept and the change webhook | edit the settings |
| Settings > Access | the members, each an email or anyone at a domain, with their roles; on a server that signs in with keys only, a note that the members apply once single sign-on is set up. API keys and connected agents stay under Spend > Keys and agents | an admin edits the members, in the same editor as the settings |
| Settings > Upstream changes | what bobr does with each kind of change it finds upstream (a price, a newer version, a new model, a change of limits): apply it automatically, ask in the inbox, or ignore it, for the project and per vendor; retirements always show, and a price set by hand always asks; and where bobr looks: each vendor's own model list and the public catalogs, with each one's last check, and how many changes of each kind it saw in the last 30 days; a line when no vendor follows catalog prices, with where to change that | an admin changes a rule, with an optional note; an admin sets a vendor's own rules; anyone with the change role checks one source, every vendor or everything now |
| Settings > Notifications | two parts: Alert rules, the project's alerts and their state; and Channels, where notifications go (moved here from Observability) | open an alert: its rule, a 24-hour chart against its threshold and its events; mute, disable or edit it; add an alert (New alert); tick alerts to edit their channels, severity, mute and on or off, rename one or delete them. Send a test to a channel; an admin adds, edits and deletes channels |
| Settings > Integrations | two parts: Exporters, where bobr sends each call as spans, with each exporter's health today; and Ingest, what apps that skip the gateway send it | send a test to an exporter; an admin adds, edits and deletes them and sets the trace link |
| Settings > Export | what the project's registry holds, kind by kind, and every prompt variable | download the registry as the YAML file `bobr export` writes, and the prompt variables as CSV |
| Settings > History | the project's changes, newest first, each change set as one entry that opens to every object's change in sentences; a filter for the changes bobr made itself | undo a change set in one step, after reading what the undo puts back (Undo anyway when an object changed since) |

Three old addresses redirect: `#/agents` opens Connect an agent over Spend > Keys and agents (`#/keys/connect`), `#/observability/channels` opens Settings > Notifications > Channels (`#/channels`), and `#/capacity`, whose load is now on the model and vendor pages, opens Models: a model's page with `?model=<name>`, a vendor's page with `?vendor=<name>`, Models > Vendors with `?view=vendor`, else Models > Models. Every other address stays where it was.

The Calls and trace pages write times in UTC, the zone their filters read a date in, and say so: a column's head ends in "(UTC)", a time on its own ends in "UTC", and the phone's call list, which hides the column heads, says "Times in UTC" once above its rows. Route tiers count from 0 on every screen, as in a filter (`tier:0`), the CLI (`--tier`) and the API, so a route's first tier is tier 0.

Edits open in a drawer with a form. Review changes checks the edit with a dry run and says in sentences what would change; Save then writes it, with an optional note for the history. It saves only if the object is still at the version you opened, and otherwise says so. The drawer's More menu copies the object as JSON, read only, for people who script against the API, and deletes it. Revoking an API key or a tenant key, switching a tenant key's mode and deleting a pick are audited but final: nothing reverts them. A revoked API key's next request gets 401, and the project's last admin key cannot be revoked.

Most lists also edit many objects at once: tick rows, pick an action in the bar above the table, fill in its drawer, read the server's review of every object it changes, and apply. A bulk edit of two or more objects is one change set: one entry in Settings > History, undone in one step. Rename takes one object at a time and changes the name everywhere it is used. [Edit many at once](../recipes/edit-many-at-once.md) walks through it, and [Replace a model everywhere](../recipes/replace-a-model-everywhere.md) moves every place that names a model.

## Roles

The app calls the same admin API as the CLI, so your role decides what succeeds, and the app hides the buttons your role cannot use:

- `read` reads every screen but the API keys, captured text included.
- `change` also edits operations, groups, overrides, models, prompts and alerts, and reverts their changes. It starts and stops eval runs, creates and edits eval suites and rubrics, and calibrates judges.
- `admin` also edits vendors, the project's settings and members, the observability exporters and channels, and tenant keys (a `change` key with the grant `tenant_keys` may too). Only an admin sees which callers under Spend > Keys and agents are keys and revokes keys there, as the API lets only an admin list and revoke them. Only an admin can move a prompt label past a failed check.

A bulk edit needs the role each of its objects needs: the app shows no checkboxes to `read` (nor, on Budgets, Keys and agents and Tenants, to `change`), and the server refuses the whole edit, writing nothing, when one object needs a role you lack.

The server still decides each write: a change to an operation's sensitive flag or a capture setting needs `admin` whoever makes it, and the app shows the refusal. [Roles and the audit trail](../concepts/roles-and-the-audit-trail.md) has the whole table.

## On a phone

On a narrow screen the sidebar becomes a bar at the bottom. It holds Spend, Operations, Models and Calls, then More. More opens a sheet with Evals, then Settings, the theme and Sign out; Escape closes it and only it, so a call or trace open under the sheet stays open. A section's tabs take their own line under its title and scroll sideways.

Lists too wide for a phone become card rows: a call, a batch job or a batch target is a few lines, with its key numbers under its name.

On Keys and agents, each key or person is a card: its name, with its spend this month on the right, and under it a line each for its kind, its role, its calls in the last 7 days and when it was created, so nothing scrolls sideways. An admin ticks a card by the box at its top left.

[Web app screens](../web.md) is for contributors: how a screen becomes a tab of a section, and how an address that moves redirects.
