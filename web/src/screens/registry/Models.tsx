// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The models: a list, and one model's page: its price, thinking levels, route, capabilities, the catalog's
// facts, the operations that run it, its week of use and its history.
import { type ReactNode, useEffect, useMemo, useState } from 'react';
import type { ApiObject, ModelSpec } from '../../api/types';
import { can, useSession } from '../../session/session';
import { href, navigate, replaceHash } from '../../shell/route';
import { SectionHeader } from '../../shell/SectionHeader';
import { ago, count, dateYear, money, NONE } from '../../lib/format';
import { useSelection } from '../../lib/selection';
import { useModelThinking } from '../../lib/thinking';
import { useBulk } from '../../ui/BulkBar';
import { useColumns, useDensity } from '../../ui/columns';
import { ColumnsMenu, LayoutMenu } from '../../ui/ColumnsMenu';
import { Chip } from '../../ui/Chip';
import { type Column, DataTable, type Sort } from '../../ui/DataTable';
import { EntityLink } from '../../ui/EntityLink';
import { type Filter, filterHref, parseTerm, splitTerms, termOf } from '../../ui/filter';
import { FilterBuilder } from '../../ui/FilterBuilder';
import { NOT_SET } from '../../ui/form';
import { Button, Card, CardHeader, EmptyState, ErrorState, PageHeader, Pill, Segmented } from '../../ui/kit';
import { ListBody } from '../../ui/ListBody';
import { type ListField, useListTools } from '../../ui/listTools';
import { MoreChip } from '../../ui/MoreChip';
import { MoreMenu } from '../../ui/MoreMenu';
import { RenameDrawer } from '../../ui/RenameDrawer';
import { RouteLanes, RouteTags } from '../../ui/RouteView';
import { SearchField } from '../../ui/SearchField';
import { Toolbar } from '../../ui/Toolbar';
import { type BulkResult, howMany } from '../../lib/changeSets';
import {
  aloneRename, FORMER_TITLE, formerOwner, formerWords, leaveNotice, NO_RESULT, renamedBack, renamedBackSaid, renamedSaid, usePageNotice,
} from '../../lib/renames';
import { SetApplied } from '../../ui/SetApplied';
import { OTHER, useQuery } from '../analytics/analytics';
import { localNoon } from '../catalog/catalog';
import { orderHref, orderOf, sortOf } from '../catalog/listOrder';
import { ReplaceButton } from '../replace/links';
import { replaceHref } from '../replace/replace';
import { Changes } from './Changes';
import { DeleteObjectDialog } from './DeleteObject';
import { DuplicateModelDialog } from './DuplicateModel';
import { RouteLoad } from './Load';
import { CatalogFactsCard, ModelUsedBy, ThinkingCard, useCatalogIdentity } from './ModelCards';
import { KEEPING_WORDS, modelActions, priceKeeping, UNCONFIRMED_TEXT } from './ModelsBulk';
import { ModelEditor } from './ModelForm';
import { modelDaySpec } from './ModelPreview';
import { namesOf, RANGE, rowsAsOne, useDayUse } from './opsUse';
import { billsTokens, included, listPrices, type Price, priceSource, priceText, rateSpan, sourceText, span, unitRates } from './price';
import { byName, editRole, modelsRun, opView, priceUsd, type Registry, specOf } from './registry';
import { RenameSaid } from './RenameSaid';
import { RouteEditorDrawer } from './RouteEditor';
import { UpstreamHeader, UpstreamNotice, UpstreamState, UpstreamStatus, useUpstreamStates } from './upstream';
import { useMedia } from './useMedia';
import './models-bulk.css';

const byText = (a: string, b: string) => (a < b ? -1 : a > b ? 1 : 0);
const typesOf = (m: ModelSpec): string[] => m.types ?? [];
const typeWord = (t: string) => t.charAt(0).toUpperCase() + t.slice(1);
// sentence starts a note with a capital, as a line of a tooltip: "set by hand" is "Set by hand".
const sentence = typeWord;

// vendorsOf is every vendor a model's route names, in route order, once.
const vendorsOf = (m: ModelSpec) => [...new Set((m.route ?? []).flatMap((t) => (t.vendors ?? []).map((v) => v.vendor)))];

// modelText is what the search field's plain words look in: a model's name, its catalog id and its aliases.
const modelText = (o: ApiObject) => {
  const m = specOf<ModelSpec>(o);
  return [o.name, m.catalog, ...(m.aliases ?? [])];
};

