// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The budgets screen: every budget, how far along its window it is, and for an admin the budget form that
// creates one. A row opens the budget's page, as rows do on the other lists; Edit and Delete of one budget are on
// that page. It is built the way a list page is built: the section header with the page's
// one filled button, a Toolbar (the state switch, the search, Add filter, then columns and row height), a
// ListBody for the loading, failed, empty and filtered states and the count, and the shared table with the
// state as a status mark first. A row says its state once, with that mark: no chip repeats it after the name, and
// the bar is grey, tinted only past its first alert mark. The state lives in the address, #/budgets?state=over, and
// so do the search and the filters (useListTools), so a link keeps them. An admin ticks rows to edit, rename or
// delete them together, from the bar docked under the list; a new state or filter starts the selection from nothing.
// Under 1280px the least needed columns are left out by width, as the Vendors list leaves its own out, so the list
// never scrolls sideways: Type first, then Window, then Scope. Under 768px it is the table's phone row: the name
// and the type, then what the budget counts, its window and its bar, in that order in every card.
// A new budget's sheet is in the address too, for an admin: ?new is its template step and ?new=<key> the form from
// that template (BudgetForm's EMPTY_START for the empty form), so a reload keeps the sheet and Back closes it.
// Opening it is a step of the history; a pick and a close are none.
import { Fragment, useMemo } from 'react';
import { dateShort, percent } from '../../lib/format';
import { useSelection } from '../../lib/selection';
import { useApi } from '../../lib/useApi';
import { usePhone } from '../../lib/usePhone';
import { closeSheet, href, navigate, parseHash, replaceHash } from '../../shell/route';
import { SectionHeader } from '../../shell/SectionHeader';
import { can, useSession } from '../../session/session';
import { useBulk } from '../../ui/BulkBar';
import { nameBreaks } from '../../ui/ChangeLine';
import { useColumns, useDensity } from '../../ui/columns';
import { ColumnsMenu, LayoutMenu } from '../../ui/ColumnsMenu';
import { type Column, DataTable } from '../../ui/DataTable';
import { EntityLink, type EntityKind } from '../../ui/EntityLink';
import { FilterBuilder } from '../../ui/FilterBuilder';
import { Section } from '../../ui/form';
import { Button, Segmented, Status } from '../../ui/kit';
import { Meter as KitMeter, MeterKey } from '../../ui/Meter';
import { ListBody } from '../../ui/ListBody';
import { type ListField, useListTools } from '../../ui/listTools';
import { SearchField } from '../../ui/SearchField';
import { StatusMark } from '../../ui/StatusIcon';
import { Toolbar } from '../../ui/Toolbar';
import {
  amount, type Badge, badge, barTone, blockedCallers, type BudgetLevel, type BudgetList, type BudgetScope, type BudgetSpec, type BudgetStatus, scopeParts,
  scopeWords, SHOWN, type ShownState, shownState, shownTone, sortBudgets, STATE_LABEL, STATE_SENTENCE, STATE_WORDS, stateFilter, ticks, unit, usedText, windowLines,
} from './budgets';
import { useMedia } from '../registry/useMedia';
import { callerLink } from '../spend/data';
import { BudgetEditor } from './BudgetForm';
import { budgetActions } from './BudgetsBulk';

type Filter = 'all' | ShownState;
const FILTERS: Filter[] = ['all', ...SHOWN];

// TYPE_WORD is what a budget does when spent, as the Type column, its filter and the budget's page write it.
export const TYPE_WORD: Record<Badge, string> = { hard: 'Hard', soft: 'Soft', observe: 'Observe' };
// TYPE_HELP is the Type header's help: a sentence for each kind.
export const TYPE_HELP = 'Hard refuses calls until the window starts over, or runs them on a cheaper model when it names one. '
  + 'Soft moves calls to the next vendor of their route and, with none left, lets them through and alerts. Observe counts and alerts, and never changes a call.';
const WINDOW_WORD: Record<string, string> = { day: 'Day', week: 'Week', month: 'Month', total: 'Total' };
const METRIC_WORD: Record<string, string> = { usd: 'Dollars', tokens: 'Tokens', calls: 'Calls' };

// counted reads the names a budget counts for one kind of thing: its match list.
const counted = (f: keyof BudgetScope) => (b: BudgetStatus) => b.spec.match?.[f];

