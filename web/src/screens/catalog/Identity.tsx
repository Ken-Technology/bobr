// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// One catalog identity: its facts, every vendor's offer of it side by side, its family in release
// order, and the project's models that are it. Its header holds the status, a line of facts (its family, when it
// was released, its context window) and, for someone who may change models, "Add to project", the page's one
// filled button, which opens a sheet.
import { type ReactNode, useState } from 'react';
import { ApiError } from '../../api/client';
import { NONE, tokens } from '../../lib/format';
import { editRole, useObjects } from '../../lib/objects';
import { useApi } from '../../lib/useApi';
import { can, useSession } from '../../session/session';
import { href } from '../../shell/route';
import { Chip } from '../../ui/Chip';
import { type Column, DataTable } from '../../ui/DataTable';
import { EntityLink } from '../../ui/EntityLink';
import { filterHref } from '../../ui/filter';
import { Button, Card, CardHeader, EmptyState, ErrorState, PageHeader, Pill } from '../../ui/kit';
import { KeyValues } from '../../ui/ValueRows';
import { AddModelSheet } from './AddModel';
import { dayText, fromWord, identityHref, notBuilt, priceCell, retryable } from './catalog';
import { StatusText } from './Catalog';
import type { CatalogModel, CatalogModelDetail, Listing, ListingList, Offer } from './types';

// none is the dash every empty value shows (the table's own, for a value outside one).
const none = <span className="none">{NONE}</span>;
const size = (n?: number): ReactNode => (n ? tokens(n) : none);
const list = (xs?: string[]): ReactNode => (xs?.length ? xs.join(', ') : none);
// day is a stored day as the app writes a date, the stored one in its hover.
const day = (d?: string): ReactNode => (d ? <span title={d}>{dayText(d)}</span> : none);
// fact is one chip of the header's line of facts: what it is in grey, then its value.
const fact = (label: string, value: ReactNode, title?: string) => <Chip title={title}><span className="faint">{label}</span>{value}</Chip>;
// familyHref is the catalog filtered by a catalog family, where every link to one goes.
const familyHref = (family: string) => filterHref('catalog', { family });

// webLink reports whether a fetched URL may be a link: only http and https, never javascript: or data:.
const webLink = (url?: string) => !!url && /^https?:\/\//i.test(url);

// Facts is an identity's facts in a card, titled "Facts" unless title says otherwise; children sit under them.
// With wide (the identity's own page, where the card has the page's width) they are the kit's key and value rows,
// two lists side by side. A model's page draws the card too, as its Catalog facts card in half the page: there
// they stay a grid of small labelled values, styled by that screen (registry.css), whose own .kv rules reach the
// kit's rows under its root.
export function Facts({ m, title = 'Facts', wide, children }: { m: CatalogModel; title?: string; wide?: boolean; children?: ReactNode }) {
  const facts: [string, ReactNode][] = [
    ['Lab', <span className="mono">{m.lab}</span>],
    ['Family', m.family ? <a className="ent mono" href={familyHref(m.family)}>{m.family}</a> : none],
    ['Released', day(m.release_date)],
    ['Knowledge cutoff', day(m.knowledge_cutoff)],
    ['Status', <span className="ct-st"><StatusText status={m.status} /></span>],
    ['Open weights', m.open_weights ? 'Yes' : 'No'],
    ['Input modalities', list(m.input_modalities)],
    ['Output modalities', list(m.output_modalities)],
    ['Context window', size(m.context_window)],
    ['Max input', size(m.max_input)],
    ['Max output', size(m.max_output)],
    ['Source', m.source ? fromWord(m.source) : none],
  ];
  const half = Math.ceil(facts.length / 2);
  return (
    <Card>
      <CardHeader title={title} />
      {wide ? (
        <div className="ct-kv2">
          <KeyValues plain rows={facts.slice(0, half)} />
          <KeyValues plain rows={facts.slice(half)} />
        </div>
      ) : (
        <dl className="ct-facts">
          {facts.map(([label, value]) => (
            <div key={label}>
              <dt>{label}</dt>
              <dd>{value}</dd>
            </div>
          ))}
        </dl>
      )}
      {children}
    </Card>
  );
}

// retires is when an offer retires and what follows it: "Dec 14, successor acme/swift-3". The day is the first
// line and the successor the second, on one line with an ellipsis where the column is narrow and all of it on the
// hover with the day as stored, the way the shared table cuts a long cell: the ten columns then fit the card at
// 1280px.
function retires(o: Offer): ReactNode {
  if (!o.retires_at) return undefined;
  if (!o.successor) return <span title={o.retires_at}>{dayText(o.retires_at)}</span>;
  return (
    <span className="ct-ret" title={`${o.retires_at}, successor ${o.successor}`}>
      <span>{dayText(o.retires_at)}, </span>
      <span className="ct-cut">successor {o.successor}</span>
    </span>
  );
}