// isType is the one term the Types switch shows: "type is chat". Another term of the type (a typed -type:embedding)
// is a chip, as every term the switch cannot show is, and so is a type no model has.
const isType = (f: Filter) => f.key === 'type' && f.op === 'eq' && !f.negate && f.values.length === 1;

const IN = (p: Price) => [p.input];
const OUT = (p: Price) => [p.output];
// rated are the prices the list shows that bill a rate (listPrices), the included ones left out.
const rated = (m: ModelSpec) => listPrices(m).prices.filter((p) => !included(p));

// phoneRates is a phone row's one price sentence: priceText without "per 1M tokens", its input and output rounded
// to the cent as the wide list's In and Out columns round them ("$0.11 to $0.20 in, $0.45 to $0.80 out"), so a
// model reads the same price at both widths. A price that bills neither stays as priceText words it.
function phoneRates(prices: Price[]): string {
  const billed = prices.filter((p) => !included(p));
  const both = (one: typeof span) => [[one(billed, IN), 'in'], [one(billed, OUT), 'out']].filter(([v]) => v).map((p) => p.join(' ')).join(', ');
  const exact = both(span);
  const text = priceText(prices, false);
  return exact ? text.replace(exact, both(rateSpan)) : text;
}

// PriceCell is the In column: the input price per 1M tokens rounded to the cent, or the price in words when it bills
// neither input nor output tokens ("Included", "$0.006 per second", "No price"). It is one line, so In and Out share
// a baseline and every row is one line high: what was a small line under the price is in the cell's tooltip, and in
// the cell for a screen reader. The tooltip has the exact prices when the cents hide digits or the columns leave a
// unit price out, the note when the prices are not the model's own, "Included at some vendors", and how the price is
// kept ("Set by hand"). A price not confirmed is a warning, so it is a pill after the model's name (COLUMNS), not
// here. A phone has no Out column: there the cell is both prices in one sentence ("$3.00 in, $15.00 out"), rounded
// as the columns are (phoneRates).
function PriceCell({ m }: { m: ModelSpec }) {
  const { prices, note } = listPrices(m);
  const keep = priceKeeping(m);
  const billed = prices.filter((p) => !included(p));
  const input = rateSpan(billed, IN);
  const output = rateSpan(billed, OUT);
  const hidden = input !== span(billed, IN) || output !== span(billed, OUT) || (!!(input || output) && !!span(billed, unitRates));
  const notes = [
    billed.length > 0 && billed.length < prices.length && 'Included at some vendors',
    keep !== 'none' && keep !== 'unconfirmed' && KEEPING_WORDS[keep],
  ].filter((n): n is string => !!n);
  const title = [hidden ? priceText(prices) : '', note ?? '', ...notes.map(sentence)].filter(Boolean).join('. ');
  return (
    <>
      <span className="mb-price hide-phone" title={title || undefined}>
        <span className="mb-rate">{input ?? (output ? NONE : priceText(prices))}</span>
        {notes.map((n) => <small key={n} className="sr">{n}</small>)}
      </span>
      <span className="mb-phone only-phone">{phoneRates(prices)}</span>
    </>
  );
}

// lowest is the least rate a model bills for input or output tokens, which the price columns sort by. A model
// that bills none (included, priced by the unit, no price) sorts as 0: its tokens cost nothing.
const lowest = (o: ApiObject, rate: (p: Price) => (number | undefined)[]) =>
  Math.min(...rated(specOf<ModelSpec>(o)).flatMap(rate).filter((v): v is number => (v ?? 0) > 0), Infinity);
const byRate = (rate: (p: Price) => (number | undefined)[]) => (a: ApiObject, b: ApiObject) => {
  const [x, y] = [lowest(a, rate), lowest(b, rate)].map((v) => (v === Infinity ? 0 : v));
  return x - y || byText(a.name, b.name);
};

