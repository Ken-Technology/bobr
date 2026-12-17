// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The models: a list, and one model's page: its price, thinking levels, route, capabilities, the catalog's
// facts, the operations that run it, its week of use and its history.
import { Fragment, useEffect, useMemo, useState } from 'react';
import type { ApiObject, ModelSpec } from '../../api/types';
import { can, useSession } from '../../session/session';
import { href, navigate, replaceHash } from '../../shell/route';
import { SectionHeader } from '../../shell/SectionHeader';
import { ago, count, money, NONE } from '../../lib/format';
import { useSelection } from '../../lib/selection';
import { useModelThinking } from '../../lib/thinking';
import { useBulk } from '../../ui/BulkBar';
import { type Column, DataTable } from '../../ui/DataTable';
import { FilterBar } from '../../ui/FilterBar';
import { type Facet, filterHref, type Filters, filtersFrom, formatFilter } from '../../ui/filter';
import { Button, Card, CardHeader, EmptyState, ErrorState, PageHeader, Pill, Segmented } from '../../ui/kit';
import { MoreMenu } from '../../ui/MoreMenu';
import { RenameDrawer } from '../../ui/RenameDrawer';
import { RouteLanes } from '../../ui/RouteView';
import type { BulkResult } from '../../lib/changeSets';
import {
  backWords, FORMER_TITLE, formerOwner, formerWords, leaveNotice, NO_RESULT, renamedBack, renamedWords, usePageNotice,
} from '../../lib/renames';
import { SetApplied } from '../../ui/SetApplied';
import { ReplaceButton } from '../replace/links';
import { Changes } from './Changes';
import { DuplicateModelDialog } from './DuplicateModel';
import { RouteLoad } from './Load';
import { CatalogFactsCard, ModelUsedBy, ThinkingCard, useCatalogIdentity } from './ModelCards';
import { KEEPING_WORDS, modelActions, priceKeeping, UNCONFIRMED_TEXT } from './ModelsBulk';
import { ModelEditor } from './ModelForm';
import { billsTokens, included, listPrices, type Price, priceSource, priceText, rateSpan, sourceText, span, unitRates } from './price';
import { byName, editRole, priceUsd, type Registry, specOf } from './registry';
import { RouteEditorDrawer } from './RouteEditor';
import { UpstreamNotice, UpstreamState, useUpstreamStates } from './upstream';
import { UnreadUseProp, useUsage } from './usage';
import './models-bulk.css';

const byText = (a: string, b: string) => (a < b ? -1 : a > b ? 1 : 0);
const typesOf = (m: ModelSpec): string[] => m.types ?? [];
const typeWord = (t: string) => t.charAt(0).toUpperCase() + t.slice(1);

// vendorsOf is every vendor a model's route names, in route order, once.
const vendorsOf = (m: ModelSpec) => [...new Set((m.route ?? []).flatMap((t) => (t.vendors ?? []).map((v) => v.vendor)))];

// matches reports whether the filter shows a model: its type, a vendor of its route, and free text found in its
// name, its catalog id or one of its aliases.
function matches(o: ApiObject, f: Filters, q: string): boolean {
  const m = specOf<ModelSpec>(o);
  if (f.type && !typesOf(m).includes(f.type)) return false;
  if (f.vendor && !vendorsOf(m).includes(f.vendor)) return false;
  const text = q.trim().toLowerCase();
  return !text || [o.name, m.catalog ?? '', ...(m.aliases ?? [])].some((s) => s.toLowerCase().includes(text));
}

const IN = (p: Price) => [p.input];
const OUT = (p: Price) => [p.output];
// rated are the prices the list shows that bill a rate (listPrices), the included ones left out.
const rated = (m: ModelSpec) => listPrices(m).prices.filter((p) => !included(p));

