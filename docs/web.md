---
test: none
---
# The web app: screens and the navigation

Each screen of the web app is a folder `web/src/screens/<name>/`. Adding a screen edits only that folder; making it a tab of a section in the sidebar adds one line to `web/src/shell/sections.ts`. The parts every screen shares (the list, its toolbar, the panel beside a list, the sheet an editor opens in) live in `web/src/ui/`, and their styles in `web/src/styles/`. [The app](surfaces/app.md) says what a person sees; this page is for whoever changes it.

## How a screen folder registers

The folder's `index.tsx` exports one list, `screens: ScreenDef[]`, the pages it renders, and `web/src/shell/screens.ts` finds every folder's with `import.meta.glob`. A `ScreenDef` claims the first segment of the route: `path: 'spend'` renders `#/spend`. The segments after it are the page's only where the page reads them: `web/src/shell/claims.ts` lists, by path, how deep each page reads (`#/budget/<name>`, `#/agents/<name>/traces`, `#/traces/t/<id>`), and the shell draws Nothing here, once, for an address that goes on past that (`#/spend/x`, `#/agents/<name>/nope`), so no screen draws its own. A page that starts to read a deeper segment adds it there and to `claims.test.tsx`; a path the list does not name reads none.

```tsx
export const screens: ScreenDef[] = [{ path: 'spend', render: (_rest, query) => <Spend query={query} /> }];
```

A route belongs to one screen's file. Routes are hash routes: `#/calls/abc?status=error` is the path `calls`, the rest `['abc']` and the query `status=error` (`web/src/shell/route.ts`). An empty address is `#/home`.

## Sections and tabs

The sidebar lists nine sections in three groups, with a divider between two groups: Home and Inbox; Agents, Operations and Models, what the project is made of; Calls, Monitoring, Evals and Spend, what it does. Search stands above them and Settings is the fixed link at the foot. Each section opens on a header with its tabs. `web/src/shell/sections.ts` holds them, each a `Section` with its `Tab`s:

```ts
export interface Tab {
  path: string; // the screen it opens, #/<path>
  label: string; // the text on the tab
  role?: Role4Key; // the lowest role that sees the tab, as the API's role check for its reads; absent is every role
  group?: string; // the heading the tab sits under in the Settings menu
  icon?: IconName; // the tab's own icon where it is listed apart from its section (Search); absent is the section's
}

export interface Section {
  key: string;
  label: string; // the text in the sidebar and the title of the section's header
  icon: IconName;
  group?: 1 | 2 | 3; // the sidebar draws a divider where the group changes
  bar?: number; // the rank on the phone's bottom bar: the four lowest ranks the person sees are on it, in rank order
  tabs: Tab[]; // in order; the sidebar link opens the first one the person sees
  useCount?: () => number | undefined; // a number on the sidebar link, such as open inbox items; a hook
}
```

A new tab is a line in its section's `tabs` and a screen with that path. A tab keeps a one-word address, `#/<path>`, never one under another tab's: an object's name may be any word, so `#/models/vendors` must stay the model named `vendors`. `web/src/shell/sections.test.ts` pins the sections and their tabs in order, and fails when two tabs share a path, a tab has no screen, a screen is in no section, or an address the app had opens nothing.

A tab's `role` hides the tab from lower roles, and a section whose tabs are all hidden leaves the sidebar, the phone bar and the More sheet. Set it only when the screen's reads need more than `read` on the server, to the role the API checks. The screen still checks the role itself, for someone who opens its address. Two tabs set it today: API keys and People, under Agents, list the keys, which only an admin reads. A section the person sees one tab of shows no tabs: its name is the page's title.

## A screen that is not a tab

A screen that is not a tab names its tab in `ScreenDef.nav`. While it is open, that tab's section shows as the current one in the sidebar:

```tsx
export const screens: ScreenDef[] = [{ path: 'drift', nav: 'evals', render: (_rest, query) => <DriftPage query={query} /> }];
```

`nav` may be a function of the route, for a screen whose tab depends on the address. A sheet with an address of its own (`#/quickstart`) lights the page it was opened over, and names that page's path in `over`: the shell then keeps the page as it is under the sheet, so opening and closing the sheet does not draw the page anew or read its lists again. Such a screen's `render` draws the page first, as the page's own screen does, and the sheet after it.

A sheet kept in a page's own address (`#/budgets?new`, `#/alerts/<name>?edit`) opens with `navigate`, a step of the history, so Back closes it. It closes with `closeSheet(to)` of `web/src/shell/route.ts`, where `to` is the page's address without the sheet. When the app opened the sheet from that address, `closeSheet` goes back, so the history is as it was and one Back leaves the page. When the sheet was opened by a link from another page, by the address alone or by a reload, the page's address takes the place of the sheet's entry. Either way Back never opens the sheet again. A screen does not close such a sheet with `navigate` (Back would reopen it) or with `replaceHash` (the page would be in the history twice).

One object's page (a budget, an operation, an agent, a trace) keeps its own header, with crumbs back to its list.

## The header

Each tab's screen opens with its section's header: a line of crumbs, then the section's icon and name, its tabs with this one on, and the page's actions on the right.

```tsx
<SectionHeader tab="vendors" actions={<Button size="sm" variant="primary" onClick={add}>New vendor</Button>} />
```

The crumbs start at the project, which opens Home, then the section, then the tab: "demo / Monitoring / Dashboards", "demo / Spend / Overview". A tab that has its section's name is not said twice: "demo / Agents", then "demo / Agents / API keys". The shell hands the project and the section to every header through `HeaderRoot`, so a page writes only what comes after them.

