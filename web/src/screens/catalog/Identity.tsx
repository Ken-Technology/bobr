// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// One catalog identity: its facts, every vendor's offer of it side by side, its family in release
// order, and the project's models that are it.
import { type ReactNode, useState } from 'react';
import { tokens } from '../../lib/format';
import { editRole, useObjects } from '../../lib/objects';
import { useApi } from '../../lib/useApi';
import { can, useSession } from '../../session/session';
import { href } from '../../shell/route';
import { filterHref } from '../../ui/filter';
import { Button, Card, CardHeader, EmptyState, ErrorState, PageHeader, Pill } from '../../ui/kit';
import { AddModelDialog } from './AddModel';
import { fromWord, identityHref, priceCell, retryable } from './catalog';
import { StatusText } from './Catalog';
import type { CatalogModel, CatalogModelDetail, ListingList, Offer } from './types';

const size = (n?: number) => (n ? tokens(n) : '-');
const list = (xs?: string[]) => (xs?.length ? xs.join(', ') : '-');

// webLink reports whether a fetched URL may be a link: only http and https, never javascript: or data:.
const webLink = (url?: string) => !!url && /^https?:\/\//i.test(url);

// Facts is an identity's facts in a card, titled "Facts" unless title says otherwise; children sit under them.
// A model's page draws it too, as its Catalog facts card.
export function Facts({ m, title = 'Facts', children }: { m: CatalogModel; title?: string; children?: ReactNode }) {
  const facts: [string, ReactNode][] = [
    ['Lab', <span className="mono">{m.lab}</span>],
    ['Family', m.family ? <a className="mono ct-link" href={filterHref('catalog', { family: m.family })}>{m.family}</a> : '-'],
    ['Released', m.release_date || '-'],
    ['Knowledge cutoff', m.knowledge_cutoff || '-'],
    ['Status', <StatusText status={m.status} />],
    ['Open weights', m.open_weights ? 'Yes' : 'No'],
    ['Input modalities', list(m.input_modalities)],
    ['Output modalities', list(m.output_modalities)],
    ['Context window', size(m.context_window)],
    ['Max input', size(m.max_input)],
    ['Max output', size(m.max_output)],
    ['Source', m.source ? fromWord(m.source) : '-'],
  ];
  return (
    <Card>
      <CardHeader title={title} />
      <dl className="ct-facts">
        {facts.map(([label, value]) => (
          <div key={label}>
            <dt>{label}</dt>
            <dd>{value}</dd>
          </div>
        ))}
      </dl>
      {children}
    </Card>
  );
}

const OFFER_COLUMNS = ['Provider', 'Id', 'Input', 'Output', 'Cache', 'Context', 'Thinking', 'Status', 'Retires', 'Linked by'];

function retires(o: Offer): string {
  if (!o.retires_at) return '-';
  return o.successor ? `${o.retires_at}, successor ${o.successor}` : o.retires_at;
}

// Offers is a table, one row per offer; on a phone each row is a card, its cells labelled.
function Offers({ offers }: { offers: Offer[] }) {
  if (!offers.length) return <p className="ct-note">No vendor offers this model in the catalog.</p>;
  return (
    <div className="ct-offers" role="table" aria-label="Offers">
      <div className="ct-tr ct-offer th" role="row">
        {OFFER_COLUMNS.map((c) => <span key={c} role="columnheader">{c}</span>)}
      </div>
      {offers.map((o) => {
        const cells: ReactNode[] = [
          webLink(o.source_url)
            ? <a className="ct-link" href={o.source_url} target="_blank" rel="noreferrer">{o.provider}</a>
            : o.provider,
          <span className="mono">{o.provider_model}</span>,
          priceCell(o.price?.input),
          priceCell(o.price?.output),
          priceCell(o.price?.cache_read),
          size(o.context_window),
          list(o.capabilities?.thinking_levels),
          <StatusText status={o.status} />,
          retires(o),
          o.linked_by ? fromWord(o.linked_by) : '-',
        ];
        return (
          <div key={`${o.provider}/${o.provider_model}`} className="ct-tr ct-offer" role="row">
            {cells.map((c, i) => <span key={OFFER_COLUMNS[i]} role="cell" data-label={OFFER_COLUMNS[i]}>{c}</span>)}
          </div>
        );
      })}
    </div>
  );
}

