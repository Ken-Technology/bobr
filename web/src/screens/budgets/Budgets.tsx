// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The budgets screen: every budget, how far along its window it is, and for an admin the budget form that
// creates one. A row opens the budget's page, as rows do on the other lists; Edit and Delete of one budget are on
// that page. It is built the way a list page is built: the section header with the page's
// one filled button, a Toolbar (the state switch, the search, Add filter, then columns and row height), a
// ListBody for the loading, failed, empty and filtered states and the count, and the shared table with the
// state as a status mark first. The state lives in the address, #/budgets?state=over, and so do the search and
// the filters (useListTools), so a link keeps them. An admin ticks rows to edit, rename or delete them together,
// from the bar docked under the list; a new state or filter starts the selection from nothing.
// Under 1280px the least needed columns are left out by width, as the Vendors list leaves its own out, so the list
// never scrolls sideways: Type first, then Window, then Scope. Under 768px it is the table's phone row.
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
import { Chip } from '../../ui/Chip';
import { useColumns, useDensity } from '../../ui/columns';
import { ColumnsMenu, LayoutMenu } from '../../ui/ColumnsMenu';
import { type Column, DataTable } from '../../ui/DataTable';
import { EntityLink, type EntityKind } from '../../ui/EntityLink';
import { FilterBuilder } from '../../ui/FilterBuilder';
import { Section } from '../../ui/form';
import { Button, Segmented, Status } from '../../ui/kit';
import { Meter as KitMeter } from '../../ui/Meter';
import { ListBody } from '../../ui/ListBody';
import { type ListField, useListTools } from '../../ui/listTools';
import { SearchField } from '../../ui/SearchField';
import { statusOf } from '../../ui/status';
import { StatusMark } from '../../ui/StatusIcon';
import { Toolbar } from '../../ui/Toolbar';
import {
  type Badge, badge, blockedCallers, blocks, type BudgetLevel, type BudgetList, type BudgetScope, type BudgetSpec, type BudgetStatus, fillTone, scopeParts, scopeWords,
  SHOWN, type ShownState, shownState, shownTone, sortBudgets, STATE_LABEL, STATE_SENTENCE, STATE_WORDS, stateFilter, ticks, usedText, windowLine,
} from './budgets';
import { useMedia } from '../registry/useMedia';
import { callerLink } from '../spend/data';
import { BudgetEditor } from './BudgetForm';
import { budgetActions } from './BudgetsBulk';

type Filter = 'all' | ShownState;
const FILTERS: Filter[] = ['all', ...SHOWN];

// TYPE_WORD is what a budget does when spent, as the Type column, its filter and the budget's page write it.
export const TYPE_WORD: Record<Badge, string> = { hard: 'Hard', soft: 'Soft', observe: 'Observe' };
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

// The widths under which the list leaves a column out: Type under 1280px, Window under 1100px and Scope under
// 960px. With all three gone the name, its state and the bar fit a 768px window with the sidebar beside it
// (budgets.css lets the name give way in between).
const NO_TYPE = '(max-width: 1279px)';
const NO_WINDOW = '(max-width: 1099px)';
const NO_SCOPE = '(max-width: 959px)';

// budgetHref is a budget's page, which its row opens.
const budgetHref = (b: BudgetStatus) => href('budget', b.name);