// FIELDS are what Add filter offers. A key is also the field's parameter in the address (#/budgets?type=hard),
// so none is "q" or "state". The state is the toolbar's switch, not a field.
const FIELDS: ListField<BudgetStatus>[] = [
  { key: 'type', label: 'Type', values: ['hard', 'soft', 'observe'], words: TYPE_WORD, negatable: true, many: true, get: (b) => badge(b.spec) },
  { key: 'window', label: 'Window', values: ['day', 'week', 'month', 'total'], words: WINDOW_WORD, many: true, get: (b) => b.spec.window || 'month' },
  { key: 'metric', label: 'Counts in', values: ['usd', 'tokens', 'calls'], words: METRIC_WORD, get: (b) => b.spec.metric ?? 'usd' },
  { key: 'vendor', label: 'Vendor', ops: ['eq', 'prefix'], negatable: true, get: counted('vendor') },
  { key: 'model', label: 'Model', ops: ['eq', 'prefix'], negatable: true, get: counted('model') },
  { key: 'operation', label: 'Operation', ops: ['eq', 'prefix'], negatable: true, get: counted('operation') },
  { key: 'group', label: 'Group', ops: ['eq', 'prefix'], negatable: true, get: counted('group') },
  { key: 'tenant', label: 'Tenant', ops: ['eq', 'prefix'], negatable: true, get: counted('tenant') },
  { key: 'caller', label: 'Caller', ops: ['eq', 'prefix'], negatable: true, get: counted('caller') },
];

// budgetText is what the plain words of the search look in: the name, and what the budget counts in words.
const budgetText = (b: BudgetStatus) => [b.name, scopeWords(b.spec)];
const NOUN = ['budget', 'budgets'] as const;
const KEEP = ['state'];

// The widths under which the list leaves a column out: Type under 1280px, Window under 1160px and Scope under
// 1020px, so what the columns that stay hold has the room to be read whole. With all three gone the name, its state
// and the bar fit a 768px window with the sidebar beside it (budgets.css lets the name give way in between).
const NO_TYPE = '(max-width: 1279px)';
const NO_WINDOW = '(max-width: 1159px)';
const NO_SCOPE = '(max-width: 1019px)';

// budgetHref is a budget's page, which its row opens.
const budgetHref = (b: BudgetStatus) => href('budget', b.name);