function Timeline({ id, members }: { id: string; members: CatalogModel[] }) {
  if (!members.length) return <p className="ct-note">Not part of a family.</p>;
  return (
    <ol className="ct-tl" aria-label="Family timeline">
      {members.map((m) => {
        const here = m.id === id;
        return (
          <li key={m.id} aria-current={here ? 'true' : undefined} className={here ? 'on' : undefined}>
            <span className="muted ct-date">{m.release_date || '-'}</span>
            <i aria-hidden="true" />
            <a className="mono ct-name" href={identityHref(m.id)}>{m.id}</a>
            <span className="ct-tl-end">
              {here && <Pill tone="violet">this model</Pill>}
              <StatusText status={m.status} />
            </span>
          </li>
        );
      })}
    </ol>
  );
}

// InProject is the project's models that are this identity and, for someone who may change models, the
// button that adds it.
function InProject({ id, names }: { id: string; names: string[] }) {
  const mayAdd = can(useSession(), editRole('model'));
  return (
    <div className="ct-note">
      {names.length ? (
        <ul className="ct-names">
          {names.map((n) => <li key={n}><a className="mono ct-link" href={href('models', n)}>{n}</a></li>)}
        </ul>
      ) : (
        <p>None of this project's models is this identity.</p>
      )}
      {mayAdd && <AddToProject id={id} />}
    </div>
  );
}

// AddToProject is the button that adds the identity id. The vendors offered are the project's vendors whose
// own list has it now: a deleted vendor's listings stay on the server, so a listing counts only while its
// vendor is still one of the project's.
function AddToProject({ id }: { id: string }) {
  const listings = useApi<ListingList>('/admin/v1/catalog/listings', { matched: 'true' });
  const objects = useObjects('vendor');
  const [adding, setAdding] = useState(false);
  const project = new Set((objects.data ?? []).map((o) => o.name));
  const vendors = (listings.data?.listings ?? []).filter((l) => l.model_id === id && !l.gone_since && project.has(l.vendor));
  const read = listings.data !== undefined && objects.data !== undefined;
  const failed = listings.error !== undefined || objects.error !== undefined;
  return (
    <>
      <div className="ct-add">
        <Button size="sm" icon="plus" disabled={!vendors.length} onClick={() => setAdding(true)}>Add to project</Button>
        {read && !failed && !vendors.length && <span>No vendor in this project lists <span className="mono">{id}</span>.</span>}
        {failed && <span className="ct-err">The vendors' lists could not be read. Reload the page to try again.</span>}
      </div>
      {adding && <AddModelDialog id={id} vendors={vendors} onClose={() => setAdding(false)} />}
    </>
  );
}

export function IdentityPage({ id }: { id: string }) {
  const slash = id.indexOf('/');
  const lab = id.slice(0, slash);
  const model = id.slice(slash + 1);
  const valid = slash > 0 && model !== '';
  const r = useApi<CatalogModelDetail>(valid ? `/admin/v1/catalog/models/${encodeURIComponent(lab)}/${encodeURIComponent(model)}` : null);
  const back = <a className="link" href={href('catalog')}>All of the catalog</a>;
  const header = (
    <PageHeader
      icon="book"
      crumbs={[{ label: 'Catalog', href: href('catalog') }]}
      title={<span className="mono">{id}</span>}
    />
  );
  if (!valid) return <>{header}<EmptyState title="A catalog model is <lab>/<model>, such as acme/swift-3." action={back} /></>;
  if (r.error) return <>{header}<ErrorState error={r.error} onRetry={retryable(r.error) ? r.reload : undefined}>{back}</ErrorState></>;
  if (!r.data) return header;
  const d = r.data;
  return (
    <>
      {header}
      <div className="scroll">
        <div className="content ct-stack">
          <Facts m={d.model} />
          <Card>
            <CardHeader title="Offers"><span className="muted ct-hint">USD per 1M tokens</span></CardHeader>
            <Offers offers={d.offers ?? []} />
          </Card>
          <div className="ct-two">
            <Card>
              <CardHeader title="Family timeline" />
              <Timeline id={d.model.id} members={d.members ?? []} />
            </Card>
            <Card>
              <CardHeader title="In this project" />
              <InProject id={d.model.id} names={d.registry_models ?? []} />
            </Card>
          </div>
        </div>
      </div>
    </>
  );
}