// The columns between the status mark and the upstream state. phone says where a cell goes in a phone row, which is
// two lines: the upstream state ends the first, and the types and the price (both rates in one sentence) make the
// second. The Out column and the route's tags would take a third line, so a phone leaves them to the model's page.
// A price copied from another model and not confirmed is a warning: an amber pill after the name, on its line.
// The types and the two prices ask for the width of their longest line and no more, so a 1280px window has the room
// for the upstream state on one line beside who uses the model and its numbers.
const COLUMNS: Column<ApiObject>[] = [
  {
    key: 'name', header: 'Model', hideable: false, cell: (o) => o.name, sort: (a, b) => byText(a.name, b.name),
    after: (o) => priceKeeping(specOf<ModelSpec>(o)) === 'unconfirmed' && <Pill tone="amber" title={UNCONFIRMED_TEXT}>Price not confirmed</Pill>,
  },
  {
    key: 'types', header: 'Types', width: '124px', phone: 'line', phoneLabel: false,
    cell: (o) => <span className="muted rg-types">{typesOf(specOf<ModelSpec>(o)).map(typeWord).join(', ')}</span>,
  },
  {
    key: 'in', header: 'In, per 1M', width: '120px', align: 'right', phone: 'line', phoneLabel: false, sort: byRate(IN),
    cell: (o) => <PriceCell m={specOf<ModelSpec>(o)} />,
  },
  {
    key: 'out', header: 'Out, per 1M', width: '120px', align: 'right', phone: 'hide', sort: byRate(OUT),
    cell: (o) => {
      const out = rateSpan(rated(specOf<ModelSpec>(o)), OUT);
      return out ? <span className="mb-out">{out}</span> : undefined;
    },
  },
  { key: 'route', header: 'Route', nowrap: true, phone: 'hide', cell: (o) => <RouteTags tiers={specOf<ModelSpec>(o).route} /> },
];

// The list's sort is in the address, written by the helper the Vendors and the Catalog lists use
// (../catalog/listOrder.ts): ?order=in, and ?order=-in for highest first. By name, A to Z, is the list as it opens
// and takes no parameter.
const SORTS = ['name', 'in', 'out', 'calls', 'cost'];
// The words a count of the operations a row does not name says, and where they are all listed.
const OPERATIONS = ['operation', 'operations'] as const;

// DayUse is a model's calls of the last 24 hours and what they cost; neither is known while the answer is on its
// way, when it failed, and for a model the answer folded away (past the 50 with the most calls).
interface DayUse { calls?: number; cost?: number }
const NO_USE: DayUse = {};
// KEEP is what the address holds beside the filter: it stays through a change of the filter and through its clear.
const KEEP = ['order'];
const BY_NAME: Sort = { key: 'name', dir: 'asc' };
// The window under which the list has no room for the route beside its other columns (they need 1250px, and the
// app's sidebar stands beside them).
const NO_ROUTE = '(max-width: 1499px)';

