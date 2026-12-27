// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The models: a list, and one model's page: its price, thinking levels, route, capabilities, the catalog's
// facts, the operations that run it, its week of use and its history.
import { Fragment, useEffect, useMemo, useState } from 'react';
import type { ApiObject, ModelSpec } from '../../api/types';
import { can, useSession } from '../../session/session';
import { href, replaceHash } from '../../shell/route';
import { SectionHeader } from '../../shell/SectionHeader';
import { ago, count, money, NONE } from '../../lib/format';
import { useSelection } from '../../lib/selection';
import { useModelThinking } from '../../lib/thinking';
import { useBulk } from '../../ui/BulkBar';
import { useColumns, useDensity } from '../../ui/columns';
import { ColumnsMenu, LayoutMenu } from '../../ui/ColumnsMenu';
import { type Column, DataTable } from '../../ui/DataTable';
import { EntityLink } from '../../ui/EntityLink';
import { type Filter, parseTerm, splitTerms, termOf } from '../../ui/filter';
import { FilterBuilder } from '../../ui/FilterBuilder';
import { NOT_SET } from '../../ui/form';
import { Button, Card, CardHeader, EmptyState, ErrorState, PageHeader, Pill, Segmented } from '../../ui/kit';
import { ListBody } from '../../ui/ListBody';
import { type ListField, useListTools } from '../../ui/listTools';
import { MoreMenu } from '../../ui/MoreMenu';
import { RenameDrawer } from '../../ui/RenameDrawer';
import { RouteLanes } from '../../ui/RouteView';
import { SearchField } from '../../ui/SearchField';
import { Toolbar } from '../../ui/Toolbar';
import { type BulkResult, howMany } from '../../lib/changeSets';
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
import { UpstreamHeader, UpstreamNotice, UpstreamState, UpstreamStatus, useUpstreamStates } from './upstream';
import { UnreadUseProp, useUsage } from './usage';
import './models-bulk.css';

const byText = (a: string, b: string) => (a < b ? -1 : a > b ? 1 : 0);
const typesOf = (m: ModelSpec): string[] => m.types ?? [];
const typeWord = (t: string) => t.charAt(0).toUpperCase() + t.slice(1);

// vendorsOf is every vendor a model's route names, in route order, once.
const vendorsOf = (m: ModelSpec) => [...new Set((m.route ?? []).flatMap((t) => (t.vendors ?? []).map((v) => v.vendor)))];

// modelText is what the search field's plain words look in: a model's name, its catalog id and its aliases.
const modelText = (o: ApiObject) => {
  const m = specOf<ModelSpec>(o);
  return [o.name, m.catalog, ...(m.aliases ?? [])];
};

// isType is the one term the Types switch shows: "type is chat". Another term of the type (a typed -type:embedding)
// is a chip, as every term the switch cannot show is.
const isType = (f: Filter) => f.key === 'type' && f.op === 'eq' && !f.negate && f.values.length === 1;