export function Budgets({ query }: { query: URLSearchParams }) {
  const session = useSession();
  const admin = can(session, 'admin');
  const list = useApi<BudgetList>('/admin/v1/budgets');
  const [density, setDensity] = useDensity('budgets');
  // What a window narrower than the whole row leaves out, by width. What a budget is set up with goes first, since
  // its page says it: what it does when spent (the mark already says whether it blocks), then its
  // window, then what it counts, which a phone row leaves to the page too. The state, the name and the bar stay
  // at every width. A phone draws its own row from every column, so nothing is left out for it here.
  const phone = usePhone();
  const noType = useMedia(NO_TYPE) && !phone;
  const noWindow = useMedia(NO_WINDOW) && !phone;
  const noScope = useMedia(NO_SCOPE) && !phone;

  const all = useMemo(() => sortBudgets(list.data?.budgets ?? []), [list.data]);
  // The search and the filters, in the address; the state stays through a change of them.
  const tools = useListTools({ path: 'budgets', rows: list.data ? all : undefined, fields: FIELDS, text: budgetText, noun: NOUN, keep: KEEP });
  const filter: Filter = stateFilter(query.get('state'), all);
  const setFilter = (f: Filter) => {
    const q = new URLSearchParams(query);
    if (f === 'all') q.delete('state');
    else q.set('state', f);
    const s = q.toString();
    navigate('#/budgets' + (s ? `?${s}` : ''));
  };
  // The rows of a state, among the ones the search and the filters leave: the list, and each count of the switch.
  const inState = (f: Filter) => (f === 'all' ? tools.rows : tools.rows.filter((b) => shownState(b.spec, b.state) === f));
  const shown = inState(filter);
  // none: the answer came and holds no budget. The empty state then has the page's one filled button.
  const none = !!list.data && all.length === 0;
  // fresh is the new budget the address asks for, for an admin: '' is its template step, a key its form.
  const fresh = admin ? query.get('new') : null;
  // listHref is this list as its state, search and filters have it, without a new budget or at one's step.
  const listHref = (step?: string) => {
    const q = new URLSearchParams(query);
    q.delete('new');
    const parts = [q.toString(), step === undefined ? '' : step === '' ? 'new' : `new=${encodeURIComponent(step)}`].filter(Boolean);
    return '#/budgets' + (parts.length ? `?${parts.join('&')}` : '');
  };

  // The state, the search and the filters are the selection's scope: a change of one starts from nothing.
  const sel = useSelection(`${filter} ${tools.scope}`, shown.map((b) => b.name));
  const picked = shown.filter((b) => sel.selected.has(b.name));
  const bulk = useBulk({ noun: 'budgets', actions: budgetActions(), picked, onClear: sel.clear, reload: list.reload, dock: 'foot' });
  const columns: Column<BudgetStatus>[] = [
    // The icon column is as narrow as its icon, so its header is for a screen reader and the columns menu.
    { key: 'state', header: <span className="sr">State</span>, label: 'State', icon: true, hideable: false,
      cell: (b) => <BudgetMark spec={b.spec} state={b.state} /> },
    // The table makes the name the row's link to the budget's page (rowHref), with all of it in the link's tooltip
    // (rowTitle). One too long for its line goes on to a second, only after a dot or a hyphen; a phone cuts it.
    { key: 'name', header: 'Name', hideable: false, phone: 'title', cell: (b) => (phone ? b.name : nameBreaks(b.name)) },
    // On a phone a budget reads as a row of the other lists does: the mark, the name and the type at the end;
    // then what it counts (a name like metered-op does not say what it limits), the window, and the bar with what
    // was spent under it on a line of its own, each saying what it is without its header.
    { key: 'scope', header: 'Scope', phone: 'line', phoneLabel: false, cell: (b) => <Scope spec={b.spec} /> },
    { key: 'window', header: 'Window', phone: 'line', phoneLabel: false, cell: (b) => <Window b={b} /> },
    { key: 'used', header: <>Used<MeterKey /></>, label: 'Used', phone: 'line', phoneLabel: false, cell: (b) => <Used b={b} /> },
    // What it does when spent is a kind of budget: plain words in the secondary tone, as a type column is. The
    // header's help mark says what each kind does.
    { key: 'type', header: 'Type', help: TYPE_HELP, phone: 'end', cell: (b) => <span className="bud-type">{TYPE_WORD[badge(b.spec)]}</span> },
  ];
  const fits = columns.filter((c) => !(c.key === 'type' && noType) && !(c.key === 'window' && noWindow) && !(c.key === 'scope' && noScope));
  const cols = useColumns('budgets', fits);

  const create = () => navigate(listHref(''));
  return (
    <div className="bud">
      <SectionHeader tab="budgets" counts={{ budgets: list.data ? all.length : undefined }} actions={admin && !none ? <Button variant="primary" icon="plus" onClick={create}>New budget</Button> : undefined} />
      {!none && (
        <Toolbar label="Budgets" filters={filter === 'all' ? 0 : 1} onClear={() => navigate('#/budgets')} end={<><ColumnsMenu {...cols.menu} /><LayoutMenu density={density} onDensity={setDensity} /></>}>
          <Segmented<Filter>
            className="bud-filter"
            label="Filter by state"
            value={filter}
            onChange={setFilter}
            options={FILTERS.map((f) => ({
              value: f,
              title: f === 'all' ? undefined : STATE_SENTENCE[f],
              label: f === 'all' ? 'All' : STATE_LABEL[f],
              count: inState(f).length,
            }))}
          />
          <SearchField {...tools.search} placeholder="Search budgets" help />
          <FilterBuilder {...tools.builder} />
        </Toolbar>
      )}
      <ListBody label="Budgets" density={density} loading={!list.data && !list.error} error={list.error} onRetry={list.reload}
        {...tools.body} count={shown.length} filtered={!none && (tools.filtered || filter !== 'all')} onClear={() => navigate('#/budgets')}
        empty={{
          icon: 'budget', title: 'No budgets yet',
          body: `A budget caps spend on a vendor, model, group, operation or tenant.${admin ? '' : ' An admin can create one.'}`,
          action: admin
            ? <Button variant="primary" icon="plus" onClick={create}>New budget</Button>
            : <Button variant="outline" href={href('spend')}>Open Spend</Button>,
        }}>
        <DataTable rows={shown} columns={cols.columns} rowKey={(b) => b.name} label="Budgets" stickyHeader density={density}
          rowHref={budgetHref} rowTitle={(b) => b.name} {...(admin ? { selected: sel.selected, onSelect: sel.onSelect } : {})} />
        <div className="bud-notes">
          {/* The kit's fold, closed until asked for: one sentence for each state the list shows, then what the bar
              draws. It is the one line under the table, so nothing shows half cut above the list's footer. */}
          <Section fold defaultOpen={false} className="bud-states" title="What the marks and the bars mean">
            <ul>
              {SHOWN.filter((s) => shown.some((b) => shownState(b.spec, b.state) === s)).map((s) => <li key={s}>{STATE_SENTENCE[s]}</li>)}
              <li className="bud-foot">A tick on a bar marks where the budget alerts. The bar is amber past the first one, and red once the budget is over its limit.</li>
              {shown.some((b) => b.used > 1) && <li>A bar past its limit stands for all that was used, and a darker mark shows where the limit was passed.</li>}
            </ul>
          </Section>
        </div>
      </ListBody>
      {/* The bar of the ticked rows is docked under the list (the kit's dock "foot"). */}
      {admin && bulk.bar}
      {/* A new budget, from the address. The template step and the form are one sheet at two addresses and one
          entry of the history: a pick puts the form's address in the place of the template step's. Cancel, Close and
          Escape leave ?new, back to the list as its filter has it; so does a save, after the list is read again.
          Leaving is the router's closeSheet: back to the list when New budget opened the sheet from it, so one Back
          then leaves the list, and in place of the sheet's entry when the address alone opened it. */}
      {fresh !== null && (
        <BudgetEditor
          key={`new ${fresh}`}
          start={fresh}
          onStart={(key) => replaceHash(listHref(key))}
          onClose={() => {
            if (parseHash(window.location.hash).query.has('new')) closeSheet(listHref());
          }}
          onSaved={() => list.reload()}
        />
      )}
      {bulk.drawer}
      {bulk.banner}
    </div>
  );
}