// PriceCell is the In column: the input price per 1M tokens rounded to the cent, or the price in words when it bills
// neither input nor output tokens ("Included", "$0.006 per second", "No price"), then how it is kept on a small line.
// Its title has the exact prices when the cents hide digits or the columns leave a unit price out, and the note when
// the prices are not the model's own.
function PriceCell({ m }: { m: ModelSpec }) {
  const { prices, note } = listPrices(m);
  const keep = priceKeeping(m);
  const billed = prices.filter((p) => !included(p));
  const input = rateSpan(billed, IN);
  const output = rateSpan(billed, OUT);
  const hidden = input !== span(billed, IN) || output !== span(billed, OUT) || (!!(input || output) && !!span(billed, unitRates));
  const title = [hidden ? priceText(prices) : '', note ?? ''].filter(Boolean).join('. ');
  return (
    <span className="mb-price">
      <span className="mb-rate" title={title || undefined}>{input ?? (output ? NONE : priceText(prices))}</span>
      {billed.length > 0 && billed.length < prices.length && <small>Included at some vendors</small>}
      {keep === 'unconfirmed'
        ? <Pill tone="amber" title={UNCONFIRMED_TEXT}>Price not confirmed</Pill>
        : keep !== 'none' && <small>{KEEPING_WORDS[keep]}</small>}
    </span>
  );
}

// RouteNames is a model's route on the list as routeText words it ("fake-a, fake-b → fake-c"), each vendor a link.
function RouteNames({ route }: { route: ModelSpec['route'] }) {
  const tiers = (route ?? []).map((t) => [...new Set((t.vendors ?? []).map((v) => v.vendor))]).filter((t) => t.length > 0);
  if (!tiers.length) return <span className="faint">No route</span>;
  return (
    <span className="rg-route">
      {tiers.map((t, i) => (
        <Fragment key={i}>
          {i > 0 && ' → '}
          {t.map((v, j) => <Fragment key={v}>{j > 0 && ', '}<a className="ent mono" href={href('vendors', v)}>{v}</a></Fragment>)}
        </Fragment>
      ))}
    </span>
  );
}

const COLUMNS: Column<ApiObject>[] = [
  { key: 'name', header: 'Model', cell: (o) => <a className="ent mono rg-name" href={href('models', o.name)}>{o.name}</a>, sort: (a, b) => byText(a.name, b.name) },
  { key: 'types', header: 'Types', width: '120px', cell: (o) => <span className="muted">{typesOf(specOf<ModelSpec>(o)).join(', ')}</span> },
  { key: 'in', header: 'In, per 1M', width: '140px', align: 'right', cell: (o) => <PriceCell m={specOf<ModelSpec>(o)} /> },
  {
    key: 'out', header: 'Out, per 1M', width: '120px', align: 'right',
    cell: (o) => {
      const out = rateSpan(rated(specOf<ModelSpec>(o)), OUT);
      return out ? <span className="mb-out">{out}</span> : undefined;
    },
  },
  { key: 'route', header: 'Route', cell: (o) => <RouteNames route={specOf<ModelSpec>(o).route} /> },
];

