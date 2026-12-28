// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The retirement map: each model of the project that retires within the window, soonest first, with
// what names it, what it cost over 30 days and its family's newest member. An operation that names a
// model directly never moves by itself, so this is where its owners see what is coming. The whole map arrives in
// one request, so the browser searches, filters and sorts it; the window and the order are kept in the address.
import { type ReactNode, useMemo } from 'react';
import { count, dateShort, money, totalDecimals } from '../../lib/format';
import { useApi } from '../../lib/useApi';
import { href } from '../../shell/route';
import { Chip } from '../../ui/Chip';
import { useColumns, useDensity } from '../../ui/columns';
import { ColumnsMenu, LayoutMenu } from '../../ui/ColumnsMenu';
import { type Column, DataTable } from '../../ui/DataTable';
import { EntityLink } from '../../ui/EntityLink';
import { FilterBuilder } from '../../ui/FilterBuilder';
import { Button } from '../../ui/kit';
import { ListBody } from '../../ui/ListBody';
import { type ListField, useListTools } from '../../ui/listTools';
import { RangeChip } from '../../ui/RangeChip';
import { SearchField, type SearchForm } from '../../ui/SearchField';
import { StatusIcon } from '../../ui/StatusIcon';
import { Toolbar } from '../../ui/Toolbar';
import { localNoon } from '../catalog/catalog';
import { useOrder } from '../families/order';
import { cut, daysTone, objectHref, signedMoney, soonWords, sortRetiring, WITHIN, withinOf } from './review';
import type { NamedBy, RetiringList, RetiringRow } from './types';

const LABEL: Record<number, string> = { 30: '30 days', 90: '90 days', 365: '1 year' };
const CHOICES = WITHIN.map((n) => ({ value: String(n), label: `Within ${LABEL[n]}` }));

// RETIRING_FIELDS are what a person filters the map by: both are numbers, so they take <, <=, > and >= (days:<8).
export const RETIRING_FIELDS: ListField<RetiringRow>[] = [
  { key: 'days', label: 'Days left', number: true, get: (r) => r.days_left },
  { key: 'calls', label: 'Calls, 30 days', number: true, get: (r) => r.calls },
];

// retiringText is what the plain words of the search look in.
const retiringText = (r: RetiringRow) => [r.model, r.catalog, r.successor?.identity, ...r.named_by.map((o) => o.name)];

const NOUN = ['model', 'models'] as const;

// KEEP are the page's own parameters, which are no part of the filter and stay through a change of it.
const KEEP = ['view', 'status', 'within', 'source', 'order'];

// OWN is the order the map has with nothing in the address: the soonest first. SORTS are the columns that sort.
const OWN = { key: 'days', dir: 'asc' } as const;
const SORTS = ['model', 'days', 'calls', 'spend'];

// HELP is the search's typed forms: this list's two fields are numbers, so a prefix has no use here.
const HELP: SearchForm[] = [{ term: 'days:<8', says: 'Models with fewer than 8 days left' }, { term: 'calls:>=100', says: 'Models with 100 calls or more' }];

// WithinControl is the window, as the kit's range chip: one button in the toolbar, on a phone too.
export function WithinControl({ query, go }: { query: URLSearchParams; go(changes: Record<string, string | undefined>): void }) {
  return (
    <RangeChip label="Retires" value={String(withinOf(query))} options={CHOICES} onChange={(v) => go({ within: v === '90' ? undefined : v })} />
  );
}

// Identity is a catalog identity, in the code font, as the link to its catalog page. It stays on one line: a long
// one is cut, with all of it in its tooltip.
function Identity({ id }: { id: string }) {
  return <EntityLink kind="catalog" name={id} className="rv-idn" title={id}>{cut(id)}</EntityLink>;
}

// Named is one thing that names the model. An operation, and a variant under its operation, is an entity tag
// that opens the operation; a family or the settings is its kind and a plain link.
function Named({ o }: { o: NamedBy }) {
  const at = o.kind === 'variant' ? o.name.lastIndexOf('/') : -1;
  const operation = o.kind === 'operation' ? o.name : at > 0 ? o.name.slice(0, at) : '';
  if (operation) return <EntityLink kind="operation" name={operation} variant="tag">{cut(o.name)}</EntityLink>;
  const link = objectHref(o.kind, o.name);
  return (
    <span className="rv-obj">
      <span className="muted">{cut(o.kind)}</span>{' '}
      {o.kind === 'family' ? <EntityLink kind="family" name={o.name}>{cut(o.name)}</EntityLink>
        : link ? <a className="ent" href={link}>{cut(o.name)}</a> : cut(o.name)}
    </span>
  );
}

function Successor({ s }: { s: NonNullable<RetiringRow['successor']> }) {
  const d = s.delta_monthly_usd;
  return (
    <span className="rv-succ">
      <Identity id={s.identity} />{' '}
      <span className="muted rv-delta">{typeof d === 'number' ? `${signedMoney(d)} a month` : 'unknown'}</span>
    </span>
  );
}