// BudgetMark is a budget's or a bucket's state as the app's one status mark, the kit's StatusMark: ui/status.ts
// reads the state as a budget's (of "budget") and gives the tone, red only when it blocks, amber when it is over or
// past an alert mark, the running ring while bobr catches up, green under its first alert mark. Its name is the
// kit's word for a budget's state ("Over, not blocking") and its tooltip the state's sentence.
// With word, the state is written beside the mark (a page header, a bucket's row), in span.bud-st, and the mark is
// decoration.
export function BudgetMark({ spec, state, word }: { spec: BudgetSpec; state: BudgetLevel; word?: boolean }) {
  const s = shownState(spec, state);
  return <StatusMark value={s} of="budget" word={word} title={STATE_SENTENCE[s]} className={word ? 'bud-st' : undefined} />;
}

// BudgetState is the older dot and words. No screen draws it: the list, the budget's page and the Spend overview's
// "Near a limit" card draw BudgetMark.
export function BudgetState({ spec, state }: { spec: BudgetSpec; state: BudgetLevel }) {
  const s = shownState(spec, state);
  return <Status tone={shownTone(s)} className={s === 'blocking' ? 'bud-block' : undefined}>{STATE_WORDS[s]}</Status>;
}

// Window is how often a budget starts again and, on a small line under it, when it does next ("Each month" over
// "Resets Jan 1"), as the amounts sit under a bar: the two lines are as tall as that, so the row is no taller. A
// total says since when it counts. On a phone both are one line. A time zone that is not UTC is in the tooltip,
// which says all of it, and written on a phone, which has none. The Spend overview's Near a limit card draws the
// same cell.
export function Window({ b }: { b: Pick<BudgetStatus, 'spec' | 'resets_at'> }) {
  const w = windowLines(b);
  return (
    <span className="bud-win" title={w.title}>
      <span className="bud-win-w">{w.words}{w.zone && <span className="bud-zone">, {w.zone}</span>}</span>
      {w.when && <span className="bud-when">{w.when}</span>}
    </span>
  );
}

// Used is a budget's bar over one line: the amounts, then why the row matters now, when it does: when the budget
// runs out, if the forecast says it does, and whose calls a spent hard budget on callers blocks. The line is as
// wide as the cell, which from 1280px up holds the longest line a row writes (budgets.css): the reason gives way first
// and ends in an ellipsis only when the row is out of width, the amounts after it, and the line's tooltip says all
// of it. The Spend overview's Near a limit card draws the same cell.
export function Used({ b }: { b: BudgetStatus }) {
  const who = blockedCallers(b);
  const out = b.forecast?.runs_out_at;
  const why = [out && `Runs out ${dateShort(out)}`, who.length > 0 && `Blocks ${who.join(' and ')}`].filter(Boolean).join('. ');
  return (
    <span className="bud-used">
      <Meter b={b} />
      <span className="bud-line" title={why ? `${usedText(b)}. ${why}.` : usedText(b)}>
        <span className="bud-amt">{usedText(b)}</span>
        {why && <span className="bud-why">{why}</span>}
      </span>
    </span>
  );
}

