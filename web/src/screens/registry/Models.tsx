// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The models: a list, and one model's price, capabilities, route, the operations that run it
// and its changes.
import { useState } from 'react';
import type { ModelSpec } from '../../api/types';
import { can, useSession } from '../../session/session';
import { href } from '../../shell/route';
import { ago, count } from '../../lib/format';
import { Button, Card, CardHeader, EmptyState, ErrorState, PageHeader } from '../../ui/kit';
import { Changes } from './Changes';
import { byName, editRole, modelsRun, opView, priceUsd, type Registry, routeText, specOf } from './registry';
import { RouteTiers } from './RouteTiers';
import { FROM_LABEL } from './Settings';
import { SpecEditor } from './SpecEditor';

type Price = NonNullable<ModelSpec['price']>;

// priceText is "$3.00 in, $15.00 out per 1M tokens", or "$0.006 per second" for a unit price. Without
// perTokens a token price leaves out "per 1M tokens", for the phone's line under the name.
export function priceText(p: Price | undefined, perTokens = true): string {
  if (!p) return 'No price';
  if (p.per_unit) return `${priceUsd(p.per_unit)} per ${p.unit_kind ?? 'unit'}`;
  const parts: string[] = [];
  if (p.input) parts.push(`${priceUsd(p.input)} in`);
  if (p.output) parts.push(`${priceUsd(p.output)} out`);
  if (!parts.length) return 'No price';
  return perTokens ? `${parts.join(', ')} per 1M tokens` : parts.join(', ');
}

export function ModelList({ r }: { r: Registry }) {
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
            </div>
            {r.models.map((o) => {
              const m = specOf<ModelSpec>(o);
              const types = (m.types ?? []).join(', ');
              const route = routeText(m.route);
              return (
                <div key={o.name} className="rg-tr rg-model">
                  <a className="mono rg-name" href={href('models', o.name)}>{o.name}</a>
                  <span className="muted">{types}</span>
                  <span>{priceText(m.price)}</span>
                  <span className="rg-ell" title={route || undefined}>{route || <span className="faint">No route</span>}</span>
                  <span className="muted rg-sub">{[types, route, priceText(m.price, false)].filter(Boolean).join(' · ')}</span>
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
      <PageHeader icon="model" title="Models" />
      {body}
    </>
  );
}

// byToken reports whether a price bills tokens: it has no unit price, or an input or output price too.
const byToken = (p: Price) => !p.per_unit || !!p.input || !!p.output;

// Per million tokens, with what a price of 0 means, as the server bills it.
function PriceRows({ p }: { p: Price }) {
  const row = (label: string, v: number | undefined, zero: string) => (
    <div className="rg-kvr" key={label}>
      <dt>{label}</dt>
      <dd className={v ? undefined : 'muted rg-zero'}>{v ? priceUsd(v) : zero}</dd>
    </div>
  );
  return (
    <dl className="kv rg-price">
      {byToken(p) && (
        <>
          {row('Input', p.input, priceUsd(0))}
          {row('Cache read', p.cache_read, 'Billed at input')}
          {row('Cache write, 5 minutes', p.cache_write, 'Billed at input')}
          {row('Cache write, 1 hour', p.cache_write_long, 'Billed as a cache write')}
          {row('Reasoning', p.reasoning, 'Billed as output')}
          {row('Output', p.output, priceUsd(0))}
        </>
      )}
      {p.per_unit ? row(`Per ${p.unit_kind ?? 'unit'}`, p.per_unit, priceUsd(0)) : null}
    </dl>
  );
}

const yes = (b: boolean | undefined) => (b ? 'Yes' : 'No');

export function ModelPage({ r, name }: { r: Registry; name: string }) {
  const session = useSession();
  const [editing, setEditing] = useState(false);
  const o = byName(r.models, name);
  const crumbs = [{ label: 'Models', href: href('models') }];
  const header = (
    <PageHeader
      icon="model"
      crumbs={crumbs}
      title={<span className="mono">{name}</span>}
      actions={o && can(session, editRole('model')) && <Button size="sm" onClick={() => setEditing(true)}>Edit</Button>}
    />
  );
  if (r.error) return <>{header}<ErrorState error={r.error} onRetry={r.reload} /></>;
  if (r.loading) return header;
  if (!o) {
    return (
      <>
        {header}
        <EmptyState title={`No model named ${name}.`} action={<a className="link" href={href('models')}>All models</a>} />
      </>
    );
  }
  const m = specOf<ModelSpec>(o);
  const price = m.price ?? {};
  const caps = m.capabilities ?? {};
  const users = r.operations.map((op) => opView(r, op)).filter((v) => modelsRun(v).has(name));
  return (
    <>
      {header}
      <div className="scroll">
        <div className="content">
          <dl className="props">
            {m.family && <div><dt>Family</dt><dd className="mono">{m.family}</dd></div>}
            <div><dt>Types</dt><dd>{(m.types ?? []).join(', ')}</dd></div>
            <div><dt>Version</dt><dd>v{o.version}</dd></div>
            <div><dt>Updated</dt><dd>{o.updated_by}, {ago(o.updated_at)}</dd></div>
          </dl>
          <div className="two rg-top">
            <Card>
              <CardHeader title="Price">
                <span className="muted rg-hint">{byToken(price) ? 'USD per 1M tokens' : `USD per ${price.unit_kind ?? 'unit'}`}</span>
              </CardHeader>
              <div className="cb"><PriceRows p={price} /></div>
            </Card>
            <Card>
              <CardHeader title="Capabilities" />
              <div className="cb">
                <dl className="kv rg-price">
                  <div className="rg-kvr"><dt>Thinking levels</dt><dd>{caps.thinking_levels?.length ? caps.thinking_levels.join(', ') : 'No thinking control'}</dd></div>
                  <div className="rg-kvr"><dt>Tools</dt><dd>{yes(caps.tools)}</dd></div>
                  <div className="rg-kvr"><dt>JSON schema</dt><dd>{yes(caps.json_schema)}</dd></div>
                  <div className="rg-kvr"><dt>Streaming</dt><dd>{yes(caps.streaming)}</dd></div>
                  <div className="rg-kvr"><dt>Prompt cache</dt><dd>{yes(caps.prompt_cache)}</dd></div>
                  <div className="rg-kvr"><dt>Max output tokens</dt><dd>{caps.max_output_tokens ? count(caps.max_output_tokens) : 'Not set'}</dd></div>
                </dl>
              </div>
            </Card>
          </div>
          <Card className="rg-gap">
            <CardHeader title="Route" />
            <RouteTiers model={m} name={name} />
          </Card>
          <Card className="rg-gap">
            <CardHeader title="Used by" />
            {users.length ? (
              <div className="rg-rows">
                {users.map((v) => (
                  <div key={v.name} className="rg-tr rg-user">
                    <a className="mono rg-name" href={href('operations', v.name)}>{v.name}</a>
                    <span className="muted">
                      {v.settings.model?.value === name ? (FROM_LABEL[v.settings.model.source] ?? '') : 'in an A/B variant'}
                    </span>
                  </div>
                ))}
              </div>
            ) : (
              <p className="rg-note">No operation runs this model.</p>
            )}
          </Card>
          <div className="rg-gap">
            <Changes kind="model" name={name} title="Changes" version={o.version} onReverted={r.reload} />
          </div>
        </div>
      </div>
      {editing && <SpecEditor kind="model" object={o} onClose={() => setEditing(false)} onSaved={r.reload} />}
    </>
  );
}