// ModelList is every model, built as every list of the app is: the section header with the page's one filled button,
// the toolbar (the types as the scope switch, the search field, Add filter, then the columns and the row height), the
// list body with its states and its count, and the table edge to edge. The filter and the sort are kept in the
// address: useListTools reads and writes the filter and keeps order through a change of it. Someone who may write
// models ticks rows, and the bar docked under the list (the kit's dock "foot") acts on them; a new filter starts
// from nothing ticked.
export function ModelList({ r, query }: { r: Registry; query: URLSearchParams }) {
  const session = useSession();
  const canEdit = can(session, editRole('model'));
  const states = useUpstreamStates();
  // Who uses each model: the operations that run it, in their own setting, their group's or the project's, or in an
  // A/B variant, by name. From the registry the list already holds, as the Operations list's Model filter reads it
  // (modelsRun), so the count's link opens the same operations.
  const usedBy = useMemo(() => {
    const by = new Map<string, string[]>();
    for (const o of r.operations) for (const m of modelsRun(opView(r, o))) by.set(m, [...(by.get(m) ?? []), o.name]);
    for (const ops of by.values()) ops.sort(byText);
    return by;
    // opView reads the operations, the groups and the project's settings of r.
  }, [r.operations, r.groups, r.settings]);
  // The last 24 hours of every model, in one question for the whole list: the one a model's card asks
  // (ModelPreview.tsx), so a card over the list sends nothing more. A model's calls are those under its name and the
  // names it had.
  const day = useQuery(modelDaySpec()).data;
  const dayOf = useMemo(() => {
    const known = new Map<string, DayUse>();
    return (o: ApiObject): DayUse => {
      if (!day) return NO_USE;
      const was = known.get(o.name);
      if (was) return was;
      const names = namesOf(o.name, o.former_names);
      const mine = day.rows.filter((x) => names.includes(x.keys[0]));
      const [calls, , cost] = rowsAsOne(mine, { p95: 1 });
      // No row is no call, unless the answer folded the rest into one row: then the numbers are not known.
      const use = !mine.length && day.rows.some((x) => x.keys[0] === OTHER) ? NO_USE : { calls: calls ?? 0, cost: cost ?? 0 };
      known.set(o.name, use);
      return use;
    };
  }, [day]);
  const columns = useMemo<Column<ApiObject>[]>(() => [
    // The row's status is its upstream state. While the states load, and when their read failed, the cell is empty.
    // The icon column is as narrow as its icon, so its header is for a screen reader and the columns menu.
    {
      key: 'state', header: <span className="sr">Status</span>, label: 'Status', icon: true, hideable: false,
      cell: (o) => (states ? <UpstreamStatus s={states.get(o.name)} /> : null),
    },
    ...COLUMNS,
    // The operations that run the model: the first as its tag, then the kit's count of the rest, a link to the
    // Operations list filtered to the model, which lists them all. One line, as the Prompts list's Used by.
    {
      key: 'used', header: 'Used by', nowrap: true, phone: 'hide',
      cell: (o) => {
        const ops = usedBy.get(o.name) ?? [];
        if (!ops.length) return undefined;
        return (
          <span className="mb-used">
            <EntityLink kind="operation" name={ops[0]} variant="tag" />
            <MoreChip hidden={ops.slice(1)} noun={OPERATIONS} href={filterHref('operations', { model: o.name })} opens="the operations" />
          </span>
        );
      },
    },
    // The model's calls of the last 24 hours and what they cost: plain numbers at the right, as the Operations list
    // writes its own, the highest first on the first press. A number that is not known leaves its cell empty and
    // sorts last.
    {
      key: 'calls', header: <span>Calls, {RANGE}</span>, label: `Calls, ${RANGE}`, align: 'right', nowrap: true, phone: 'hide', sortFirst: 'desc',
      sort: (a, b) => (dayOf(a).calls ?? -1) - (dayOf(b).calls ?? -1) || byText(a.name, b.name),
      cell: (o) => {
        const n = dayOf(o).calls;
        return n === undefined ? null : <span className="mb-n">{count(n)}</span>;
      },
    },
    {
      key: 'cost', header: <span>Cost, {RANGE}</span>, label: `Cost, ${RANGE}`, align: 'right', nowrap: true, phone: 'hide', sortFirst: 'desc',
      sort: (a, b) => (dayOf(a).cost ?? -1) - (dayOf(b).cost ?? -1) || byText(a.name, b.name),
      cell: (o) => {
        const usd = dayOf(o).cost;
        return usd === undefined ? null : <span className="mb-n">{money(usd)}</span>;
      },
    },
    // The state in words, which ends a phone row's first line. A model with no state, and a read that failed, leave
    // the cell empty.
    {
      key: 'upstream', header: 'Upstream', width: '140px', phone: 'end',
      cell: (o) => {
        const s = states?.get(o.name);
        return s ? <UpstreamState s={s} /> : undefined;
      },
    },
  ], [states, usedBy, dayOf]);
  // A window narrower than the columns leaves the route's tags out, as a phone row does and as the Vendors list
  // leaves out what a vendor's page says: the model's page draws the route. Who uses the model, its calls, their
  // cost and what waits upstream are what the list is read for, so they stay at every width.
  const noRoute = useMedia(NO_ROUTE);
  const fits = useMemo(() => (noRoute ? columns.filter((c) => c.key !== 'route') : columns), [columns, noRoute]);
  const cols = useColumns('models', fits);
  const [density, setDensity] = useDensity('models');
  const types = useMemo(() => [...new Set(r.models.flatMap((o) => typesOf(specOf<ModelSpec>(o))))].sort(byText), [r.models]);
  const vendors = useMemo(
    () => [...new Set([...r.vendors.map((v) => v.name), ...r.models.flatMap((o) => vendorsOf(specOf<ModelSpec>(o)))])].sort(byText),
    [r.models, r.vendors],
  );
  // What a person can filter by. The Types switch writes the type, so the builder does not offer it (typed): it only
  // names the chip of a term the switch cannot show. A key is also the address parameter: ?type=chat&vendor=fake-c.
  const fields = useMemo<ListField<ApiObject>[]>(() => [
    {
      key: 'type', label: 'Type', values: types, words: Object.fromEntries(types.map((t) => [t, typeWord(t)])), typed: true, negatable: true,
      get: (o) => typesOf(specOf<ModelSpec>(o)),
    },
    { key: 'vendor', label: 'Vendor', ...(vendors.length ? { values: vendors } : {}), negatable: true, get: (o) => vendorsOf(specOf<ModelSpec>(o)) },
  ], [types, vendors]);
  // The rows are read when every list has answered; until then, and when a read failed, the list body says so.
  const read = !r.loading && r.error === undefined;
  const tools = useListTools({ path: 'models', rows: read ? r.models : undefined, fields, text: modelText, noun: ['model', 'models'], keep: KEEP });
  const sort = sortOf(query.get('order'), SORTS, BY_NAME);
  // A header press is a step of the history, as a filter is: Back gives the order before it.
  const setSort = (next: Sort) => navigate(orderHref(window.location.hash, orderOf(next, BY_NAME)));
  // In name order, as the table starts: the bar's actions list the ticked models in that order, as today.
  const rows = useMemo(() => [...tools.rows].sort((a, b) => byText(a.name, b.name)), [tools.rows]);
  const sel = useSelection(tools.scope, rows.map((o) => o.name));
  const picked = rows.filter((o) => sel.selected.has(o.name));
  const bulk = useBulk({ noun: 'models', actions: canEdit ? modelActions(r) : [], picked, onClear: sel.clear, reload: r.reload, dock: 'foot' });
  // none: the project has no model. The toolbar stays, as on every list; the list body says so and holds the button.
  const none = read && r.models.length === 0;
  // The scope switch reads the type off the filter's terms and writes it back first, so the address reads
  // ?type=chat&vendor=fake-c; picking a type takes any other term of the type away.
  const terms = splitTerms(tools.builder.value);
  const type = terms.map((t) => parseTerm(t)).find((f) => f !== undefined && isType(f))?.values[0] ?? '';
  const setType = (t: string) => tools.builder.onChange(
    [t ? termOf({ key: 'type', op: 'eq', values: [t] }) : '', ...terms.filter((term) => parseTerm(term)?.key !== 'type')].filter(Boolean).join(' '),
  );
  // A model is added from its catalog page (Add to project), so the page's one filled button goes there, with the
  // plus every create button has. A project with no model has it in the empty state, so the header does not offer
  // it a second time: it comes to the header with the first model, as on the Traces list.
  return (
    <>
      <SectionHeader tab="models" counts={{ models: read ? r.models.length : undefined, vendors: read ? r.vendors.length : undefined }}
        actions={canEdit && !none ? <Button variant="primary" size="sm" icon="plus" href={href('catalog')}>Add a model</Button> : undefined} />
      {bulk.banner}
      <Toolbar label="Models" filters={types.includes(type) ? 1 : 0} onClear={tools.clear} end={<><ColumnsMenu {...cols.menu} /><LayoutMenu density={density} onDensity={setDensity} /></>}>
        {/* A switch with All alone picks nothing: a project with no model has none. */}
        {types.length > 0 && (
          <Segmented label="Types" className="mb-types" value={type} onChange={setType}
            options={[
              { value: '', label: <>All <span className="n">{count(r.models.length)}</span></> },
              ...types.map((t) => ({
                value: t,
                label: <>{typeWord(t)} <span className="n">{count(r.models.filter((o) => typesOf(specOf<ModelSpec>(o)).includes(t)).length)}</span></>,
              })),
            ]} />
        )}
        <SearchField {...tools.search} placeholder="Search models" help />
        {/* A type no model has is a chip, as on Operations: the switch has no option to show it. */}
        <FilterBuilder {...tools.builder} inSearch={(f) => isType(f) && types.includes(f.values[0])} />
      </Toolbar>
      {/* A project with no model says so whatever filter the address holds: nothing is there to match. */}
      <ListBody label="Models" density={density} loading={r.loading} error={r.error} onRetry={r.reload} {...tools.body}
        filtered={tools.body.filtered && !none}
        empty={{
          icon: 'model', title: 'No models yet',
          body: canEdit ? 'Open a model in the Catalog and pick Add to project.' : 'A person with the change role adds models from the Catalog.',
          action: canEdit ? <Button variant="primary" icon="plus" href={href('catalog')}>Add a model</Button> : undefined,
        }}>
        <DataTable label="Models" rows={rows} columns={cols.columns} rowKey={(o) => o.name} stickyHeader density={density}
          sort={sort} onSort={setSort} rowHref={(o) => href('models', o.name)}
          selected={canEdit ? sel.selected : undefined} onSelect={canEdit ? sel.onSelect : undefined} />
      </ListBody>
      {bulk.bar}
      {bulk.drawer}
    </>
  );
}