// The offers' columns, for the kit's table: its tinted header, its dash for a value an offer does not have, and
// on a phone its row, the provider and the status on the first line and every other value under them with its
// label. An empty cell gives the table nothing, so it draws the dash.
const OFFER_COLUMNS: Column<Offer>[] = [
  {
    key: 'provider', header: 'Provider', phone: 'title',
    cell: (o) => (webLink(o.source_url) ? <a className="ent" href={o.source_url} target="_blank" rel="noreferrer">{o.provider}</a> : o.provider),
  },
  { key: 'id', header: 'Id', mono: true, phone: 'line', cell: (o) => o.provider_model },
  { key: 'input', header: 'Input', align: 'right', phone: 'line', cell: (o) => priceCell(o.price?.input) },
  { key: 'output', header: 'Output', align: 'right', phone: 'line', cell: (o) => priceCell(o.price?.output) },
  { key: 'cache', header: 'Cache', align: 'right', phone: 'line', cell: (o) => priceCell(o.price?.cache_read) },
  { key: 'context', header: 'Context', align: 'right', phone: 'line', cell: (o) => (o.context_window ? tokens(o.context_window) : undefined) },
  { key: 'thinking', header: 'Thinking', phone: 'line', cell: (o) => o.capabilities?.thinking_levels?.join(', ') },
  { key: 'status', header: 'Status', phone: 'end', cell: (o) => (o.status ? <span className="ct-st"><StatusText status={o.status} /></span> : undefined) },
  { key: 'retires', header: 'Retires', phone: 'line', cell: retires },
  { key: 'linked', header: 'Linked by', phone: 'line', cell: (o) => (o.linked_by ? fromWord(o.linked_by) : undefined) },
];

// Offers is the kit's table, one row per offer.
function Offers({ offers }: { offers: Offer[] }) {
  if (!offers.length) {
    return (
      <EmptyState className="sm" icon="vendor" title="No offers" action={<Button size="sm" href={href('upstream')}>Open Upstream changes</Button>}>
        No vendor offers this model in the catalog.
      </EmptyState>
    );
  }
  return <DataTable label="Offers" rows={offers} columns={OFFER_COLUMNS} rowKey={(o) => `${o.provider}/${o.provider_model}`} />;
}

function Timeline({ id, members }: { id: string; members: CatalogModel[] }) {
  if (!members.length) return <p className="ct-note">Not part of a family.</p>;
  return (
    <ol className="ct-tl" aria-label="Family timeline">
      {members.map((m) => {
        const here = m.id === id;
        return (
          <li key={m.id} aria-current={here ? 'true' : undefined} className={here ? 'on' : undefined}>
            <span className="muted ct-date">{day(m.release_date)}</span>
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

// Adding is what "Add to project" can offer: the project's vendors that list the identity now, none when the
// lists were read and no vendor of the project has it, and failed when they could not be read.
interface Adding { vendors: Listing[]; none?: boolean; failed?: boolean }

// InProject is the project's models that are this identity, each a tag that opens the model. Each of its two lists
// says that it is empty as the kit's small empty state does: a title, a sentence and the next step. With no model,
// the step is the header's "Add to project" for someone it is offered to (onAdd opens its sheet; it has a name of
// its own, so the page has one button of each name), and nothing for a reader. With no vendor of the project that lists the identity, nothing can be added, so one state says that and
// leads to Vendors, under the models when there are some.
function InProject({ id, names, add, onAdd }: { id: string; names: string[]; add?: Adding; onAdd(): void }) {
  const mono = <span className="mono">{id}</span>;
  return (
    <>
      {names.length > 0 && (
        <ul className="ct-names">
          {names.map((n) => <li key={n}><EntityLink kind="model" name={n} variant="tag" /></li>)}
        </ul>
      )}
      {!names.length && !add?.none && (
        <EmptyState
          className="sm" icon="model" title="Not in this project"
          action={add && !add.failed && <Button size="sm" icon="plus" disabled={!add.vendors.length} onClick={onAdd}>Add it to the project</Button>}
        >
          The project's models that are {mono} are listed here.
        </EmptyState>
      )}
      {add?.none && (
        <EmptyState
          className={names.length ? 'sm ct-under' : 'sm'} icon="vendor" title={`No vendor of this project lists ${id}`}
          action={<Button size="sm" href={href('vendors')}>Open Vendors</Button>}
        >
          {!names.length && "None of this project's models is this identity. "}Add to project needs a vendor of this project that lists it.
        </EmptyState>
      )}
      {add?.failed && (
        <div className="ct-note"><span className="field-err" role="alert">The vendors' lists could not be read. Reload the page to try again.</span></div>
      )}
    </>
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
  return <>{children({ vendors, failed, none: !failed && read && !vendors.length })}</>;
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
    } else if (r.error instanceof ApiError && r.error.status === 404 && !notBuilt(r.error)) {
      // As every page says an object that is not there: a title with no period, one sentence, and the way back.
      body = (
        <EmptyState gone icon="book" title={`No catalog model named ${id}`} action={back}>
          The catalog does not list it, or the address is mistyped.
        </EmptyState>
      );
    } else if (r.error) {
      body = <ErrorState error={r.error} onRetry={retryable(r.error) ? r.reload : undefined}>{back}</ErrorState>;
    } else if (d) {
      body = (
        <div className="scroll">
          <div className="content ct-stack">
            <Facts m={d.model} wide />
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
                <InProject id={d.model.id} names={d.registry_models ?? []} add={add} onAdd={() => add && setAdding(add.vendors)} />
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
          facts={d && (d.model.family || d.model.release_date || d.model.context_window) ? (
            <>
              {d.model.family && (
                <Chip outline mono icon="book" href={familyHref(d.model.family)} aria-label={`Catalog family ${d.model.family}`}>{d.model.family}</Chip>
              )}
              {d.model.release_date && fact('Released', dayText(d.model.release_date), d.model.release_date)}
              {d.model.context_window ? fact('Context', tokens(d.model.context_window)) : null}
            </>
          ) : undefined}
          actions={d && add && (
            <Button variant="primary" size="sm" icon="plus" disabled={!add.vendors.length} onClick={() => setAdding(add.vendors)}>Add to project</Button>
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