// BudgetBar is a used share as the kit's Meter, with a tick at each alert mark. The row's mark says the state, so
// the bar says it only where it happens: past the first alert mark, amber, and red once the budget is over its
// limit (tone, from barTone). The kit's meter tints only the part past the mark (markTone).
// A bar past its limit shows it, which is the kit's too (Meter's limit): the bar then stands for all that was
// used, the limit is a mark of its own as far in from the end as the budget is over, and the alert marks move in
// with it. limit is the limit in words ("$5.00"), for that mark's tooltip. With pct the percent is written beside
// the bar, so 103% and 130% never read alike. With titled each tick says what it marks.
export function BudgetBar({ used, at, label, tone, titled, pct, limit }: {
  used: number; at: number[]; label: string; tone: '' | 'warn' | 'fail'; titled?: boolean; pct?: boolean; limit?: string;
}) {
  const marks = at.map((f) => ({ at: f, title: titled ? `Alerts at ${percent(f)} of the limit` : undefined }));
  const words = `${percent(used)} used`;
  // A row the server calls alert a hair under its mark (2.4 of 3 in floating point) still shows a tinted end.
  const plain = Math.min(Math.min(...at), 0.96 * Math.min(1, used));
  return (
    <span className="bud-meter">
      <span className="bud-bar">
        <KitMeter value={used} label={label} text={words} ticks={marks} mark={tone ? plain : undefined} markTone={tone || undefined} limit={limit ?? true} />
      </span>
      {pct && <span className="bud-pct">{percent(used)}</span>}
    </span>
  );
}

// Meter is a budget's used share as that bar, each tick with what it marks as its tooltip and the percent beside it.
export function Meter({ b }: { b: BudgetStatus }) {
  const at = ticks(b.spec);
  const m = b.spec.metric;
  return <BudgetBar used={b.used} at={at} label={`${b.name} used`} tone={barTone(b.used, at, b.state)} titled pct limit={`${amount(m, b.limit)}${unit(m)}`} />;
}

// SCOPE_PAGE is the kind of page a scope's names open. A caller has none and opens its calls this month instead; a payer opens nothing.
const SCOPE_PAGE: Partial<Record<keyof BudgetScope, EntityKind>> = { vendor: 'vendor', model: 'model', group: 'group', operation: 'operation', tenant: 'tenant' };

// ScopeName is one name a budget counts or splits by, as the link to it: its record's page, with the record's card on
// hover as on every list, or a caller's calls this month. A name with neither (a payer, a dimension with no page) is plain text. named says whether it is a link.
export const named = (field: string | undefined): boolean => field === 'caller' || (!!field && field in SCOPE_PAGE);
export function ScopeName({ field, name }: { field?: string; name: string }) {
  const kind = field ? SCOPE_PAGE[field as keyof BudgetScope] : undefined;
  if (kind) return <EntityLink kind={kind} name={name} />;
  if (field === 'caller') return <a className="ent" href={callerLink(name, new Date())}>{name}</a>;
  return <>{name}</>;
}

// Scope is what a budget counts, each kind in grey words and each name in the color of the text, a link when it has
// a page. One too long for its column goes on to a second line, which the row's height has room for beside the bar
// and its amounts; it is cut only after that, with all of it in its tooltip and on the budget's page.
export function Scope({ spec }: { spec: BudgetSpec }) {
  return (
    <span className="bud-scope">
      <span className="bud-scope-l" title={scopeWords(spec)}>
        {scopeParts(spec).map((p, i) => (
          <Fragment key={i}>
            {i > 0 && ', '}
            <span className="bud-k">{p.kind}</span>
            {p.names.map((n, j) => {
              return (
                <Fragment key={n}>
                  {j === 0 ? ' ' : ' or '}
                  <span className="bud-n"><ScopeName field={p.field} name={n} /></span>
                </Fragment>
              );
            })}
          </Fragment>
        ))}
      </span>
    </span>
  );
}