// Per million tokens, with what a price of 0 means, as the server bills it. An audio or image rate
// shows only when the price sets one, as a call's audio and image tokens otherwise bill at input or
// output. The unit row is a range when the price's unit rules bill other unit prices.
function PriceRows({ p }: { p: Price }) {
  const row = (label: string, v: string | undefined, zero: string) => (
    <div className="rg-kvr" key={label}>
      <dt>{label}</dt>
      <dd className={v ? undefined : 'muted rg-zero'}>{v ?? zero}</dd>
    </div>
  );
  const usd = (v: number | undefined) => (v ? priceUsd(v) : undefined);
  const unit = span([p], unitRates);
  return (
    <dl className="kv rg-price">
      {billsTokens(p) && (
        <>
          {row('Input', usd(p.input), priceUsd(0))}
          {p.audio_input ? row('Audio input', usd(p.audio_input), '') : null}
          {p.image_input ? row('Image input', usd(p.image_input), '') : null}
          {row('Cache read', usd(p.cache_read), 'Billed at input')}
          {row('Cache write, 5 minutes', usd(p.cache_write), 'Billed at input')}
          {row('Cache write, 1 hour', usd(p.cache_write_long), 'Billed as a cache write')}
          {row('Reasoning', usd(p.reasoning), 'Billed as output')}
          {row('Output', usd(p.output), priceUsd(0))}
          {p.audio_output ? row('Audio output', usd(p.audio_output), '') : null}
          {p.image_output ? row('Image output', usd(p.image_output), '') : null}
        </>
      )}
      {unit ? row(`Per ${p.unit_kind ?? 'unit'}`, unit, '') : null}
    </dl>
  );
}

