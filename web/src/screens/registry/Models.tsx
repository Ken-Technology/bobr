// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The models: a list, and one model's page: its price, thinking levels, route, capabilities, the catalog's
// facts, the operations that run it, its week of use and its history.
import { useEffect, useState } from 'react';
import type { ModelSpec } from '../../api/types';
import { can, useSession } from '../../session/session';
import { href, replaceHash } from '../../shell/route';
import { SectionHeader } from '../../shell/SectionHeader';
import { ago, count, money } from '../../lib/format';
import { Button, Card, CardHeader, EmptyState, ErrorState, PageHeader } from '../../ui/kit';
import { RenameDrawer } from '../../ui/RenameDrawer';
import { RouteLanes } from '../../ui/RouteView';
import { Changes } from './Changes';
import { DuplicateModelDialog } from './DuplicateModel';
import { RouteLoad } from './Load';
import { CatalogFactsCard, ModelUsedBy, ThinkingCard, useCatalogIdentity } from './ModelCards';
import { ModelEditor } from './ModelForm';
import { billsTokens, included, listPrices, type Price, priceSource, priceText, sourceText, span, unitRates } from './price';
import { byName, editRole, priceUsd, type Registry, routeText, specOf } from './registry';
import { RouteEditorDrawer } from './RouteEditor';
import { SpecEditor } from './SpecEditor';
import { needsLook, stateText, UpstreamRow, UpstreamState, useUpstreamStates } from './upstream';
import { UnreadUseProp, useUsage } from './usage';