// DaysLeft is the measure of the row: a chip, amber inside a month, then the day it retires. The catalog gives the
// day as a date (2026-12-14), read at noon where the browser is (catalog.ts localNoon).
function DaysLeft({ r }: { r: RetiringRow }) {
  const tone = daysTone(r.days_left);
  const day = r.retires_at.slice(0, 10);
  return (
    <span className="rv-days">
      <Chip icon="clock" tone={tone === 'none' ? 'neutral' : tone}>{`${count(r.days_left)} ${r.days_left === 1 ? 'day' : 'days'}`}</Chip>
      <time className="muted rv-date" dateTime={day}>{dateShort(localNoon(day))}</time>
    </span>
  );
}

// columnsOf are the map's columns. A cell with nothing to say answers null and the table draws its dash. digits is
// the decimals the spend of the rows shown shares (totalDecimals over them), so the column has one precision and
// its digits line up at its right edge: "$0.0000" over "$0.0012". The spend is a total over 30 days, so it is a
// plain number and no chip.
const columnsOf = (digits: number): Column<RetiringRow>[] => [
  {
    key: 'state', header: <span className="sr">Status</span>, label: 'Status', icon: true, hideable: false,
    cell: (r) => <StatusIcon tone={daysTone(r.days_left)} label={soonWords(r.days_left)} />,
  },
  { key: 'model', header: 'Model', hideable: false, sort: (a, b) => a.model.localeCompare(b.model), cell: (r) => cut(r.model) },
  { key: 'identity', header: 'Identity', phone: 'hide', cell: (r) => (r.catalog ? <Identity id={r.catalog} /> : null) },
  { key: 'days', header: 'Days left', phone: 'end', sort: (a, b) => a.days_left - b.days_left, cell: (r) => <DaysLeft r={r} /> },
  {
    key: 'named', header: 'Named by', phone: 'line', phoneLabel: false,
    cell: (r) => (r.named_by.length
      ? <span className="rv-named">{r.named_by.map((o, i) => <Named key={i} o={o} />)}</span>
      : <span className="faint">Nothing</span>),
  },
  { key: 'calls', header: 'Calls, 30 days', align: 'right', phone: 'hide', sort: (a, b) => a.calls - b.calls, sortFirst: 'desc', cell: (r) => count(r.calls) },
  {
    key: 'spend', header: 'Spend, 30 days', align: 'right', phone: 'line', phoneLabel: true, sort: (a, b) => a.spend_usd - b.spend_usd, sortFirst: 'desc',
    cell: (r) => money(r.spend_usd, digits),
  },
  // A phone row is two lines: what names the model and what it cost. The successor is on the wide table.
  { key: 'successor', header: 'Successor', phone: 'hide', cell: (r) => (r.successor ? <Successor s={r.successor} /> : null) },
];

// Retiring is the map under the page's toolbar. lead is the two switches the page puts first in it.
export function Retiring({ query, lead, go }: { query: URLSearchParams; lead: ReactNode; go(changes: Record<string, string | undefined>): void }) {
  const within = withinOf(query);
  const list = useApi<RetiringList>('/admin/v1/catalog/retiring', { within_days: within });
  const sorted = useMemo(() => (list.data ? sortRetiring(list.data.models ?? []) : undefined), [list.data]);
  const tools = useListTools({ path: 'review', rows: sorted, fields: RETIRING_FIELDS, text: retiringText, noun: NOUN, keep: KEEP });
  // The columns change only with the precision, so the columns menu keeps its place between draws.
  const digits = useMemo(() => totalDecimals(tools.rows.map((r) => r.spend_usd)), [tools.rows]);
  const cols = useColumns('retiring', useMemo(() => columnsOf(digits), [digits]));
  const [density, setDensity] = useDensity('retiring');
  const order = useOrder('review', SORTS, OWN);
  return (
    <>
      <Toolbar label="Review" end={<><ColumnsMenu {...cols.menu} /><LayoutMenu density={density} onDensity={setDensity} /></>}>
        {lead}
        <WithinControl query={query} go={go} />
        <SearchField {...tools.search} placeholder="Search retiring models" help={HELP} />
        <FilterBuilder {...tools.builder} />
      </Toolbar>
      <ListBody label="Retiring models" density={density} loading={list.loading && !list.data} error={list.error} onRetry={list.reload}
        {...tools.body}
        empty={{
          icon: 'clock',
          title: `Nothing retires within ${LABEL[within]}`,
          body: 'A model shows here once the catalog gives it a retirement date inside this window.',
          action: within < 365
            ? <Button onClick={() => go({ within: '365' })}>Look a year ahead</Button>
            : <Button href={href('catalog')}>Open the catalog</Button>,
        }}>
        <p className="muted rv-plain rv-hint rv-lead">Operations that name a model directly never move by themselves. Move them, or let them name a family.</p>
        <DataTable label="Retiring models" rows={tools.rows} columns={cols.columns} rowKey={(r) => r.model}
          {...order} rowHref={(r) => href('models', r.model)} stickyHeader density={density} />
      </ListBody>
    </>
  );
}
