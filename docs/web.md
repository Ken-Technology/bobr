---
test: none
---
# The web app: screens and the navigation

Each screen of the web app is a folder `web/src/screens/<name>/`. Adding a screen edits only that folder; making it a tab of a section in the sidebar adds one line to `web/src/shell/sections.ts`.

## How a screen folder registers

The folder's `index.tsx` exports one list, `screens: ScreenDef[]`, the pages it renders, and `web/src/shell/screens.ts` finds every folder's with `import.meta.glob`. A `ScreenDef` claims the first segment of the route: `path: 'spend'` renders `#/spend` and `#/spend/...`.

```tsx
export const screens: ScreenDef[] = [{ path: 'spend', render: (_rest, query) => <Spend query={query} /> }];
```

## Sections and tabs

The sidebar lists six sections, Inbox, Spend, Operations, Models, Evals and Calls, with Settings as the fixed link at its foot. Each section opens on a header with its tabs. `web/src/shell/sections.ts` holds them, each a `Section` with its `Tab`s:

```ts
export interface Tab {
  path: string; // the screen it opens, #/<path>
  label: string; // the text on the tab
  role?: Role4Key; // the lowest role that sees the tab, as the API's role check for its reads; absent is every role
}

export interface Section {
  key: string;
  label: string; // the text in the sidebar and the title of the section's header
  icon: IconName;
  bar?: boolean; // also on the phone's bottom bar; at most four sections set it
  tabs: Tab[]; // in order; the sidebar link opens the first one the person sees
  useCount?: () => number | undefined; // a number on the sidebar link, such as unread items; a hook
}
```

A new tab is a line in its section's `tabs` and a screen with that path. A tab keeps a one-word address, `#/<path>`, never one under another tab's: an object's name may be any word, so `#/models/vendors` must stay the model named `vendors`. `web/src/shell/sections.test.ts` fails when two tabs share a path, a tab has no screen, a screen is in no section, or an address the app had opens nothing.

A tab's `role` hides the tab from lower roles, and a section whose tabs are all hidden leaves the sidebar, the phone bar and the More sheet. Set it only when the screen's reads need more than `read` on the server, to the role the API checks. The screen still checks the role itself, for someone who opens its address. No tab sets it today: Keys and agents holds the key list, which only an admin reads and which says so to anyone else, and Connect an agent, which every role uses.

## A screen that is not a tab

A screen that is not a tab names its tab in `ScreenDef.nav`. While it is open, that tab's section shows as the current one in the sidebar:

```tsx
export const screens: ScreenDef[] = [{ path: 'drift', nav: 'evals', render: (_rest, query) => <DriftPage query={query} /> }];
```

One object's page (a budget, an operation, a call) keeps its own header, with crumbs back to its list.

## The header

Each tab's screen opens with its section's header: the section's icon and name, its tabs with this one on, and the page's actions on the right.

```tsx
<SectionHeader tab="vendors" actions={<Button size="sm">New vendor</Button>} />
```

A tab with parts of its own adds `SubTabs`, a row of links under the header, each to an address of its own:

```tsx
<SectionHeader tab="batch" />
<SubTabs label="Batch" value="jobs" tabs={[
  { value: 'jobs', label: 'Jobs', href: href('batch') },
  { value: 'targets', label: 'Targets', href: href('batch-targets') },
]} />
```

## An address that moves

When an address moves, add a line to `MOVES` in `web/src/shell/redirects.ts`. The shell sends the old address to the new one with its query, in place of the history entry, so links in mail, chat and notifications keep working and Back skips the old address:

```ts
{ path: 'agents', to: (r) => withQuery('#/keys/connect', r.query) },
```

## The phone bar

On a phone, the sections with `bar: true` sit on the bottom bar, in order, followed by More. More opens a sheet with every other section, in order, then Settings. At most four sections set `bar`: Spend, Operations, Models and Calls hold the four places, so More holds Inbox, Evals, then Settings.

## The sections

| Section | Tab | Address |
| -- | -- | -- |
| Inbox | Inbox | `#/inbox`, and an empty address; `?state=auto_applied`, `?state=dismissed`, `&group=<group>` |
| Spend | Overview | `#/spend` |
| Spend | Budgets | `#/budgets`; one budget at `#/budget/<name>` |
| Spend | Keys and agents | API keys at `#/keys`, Connect an agent at `#/keys/connect` |
| Spend | Tenants | `#/tenants`, `#/tenants/<name>` |
| Operations | Operations | `#/operations`, `#/operations/<name>`, with `/route` and `/changes` |
| Operations | Prompts | Prompts at `#/prompts...`, Variables at `#/prompt-variables`; the editor at `#/prompt-edit...` and the playground at `#/playground` |
| Operations | Experiments | `#/experiments...` |
| Models | Models | `#/models`, `#/models/<name>`; replace a model everywhere at `#/replace?from=<name>` |
| Models | Vendors | `#/vendors`, `#/vendors/<name>` |
| Models | Catalog | Identities at `#/catalog` and `#/catalog/<lab>/<model>`, Families at `#/families...`, Review at `#/review` |
| Evals | Runs | `#/evals`, filtered `#/evals?suite=<s>&operation=<op>&kind=<k>&status=<st>`, `#/evals/runs/<id>`; verdict drift at `#/drift` |
| Evals | Suites | `#/suites`; a suite's name opens its runs at `#/evals?suite=<name>` |
| Evals | Judges | `#/judges...` |
| Evals | Labels | `#/labels...` |
| Evals | Datasets | `#/datasets...` |
| Calls | Calls | `#/calls`, `#/calls/<id>` |
| Calls | Traces | All at `#/traces` and `#/traces/t/<id>`, Sessions at `#/traces/sessions...`, Users at `#/traces/users...` |
| Calls | Analytics | `#/analytics` |
| Calls | Batch | Jobs at `#/batch` and `#/batch/<id>`, Targets at `#/batch-targets` |
| Calls | Cache | Responses at `#/cache` and `#/cache/<operation>`, Prompt cache at `#/prompt-cache` |
| Settings | Project | `#/settings` |
| Settings | Access | `#/access` |
| Settings | Upstream changes | `#/upstream` |
| Settings | Notifications | Alert rules at `#/alerts` and `#/alerts/<name>`, Channels at `#/channels` |
| Settings | Integrations | Exporters at `#/observability` and `#/observability/exporters`, Ingest at `#/observability/ingest` |
| Settings | Export | `#/export` |
| Settings | History | `#/history`; one change set at `#/history?set=<id>`, the changes bobr made itself at `#/history?actor=upstream` |

Three addresses moved and redirect: `#/agents` opens `#/keys/connect`, `#/observability/channels` opens `#/channels`, and `#/capacity` opens the page that shows its load: `?model=<name>` opens `#/models/<name>` (a model wins over a vendor), `?vendor=<name>` opens `#/vendors/<name>`, `?view=vendor` opens `#/vendors`, and anything else `#/models`.

Every section's icon is in `web/src/ui/icons.ts` already. A task that needs another icon names it in its report instead of editing that file.
