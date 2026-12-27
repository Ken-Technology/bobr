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

The breadcrumb line over the header is the project, the section and the tab: "demo / Monitoring / Dashboards", "demo / Spend / Overview". A tab that has its section's name is not said twice: "demo / Agents", then "demo / Agents / API keys".

A tab can carry a count, how many things its page lists. One rule decides which tabs do, in `TAB_COUNTS` of `web/src/shell/counts.tsx`: a tab whose page is a list of things people set up (operations, budgets, judges) has a count, and a tab over a stream (calls, runs, a dashboard, an overview) has none. A new tab adds its line there, a count or `STREAM`; a test fails until it does. The count is drawn muted after the label and is part of the tab's name ("Vendors 3"). A number that is not known yet is not drawn, and neither is 0.

Every tab of a section shows its count on every tab of that section. A page passes the header the number of each tab whose list it reads, by tab path, `undefined` while it reads. The shell reads the tabs no page names, with the request their list makes:

```tsx
<SectionHeader tab="vendors" counts={{ models: read ? models.length : undefined, vendors: read ? vendors.length : undefined }} />
```

A tab of `SubTabs` takes its own `count`.

## An address that moves

When an address moves, add a line to `MOVES` in `web/src/shell/redirects.ts`. The shell sends the old address to the new one with its query, in place of the history entry, so links in mail, chat and notifications keep working and Back skips the old address:

```ts
{ path: 'agents', to: (r) => withQuery('#/keys/connect', r.query) },
```

## The phone bar

On a phone, the sections with `bar: true` sit on the bottom bar, in order, followed by More. More opens a sheet with every other section, in order, then Settings. At most four sections set `bar`: Inbox, Spend, Operations and Models hold the four places, so More holds Evals, Calls, then Settings.

## The sections

| Section | Tab | Address |
| -- | -- | -- |
| Inbox | Inbox | `#/inbox`, and an empty address; `?state=auto_applied`, `?state=dismissed`, `&group=<group>`, `&kind=<kind>` |
| Spend | Overview | `#/spend` |
| Spend | Budgets | `#/budgets`; one budget at `#/budget/<name>` |
| Spend | Keys and agents | API keys at `#/keys`, Connect an agent at `#/keys/connect` |
| Spend | Tenants | `#/tenants`, filtered `#/tenants?q=<text>`, `#/tenants/<name>` |
| Operations | Operations | `#/operations`, `#/operations/<name>`, with `/route` and `/changes` |
| Operations | Prompts | Prompts at `#/prompts...`, Variables at `#/prompt-variables`; the editor at `#/prompt-edit...` and the playground at `#/playground` |
| Operations | Experiments | `#/experiments...` |
| Models | Models | `#/models`, `#/models/<name>`; replace a model everywhere at `#/replace?from=<name>` |
| Models | Vendors | `#/vendors`, `#/vendors/<name>` |
| Models | Catalog | Identities at `#/catalog` and `#/catalog/<lab>/<model>`, Families at `#/families...`, Review at `#/review` |
| Evals | Runs | `#/evals`, filtered `#/evals?suite=<s>&operation=<op>&kind=<k>&status=<st>`, `#/evals/runs/<id>`; verdict drift at `#/drift` |
| Evals | Suites | `#/suites`, filtered `#/suites?operation=<op>&dataset=<d>&q=<text>`; a suite's name opens its runs at `#/evals?suite=<name>` |
| Evals | Judges | `#/judges...`, filtered `#/judges?kind=<k>&status=<st>&rubric=<r>&q=<text>` |
| Evals | Labels | `#/labels...` |
| Evals | Datasets | `#/datasets...`, filtered `#/datasets?kind=<k>&operation=<op>&q=<text>` |
| Calls | Calls | `#/calls`, `#/calls/<id>` |
| Calls | Traces | All at `#/traces` and `#/traces/t/<id>`, Sessions at `#/traces/sessions...`, Users at `#/traces/users...` |
| Calls | Analytics | `#/analytics` |
| Calls | Batch | Jobs at `#/batch` and `#/batch/<id>`, Targets at `#/batch-targets` |
| Calls | Cache | Responses at `#/cache` and `#/cache/<operation>`, Prompt cache at `#/prompt-cache` |
| Settings | Project | `#/settings` |
| Settings | Upstream changes | `#/upstream` |
| Settings | Access | `#/access` |
| Settings | Notifications | Alert rules at `#/alerts` and `#/alerts/<name>`, Channels at `#/channels` |
| Settings | Integrations | Exporters at `#/observability` and `#/observability/exporters`, Ingest at `#/observability/ingest` |
| Settings | Export | `#/export` |
| Settings | History | `#/history`; one change set at `#/history?set=<id>`, the changes bobr made itself at `#/history?actor=upstream` |