// INCLUDED_NOTE says what an included price means, as the ledger bills it (internal/pricing/pricer.go).
const INCLUDED_NOTE = 'The plan or allowance pays for these calls: each costs $0, unless the vendor reports a cost.';

// IncludedRows is an included price: no rates, and the units it counts when it names them.
function IncludedRows({ p }: { p: Price }) {
  const units = p.unit_name || p.unit_kind;
  return (
    <dl className="kv rg-price">
      <div className="rg-kvr"><dt>Price</dt><dd>Included</dd></div>
      {units && <div className="rg-kvr"><dt>Counted in</dt><dd>{units}</dd></div>}
    </dl>
  );
}

const yes = (b: boolean | undefined) => (b ? 'Yes' : 'No');
// releaseDay is a release date, stored as a day ("2026-11-20"), as the app writes a date with its year
// (lib/format.ts dateYear): "Nov 20", and "Nov 20, 2025" when the year is not this one. A model is often older
// than a year, and a phone has no tooltip to say which November. Read at noon where the browser is
// (catalog.ts localNoon), so it is the stored day in every zone.
export function releaseDay(date: string, now: Date = new Date()): string {
  return dateYear(localNoon(date), now);
}

export function ModelPage({ r, name }: { r: Registry; name: string }) {
  const session = useSession();
  const [editing, setEditing] = useState<'form' | null>(null);
  const [duplicating, setDuplicating] = useState(false);
  const [deleting, setDeleting] = useState(false);
  const [routeOpen, setRouteOpen] = useState(false);
  const o = byName(r.models, name);
  const [renaming, setRenaming] = useState(false);
  // movedTo is the name a rename, or a revert or an undo of one, gave the model. The page waits until the list
  // holds it, then opens it there, in place of this address, which names nothing now. A failed reload opens it
  // too: that page offers Try again.
  const [movedTo, setMovedTo] = useState<string>();
  const arrived = movedTo !== undefined && (byName(r.models, movedTo) !== undefined || r.error !== undefined);
  useEffect(() => {
    if (arrived && movedTo) replaceHash(href('models', movedTo), { renamed: true });
  }, [arrived, movedTo]);
  // notice is the line a page left for this one: what a rename did, with Undo all for its set.
  const [notice, setNotice] = usePageNotice('model', name);
  // follow opens the model under to once the list holds it, with message over it.
  const follow = (to: string, message: string, result: BulkResult = NO_RESULT) => {
    leaveNotice('model', to, { message, result });
    setMovedTo(to);
    r.reload();
  };
  // undone follows the name an undo gave back, else reads the lists again.
  const undone = (res: BulkResult) => {
    const back = renamedBack(res, 'model', name);
    if (back) follow(back, renamedBackSaid('model', name, back), res);
    else r.reload();
  };
  // nowNamed is the model's name now when this address names a former name of it: the page opens there.
  const nowNamed = !r.loading && r.error === undefined && !o && movedTo === undefined ? formerOwner(r.models, name)?.name : undefined;
  useEffect(() => {
    if (!nowNamed) return;
    leaveNotice('model', nowNamed, { message: formerWords('model', name, nowNamed), result: NO_RESULT });
    replaceHash(href('models', nowNamed), { renamed: true });
  }, [nowNamed, name]);
  const facts = useCatalogIdentity(specOf<ModelSpec>(o).catalog);
  const day = useDayUse('model', o ? name : undefined, o?.former_names);
  const thinking = useModelThinking(o ? name : undefined);
  const crumbs = [{ label: 'Models', href: href('models') }];
  const m = specOf<ModelSpec>(o);
  const known = facts.data?.model;
  // fact is one chip of the header's line: what it is in grey, then its value.
  const fact = (label: string, value: ReactNode, title?: string) => <Chip title={title}><span className="faint">{label}</span>{value}</Chip>;
  // The header is the page's name and state, as the operation and trace pages have theirs: the upstream state in
  // words, the catalog identity as the id chip, the facts on the kit's line under the bar, and for an editor the
  // one filled button, Edit, after a More menu with the rest, which Delete ends. The duplicate dialog rides with
  // the header, so it stays open whatever the page under it draws: a reload that fails after the copy is made must
  // not close it before it opens the copy's page.
  const header = (
    <>
      <PageHeader
        icon="model"
        crumbs={crumbs}
        title={name}
        idChip={o && m.catalog ? m.catalog : undefined}
        status={o && <UpstreamHeader name={name} />}
        facts={o && (
          <>
            {m.family && <EntityLink kind="family" name={m.family} variant="tag" />}
            {fact('Types', typesOf(m).map(typeWord).join(', ') || NONE)}
            {!m.catalog && fact('Catalog', 'Not linked')}
            {o.former_names?.length ? fact('Formerly', <span className="mono">{o.former_names.join(', ')}</span>, FORMER_TITLE) : null}
            {known?.context_window ? fact('Context', count(known.context_window)) : null}
            {known?.release_date ? fact('Released', releaseDay(known.release_date), known.release_date) : null}
            {/* Its calls and spend of the last 24 hours, the range its card and the lists' numbers are of. */}
            {day.error
              ? fact(`Calls and spend, ${RANGE}`, 'Could not be read')
              : fact(`Last ${RANGE}`, day.use ? `${howMany(day.use.calls, 'call')}, ${money(day.use.cost)}` : NONE)}
            {fact('Updated', `${o.updated_by}, ${ago(o.updated_at)}`)}
          </>
        )}
        actions={o && can(session, editRole('model')) && (
          <>
            <MoreMenu label={`More for model ${name}`} items={[
              { key: 'rename', label: 'Rename', run: () => setRenaming(true) },
              { key: 'duplicate', label: 'Duplicate', run: () => setDuplicating(true) },
              { key: 'replace', label: 'Replace everywhere', run: () => navigate(replaceHref({ from: [name] })) },
              // Last and in red, as every menu ends with what cannot be taken back in a click.
              { key: 'delete', label: 'Delete', danger: true, run: () => setDeleting(true) },
            ]} />
            <Button size="sm" variant="primary" onClick={() => setEditing('form')}>Edit</Button>
          </>
        )}
      />
      {duplicating && <DuplicateModelDialog r={r} from={name} onClose={() => setDuplicating(false)} />}
      {/* A deleted model has no page: the list opens, and the toast says what was deleted. A model something
          still uses is refused, and the dialog says by what. */}
      {deleting && o && (
        <DeleteObjectDialog kind="model" noun="model" object={o} onClose={() => setDeleting(false)} onChanged={r.reload}
          onDeleted={() => {
            r.reload();
            navigate(href('models'));
          }} />
      )}
      {renaming && (
        <RenameDrawer target={{ kind: 'model', name }} onClose={() => setRenaming(false)}
          onRenamed={(to, res) => {
            setRenaming(false);
            follow(to, renamedSaid('model', name, to), res);
          }} />
      )}
    </>
  );
  if (r.error) return <>{header}<ErrorState error={r.error} onRetry={r.reload} /></>;
  if (r.loading || movedTo !== undefined || nowNamed !== undefined) return header;
  if (!o) {
    return (
      <>
        {header}
        <EmptyState gone icon="model" title={`No model named ${name}`} action={<Button href={href('models')}>All models</Button>}>
          It may have been renamed or deleted, or the address is mistyped.
        </EmptyState>
      </>
    );
  }
  const source = priceSource(m);
  const price = source.from === 'none' ? undefined : source.price;
  const unconfirmed = priceKeeping(m) === 'unconfirmed';
  const caps = m.capabilities ?? {};
  // A model with no thinking control says so in Capabilities, and one with no catalog link in its props: a card for one
  // line is too much.
  const noThinking = (thinking.data?.levels ?? caps.thinking_levels ?? []).length === 0;
  const thinkingCard = noThinking ? null : <ThinkingCard r={r} name={name} levels={caps.thinking_levels} words={thinking.data} />;
  const catalogCard = m.catalog ? <CatalogFactsCard id={m.catalog} detail={facts} /> : null;
  const capabilities = (
    <Card>
      <CardHeader title="Capabilities" />
      <div className="cb">
        <dl className="kv rg-price">
          {noThinking && <div className="rg-kvr"><dt>Thinking</dt><dd>No control</dd></div>}
          <div className="rg-kvr"><dt>Tools</dt><dd>{yes(caps.tools)}</dd></div>
          <div className="rg-kvr"><dt>JSON schema</dt><dd>{yes(caps.json_schema)}</dd></div>
          <div className="rg-kvr"><dt>Streaming</dt><dd>{yes(caps.streaming)}</dd></div>
          <div className="rg-kvr"><dt>Prompt cache</dt><dd>{yes(caps.prompt_cache)}</dd></div>
          <div className="rg-kvr"><dt>Max output tokens</dt><dd>{caps.max_output_tokens ? count(caps.max_output_tokens) : NOT_SET}</dd></div>
        </dl>
      </div>
    </Card>
  );
  return (
    <>
      {header}
      <div className="scroll">
        <div className="content">
          {/* What a rename did, in the one sentence the operation's page says it in: one made in a set with Undo all
              for the set, one made alone with its own Undo. */}
          {notice && (aloneRename(notice.result)
            ? <RenameSaid message={notice.message} change={aloneRename(notice.result)!} where="under History" onUndone={(back) => follow(back, renamedBackSaid('model', name, back))} />
            : <SetApplied message={notice.message} result={notice.result} onClose={() => setNotice(undefined)} onUndone={undone} />)}
          <UpstreamNotice name={name} />
          <div className="two rg-top">
            <Card>
              <CardHeader title="Price">
                {unconfirmed && <Pill tone="amber">Price not confirmed</Pill>}
                {price && !included(price) && <span className="muted rg-hint">{billsTokens(price) ? 'USD per 1M tokens' : `USD per ${price.unit_kind ?? 'unit'}`}</span>}
              </CardHeader>
              <div className="cb">
                {!price ? (
                  <p className="rg-plain">No price</p>
                ) : included(price) ? (
                  <>
                    <IncludedRows p={price} />
                    <p className="foot">{INCLUDED_NOTE}</p>
                  </>
                ) : (
                  <PriceRows p={price} />
                )}
                <p className="foot rg-source">{sourceText(source)}</p>
                {unconfirmed && <p className="foot rg-warn">{UNCONFIRMED_TEXT}</p>}
              </div>
            </Card>
            {thinkingCard ?? capabilities}
          </div>
          <Card className="rg-gap">
            <CardHeader title="Route">
              {can(session, editRole('model')) && <Button size="xs" onClick={() => setRouteOpen(true)}>Edit route</Button>}
            </CardHeader>
            <RouteLanes route={m.route ?? []} model={name} modelPrice={m.price} />
            <RouteLoad model={name} spec={m} />
          </Card>
          {(thinkingCard || catalogCard) && (
            <div className="two rg-gap">
              {thinkingCard && capabilities}
              {catalogCard}
            </div>
          )}
          <ModelUsedBy name={name} action={can(session, editRole('model')) ? <ReplaceButton from={[name]} /> : undefined} />
          <div className="rg-gap">
            <Changes kind="model" name={name} title="History" version={o.version}
              onReverted={(renamedTo) => (renamedTo ? follow(renamedTo, renamedBackSaid('model', name, renamedTo)) : r.reload())} />
          </div>
        </div>
      </div>
      {editing === 'form' && (
        <ModelEditor object={o} onClose={() => setEditing(null)}
          onSaved={() => {
            setEditing(null);
            r.reload();
          }} />
      )}
      {routeOpen && (
        <RouteEditorDrawer model={o} onClose={() => setRouteOpen(false)}
          onSaved={() => {
            setRouteOpen(false);
            r.reload();
          }} />
      )}
    </>
  );
}