// ModelList is every model in the shared table, with type chips and a filter kept in the hash query. Someone who
// may write models ticks rows, and the bar above the table acts on them; a new filter starts from nothing ticked.
export function ModelList({ r, query }: { r: Registry; query: URLSearchParams }) {
  const session = useSession();
  const canEdit = can(session, editRole('model'));
  // A model is added from its catalog page (Add to project), so the list links there.
  const toCatalog = (text: string, className: string) => <a className={className} href={href('catalog')}>{text}</a>;
  const states = useUpstreamStates();
  const columns = useMemo<Column<ApiObject>[]>(
    // A model the upstream pass has no state for (or a read that failed) shows the empty cell.
    () => [...COLUMNS, { key: 'upstream', header: 'Upstream', width: '140px', cell: (o) => (states?.has(o.name) ? <UpstreamState s={states.get(o.name)} /> : undefined) }],
    [states],
  );
  const types = [...new Set(r.models.flatMap((o) => typesOf(specOf<ModelSpec>(o))))].sort(byText);
  const vendors = [...new Set([...r.vendors.map((v) => v.name), ...r.models.flatMap((o) => vendorsOf(specOf<ModelSpec>(o)))])].sort(byText);
  const facets: Facet[] = [{ key: 'type', label: 'type', values: types }, { key: 'vendor', label: 'vendor', values: vendors }];
  const filters = filtersFrom(query, facets);
  const q = query.get('q') ?? '';
  const rows = r.models.filter((o) => matches(o, filters, q)).sort((a, b) => byText(a.name, b.name));
  const sel = useSelection(formatFilter(filters, q), rows.map((o) => o.name));
  const picked = rows.filter((o) => sel.selected.has(o.name));
  const bulk = useBulk({ noun: 'models', actions: canEdit ? modelActions(r) : [], picked, onClear: sel.clear, reload: r.reload });

  let body;
  if (r.error) body = <ErrorState error={r.error} onRetry={r.reload} />;
  else if (r.loading) body = null;
  else if (!r.models.length) {
    body = (
      <EmptyState title="No models yet." action={canEdit ? toCatalog('Add one from the Catalog', 'link') : undefined}>
        {canEdit ? 'Open a model in the Catalog and pick Add to project.' : undefined}
      </EmptyState>
    );
  } else {
    body = (
      <div className="scroll">
        <div className="content rg-stack">
          <div className="mb-tb">
            <FilterBar facets={facets} value={filters} free={q} placeholder="Filter models"
              onChange={(f, free) => navigate(filterHref('models', { ...f, q: free }))} />
            <Segmented label="Types" className="mb-types" value={filters.type ?? ''}
              onChange={(t) => navigate(filterHref('models', { ...filters, type: t, q }))}
              options={[
                { value: '', label: <>All <span className="n">{count(r.models.length)}</span></> },
                ...types.map((t) => ({
                  value: t,
                  label: <>{typeWord(t)} <span className="n">{count(r.models.filter((o) => typesOf(specOf<ModelSpec>(o)).includes(t)).length)}</span></>,
                })),
              ]} />
          </div>
          {bulk.banner}
          {bulk.bar}
          <Card>
            <DataTable label="Models" rows={rows} columns={columns} rowKey={(o) => o.name} sort={{ key: 'name', dir: 'asc' }}
              selected={canEdit ? sel.selected : undefined} onSelect={canEdit ? sel.onSelect : undefined}
              onRowClick={(o) => navigate(href('models', o.name))}
              empty={<EmptyState title="No models match." action={<a className="link" href={href('models')}>Clear the filter</a>} />} />
          </Card>
        </div>
      </div>
    );
  }
  return (
    <>
      <SectionHeader tab="models" actions={canEdit ? toCatalog('Add from the Catalog', 'btn out sm') : undefined} />
      {body}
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

export function ModelPage({ r, name }: { r: Registry; name: string }) {
  const session = useSession();
  const [editing, setEditing] = useState<'form' | null>(null);
  const [duplicating, setDuplicating] = useState(false);
  const [routeOpen, setRouteOpen] = useState(false);
  const o = byName(r.models, name);
  const [renaming, setRenaming] = useState(false);
  // movedTo is the name a rename, or a revert or an undo of one, gave the model. The page waits until the list
  // holds it, then opens it there, in place of this address, which names nothing now. A failed reload opens it
  // too: that page offers Try again.
  const [movedTo, setMovedTo] = useState<string>();
  const arrived = movedTo !== undefined && (byName(r.models, movedTo) !== undefined || r.error !== undefined);
  useEffect(() => {
    if (arrived && movedTo) replaceHash(href('models', movedTo));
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
    if (back) follow(back, backWords('model', name, back), res);
    else r.reload();
  };
  // nowNamed is the model's name now when this address names a former name of it: the page opens there.
  const nowNamed = !r.loading && r.error === undefined && !o && movedTo === undefined ? formerOwner(r.models, name)?.name : undefined;
  useEffect(() => {
    if (!nowNamed) return;
    leaveNotice('model', nowNamed, { message: formerWords('model', name, nowNamed), result: NO_RESULT });
    replaceHash(href('models', nowNamed));
  }, [nowNamed, name]);
  const facts = useCatalogIdentity(specOf<ModelSpec>(o).catalog);
  const use = useUsage('model');
  const thinking = useModelThinking(o ? name : undefined);
  const crumbs = [{ label: 'Models', href: href('models') }];
  // The duplicate dialog rides with the header, so it stays open whatever the page under it draws: a reload
  // that fails after the copy is made must not close it before it opens the copy's page.
  const header = (
    <>
      <PageHeader
        icon="model"
        crumbs={crumbs}
        title={<span className="mono">{name}</span>}
        actions={o && can(session, editRole('model')) && (
          <>
            {/* Edit and Replace everywhere are buttons at every width; the rarer actions are one menu beside them. */}
            <MoreMenu label={`More for model ${name}`} items={[
              { key: 'rename', label: 'Rename', run: () => setRenaming(true) },
              { key: 'duplicate', label: 'Duplicate', run: () => setDuplicating(true) },
            ]} />
            <Button size="sm" onClick={() => setEditing('form')}>Edit</Button>
            <ReplaceButton from={[name]} primary />
          </>
        )}
      />
      {duplicating && <DuplicateModelDialog r={r} from={name} onClose={() => setDuplicating(false)} />}
      {renaming && (
        <RenameDrawer target={{ kind: 'model', name }} onClose={() => setRenaming(false)}
          onRenamed={(to, res) => {
            setRenaming(false);
            follow(to, renamedWords('model', name, to, res, 'under History'), res);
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
        <EmptyState title={`No model named ${name}.`} action={<a className="link" href={href('models')}>All models</a>} />
      </>
    );
  }
  const m = specOf<ModelSpec>(o);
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
          <div className="rg-kvr"><dt>Max output tokens</dt><dd>{caps.max_output_tokens ? count(caps.max_output_tokens) : 'Not set'}</dd></div>
        </dl>
      </div>
    </Card>
  );
  const known = facts.data?.model;
  const week = use.of(name);
  return (
    <>
      {header}
      <div className="scroll">
        <div className="content">
          <dl className="props">
            {m.family && <div><dt>Family</dt><dd className="mono">{m.family}</dd></div>}
            <div><dt>Types</dt><dd>{(m.types ?? []).join(', ')}</dd></div>
            {!m.catalog && <div><dt>Catalog</dt><dd>Not linked</dd></div>}
            {o.former_names?.length ? <div><dt>Formerly</dt><dd className="mono" title={FORMER_TITLE}>{o.former_names.join(', ')}</dd></div> : null}
            {known?.context_window ? <div><dt>Context</dt><dd>{count(known.context_window)}</dd></div> : null}
            {known?.release_date ? <div><dt>Released</dt><dd>{known.release_date}</dd></div> : null}
            {use.error ? <UnreadUseProp /> : (
              <>
                <div><dt>Calls, 7 days</dt><dd>{week ? count(week.calls) : '-'}</dd></div>
                <div><dt>Spend, 7 days</dt><dd>{week ? money(week.cost) : '-'}</dd></div>
              </>
            )}
            <div><dt>Updated</dt><dd>{o.updated_by}, {ago(o.updated_at)}</dd></div>
          </dl>
          {notice && <SetApplied message={notice.message} result={notice.result} onClose={() => setNotice(undefined)} onUndone={undone} />}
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
          <ModelUsedBy name={name} />
          <div className="rg-gap">
            <Changes kind="model" name={name} title="History" version={o.version}
              onReverted={(renamedTo) => (renamedTo ? follow(renamedTo, backWords('model', name, renamedTo)) : r.reload())} />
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