// RouteTags is a model's route on the list: each vendor a tag that opens its page, tier by tier, with an arrow
// between the tiers.
function RouteTags({ route }: { route: ModelSpec['route'] }) {
  const tiers = (route ?? []).map((t) => [...new Set((t.vendors ?? []).map((v) => v.vendor))]).filter((t) => t.length > 0);
  if (!tiers.length) return <span className="faint">No route</span>;
  return (
    <span className="mb-route">
      {tiers.map((t, i) => (
        <Fragment key={i}>
          {i > 0 && <span className="mb-then">→</span>}
          <span className="mb-tier">{t.map((v) => <EntityLink key={v} kind="vendor" name={v} variant="tag" />)}</span>
        </Fragment>
      ))}
    </span>
  );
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

// The columns between the status mark and the upstream state. phone says where a cell goes in a phone row: the types
// end the first line, the rest make the second; a price shows its header before it there ("In, per 1M $3.00"), a row
// of tags needs none.
const COLUMNS: Column<ApiObject>[] = [
  { key: 'name', header: 'Model', hideable: false, cell: (o) => o.name, sort: (a, b) => byText(a.name, b.name) },
  {
    key: 'types', header: 'Types', width: '120px', phone: 'end', phoneLabel: false,
    cell: (o) => <span className="muted rg-types">{typesOf(specOf<ModelSpec>(o)).join(', ')}</span>,
  },
  { key: 'in', header: 'In, per 1M', width: '140px', align: 'right', phone: 'line', phoneLabel: true, cell: (o) => <PriceCell m={specOf<ModelSpec>(o)} /> },
  {
    key: 'out', header: 'Out, per 1M', width: '120px', align: 'right', phone: 'line', phoneLabel: true,
    cell: (o) => {
      const out = rateSpan(rated(specOf<ModelSpec>(o)), OUT);
      return out ? <span className="mb-out">{out}</span> : undefined;
    },
  },
  { key: 'route', header: 'Route', phone: 'line', phoneLabel: false, cell: (o) => <RouteTags route={specOf<ModelSpec>(o).route} /> },
];

// ModelList is every model, built as every list of the app is: the section header with the page's one filled button,
// the toolbar (the types as the scope switch, the search field, Add filter, then the columns and the row height), the
// list body with its states and its count, and the table edge to edge. The filter is kept in the address, which
// useListTools reads and writes. Someone who may write models ticks rows, and the bar docked under the list (the
// kit's dock "foot") acts on them; a new filter starts from nothing ticked.
export function ModelList({ r }: { r: Registry; query: URLSearchParams }) {
  const session = useSession();
  const canEdit = can(session, editRole('model'));
  const states = useUpstreamStates();
  const columns = useMemo<Column<ApiObject>[]>(() => [
    // The row's status is its upstream state. While the states load, and when their read failed, the cell is empty.
    // The icon column is as narrow as its icon, so its header is for a screen reader and the columns menu.
    {
      key: 'state', header: <span className="sr">Status</span>, label: 'Status', icon: true, hideable: false,
      cell: (o) => (states ? <UpstreamStatus s={states.get(o.name)} /> : null),
    },
    ...COLUMNS,
    // The state in words. A model with no state, and a read that failed, leave the cell empty.
    {
      key: 'upstream', header: 'Upstream', width: '140px', phone: 'line', phoneLabel: false,
      cell: (o) => {
        const s = states?.get(o.name);
        return s ? <UpstreamState s={s} /> : undefined;
      },
    },
  ], [states]);
  const cols = useColumns('models', columns);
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
  const tools = useListTools({ path: 'models', rows: read ? r.models : undefined, fields, text: modelText, noun: ['model', 'models'] });
  // In name order, as the table starts: the bar's actions list the ticked models in that order, as today.
  const rows = useMemo(() => [...tools.rows].sort((a, b) => byText(a.name, b.name)), [tools.rows]);
  const sel = useSelection(tools.scope, rows.map((o) => o.name));
  const picked = rows.filter((o) => sel.selected.has(o.name));
  const bulk = useBulk({ noun: 'models', actions: canEdit ? modelActions(r) : [], picked, onClear: sel.clear, reload: r.reload, dock: 'foot' });
  // none: the project has no model. The empty state then holds the page's filled button, so the header leaves its
  // own out, and there is nothing for a toolbar to search.
  const none = read && r.models.length === 0;
  // The scope switch reads the type off the filter's terms and writes it back first, so the address reads
  // ?type=chat&vendor=fake-c; picking a type takes any other term of the type away.
  const terms = splitTerms(tools.builder.value);
  const type = terms.map((t) => parseTerm(t)).find((f) => f !== undefined && isType(f))?.values[0] ?? '';
  const setType = (t: string) => tools.builder.onChange(
    [t ? termOf({ key: 'type', op: 'eq', values: [t] }) : '', ...terms.filter((term) => parseTerm(term)?.key !== 'type')].filter(Boolean).join(' '),
  );
  // A model is added from its catalog page (Add to project), so the page's filled button goes there.
  const add = (size: 'md' | 'sm') => <Button variant="primary" size={size} href={href('catalog')}>Add a model</Button>;
  return (
    <>
      <SectionHeader tab="models" counts={{ models: read ? r.models.length : undefined, vendors: read ? r.vendors.length : undefined }} actions={canEdit && !none ? add('sm') : undefined} />
      {bulk.banner}
      {!none && (
        <Toolbar label="Models" end={<><ColumnsMenu {...cols.menu} /><LayoutMenu density={density} onDensity={setDensity} /></>}>
          <Segmented label="Types" className="mb-types" value={type} onChange={setType}
            options={[
              { value: '', label: <>All <span className="n">{count(r.models.length)}</span></> },
              ...types.map((t) => ({
                value: t,
                label: <>{typeWord(t)} <span className="n">{count(r.models.filter((o) => typesOf(specOf<ModelSpec>(o)).includes(t)).length)}</span></>,
              })),
            ]} />
          <SearchField {...tools.search} placeholder="Search models" help />
          <FilterBuilder {...tools.builder} inSearch={isType} />
        </Toolbar>
      )}
      {/* A project with no model says so whatever filter the address holds: nothing is there to match. */}
      <ListBody label="Models" density={density} loading={r.loading} error={r.error} onRetry={r.reload} {...tools.body}
        filtered={tools.body.filtered && !none}
        empty={{
          icon: 'model', title: 'No models yet',
          body: canEdit ? 'Open a model in the Catalog and pick Add to project.' : 'A person with the change role adds models from the Catalog.',
          action: canEdit ? add('md') : undefined,
        }}>
        <DataTable label="Models" rows={rows} columns={cols.columns} rowKey={(o) => o.name} stickyHeader density={density}
          sort={{ key: 'name', dir: 'asc' }} rowHref={(o) => href('models', o.name)}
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
        title={name}
        status={o && <UpstreamHeader name={name} />}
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
        <EmptyState icon="model" title={`No model named ${name}.`} action={<Button href={href('models')}>All models</Button>}>
          It may have been renamed or deleted.
        </EmptyState>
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
          <div className="rg-kvr"><dt>Max output tokens</dt><dd>{caps.max_output_tokens ? count(caps.max_output_tokens) : NOT_SET}</dd></div>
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
              <div><dt>Last 7 days</dt><dd>{week ? `${howMany(week.calls, 'call')}, ${money(week.cost)}` : '-'}</dd></div>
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