An object's page draws `PageHeader` (`web/src/ui/kit.tsx`) itself: `crumbs` back to its list, the `title`, an `idChip` that copies the id, a `status` mark, `facts` (one line of chips under the bar, such as a trace's duration, tokens and cost) and `actions`. On a phone the actions stay on the title's line: when they do not fit beside the title, the plain buttons go into one More menu before the filled button (the page's own More when the bar has one, listed before its rows, so a bar never has two), then a status gives up its word and keeps its icon, with the word as its tooltip, and when that is not enough the filled button is drawn as its icon. A single control never sits alone on a second row: the title gives way first. A title that still does not fit takes a second line on a phone before it is cut. A crumb line of more than three parts keeps its last two and folds the earlier ones into one "…" button, a menu of those pages. The tabs scroll sideways from edge to edge and fade where there are more. A header with crumbs also tells the shell the page was viewed, which is how Search lists it under Recently viewed, by the name that ends its crumb line, or by `viewedAs` when the list should say another name (an editor's line ends in "Edit", and the list says of what).

```tsx
<PageHeader icon="bot" title={name} crumbs={[{ label: 'Agents', href: href('agents') }]} idChip={key.id} actions={menu} />
```

A tab can carry a count, how many things its page lists. One rule decides which tabs do, in `TAB_COUNTS` of `web/src/shell/counts.tsx`: a tab whose page is a list of things people set up (operations, budgets, judges) has a count, and a tab over a stream (calls, a dashboard, an overview) has none. Evals > Runs has one, though its list is paged with no total: it counts the runs loaded, the first 50 where the shell reads it and more as its own page loads more, so the number is how many runs the list shows, not how many there are. While a page follows the runs loaded, the tab says so: "Runs 50+", read "50 or more" (`atLeast`, which a `UseCount` answers and a page passes its header beside `counts`). Tenants has none: its list is put together from every tenant key and every pick, which the server sends a page at a time, so no single bounded request holds the number, and the list says how many at its foot. A new tab of a sidebar section adds its line there: a count, `PAGE` when its own page tells the number (the three Agents tabs), or `STREAM`. A test fails until it does. A Settings tab adds none. The count is drawn muted after the label and is part of the tab's name ("Vendors 3"). A number that is not known yet is not drawn, and neither is 0. A page whose count is not the length of one list tells the shell its own number with `useTabCount(tab, n)`: Review tells the open items of its queue, and the shell then does not read that list a second time while the page is up.

Every tab of a section shows its count on every tab of that section. A page passes the header the number of each tab whose list it reads, by tab path, `undefined` while it reads. The shell reads the tabs no page names, with the request their list makes:

```tsx
<SectionHeader tab="vendors" counts={{ models: read ? models.length : undefined, vendors: read ? vendors.length : undefined }} />
```

A tab with parts of its own draws a switch between them, and each part has an address of its own. Traces (All, Sessions, Users), Batch (Jobs, Targets), Cache (Responses, Prompt cache) and Prompts (All prompts, Variables) draw it in the toolbar, a `Segmented` named Scope (Prompts on the prompts' one). Observability (Exporters, Ingest) and Inbox (Needs you, Applied automatically, Dismissed) draw theirs as the header's tabs, passed in `SectionHeader`'s `tabs`. A part with a path of its own names the tab in `nav`, as `#/batch-targets` names `batch`. The parts of Traces and Observability are addresses under the tab's own path, and Inbox's are `?state=`.

## An address that moves

When an address moves, add a line to `MOVES` in `web/src/shell/redirects.ts`. The shell opens the new address in place of the history entry, so links in mail, chat and notifications keep working and Back skips the old address. Each move's `to` decides what it keeps of the query: `#/keys/connect` and `#/observability/channels` keep all of it, `#/analytics` keeps it and adds the measure and the range that page opened on, and `#/capacity` keeps none. `rest`, when set, moves only the addresses under that word:

```ts
{ path: 'observability', rest: 'channels', to: (r) => withQuery('#/channels', r.query) },
```

A tab that moves to another section keeps its path, so nothing redirects: `#/keys` is under Agents, `#/alerts` and `#/dashboards` under Monitoring, and `#/channels` under Settings.

## The phone bar

On a phone, the four sections with the lowest `bar` rank the person sees sit on the bottom bar, in rank order, followed by More: Home, Inbox, Calls and Agents. Operations has the next rank, so it takes a place when one of the four is hidden. More opens a sheet with Search, every other section in order, then Settings, and the theme and Sign out at its foot. A header shows a Search button at the end of its crumbs on a phone, where the sidebar's is gone.

## Settings

Settings is a page of its own. While one of its tabs is open, the shell draws the Settings menu where the sidebar is (`web/src/screens/settings/SettingsMenu.tsx`): "Back to app", which opens the last page the person was on outside Settings, then the tabs under the heading each names in `group`: Project, Access, Notifications, Integrations. On a phone the menu is a row with a picker above the page, and the bottom bar is not drawn. A Settings page's header names the page, not the section. That folder is no screen: it has no `index.tsx`, and holds the menu and the General page's form (`General.tsx`). `web/src/screens/registry/` registers General and Members and roles, `web/src/screens/observability/` registers Channels and Observability, and Upstream changes, Export and History are in their own folders.

## Search and recently viewed

Search, in the sidebar and under Ctrl+K or Cmd+K, is `ShellPalette` (`web/src/shell/palette.tsx`) over the kit's `CommandPalette`. It lists the pages the person viewed last, every section and tab they see, and the project's operations, models, vendors, agents (for an admin), prompts, dashboards, alerts and budgets by name. A dashboard is listed by its words ("Support costs"), bobr's own dashboards and the stored ones alike. The word at a row's right says what its group's heading does not: under Recently viewed an object's kind ("Operation", "Agent") or a page's section, under Pages the section a tab is in. Under a kind's own heading (Operations, Dashboards) a row has no word. The lists are read only while it is open. A new tab is listed by itself; a new kind of object adds a line to `KINDS` there.

Recently viewed is the last eight pages, kept in the browser per project and person (`web/src/shell/recent.ts`); signing out empties the list of the person who signs out and no other. An object's page is kept once whatever its query says; a list is told apart by its query. A page whose object is not there leaves the list: the page marks the state that says so (`EmptyState gone`, or an `ErrorState` the page gives `own` for the read of its own object, which then marks the server's 404), and the shell counts the mark when it stands in place of the page's body, under its header (`web/src/shell/gone.ts`). A 404 of any other read marks nothing, so a card that found nothing does not drop its page, and the same mark after something of the page is a part's (a trace's step that is no longer stored): the page stays. A page that stops saying so, such as one that loads on Try again, is kept again. A kept page follows its object to a new name only when the page that replaces its address says it is a rename (`replaceHash(to, { renamed: true })`): a peek stepping to the next object replaces its address too and moves nothing.

## The sections

| Section | Tab | Address |
| -- | -- | -- |
| Home | Home | `#/home`, and an empty address |
| Inbox | Inbox | `#/inbox`; `?state=auto_applied`, `?state=dismissed`, `&group=<group>`, `&kind=<kind>` |
| Agents | Agents | `#/agents`, one agent at `#/agents/<name>` with its tabs at `#/agents/<name>/traces` and `#/agents/<name>/access`; Connect an agent at `#/agents?connect=`, one client's steps at `#/agents?connect=<client>` |
| Agents | API keys | `#/keys` |
| Agents | People | `#/people` |
| Operations | Operations | `#/operations`, `#/operations/<name>`, with `/route` and `/changes` |
| Operations | Prompts | All prompts at `#/prompts...`, Variables at `#/prompt-variables`; the editor at `#/prompt-edit...` and the playground at `#/playground` |
| Operations | Experiments | `#/experiments...` |
| Models | Models | `#/models`, `#/models/<name>`; replace a model everywhere at `#/replace?from=<name>` |
| Models | Vendors | `#/vendors`, `#/vendors/<name>` |
| Models | Catalog | `#/catalog`, `#/catalog/<lab>/<model>` |
| Models | Families | `#/families`, sorted `#/families?order=<column>`, `#/families/<name>` |
| Models | Review | The queue at `#/review` and `#/review?status=all`, the retirement map at `#/review?view=retiring` (its window `&within=30` or `365`, its order `&order=<column>`) |
| Calls | Calls | `#/calls`, one call beside the list at `#/calls/<id>`; "Send your first call" at `#/quickstart` |
| Calls | Traces | All at `#/traces`, one trace beside the list at `#/traces?peek=<id>` and on its page at `#/traces/t/<id>`, Sessions at `#/traces/sessions...`, Users at `#/traces/users...` |
| Calls | Batch | Jobs at `#/batch` and `#/batch/<id>`, Targets at `#/batch-targets` |
| Calls | Cache | Responses at `#/cache` and `#/cache/<operation>`, Prompt cache at `#/prompt-cache` |
| Monitoring | Dashboards | Overview at `#/dashboards`, any other at `#/dashboards/<name>`; one of its charts opened large with `?chart=<key>`, and a chart the address describes itself with `?measure=<measure>&by=<dimension>` |
| Monitoring | Alerts | `#/alerts`, one alert beside the list at `#/alerts/<name>`; the templates at `#/alerts?new`, a new alert's sheet at `#/alerts?new=<template>` |
| Evals | Runs | `#/evals`, filtered `#/evals?suite=<s>&operation=<op>&kind=<k>&status=<st>`, `#/evals/runs/<id>`; verdict drift at `#/drift` |
| Evals | Suites | `#/suites`, filtered `#/suites?operation=<op>&dataset=<d>&q=<text>`; a suite's name opens its runs at `#/evals?suite=<name>` |
| Evals | Judges | `#/judges...`, filtered `#/judges?kind=<k>&status=<st>&rubric=<r>&q=<text>` |
| Evals | Label queues | `#/labels...` |
| Evals | Datasets | `#/datasets...`, filtered `#/datasets?kind=<k>&operation=<op>&q=<text>` |
| Spend | Overview | `#/spend`; `?month=<YYYY-MM>`, `?by=<dimension>`, `?key=<name>` for the row on the chart, and the filter as `?group=<group>&operation=<op>` |
| Spend | Budgets | `#/budgets`; one budget at `#/budget/<name>` |
| Spend | Tenants | `#/tenants`, `#/tenants/<name>` |
| Settings | General | `#/settings` |
| Settings | Upstream changes | `#/upstream` |
| Settings | Export | `#/export` |
| Settings | History | `#/history`; one change set open beside the list at `#/history?set=<id>` and one change at `?change=<id>`, the changes bobr made itself at `#/history?actor=upstream`, one kind at `?kind=<kind>`, the search at `?q=` |
| Settings | Members and roles | `#/access` |
| Settings | Channels | `#/channels` |
| Settings | Observability | Exporters at `#/observability` and `#/observability/exporters`, Ingest at `#/observability/ingest` |

Four addresses moved and redirect: `#/keys/connect` opens `#/agents?connect=`, `#/observability/channels` opens `#/channels`, `#/analytics` opens `#/dashboards` (with a query, the chart it described, open large over Overview), and `#/capacity` opens the page that shows its load: `?model=<name>` opens `#/models/<name>` (a model wins over a vendor), `?vendor=<name>` opens `#/vendors/<name>`, `?view=vendor` opens `#/vendors`, and anything else `#/models`.

Every section's icon is in `web/src/ui/icons.ts` already. A task that needs another icon names it in its report instead of editing that file.

## A list page

Every list is built from the same parts, in the same order, and adds nothing of its own. `web/src/screens/traces/TraceList.tsx` and `web/src/screens/alerts/Alerts.tsx` are the two to read first.

```tsx
const tools = useListTools({ path: 'alerts', rows: alerts, fields: FIELDS, text: (a) => [a.name], noun: ['alert', 'alerts'] });

<SectionHeader tab="alerts" actions={newButton} />
<PeekLayout
  toolbar={
    <Toolbar label="Alerts" end={<><ColumnsMenu {...cols.menu} /><LayoutMenu density={density} onDensity={setDensity} /></>}>
      <SearchField {...tools.search} placeholder="Search alerts" help />
      <FilterBuilder {...tools.builder} />
    </Toolbar>
  }
  peek={open && <Peek title={open.name} onClose={close} onPrev={prev} onNext={next}>...</Peek>}>
  <ListBody label="Alerts" loading={!alerts} {...tools.body} empty={{ icon: 'bell', title: 'Create your first alert', action: newButton }}>
    <DataTable label="Alerts" rows={tools.rows} columns={cols.columns} rowKey={(a) => a.name} density={density}
      activeKey={open?.name} onRowClick={(a) => navigate(href('alerts', a.name))} />
  </ListBody>
</PeekLayout>
```

- **`Toolbar`** is the one row of controls, in one order on every page, whatever order the page wrote its parts: the saved view, the time range, the scope switch, the page's quick filters, the search, Add filter, a button or link of the page's own, and at the right edge the group menu, the columns menu and the row height. A page leaves out what it has none of. The toolbar reads what each child drew to know which part it is, so a page passes the kit's own parts. On a phone a toolbar with a search is one row: the search and Filters, a button with the count of the filter's chips (plus `filters`, for what a page counts itself: Calls, Budgets, Operations, Models, History and the keys' tabs pass 1 while their scope switch is off its first choice, and an `onClear` that puts it back; Sessions and Users pass 1 too, and their `onClear` opens every trace). It opens a `Sheet` with every other part, the list's sort and the row height, each applied as it changes, with Clear filters (`onClear`, or the filter's own Clear all) and Done. A switch that goes to another page (Traces, Batch, Cache) is a scope switch like any other, in the sheet. A phone's toolbar with no search wraps as a wide one does; with `phoneFold` it folds too when it has three parts or more: the row keeps its first part (never the filter), then Filters with the rest. `phoneFold="all"` keeps no part: the row is Filters alone and the sheet holds every part, for a bar whose first part is too wide for a phone (the inbox's switch of groups). A `Segmented` in a sheet wraps where its options are wider than the sheet. A dashboard's bar is the range and Filters that way, with Group by and Add filter in the sheet. Beside an open panel on a wide screen it folds the same way, to the search and Filters, so a filter can still be added there. With a `summary` it adds one muted line that says what the hidden parts are set to (the view, the time range), and a press on it (`onSummary`) closes the panel. The line never counts the rows: the list's footer says the count, once.
- **`SearchField`** holds the plain words. `help` adds the button that explains the typed forms: `key:value`, `-key:value` to leave rows out, `key:val*` for a prefix. A list whose server takes fewer forms passes the ones it takes. `keys` are the keys the list's filter takes, which the help names after the forms ("Keys: group model calls"); a list on `useListTools` gets them with its search props. `keyMenu` (the list's filter keys, each with its label) adds a small menu in the field: a pick writes the key and a colon, with the caret after them. The Agents, Calls, Traces, Sessions, Users and Batch lists have it, and the keys' tabs.
- **`FilterBuilder`** is Add filter: it picks a field, an operator and a value, and draws each term as a chip with "Clear all" after them. The filter is one text in the grammar of `web/src/ui/filter.ts`, the one the server reads.
- **`useListTools`** (`web/src/ui/listTools.tsx`) is for a list the browser filters itself, where every row is loaded: it filters the rows, keeps the filter in the address (`#/operations?group=support&q=reply`) and gives back the props of the three parts above. A list the server pages (Traces, Calls, the catalog, eval runs) sends its filter to the server instead, and keeps it in the address with `web/src/ui/listFilter.ts`. To narrow the words to one field, a person types its key (`model:large`): a list can give its fields to the search field's key menu (`keyMenu`), as the keys' tabs, Sessions, Users and Batch do, and the others name the keys in the search help. Such a list has no picker of what the search looks in. An older address that still names one (`?in=model`) just searches. Calls and Traces, which the server searches, have no picker either: a plain word is the start of a call's operation or of a trace's name, and Traces adds the text keys (`text`, `input`, `output`) to its key menu where the project searches its traces' text.
- **`ViewPicker`** is the saved views, on the pages that have them: Calls, Traces and a chart open large over a dashboard. Sessions and Users show the trace list's views, which open that list, and save none of their own. It shows "changed" when the page differs from the open view, and offers Save changes and Save as new. A page remembers which view it opened, by owner and name (`useOpenView`), since its address names a view by name alone and a name may be two views, your own and the project's. When the list read again no longer holds that view, the page lets go of the name, keeps its filters and says why in one line: "The view X was deleted.", "Your own view X was deleted." when the project still has one of that name, or "Your own view X now opens in place of the project's." when you saved your own under the name the open project view has. Nothing takes the gone view's place, so the page can then only be saved as a new view. Each write says what the page read (`saveView` and `deleteView` in `web/src/screens/dashboards/store.ts`): Save changes and Delete go only to a view the list the page read holds, with the `updated_at` it was read with, and for any other view nothing is sent and the list is read again.
- **`ColumnsMenu`** and **`LayoutMenu`** show and hide columns and switch the row height between Comfortable and Compact. `useColumns` and `useDensity` (`web/src/ui/columns.ts`) keep both in the browser under the list's id. Neither is drawn in a phone's toolbar row, where every row is the phone row; the row height is in the toolbar's Filters sheet there, as a switch.
- **`ListBody`** is the box the list scrolls in: its skeleton while it loads (shaped by what leads the list's rows, a checkbox, a status, both or neither, read from the list's own table or said with `lead`, so the rows do not shift when they come), its error with a retry, its empty state, "Clear filters" when the filter hides every row, and a footer with the count ("12 of 40 operations") and "Load more". Words a page adds after the count follow a middle dot: "5 alerts · 1 firing, 1 muted". A list with a time range says it there, after a count with no range in it: "50 loaded · In the last 24 hours" on Calls, Traces, Sessions and Users. A list with a row open in the panel beside it says the keys that walk it there: `footOf(words, open)` (`web/src/ui/ListKeys.tsx`) adds the K and J hint after the page's words, on a wide screen only.
- **`DataTable`** draws the rows: the status mark first, then the name, then the rest. A column says whether it stays beside an open panel (`keep`), where its cell goes in a phone row (`phone`: the title, the end of the first line, the second line, hidden, or `first`: on the title's line after the name, muted, where it is cut before the name is) and whether it starts hidden. A column with `nowrap` keeps its cells on one line on a wide screen. A column with `from` (a window width in px) is drawn from that width up and left out under it, header and cells, so a list fits its box beside the sidebar and does not scroll sideways: it is for what the row's page or panel says anyway, the rows keep the order of a sort by it, the columns menu lists it with "Hidden at this width", and a phone's card is not affected (`useUnder` in `web/src/lib/useMedia.ts` reads the window). On a phone a row is a card: the first line, then each value on a line of two columns, its header at the left and the value beside it, and a cell that draws a `Meter` as wide as the card. A column with `phoneInline` keeps its cell in the line of chips under the name instead, its header before its value ("Vendor fake-a"), and the lines of their own follow that line, so a list can hold its card to two or three lines. With `phoneOneLine` the second line never wraps: its cells stand on one row with no header before them, and a text cell is cut where the row ends (Calls). A header too long for its 124px column wraps there. A sortable header's arrow is after its name, and before it in a right-aligned column, so the name ends where the numbers under it end and the arrow stays inside the column. The sort is in the toolbar's Filters sheet (`web/src/ui/listSort.ts` is where the table and the toolbar meet); a table with no such toolbar keeps a row of sort chips above its rows. A `brief` table (a short list inside a page) draws a phone row as one line, and a row with no end cell puts its second cell under the name where the two do not fit one line; its `briefFooter` is its own last line: how many the whole list holds, as a link to it ("All 8 agents"); with `twoLine` it keeps the second line, each value after its header. In any table `twoLine` also draws the title column's `under` as a second line beside an open panel on a wide screen, where the columns that are not kept are gone. A ticked row and the open row are violet, under the pointer too. A row that opens is one tab stop, as a grid's row is: the row itself when it opens in place (`onRowClick`), the link in its name when it opens a page (`rowHref`). Tab goes from row to row; the right and left arrows go through what the row holds (its checkbox, its links, its menu) and the up and down arrows to the row above or below. On a list whose rows open a page, J and K move between the rows' links too. When J, K or the panel's arrows move the open row, the focus moves with it. A group row's count names its rows when the group gives a `noun` ("3 operations"). With `groupFold` (the list's id) a group row starts with a chevron that folds its rows away; rows ticked before their group folds leave the selection, so the bulk bar counts only rows that are drawn. The folds are kept in the browser for the signed-in person in that project (`web/src/ui/folds.ts`: `bobr-folds:<project>:<who>`, as Recently viewed keeps its pages, since a group's name is the project's own) and leave it when that person signs out. With `groups` (every group the list has, in order) a group with no rows still draws its row, and a fold drops the stored groups the list no longer has. A table with no rows draws its `empty`; one that passes none, outside a `ListBody`, gets a small empty state made from its label and a warning in the developer's console that names the component.
- **`Peek`** inside **`PeekLayout`** is the panel a row opens beside the list. Its bar leads with the status, the name and an id to copy; the place in the list ("2 of 14") with previous and next sits to their right, before a link to copy (with `link` the panel copies the page's address itself, by the clipboard or, where the browser gives the page none, as on plain HTTP, by a hidden field as the id chip does, and says "Copied the link." or that it could not; no screen writes that toast), the link to the full page when the thing has one, and Close. What a person does to the record (Edit, Revert) is the panel's `menu`: outline buttons before the link to copy on a wide screen, rows of the More menu, with Copy link, on a phone. A picker among its `actions` (a chart's range) is its icon alone there. So no action stands on a row of its own under the title. J opens the next row and K the one before, and the bar shows the two keys beside the arrows wherever it has room for them: when it gets tight the facts go first, then the key hints, and the title is cut last. Below 1150px it covers the list and starts with a back chevron. A screen adds a history entry when the panel opens and replaces the address on previous and next, so Back closes the panel.
- **`BulkBar`** with **`useBulk`** (`web/src/ui/BulkBar.tsx`) is the bar ticked rows get: how many are selected, the list's actions, a red Delete last, and Clear. An action opens its drawer on the rows ticked at the click (the undo of a change set, `UndoSetDialog` in `web/src/ui/UndoSet.tsx`, is the same kind of sheet); after the apply a toast says what was done and, when the write made a change set, offers to undo all of it ("Undo all 3"). An action that is off (`disabled: '<why>'`) says why in words under the buttons. The bar docked at the foot of a list (`dock="foot"`) wraps to a second line when its actions do not fit. A drawer is a `BulkDrawer` (`web/src/ui/BulkDrawer.tsx`): a sheet with Cancel and Review changes in its title bar, titled by the row's name when one row is ticked ("Revoke support-bot", "Edit settings · support-errors") and by the count otherwise ("Revoke · 3 keys"). `useBulk` reads the name from the row's `name`, or from `nameOf`.

A list that offers a first step when it is empty passes it to `ListBody` as `empty`: an icon, a title, one sentence, one button and at most one quiet link.

## How things look

The kit (`web/src/ui/`, `web/src/styles/`) draws these one way on every screen. A screen does not restyle them, and a screen's stylesheet may not take a class a kit sheet names one of its parts with, nor a new kit sheet a class a screen uses: every sheet ends up in one page, so a class is one name for the whole app. `web/src/styles/classClash.test.ts` reads every stylesheet under `web/src` and fails on such a name, with the class and the files. Building on the kit's first classes inside a part of your own (`.x .btn`) is no clash, and neither is a state word after a class of your own (`.x-dot.ok`).

- **A linked name.** The name or id of a stored thing that opens its page (an operation, a model, a vendor, an agent, a budget, a run, a judge, a prompt, a trace) is an `EntityLink`, or an `<a>` with the class `ent` where a screen draws the link itself. `EntityLink` also has a kind for a user and a session of the traces, a suite (its eval runs), a group (its operations), a family, a catalog model, a key (its page, by the key's name), a caller with no key (its calls), a notification channel (its sheet over the list) and a dashboard, which it writes as its words. A prompt's link takes a `version`, and `href` sends any link to another address (a trace's name that opens the peek). On hover and focus it shows a small card of facts, read when the card opens: an operation, a group, a model, a vendor, a tenant, a prompt, an agent, a trace, a budget, a user and a session have one built in, and a screen passes its own with `card`. A card says what the row beside the name does not: an agent's is its quota, as what it spent of its limit over the kit's bar (amber from the quota's alert on, red only when it blocks the calls), and its last failed attempt of the last 24 hours (a refused one too) with the vendor it failed on and its time; that attempt and the card's link to the agent's calls are looked for under the names a renamed key had too. Every card counts the last 24 hours: it says so over its figures, reads that window, and its link to the calls opens them over the same one. A list that names an agent opens this card (`AgentCard`) and draws none of its own: the Agents list, Home's Agents table and every other name of an agent. It keeps the color and face of the text around it, plain at rest, and gets a thin underline on hover, on keyboard focus and while its preview card is open; it does not change color. As a tag beside a row it is one outlined chip with the kind's icon, the one chip for a linked record, or with the `icon` a screen passes for the record's own type (a channel's: a Slack channel's hash, a webhook's globe); a `Chip` that tags a record with no kind ("+1" more of them) passes `outline` with its `href` and is drawn the same way, and a chip that is a value of its row (a role) stays filled when it also leads somewhere. Words in such a column that name no record and lead nowhere ("Inbox only", for an alert that tells no channel) are plain text in the secondary tone, with no outline. `web/src/test/oneLook.test.ts` fails when a link in the code font lacks `ent`.
- **A used share** (of a budget, a quota, a limit) is a `Meter` (`web/src/ui/Meter.tsx`): grey, amber with `tone="warn"`, red with `tone="fail"`, with a tick where an alert fires, whose tooltip a pointer reaches from 12px around it. With `mark` and `markTone` only the part past the mark takes the tone, and the part up to it stays grey. With `limit` a bar past its limit stands for all that was used, up to four times the limit: it is still full, the limit is a mark of its own as far in from the end as the share is over, and the ticks move in with it (a budget's bar). How far work has come (the rows of a batch job done) is a `Progress` (`web/src/ui/Progress.tsx`): `value` of `max`, named by its `label` for a screen reader, neutral. A screen draws no bar of its own. A sentence beside a step's fields is a `.note` line (`web/src/styles/kit-more.css`): plain, amber with `warn`, and red with `fail` for a step that failed (a purge, a download), which starts with its icon and says in bold what failed.
- **A name** is in the text's font: an operation, a group, a model, a vendor, an agent, a prompt, a budget, a judge. Only a raw id (a key id, a run, a trace, a call, a batch, a catalog identity, a vendor's own id for a model), a version and code are in the code font. `EntityLink`, `ChangeLine`, `RouteView`, `WhereUsed`, `ThinkingSelect`, the bulk and rename drawers and `ObjectEditor`'s title follow it. So does a bar list (`BarList`, `web/src/ui/charts/`): a row's name is in the text face whatever it names, a model on a dashboard's "Cost by model" as an operation on an agent's page, and only a row whose label is a raw id says `mono` (a dashboard's bars by session, by run or by a vendor's own id for a model). `ChangeLine` draws each part of a sentence in backticks as a name when its caller passes no `names`, since a sentence a screen writes itself puts only names in backticks; a caller whose sentences mix names with ids, values and fields (`describeChange`'s) passes the names among them (`namesIn`), and every other part is in the code font. `namesIn` finds every kind of name a sentence can hold (a vendor, a model, a group, an operation, a tenant, a caller, a prompt, a dataset, a judge, a rubric, a suite, a family, a notification channel), and with the change's `kind`, which every caller passes (the bulk drawer, `ObjectEditor`'s review, the project settings' review, Settings > History and an object's History card), the changed object's own name where its spec holds it (a key's). In the history the name a rename left behind ("Renamed from `support.reply`.") is a name of the object's kind as well (`entryNames`), drawn as the name alone and never as a link, since no record has it now; a pattern or a path (`support.*`, `support/reply`) stays in the code font. `web/src/ui/names.kit.test.tsx` walks every kit specimen and fails on a name in the code font.
- **A status** is a `StatusMark` (`web/src/ui/StatusIcon.tsx`): the icon alone in a row, with its word in a header. Red is for failing only, amber for a warning or a stale thing, green for running or passing.
- **A text link** in a sentence ("Open trace", "See the judges") is `.link`: the color and weight of the text, with a thin underline at rest in the strong line color, so it can be told from the words around it; under the pointer and on keyboard focus the line takes the color of the text. A linked name (above) is plain at rest: its place in a column or a header says it is a link. Violet is for selection, focus and the active tab only.
- **The one filled button** of a page or a sheet has the color of the text (`--fill`, with `--on-fill` for its words): near-black with white words in the light theme, cream with near-black words in the dark one. New operation in a header and Review changes on a sheet are such buttons. Every other button is an outline, or a ghost with no ring (Clear on the bulk bar).
- **The page column** is `.content`: 1064px wide with 20px gutters (16px on a phone). A page may be narrower by its own class, and `.content.wide` takes all the room.
- **Text only a screen reader gets** (the name of a column of marks) has the class `sr`. A screen carries no hidden-text rule of its own.
- **A prompt's version** reads as the prompt's name in the text font, then the version in the code font and grey: support/reply-system `v3`, one link to that version (`<EntityLink kind="prompt" version={3}>`). A trace's step writes the whole reference in the code font.
- **A disabled button** keeps its fill and ring and fades its label and icon, grey whatever their color when it can act. A primary button fades as a whole. Its `title` says why it cannot run, and the part that draws it says the same in words beside it: the bulk bar under its buttons, the editor in its footer.
- **A row of tabs or chips** (`Tabs`, `Segmented`) scrolls sideways on a phone with no scrollbar, fades out at an edge with more past it, and scrolls the tab or chip that is on into view. `Segmented` is 28px high, or 26px with `size="sm"` for the head of a card or a section; on a phone every `Segmented` is 36px high, as high as a button. An option takes a `count`, drawn grey after its label ("Open 4"); a screen styles no count of its own. A `Segmented` is one tab stop: the arrows, Home and End move between its options, and Enter or Space picks.
- **Money** goes through a helper. `money` (`web/src/lib/format.ts`) writes an amount with a dollar sign, thousands separators and two decimals ("$4,172.82", "$8,000.00", "$0.50"), and under a cent with two significant digits, so a small cost never reads as $0.00 ("$0.0042"). That is for a total: a window's spend, a budget, a day. The cost of one call, attempt, step, run, batch job, session or trace has one rule of its own, `oneCost`, so the same record reads the same in its row, its panel, its page, the trace's graph and the step tree: four decimals under $1 ("$0.0114", and "$0.0000" for none), two at $1 or more ("$2.50"). The costs of one column share one precision: `costDecimals` says how many decimals the column's amounts get, four when any of them is under $1 and two otherwise, never more, and `money` and the kit's `CostChip` (`digits`) write every row with them ("$0.0300" over "$0.0042"). A trace's step tree is such a column, and so are the attempts of an open call, with the digits of the call. A column of totals (what a user or a key spent) takes `totalDecimals` in its place: two when every amount is a cent or more, four otherwise. An amount under the least those decimals say, and not zero, reads as under it ("<$0.0001" in a column of four decimals), and the `CostChip` holds the amount as `money` alone writes it in its tooltip ("$0.000051"); a zero has the column's decimals ("$0.0000"), and a missing cost stays the dash. `CostChip` takes a `title` for a tooltip a caller gives in place of that one: the calls list gives it the whole amount of a cost the column's decimals cut. One record's cost with no column beside it (a call's page, a trace's page) is `oneCost`'s text, with the whole amount in the tooltip of one it cuts; `CostCell` and `CostValue` (`web/src/screens/calls/CallCost.tsx`) draw it, as a chip and as plain text. A duration's number and its unit, and the parts of "28 min ago", are joined by no-break spaces, so a line never ends between them; a test that compares such text spells the space as `\u00a0`. `priceUsd` (`web/src/lib/objects.ts`) writes a price per 1M tokens or per unit, and a cost limit per answer, with the decimals it was set with ("$0.1113", "$0.075", "$0.012"); an eval's verdict writes the cost per answer it compares with that limit the same way, so the two never round to the same cent. A chart's axis labels may round ("$1.2k"), and every label of one axis is in one unit and one precision ("0 s" under "2.0 s", "5%" between "0%" and "10%"): a screen that words its axis with `axisText` (`web/src/ui/charts/axis.ts`) gets that from the chart, and an axis with a gridline under a thousand stays whole ("$500", "$1,000"). `oneLook.test.ts` fails when a screen puts a "$" before a number itself. Numbers and times are written only by `web/src/lib/format.ts`.
- **A toast** (`toast()` in `web/src/ui/Toast.tsx`) is one full sentence that starts with the verb, in the past, names its object by kind and name and ends in a period: "Saved the operation support.reply." `web/src/ui/Toast.wording.test.ts` reads every toast in the app and fails on one with no period. A toast takes a `link` ("Review switch"), drawn after the sentence and before its button, so a screen writes no link into the message.

## Forms

Every bobr object is created and edited in a form, never by typing its JSON, and two tests keep it that way.

### The object editor

`ObjectEditor` (`web/src/ui/ObjectEditor.tsx`) is the sheet every object is created and edited in: a `Sheet` (`web/src/ui/Sheet.tsx`), a full-height panel from the right over the page, titled with the noun and the name ("operation support.reply", which the stylesheet draws with a capital first letter, or "New operation" for a new one). Its bar holds a chevron that closes it, the title, the More menu, an outline Cancel and the step's one filled button. On a phone the chevron is a button that says Close, unless the bar's filled button is itself the way out (`done`). On a phone an outline button that only closes (Cancel) is not drawn, as Close does the same, and the title stays on one line: when it does not fit beside the buttons, an outline button that does something else (Back) becomes its icon and the filled button drops the words marked `SheetExtra` ("Review" for "Review and create"), and a title still too long goes under the bar. A screen passes the stored object and draws the form; the editor does the rest. A new object's form says "Name" once, as the title of its first row; `nameRowHint` is a line under that title and `nameHint` the help under the field. The save toast names the noun, or `savedNoun` when the form edits one part of its object ("Saved the privacy and picks of support.private.").

- **Every field is kept.** The form changes the draft with `patch(draft, changes)` from `web/src/lib/objects.ts`, a copy with only those keys changed, so a field the form does not draw is written back as it was.
- **Review, then save.** The filled button is "Review changes" for a stored object, off until something changed, and "Review and create" for a new one, off until its name and what `ready` names are filled; while it waits the footer says what for ("Give it a name first.", or the first thing `problem` names). It runs the form's own checks, then a dry run of the write, and lists what changes in sentences, the history's own said in the present tense (`describeChange` and `asReview` in `web/src/lib/describeChange.ts`). The review step has Back and the filled Save or Create. It saves only if the object is still at the version it opened, and otherwise offers to load the latest version with the person's edits on top.
- **The note is optional.** The review asks for "Note (optional)" (`NoteField`). Save never waits on it; with no note, the history shows what changed. A dry run sends no note. Under the note is "On behalf of" (`BehalfField`), who the change is for: a `change` key must fill it, and anyone else may open it.
- **More.** The More menu holds "Copy as JSON", a read-only copy for people who script against the API, and "Delete {noun}" when the screen passes `onDeleted`. Delete asks first, with the same optional note.
- **A line beside the title.** `sub` is drawn beside a new object's title ("From the template Chat reply"), after the version line of a stored one. The toast after a write names the object with the article: "Saved the operation support.reply."
- **A preview beside the form.** `preview` draws the draft at the right of the sheet (under the form on a phone): the chart a new alert would watch.
- **Errors by field.** A field's `Field` carries `data-field="<key>"` and shows `ctx.errorFor('<key>')` as its error, so a problem the form or the server names by field shows under that field. Every other error and server answer shows in a footer that is drawn only while there is something to say, such as what a new object's button waits for.
- **Unsaved changes ask first.** Closing the sheet, or leaving the page, with unsaved changes asks before it drops them (`guardNavigation` in `web/src/shell/route.ts`). The button that drops them is the dialog's plain filled one: nothing stored is lost. Red is for Delete.
- **While the object is read.** A form that reads its object itself draws `EditorPlace` until it has it: the same sheet and title, "Loading the budget", or the error with Try again.
- **A stored spec the form cannot draw** does not take the page down: that part of the form says so, and Review changes lets the server say what is wrong.

Each kind has its own editor, which any page can open: `OperationEditor`, `PrivacyEditor`, `GroupEditor`, `OverrideEditor`, `ProjectEditor`, `ModelEditor`, `RouteEditorDrawer`, `VendorEditor`, `MappingEditor`, `BudgetEditor`, `AlertEditor`, `SuiteEditor`, `JudgeEditor`, `RubricEditor`, `FamilyEditor` (which only creates: a stored family changes on its own page) and `ExperimentForm` (with `EditExperiment`, which reads a stored experiment by name). Most take `{ object?, name?, onClose, onSaved, onDeleted? }` plus what their kind needs; `RouteEditorDrawer` takes the `model` whose route it edits.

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

A sheet that saves nothing (the quickstart, a step that only closes) draws `Sheet` itself, with its one filled button as `primary` or `done`. On the quickstart that button is filled once the steps before it are done; until then it is an outline, and the filled button is the step still to do. What arrives in such a sheet while it is open comes into view once: the wait for a call (`FirstCall`, on the quickstart and in Connect an agent) scrolls to the call that arrived, and the quickstart takes away its own toast, which would lie over it. The wait's banner is green for a call that went through and red for one that was refused or failed, with the server's reason, and after such a call it goes on asking (`useFirstCall`).

### Starting from a template

A new thing with more than one common shape starts on a choice of templates. `TemplateGrid` (`web/src/ui/TemplateGrid.tsx`) draws them under "Start from a template" (a card each: an icon, a title, one line that says what it sets up), with the empty form as one more card, with the same border, under "Start from scratch"; only the picked card is ringed. A pick fills the form the screen opens next and stays editable; the grid keeps nothing. A template the project cannot use yet is drawn faint and says why in place of its hint. A template that opens another page instead of the form (`leaves`) has the kit's arrow at the end of its title. On a phone, where the grid is one column, the empty form's card comes first.

- New operation, New suite and New budget open `TemplateStart` (`web/src/screens/registry/TemplateStart.tsx`), the grid on a sheet with the form's title, and mount the form on the pick. The step's sheet is the wider one (1040px, as a sheet with a preview), so a row holds two template cards of 320px beside the empty form's card. An editor that passes `icon` gets its icon in a square beside the question.
- New alert and Connect an agent draw the grid on a page of their own, under an address (`#/alerts?new`, `#/agents?connect=`). A pick opens the sheet under the address with its key (`#/alerts?new=<template>`, `#/agents?connect=<client>`): Connect an agent's over the grid, New alert's over the list.
- New vendor opens on the presets the server ships (`web/src/screens/registry/VendorPreset.tsx`).

### The parts

- `web/src/ui/form.tsx`: `Switch`, `Select`, `NumberField`, `TextArea`, `Section`, `ButtonTabs`, `Dialog`, `ConfirmDialog` (with `note`, an optional note field), `KeyValueRows`, `RowList` and `Term`. An option of `Select` may name a `group`: options that follow each other under one name are drawn under it.
  `Section` takes `number` (a step, numbered by the stylesheet), `foldNote` (what a closed fold holds, as a chip after its title) and `problem` (true, or the problem's text: a fold with one opens and stays open while it stands), and a fold opens in a read-only form too. On a sheet a `Section` is two columns: its title and hint at the left, its fields at the right. `NumberField` takes `prefix` ("$") and `readOnly`; an input or a text area with `readOnly` is drawn as a value, on the well.
- `web/src/ui/Combobox.tsx`: `Combobox` and `MultiSelect`, for a long list typed into. The open list draws 50 matches at first and the next 50 each time it is scrolled to its end, so every option can be reached. `web/src/ui/DateField.tsx` and `web/src/ui/DateRange.tsx` for days.
- `web/src/ui/pickers.tsx`: a picker for each thing a form names (a model, a vendor, a group, an operation, a prompt, a tenant, a channel), and `SecretField` for a stored secret.
- `web/src/ui/RadioCards.tsx`: a choice of a few, a card each with a line that says what it means (a key's role, a chart's type).
- `web/src/ui/ThinkingSelect.tsx`: the one way a form picks a thinking level.
- `web/src/ui/CodeField.tsx`: a labelled, checked code field, for the three values that are JSON by nature and nothing else: a mapped vendor's sample request and response, the JSON Schema of a schema check, and a privacy rule's request body. `jsonProblem(text)` says what is wrong with the text.
- `web/src/ui/Snippet.tsx`: code a person copies, with the values the app filled in marked (the server's address, a model, a key shown once).

### The no-JSON rule

- `expectFormFirst(container)` (`web/src/test/formFirst.ts`) fails when a view opens on JSON: a text area or code editor holding a JSON object or array, in the container or in a dialog over it. A `CodeField` is skipped. A form's test calls it on the editor's first view.
- `web/src/test/everyEditor.test.tsx` opens every create and edit path of the app on the demo fixtures and calls `expectFormFirst` on each. A new editor adds its row there.
- `web/src/test/everyEditorCoverage.test.ts` fails when a screen folder draws an `ObjectEditor`, a `Sheet` or a modal `Panel` and no row of that table names it, and when a screen still names a JSON spec editor.
- No JSON for a person on a page that reads a value either: draw it with `ValueRows` (`web/src/ui/ValueRows.tsx`: an object as rows of its keys and values, a list numbered, text as text) or a sentence, and on one line with `valueLine` (`web/src/lib/valueWords.ts`: "input_tokens: 12; cache: (read: 3)"). `web/src/test/noJsonForAPerson.test.ts` refuses pretty-printed JSON, and JSON drawn straight into the page, outside its allow list, which holds only the three code fields, the request and answer of a mapped vendor's test run, Copy as JSON, the JSON side of a message card and setup files for other tools. Text bobr captured as it was sent (a call's or a span's raw request or answer) is the record, and shows as it is.

### A review says what a save will do

`describeChange` (`web/src/lib/describeChange.ts`) says what a change did, in the past tense, for the history. A review, where nothing is saved yet, says the same sentences through `asReview`: "Creates the alert.", "Raises the limit to $20.00 (was $10.00)." The verbs are a table in that file: a sentence with a new one adds it there.

### Empty states and hints name the button

An empty page or a hint says which button in the app does the job ("An admin adds one with New vendor", "press Edit on its Settings card, and turn on Response cache"), and for a role that may not, who may ("A person with the change role adds one with New alert"). Where the app has the button, the empty list offers it: Calls and Traces with nothing in them yet offer "Send a call", which opens the quickstart at `#/quickstart`, with "Read the quickstart" beside it, and a Spend page with no spend yet offers "Send your first call". It prints a CLI command only where the app has no such button: a dataset from a file, a batch job, a tenant's key, scoring a trace, the setup of another tool, or a revert after a delete. Datasets is the one exception: its empty list names `bobr dataset create` beside New dataset.

A list with nothing in it says so with the kit's `EmptyState` (or `ListBody`'s `empty`): an icon, a title, one sentence, and exactly one filled or outline button, with at most one quiet link beside it. No table is left to its own fallback ("No vendors"), and no list to a plain line of text. `web/src/test/everyEmptyList.test.tsx` opens every tab and every part of a tab on the emptied demo (`?fixture=empty`) and fails on a list that says less; a new part of a tab adds its address there. `web/src/test/everyObjectPage.test.tsx` does the same for the pages of one object (a budget, a judge, a run): an empty part of one offers its next step, a button or a quiet link, unless it is a log that only time fills, which the test lists with the reason.

## The fixtures demo

`pnpm demo` (`vite --mode fixtures --strictPort`) runs the whole app in the browser on invented data, with no server: `web/src/fixtures/install.ts` answers every API request from the `fixtures.ts` of each screen folder. The production build leaves all of it out. Tests draw screens on the same fixtures (`renderWithApp` in `web/src/test/render.tsx`), so the demo and the tests agree.

Two switches go in the page's query, before the `#`:

| Switch | What it does |
| -- | -- |
| `?theme=light`, `?theme=dark` | Picks the theme, over the one the browser kept and the device's setting. |
| `?fixture=signed-out` | The sign-in screen, with single sign-on. |
| `?fixture=key` | Sign-in with a key: any key that starts with `bobr_` is accepted. |
| `?fixture=no-me` | Single sign-on, and the server cannot say who is signed in: the sign-in screen shows its message. |
| `?fixture=empty` | Signed in to a project with nothing in it: every list answers no rows, so each screen shows its empty state. What a person creates there shows up. |

The demo answers at `http://localhost:5173/`, and stops when that port is taken. Both can be set at once: `http://localhost:5173/?theme=dark&fixture=empty#/calls`. With no `?fixture=`, the demo is signed in as an admin through single sign-on.

### The kit page

The demo, and only the demo, has a page that shows every shared part in each of its states, for screenshots and review: `#/kit` shows every group and `#/kit/<group>` one (`cards`, `charts`, `controls`, `editor`, `feedback`, `filter`, `menus`, `panels`, `parts`, `rows`, `table`, `toolbar`, `views`). A group is one file `web/src/ui/<group>.kit.tsx` that exports `kit`, a list of `{ title, render }`; a new part adds its states there. A part that opens over the page (a sheet, a menu, the filter panel) opens by itself when the address ends in `?open=<key>`, such as `#/kit/editor?open=editor`, so a screenshot shows it open.

A new page is built from these parts: `PageHeader` or `SectionHeader`, `Toolbar`, `ListBody`, `DataTable`, `Peek`, `Sheet`, `ObjectEditor`, `StatusMark` and `EntityLink`. When a page needs something none of them does, add it to the kit with its states on the kit page, not to the screen.
