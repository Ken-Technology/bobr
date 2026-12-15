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

The sidebar lists these screens, in this order, with Settings as the fixed link at its foot. Every screen reads with the role `read`, except Keys, which only an admin sees.

| Screen | What it shows | What you can do there |
| -- | -- | -- |
| Spend | this month's spend against the same days of last month, day by day | move between months; break the spend down by group, operation, model or vendor |
| Budgets, Capacity | placeholders for now: they point to `bobr set budget`, and to a pool on a model's tier with `bobr set model` | nothing yet |
| Operations | every operation, by group, with its model, thinking level and A/B tests | open one: its model, thinking level, variants, overrides, privacy and picks, its route, and its changes; add an operation, edit one or its group, revert a change |
| Prompts | every prompt in folders by name, with its labels, newest version, bindings and last 7 days of calls | open one: its versions, a diff of any two, its labels and bindings; move, promote or remove a label |
| Evals, Judges, Labels, Datasets | placeholders for now, which say "Coming soon" | nothing yet |
| Models | every model, with its price: its own, else what its route vendors bill (also when each has its own), as a range when they differ | open one: its price and where it comes from (its own, else the first route vendor with one), capabilities, its route with the price each vendor bills, the operations that run it and its changes; edit it |
| Vendors | each vendor's base URL and the secret its key comes from; header values are never shown | edit a vendor and its privacy |
| Tenants | every tenant seen in the ledger in the last 30 days, or with a key or a stored pick, with its spend by who paid | open one: its keys, stored picks, the overrides that name it and its spend; switch a key's mode, revoke a key, delete a pick |
| Calls | every call through the gateway, newest first, its vendor attempts grouped under it | filter the list; open a call: its attempts on a timeline, its tokens and cost, and its captured text when capture kept some and the call was not sensitive |
| Analytics | one measure broken down by one dimension over a time range: a chart of the top series and a table | pick the measure, the dimension and the range; the view lives in the address, so a link to it opens the same view |
| Alerts | the project's alerts and their state | open one: its rule, a 24-hour chart against its threshold and its events; mute, disable or edit it |
| Observability | three tabs: Exporters, where bobr sends each call as spans, with each exporter's health today; Channels, where notifications go; Ingest, what apps that skip the gateway send it | send a test to an exporter or a channel; an admin adds, edits and deletes them and sets the trace link |
| Keys | the project's API keys, live ones newest first and revoked ones apart: each key's name, its first 12 characters, its role, the tenant and grants it is bound to, and when and by whom it was created and revoked. Never a key itself: bobr shows a key once, where it is made | revoke a key, with a reason, after a confirm that names it. A key made on Agents, with `bobr key create` or through the API is listed here |
| Settings | the project's defaults, how long captured text is kept, the change webhook and the members; on a server that signs in with keys only, a note that the members apply once single sign-on is set up | edit the settings |

The Calls and trace pages write times in UTC, the zone their filters read a date in, and say so: a column's head ends in "(UTC)", a time on its own ends in "UTC", and the phone's call list, which hides the column heads, says "Times in UTC" once above its rows. Route tiers count from 0 on every screen, as in a filter (`tier:0`), the CLI (`--tier`) and the API, so a route's first tier is tier 0.

Edits of operations, groups, overrides, models, vendors and settings end in one editor: the object's spec as JSON, checked with a dry run that shows what would change, then saved with an optional note that says why. It saves only if the object is still at the version you opened, and otherwise asks you to open it again. Revoking an API key or a tenant key, switching a tenant key's mode and deleting a pick are audited but final: nothing reverts them. A revoked API key's next request gets 401, and the project's last admin key cannot be revoked.

Experiments (`#/experiments`) lists the A/B experiments.

## Roles

The app calls the same admin API as the CLI, so your role decides what succeeds, and the app hides the buttons your role cannot use:

- `read` reads every screen but Keys, captured text included.
- `change` also edits operations, groups, overrides, models, prompts and alerts, and reverts their changes.
- `admin` also edits vendors, the project's settings and members, the observability exporters and channels, and tenant keys (a `change` key with the grant `tenant_keys` may too). Only an admin sees Keys and revokes API keys there, as the API lets only an admin list and revoke them. Only an admin can move a prompt label past a failed check.

The server still decides each write: a change to an operation's sensitive flag or a capture setting needs `admin` whoever makes it, and the app shows the refusal. [Roles and the audit trail](../concepts/roles-and-the-audit-trail.md) has the whole table.

## On a phone

On a narrow screen the sidebar becomes a bar at the bottom. It holds the screens marked for it, Spend, Operations, Models and Calls, then More. More opens a sheet with every other screen your role sees, in order, then Settings, the theme and Sign out; Escape closes it and only it, so a call or trace open under the sheet stays open.

Lists too wide for a phone become card rows: a call, a batch job or a batch target is a few lines, with its key numbers under its name.

On Keys, each key is one row of two lines: its name, with Revoke on the right, and under it a line with its role, its first 12 characters, what it is bound to and when it was created, so nothing scrolls sideways.

[Web app screens](../web.md) is for contributors: how a screen joins the navigation and the bar.