Three addresses moved and redirect: `#/agents` opens `#/keys/connect`, `#/observability/channels` opens `#/channels`, and `#/capacity` opens the page that shows its load: `?model=<name>` opens `#/models/<name>` (a model wins over a vendor), `?vendor=<name>` opens `#/vendors/<name>`, `?view=vendor` opens `#/vendors`, and anything else `#/models`.

Every section's icon is in `web/src/ui/icons.ts` already. A task that needs another icon names it in its report instead of editing that file.

## How things look

The kit (`web/src/ui/`, `web/src/styles/kit.css`) draws these one way on every screen. A screen does not restyle them.

- **A linked name.** The name or id of a stored thing that opens its page (an operation, a model, a vendor, a key, a budget, a run, a judge, a prompt, a call) is an `EntityLink`, or an `<a>` with the class `ent` where a screen draws the link itself. `EntityLink` also has a kind for an agent (named by its key id, `#/agents/<key id>`), a user and a session of the traces, a suite (its eval runs), a family and a catalog model. It keeps the color and face of the text around it, with a dotted grey underline, and turns violet with a solid underline on hover and keyboard focus. `web/src/test/oneLook.test.ts` fails when a link in the code font lacks `ent`.
- **A text link** in a sentence ("Clear the filter", "All models") is `.link`: the color of the text with a thin underline, which darkens under the pointer. Violet is for selection, focus and the active tab only.
- **The page column** is `.content`: 1064px wide with 20px gutters (16px on a phone). A page may be narrower by its own class, and `.content.wide` takes all the room.
- **Text only a screen reader gets** (the name of a column of marks) has the class `sr`. A screen carries no hidden-text rule of its own.
- **A prompt's version** reads as the prompt's name in mono, then the version in the text font and grey: `support/reply-system` v3, one link to that version.
- **A disabled button** keeps its fill and ring and fades its label and icon, grey whatever their color when it can act. A primary button fades as a whole. Its `title` says why it cannot run.
- **A row of tabs or chips** (`Tabs`, `Segmented`) scrolls sideways on a phone with no scrollbar, fades out at an edge with more past it, and scrolls the tab or chip that is on into view. `Segmented` is 28px high, or 26px with `size="sm"` for the head of a card or a section; on a phone every `Segmented` is 36px high, as high as a button.
- **Money** goes through a helper. `money` (`web/src/lib/format.ts`) writes an amount with a dollar sign, thousands separators and two decimals ("$4,172.82", "$8,000.00", "$0.50"), and under a cent with two significant digits, so a small cost never reads as $0.00 ("$0.0042"). `priceUsd` (`web/src/lib/objects.ts`) writes a price per 1M tokens or per unit, and a cost limit per answer, with the decimals it was set with ("$0.1113", "$0.075", "$0.012"); an eval's verdict writes the cost per answer it compares with that limit the same way, so the two never round to the same cent. A chart's axis labels may round ("$1.2k"). `oneLook.test.ts` fails when a screen puts a "$" before a number itself.

## Forms

Every bobr object is created and edited in a form, never by typing its JSON, and two tests keep it that way.

### The object editor

`ObjectEditor` (`web/src/ui/ObjectEditor.tsx`) is the drawer every object is created and edited in: a modal `Panel` titled with the noun and the name ("operation support.reply", or "New operation" for a new one). A screen passes the stored object and draws the form; the editor does the rest.

- **Every field is kept.** The form changes the draft with `patch(draft, changes)` from `web/src/lib/objects.ts`, a copy with only those keys changed, so a field the form does not draw is written back as it was.
- **Review, then save.** Review changes runs the form's own checks, then a dry run of the write, and lists what changes in sentences, in the same words as the history (`describeChange` in `web/src/lib/describeChange.ts`). It saves only if the object is still at the version it opened, and otherwise offers to load the latest version.
- **The note is optional.** The review asks for "Note (optional)" (`NoteField`). Save never waits on it; with no note, the history shows what changed. A dry run sends no note.
- **More.** The footer's More menu holds "Copy as JSON", a read-only copy for people who script against the API, and "Delete {noun}" when the screen passes `onDeleted`. Delete asks first, with the same optional note.
- **A line beside the title.** `sub` is drawn beside a new object's title ("From the template Support reply"), after the version line of a stored one. The toast after a write names the object with the article: "Saved the operation support.reply."
- **Errors by field.** A field's `Field` carries `data-field="<key>"` and shows `ctx.errorFor('<key>')` as its error, so a problem the form or the server names by field shows under that field.
- **A stored spec the form cannot draw** does not take the page down: that part of the form says so, and Review changes lets the server say what is wrong.