export function Budgets({ query }: { query: URLSearchParams }) {
  const session = useSession();
  const admin = can(session, 'admin');
  const list = useApi<BudgetList>('/admin/v1/budgets');
  const [density, setDensity] = useDensity('budgets');
  // What a window narrower than the whole row leaves out, by width. What a budget is set up with goes first, since
  // its page says it: what it does when spent (the chip after the name already says Blocking or Over), then its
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
    // The name is text: the table makes it the row's link to the budget's page (rowHref), on one line, cut with all
    // of it in its tooltip. It draws the chip after it whole, cuts the name to make room, and names the row's tick
    // box by the name alone.
    { key: 'name', header: 'Name', hideable: false, phone: 'title', cell: (b) => b.name, after: stateChip },
    // On a phone a budget is two lines, as a row of the other lists is: the mark, the name with its state and the
    // type at the end; then the window and the bar with what was spent, each saying what it is without its
    // header. What it counts is on the budget's page there.
    { key: 'scope', header: 'Scope', phone: 'hide', cell: (b) => <Scope spec={b.spec} /> },
    // Wide enough for "Each month" on one line when a full row squeezes the columns. A longer one (a total with its
    // start and time zone) is cut by the table, all of it in its tooltip and on the budget's page, so every row is
    // one height.
    { key: 'window', header: 'Window', width: '120px', cut: true, maxWidth: '110px', phone: 'line', phoneLabel: false, cell: (b) => windowLine(b.spec) },
    { key: 'used', header: 'Used', phone: 'line', phoneLabel: false, cell: (b) => <Used b={b} /> },
    { key: 'type', header: 'Type', phone: 'end', cell: (b) => <Chip size="sm" outline>{TYPE_WORD[badge(b.spec)]}</Chip> },
  ];
  const fits = columns.filter((c) => !(c.key === 'type' && noType) && !(c.key === 'window' && noWindow) && !(c.key === 'scope' && noScope));
  const cols = useColumns('budgets', fits);

  const create = () => navigate(listHref(''));
  return (
    <div className="bud">
      <SectionHeader tab="budgets" counts={{ budgets: list.data ? all.length : undefined }} actions={admin && !none ? <Button variant="primary" icon="plus" onClick={create}>New budget</Button> : undefined} />
      {!none && (
        <Toolbar label="Budgets" end={<><ColumnsMenu {...cols.menu} /><LayoutMenu density={density} onDensity={setDensity} /></>}>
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
          rowHref={budgetHref} {...(admin ? { selected: sel.selected, onSelect: sel.onSelect } : {})} />
        <div className="bud-notes">
          {/* The kit's fold, closed until asked for: one sentence for each state the list shows. */}
          <Section fold defaultOpen={false} className="bud-states" title="What the states mean">
            <ul>
              {SHOWN.filter((s) => shown.some((b) => shownState(b.spec, b.state) === s)).map((s) => <li key={s}>{STATE_SENTENCE[s]}</li>)}
            </ul>
          </Section>
          <p className="bud-foot">A tick on a bar marks where the budget alerts.</p>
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

// BudgetState is the older dot and words, which the Spend overview's "Near a limit" card still draws
// (screens/spend/NearLimit.tsx). The list and the budget's page draw BudgetMark.
export function BudgetState({ spec, state }: { spec: BudgetSpec; state: BudgetLevel }) {
  const s = shownState(spec, state);
  return <Status tone={shownTone(s)} className={s === 'blocking' ? 'bud-block' : undefined}>{STATE_WORDS[s]}</Status>;
}

// stateChip is a budget's state as a small chip after its name, when the budget is not OK, so the row says why its
// mark is not green: the mark's own tone and word, from ui/status.ts. Red when it blocks, amber when it is over or
// past an alert mark, the green of running while bobr catches up, which is no warning. The chip is for the eye
// only: the mark in the first cell already names the state.
function stateChip(b: BudgetStatus) {
  const s = shownState(b.spec, b.state);
  if (s === 'ok') return null;
  const { tone, word } = statusOf(s, { of: 'budget' });
  return <Chip size="sm" tone={tone} aria-hidden="true">{word}</Chip>;
}

// Used is a budget's bar over one line: the amounts. When the budget runs out, if the forecast says it does, and
// whose calls a spent hard budget on callers blocks, are a sentence the column would cut to a stub ("Run…"), so the
// row does not draw it: the line's tooltip says it after the amounts, the chip after the name already says Blocking
// or Over, and the budget's page says the rest. The amounts are cut where the column ends, so every row is one
// height.
function Used({ b }: { b: BudgetStatus }) {
  const who = blockedCallers(b);
  const out = b.forecast?.runs_out_at;
  const more = [out && `Runs out ${dateShort(out)}`, who.length > 0 && `Blocks calls from ${who.join(' and ')}`].filter(Boolean);
  const whole = more.length ? `${[usedText(b), ...more].join('. ')}.` : usedText(b);
  return (
    <span className="bud-used">
      <Meter b={b} />
      <span className="bud-line" title={whole}>
        <span className="bud-amt">{usedText(b)}</span>
      </span>
    </span>
  );
}

// Meter is the used share as a bar, the kit's Meter (ui/Meter.tsx), with a tick at each alert_at, whose title
// says what it is. Its color is the state's, the one the row's mark shows.
export function Meter({ b }: { b: BudgetStatus }) {
  const at = ticks(b.spec);
  return (
    <KitMeter className="bud-bar" value={b.used} label={`${b.name} used`} text={`${percent(b.used)} used`}
      tone={fillTone(b.used, at, blocks(b.spec), b.state) || undefined}
      ticks={at.map((f) => ({ at: f, title: `Alerts at ${percent(f)} of the limit` }))} />
  );
}

// SCOPE_PAGE is the kind of page a scope's names open. A caller has none and opens its calls this month instead; a payer opens nothing.
const SCOPE_PAGE: Partial<Record<keyof BudgetScope, EntityKind>> = { vendor: 'vendor', model: 'model', group: 'group', operation: 'operation', tenant: 'tenant' };

// Scope is what a budget counts, each kind in grey words and each name in the color of the text, a link when it has
// a page. It is one line, cut where the column ends, with all of it in its tooltip and on the budget's page.
function Scope({ spec }: { spec: BudgetSpec }) {
  return (
    <span className="bud-scope">
      <span className="bud-scope-l" title={scopeWords(spec)}>
        {scopeParts(spec).map((p, i) => (
          <Fragment key={i}>
            {i > 0 && ', '}
            <span className="bud-k">{p.kind}</span>
            {p.names.map((n, j) => {
              const kind = p.field && SCOPE_PAGE[p.field];
              return (
                <Fragment key={n}>
                  {j === 0 ? ' ' : ' or '}
                  {kind ? <EntityLink kind={kind} name={n} preview={false} />
                    : p.field === 'caller' ? <a className="ent" href={callerLink(n, new Date())}>{n}</a>
                    : n}
                </Fragment>
              );
            })}
          </Fragment>
        ))}
      </span>
    </span>
  );
}
