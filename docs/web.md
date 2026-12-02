---
test: none
---
# The web app: screens and the navigation

Each screen of the web app is a folder `web/src/screens/<name>/`. Adding a screen, or a line in the sidebar, edits only that folder: no shared file changes.

## How a screen folder registers

The folder's `index.tsx` exports two lists, and `web/src/shell/screens.ts` finds every folder's with `import.meta.glob`:

- `screens: ScreenDef[]` - the pages it renders. A `ScreenDef` claims the first segment of the route: `path: 'spend'` renders `#/spend` and `#/spend/...`.
- `nav: NavEntry[]` - its lines in the sidebar, if any. The shell sorts every folder's entries by `order`.

```ts
export const nav: NavEntry[] = [{ path: 'spend', label: 'Spend', icon: 'spend', order: 10, bar: true }];
```

A `NavEntry` has:

- `path` - the section it opens, `#/<path>`. A screen with this path must exist.
- `label` - the text in the sidebar.
- `icon` - a name from `web/src/ui/icons.ts`.
- `order` - its place in the sidebar, smallest first. It is unique across the app: take it from the table below.
- `bar` - also on the phone's bottom bar.
- `role` - the lowest role that sees the entry, in the sidebar, the phone bar and the More sheet. Leave it out and every role sees it. Set it only when the screen's reads need more than `read` on the server, to the role the API checks: Keys sets `admin`, as listing keys does. The screen still checks the role itself, for someone who opens its address.

Settings is not an entry: it is the fixed link at the foot of the sidebar, and the last link in the phone's More sheet.

## A screen that is not its own entry

A screen with no line in the sidebar highlights another entry with `ScreenDef.nav`, the path of that entry. While it is open, that entry shows as the current one:

```tsx
export const screens: ScreenDef[] = [{ path: 'drift', nav: 'vendors', render: () => <Drift /> }];
```

## The phone bar

On a phone, the entries with `bar: true` sit on the bottom bar, in order, followed by More. More opens a sheet with every other entry, in order, then Settings. At most four entries set `bar`: Spend, Operations, Models and Calls hold the four places today, so a new entry leaves `bar` out.

## The order table

These are the numbers taken so far. A screen takes its number from this table and adds its line to its own `index.tsx`; it changes the table only to add a row. `web/src/shell/screens.test.ts` fails when two entries share an order or a path, and names both.

| Order | Entry | Icon | Folder (owner) |
| -- | -- | -- | -- |
| 10 | Spend | `spend` | `spend` (foundation) |
| 12 | Budgets | `budget` | `budgets` (budgets) |
| 14 | Capacity | `gauge` | `capacity` (budgets) |
| 20 | Operations | `ops` | `registry` (foundation) |
| 22 | Prompts | `prompt` | `prompts` (prompts) |
| 24 | Experiments | `flask` | `experiments` (A/B) |
| 26 | Evals | `eval` | `evals` (evals) |
| 27 | Judges | `scale` | `judges` (evals) |
| 28 | Labels | `label` | `labels` (evals) |
| 29 | Datasets | `table` | `datasets` (evals) |
| 30 | Models | `model` | `registry` (foundation) |
| 32 | Catalog | `book` | `catalog` (catalog) |
| 40 | Vendors | `vendor` | `registry` (foundation) |
| 42 | Tenants | `users` | `tenants` (tenancy) |
| 50 | Calls | `calls` | `calls` (foundation) |
| 51 | Traces | `hist` | `traces` (observability) |
| 52 | Analytics | `chart` | `analytics` (observability) |
| 54 | Alerts | `bell` | `alerts` (observability) |
| 56 | Observability | `pulse` | `observability` (observability) |
| 60 | Cache | `layers` | `cache` (cache) |
| 62 | Batch | `stack` | `batch-jobs` (batch) |
| 70 | Agents | `bot` | `agents` (surfaces) |
| 72 | Keys | `key` | `keys` (surfaces) |

Screens that are not entries highlight one with `ScreenDef.nav`:

- the adapters' `#/drift` highlights Vendors;
- the catalog's family and review pages highlight Catalog;
- the prompt editor and playground highlight Prompts.

Every icon in the table is in `web/src/ui/icons.ts` already. A screen that needs another icon names it in its report instead of editing that file.