Each kind has its own editor, which any page can open: `OperationEditor`, `PrivacyEditor`, `GroupEditor`, `OverrideEditor`, `ProjectEditor`, `ModelEditor`, `RouteEditorDrawer`, `VendorEditor`, `MappingEditor`, `BudgetEditor`, `AlertEditor`, `SuiteEditor`, `JudgeEditor`, `RubricEditor` and `ExperimentForm` (with `EditExperiment`, which reads a stored experiment by name). Most take `{ object?, name?, onClose, onSaved, onDeleted? }` plus what their kind needs; `RouteEditorDrawer` takes the `model` whose route it edits.

```tsx
<ObjectEditor<BudgetSpec> kind="budget" noun="budget" object={object} initial={{} as BudgetSpec}
  onClose={onClose} onSaved={onSaved} onDeleted={onDeleted}>
  {(draft, set, ctx) => (
    <Field label="Limit" data-field="limit" error={ctx.errorFor('limit')}>
      <NumberField value={draft.limit ?? null} unit="USD" above={0}
        onChange={(v) => set(patch(draft, { limit: v ?? undefined }))} />
    </Field>
  )}
</ObjectEditor>
```

### The parts

- `web/src/ui/form.tsx`: `Switch`, `Select`, `NumberField`, `TextArea`, `Section`, `ButtonTabs`, `Dialog`, `ConfirmDialog` (with `note`, an optional note field), `KeyValueRows`, `RowList` and `Term`.
  `Section` takes `number` (a step, numbered by the stylesheet), `foldNote` (what a closed fold holds, as a chip after its title) and `problem` (true, or the problem's text: a fold with one opens and stays open while it stands), and a fold opens in a read-only form too. `NumberField` takes `prefix` ("$") and `readOnly`; an input or a text area with `readOnly` is drawn as a value, on the well.
- `web/src/ui/Combobox.tsx`: `Combobox` and `MultiSelect`, for a long list typed into. The open list draws 50 matches at first and the next 50 each time it is scrolled to its end, so every option can be reached. `web/src/ui/DateField.tsx` and `web/src/ui/DateRange.tsx` for days.
- `web/src/ui/pickers.tsx`: a picker for each thing a form names (a model, a vendor, a group, an operation, a prompt, a tenant, a channel), and `SecretField` for a stored secret.
- `web/src/ui/ThinkingSelect.tsx`: the one way a form picks a thinking level.
- `web/src/ui/CodeField.tsx`: a labelled, checked code field, for the three values that are JSON by nature and nothing else: a mapped vendor's sample request and response, the JSON Schema of a schema check, and a privacy rule's request body. `jsonProblem(text)` says what is wrong with the text.

### The no-JSON rule

- `expectFormFirst(container)` (`web/src/test/formFirst.ts`) fails when a view opens on JSON: a text area or code editor holding a JSON object or array, in the container or in a dialog over it. A `CodeField` is skipped. A form's test calls it on the editor's first view.
- `web/src/test/everyEditor.test.tsx` opens every create and edit path of the app on the demo fixtures and calls `expectFormFirst` on each. A new editor adds its row there.
- `web/src/test/everyEditorCoverage.test.ts` fails when a screen folder draws an `ObjectEditor` or a modal `Panel` and no row of that table names it, and when a screen still names a JSON spec editor.
- No JSON for a person on a page that reads a value either: draw it with `ValueRows` (`web/src/ui/ValueRows.tsx`: an object as rows of its keys and values, a list numbered, text as text) or a sentence, and on one line with `valueLine` (`web/src/lib/valueWords.ts`: "input_tokens: 12; cache: (read: 3)"). `web/src/test/noJsonForAPerson.test.ts` refuses pretty-printed JSON, and JSON drawn straight into the page, outside its allow list, which holds only the three code fields, Copy as JSON and setup files for other tools. Text bobr captured as it was sent (a call's or a span's raw request or answer) is the record, and shows as it is.

### Empty states and hints name the button

An empty page or a hint says which button in the app does the job ("Add one with New suite", "press Edit on its Settings card, and turn on Response cache"), and for a role that may not, who may ("A person with the change role adds one with New suite"). It prints a CLI command only where the app has no such button: a dataset from a file, a batch job, a tenant's key, scoring a trace, the setup of another tool, or a revert after a delete.
