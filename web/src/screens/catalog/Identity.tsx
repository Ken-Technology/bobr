// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// One catalog identity: its facts, every vendor's offer of it side by side, its family in release
// order, and the project's models that are it. Its header holds the status and, for someone who may change
// models, "Add to project", the page's one filled button, which opens a sheet.
import { type ReactNode, useState } from 'react';
import { tokens } from '../../lib/format';
import { editRole, useObjects } from '../../lib/objects';
import { useApi } from '../../lib/useApi';
import { can, useSession } from '../../session/session';
import { href } from '../../shell/route';
import { EntityLink } from '../../ui/EntityLink';
import { filterHref } from '../../ui/filter';
import { Button, Card, CardHeader, EmptyState, ErrorState, PageHeader, Pill } from '../../ui/kit';
import { AddModelSheet } from './AddModel';
import { fromWord, identityHref, priceCell, retryable } from './catalog';
import { StatusText } from './Catalog';
import type { CatalogModel, CatalogModelDetail, Listing, ListingList, Offer } from './types';

const size = (n?: number) => (n ? tokens(n) : '-');
const list = (xs?: string[]) => (xs?.length ? xs.join(', ') : '-');

// webLink reports whether a fetched URL may be a link: only http and https, never javascript: or data:.
const webLink = (url?: string) => !!url && /^https?:\/\//i.test(url);