export function ModelList({ r }: { r: Registry }) {
  const states = useUpstreamStates();
  let body;
  if (r.error) body = <ErrorState error={r.error} onRetry={r.reload} />;
  else if (r.loading) body = null;
  else if (!r.models.length) body = <EmptyState title="No models yet." />;
  else {
    body = (
      <div className="scroll">
        <div className="content">
          <Card className="rg-list">
            <div className="rg-tr rg-model th">
              <span>Model</span>
              <span>Types</span>
              <span>Price</span>
              <span>Route</span>
              <span>Upstream</span>
            </div>
            {r.models.map((o) => {
              const m = specOf<ModelSpec>(o);
              const types = (m.types ?? []).join(', ');
              const route = routeText(m.route);
              const { prices, note } = listPrices(m);
              const st = states?.get(o.name);
              return (
                <div key={o.name} className="rg-tr rg-model">
                  <a className="mono rg-name" href={href('models', o.name)}>{o.name}</a>
                  <span className="muted">{types}</span>
                  <span title={note}>{priceText(prices)}</span>
                  <span className="rg-ell" title={route || undefined}>{route || <span className="faint">No route</span>}</span>
                  <span><UpstreamState s={st} /></span>
                  <span className="muted rg-sub">
                    {[types, route, priceText(prices, false), needsLook(st) ? stateText(st) : ''].filter(Boolean).join(' · ')}
                  </span>
                </div>
              );
            })}
          </Card>
        </div>
      </div>
    );
  }
  return (
    <>
      <SectionHeader tab="models" />
      {body}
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
  const [editing, setEditing] = useState<'form' | 'json' | null>(null);
  const [duplicating, setDuplicating] = useState(false);
  const [routeOpen, setRouteOpen] = useState(false);
  const o = byName(r.models, name);
  const [renaming, setRenaming] = useState(false);
  // movedTo is the name a rename, or the revert of one, gave the model. The page waits until the list holds
  // it, then opens it there, in place of this address, which names nothing now. A failed reload opens it too:
  // that page offers Try again.
  const [movedTo, setMovedTo] = useState<string>();
  const arrived = movedTo !== undefined && (byName(r.models, movedTo) !== undefined || r.error !== undefined);
  useEffect(() => {
    if (arrived && movedTo) replaceHash(href('models', movedTo));
  }, [arrived, movedTo]);
  const facts = useCatalogIdentity(specOf<ModelSpec>(o).catalog);
  const use = useUsage('model');
  const crumbs = [{ label: 'Models', href: href('models') }];
  // Removed once every route-entry field has a form.
  const asJson = <Button size="sm" variant="ghost" onClick={() => setEditing('json')}>Edit as JSON</Button>;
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
            <Button size="sm" onClick={() => setRenaming(true)}>Rename</Button>
            <Button size="sm" icon="copy" onClick={() => setDuplicating(true)}>Duplicate</Button>
            {asJson}
            <Button size="sm" onClick={() => setEditing('form')}>Edit</Button>
          </>
        )}
      />
      {duplicating && <DuplicateModelDialog r={r} from={name} onClose={() => setDuplicating(false)} />}
      {renaming && (
        <RenameDrawer target={{ kind: 'model', name }} onClose={() => setRenaming(false)}
          onRenamed={(to) => {
            setRenaming(false);
            setMovedTo(to);
            r.reload();
          }} />
      )}
    </>
  );
  if (r.error) return <>{header}<ErrorState error={r.error} onRetry={r.reload} /></>;
  if (r.loading || movedTo !== undefined) return header;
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
  const caps = m.capabilities ?? {};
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
            <UpstreamRow name={name} />
            {known?.context_window ? <div><dt>Context</dt><dd>{count(known.context_window)}</dd></div> : null}
            {known?.release_date ? <div><dt>Released</dt><dd>{known.release_date}</dd></div> : null}
            {use.error ? <UnreadUseProp /> : (
              <>
                <div><dt>Calls, 7 days</dt><dd>{week ? count(week.calls) : '-'}</dd></div>
                <div><dt>Spend, 7 days</dt><dd>{week ? money(week.cost) : '-'}</dd></div>
              </>
            )}
            <div><dt>Version</dt><dd>v{o.version}</dd></div>
            <div><dt>Updated</dt><dd>{o.updated_by}, {ago(o.updated_at)}</dd></div>
          </dl>
          <div className="two rg-top">
            <Card>
              <CardHeader title="Price">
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
              </div>
            </Card>
            <ThinkingCard r={r} name={name} levels={caps.thinking_levels} />
          </div>
          <Card className="rg-gap">
            <CardHeader title="Route">
              {can(session, editRole('model')) && <Button size="sm" variant="ghost" onClick={() => setRouteOpen(true)}>Edit route</Button>}
            </CardHeader>
            <RouteLanes route={m.route ?? []} model={name} modelPrice={m.price} />
            <RouteLoad model={name} spec={m} />
          </Card>
          <div className="two rg-gap">
            <Card>
              <CardHeader title="Capabilities" />
              <div className="cb">
                <dl className="kv rg-price">
                  <div className="rg-kvr"><dt>Tools</dt><dd>{yes(caps.tools)}</dd></div>
                  <div className="rg-kvr"><dt>JSON schema</dt><dd>{yes(caps.json_schema)}</dd></div>
                  <div className="rg-kvr"><dt>Streaming</dt><dd>{yes(caps.streaming)}</dd></div>
                  <div className="rg-kvr"><dt>Prompt cache</dt><dd>{yes(caps.prompt_cache)}</dd></div>
                  <div className="rg-kvr"><dt>Max output tokens</dt><dd>{caps.max_output_tokens ? count(caps.max_output_tokens) : 'Not set'}</dd></div>
                </dl>
              </div>
            </Card>
            <CatalogFactsCard id={m.catalog} detail={facts} />
          </div>
          <ModelUsedBy name={name} />
          <div className="rg-gap">
            <Changes kind="model" name={name} title="History" version={o.version}
              onReverted={(renamedTo) => {
                if (renamedTo) setMovedTo(renamedTo);
                r.reload();
              }} />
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
      {editing === 'json' && <SpecEditor kind="model" object={o} onClose={() => setEditing(null)} onSaved={r.reload} />}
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