// Facts is an identity's facts in a card, titled "Facts" unless title says otherwise; children sit under them.
// A model's page draws it too, as its Catalog facts card.
export function Facts({ m, title = 'Facts', children }: { m: CatalogModel; title?: string; children?: ReactNode }) {
  const facts: [string, ReactNode][] = [
    ['Lab', <span className="mono">{m.lab}</span>],
    ['Family', m.family ? <a className="ent mono" href={filterHref('catalog', { family: m.family })}>{m.family}</a> : '-'],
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

// retires is when an offer retires and what follows it: "2026-12-14, successor acme/swift-3". The day is the first
// line and the successor the second, on one line with an ellipsis where the column is narrow and all of it on the
// hover, the way the shared table cuts a long cell: the ten columns then fit the card at 1280px.
function retires(o: Offer): ReactNode {
  if (!o.retires_at) return '-';
  if (!o.successor) return o.retires_at;
  return (
    <span className="ct-ret" title={`${o.retires_at}, successor ${o.successor}`}>
      <span>{o.retires_at}, </span>
      <span className="ct-cut">successor {o.successor}</span>
    </span>
  );
}

// Offers is a table, one row per offer; on a phone each row is a card, its cells labelled.
function Offers({ offers }: { offers: Offer[] }) {
  if (!offers.length) {
    return (
      <EmptyState className="sm" icon="vendor" title="No offers" action={<Button size="sm" href={href('upstream')}>Open Upstream changes</Button>}>
        No vendor offers this model in the catalog.
      </EmptyState>
    );
  }
  return (
    <div className="ct-offers" role="table" aria-label="Offers">
      <div className="ct-tr ct-offer th" role="row">
        {OFFER_COLUMNS.map((c) => <span key={c} role="columnheader">{c}</span>)}
      </div>
      {offers.map((o) => {
        const cells: ReactNode[] = [
          webLink(o.source_url)
            ? <a className="ent" href={o.source_url} target="_blank" rel="noreferrer">{o.provider}</a>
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
            <a className="ent mono ct-name" href={identityHref(m.id)}>{m.id}</a>
            <span className="ct-tl-end">
              {here && <Pill tone="neutral">this model</Pill>}
              <StatusText status={m.status} />
            </span>
          </li>
        );
      })}
    </ol>
  );
}

// Adding is what "Add to project" can offer: the project's vendors that list the identity now, and the sentence
// that says why there is none.
interface Adding { vendors: Listing[]; why?: ReactNode }

// InProject is the project's models that are this identity, each a tag that opens the model, and why the
// identity cannot be added when it cannot.
function InProject({ names, why }: { names: string[]; why?: ReactNode }) {
  return (
    <div className="ct-note">
      {names.length ? (
        <ul className="ct-names">
          {names.map((n) => <li key={n}><EntityLink kind="model" name={n} variant="tag" /></li>)}
        </ul>
      ) : (
        <p>None of this project's models is this identity.</p>
      )}
      {why && <div className="ct-add">{why}</div>}
    </div>
  );
}

// Addable reads what "Add to project" needs and hands it to the page. The vendors offered are the project's vendors
// whose own list has the identity now: a deleted vendor's listings stay on the server, so a listing counts only
// while its vendor is still one of the project's. Only someone who may change models mounts it, so a reader reads
// no listing.
function Addable({ id, children }: { id: string; children(a: Adding): ReactNode }) {
  const listings = useApi<ListingList>('/admin/v1/catalog/listings', { matched: 'true' });
  const objects = useObjects('vendor');
  const project = new Set((objects.data ?? []).map((o) => o.name));
  const vendors = (listings.data?.listings ?? []).filter((l) => l.model_id === id && !l.gone_since && project.has(l.vendor));
  const read = listings.data !== undefined && objects.data !== undefined;
  const failed = listings.error !== undefined || objects.error !== undefined;
  const why = failed ? <span className="ct-err">The vendors' lists could not be read. Reload the page to try again.</span>
    : read && !vendors.length ? <span>No vendor in this project lists <span className="mono">{id}</span>.</span> : undefined;
  return <>{children({ vendors, why })}</>;
}

export function IdentityPage({ id }: { id: string }) {
  const slash = id.indexOf('/');
  const lab = id.slice(0, slash);
  const model = id.slice(slash + 1);
  const valid = slash > 0 && model !== '';
  const r = useApi<CatalogModelDetail>(valid ? `/admin/v1/catalog/models/${encodeURIComponent(lab)}/${encodeURIComponent(model)}` : null);
  const mayAdd = can(useSession(), editRole('model'));
  // The vendors the open "Add to project" sheet offers; null while it is closed. The sheet is drawn here, beside
  // the scroll area: a sheet sits where it is drawn, and inside a card it would take the card's muted text.
  const [adding, setAdding] = useState<Listing[] | null>(null);
  const back = <Button href={href('catalog')}>All of the catalog</Button>;
  const d = r.data;
  // The page in each of its states, with what Add to project offers for someone who may add, and without it for
  // a reader. Every state is the header and then its body, so the header keeps its place while the identity loads.
  const page = (add?: Adding) => {
    let body: ReactNode = null;
    if (!valid) {
      body = (
        <EmptyState gone icon="book" title="Not a catalog identity" action={back}>
          A catalog model is &lt;lab&gt;/&lt;model&gt;, such as acme/swift-3.
        </EmptyState>
      );
    } else if (r.error) {
      body = <ErrorState error={r.error} onRetry={retryable(r.error) ? r.reload : undefined}>{back}</ErrorState>;
    } else if (d) {
      body = (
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
                <InProject names={d.registry_models ?? []} why={add?.why} />
              </Card>
            </div>
          </div>
        </div>
      );
    }
    return (
      <>
        <PageHeader
          icon="book"
          crumbs={[{ label: 'Catalog', href: href('catalog') }]}
          label={id}
          title={<span className="mono">{id}</span>}
          status={d && <StatusText status={d.model.status} />}
          actions={d && add && (
            <Button variant="primary" size="sm" disabled={!add.vendors.length} onClick={() => setAdding(add.vendors)}>Add to project</Button>
          )}
        />
        {body}
        {d && adding && <AddModelSheet id={d.model.id} vendors={adding} onClose={() => setAdding(null)} />}
      </>
    );
  };
  // The listings are read beside the identity, not after it, and only for an address that can be one.
  return mayAdd && valid ? <Addable id={d?.model.id ?? id}>{page}</Addable> : page();
}
