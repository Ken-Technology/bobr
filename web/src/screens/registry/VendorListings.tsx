// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The models a vendor lists, from GET /admin/v1/upstream/vendors/{name}/models: each id with where the project
// stands with it (new, in use, available, price changed, retiring, gone), its price and context at the vendor,
// and Add, which makes models of the ids picked in one all-or-none write, after a dry run shows what it makes, then
// says what Add made, with one undo for the models added together. For a vendor bobr does not list (not_listed),
// the card says why.
import { type ReactElement, type ReactNode, useState } from 'react';
import { api } from '../../api/client';
import type { components } from '../../api/schema';
import type { ModelSpec } from '../../api/types';
import { ago, count, dateShort, tokens } from '../../lib/format';
import { headerProblem } from '../../lib/objects';
import { useApi } from '../../lib/useApi';
import { can, useSession } from '../../session/session';
import { href, replaceHash, useRoute } from '../../shell/route';
import { type Column, DataTable } from '../../ui/DataTable';
import { EntityLink } from '../../ui/EntityLink';
import { Dialog, Select } from '../../ui/form';
import { Button, Card, CardHeader, EmptyState, ErrorState, Field, Pill, Segmented } from '../../ui/kit';
import { NoteField } from '../../ui/NoteField';
import { SetApplied } from '../../ui/SetApplied';
import { statusOf } from '../../ui/status';
import { StatusMark } from '../../ui/StatusIcon';
import { paramHref } from '../catalog/listOrder';
import { priceText } from './price';
import { type Registry, specOf } from './registry';

type S = components['schemas'];
export type Listed = S['VendorListedModel'];
type Added = S['AddVendorModelsResult'];

export const vendorModelsPath = (vendor: string) => `/admin/v1/upstream/vendors/${encodeURIComponent(vendor)}/models`;

// statusText is a listed id's state in the kit's words (ui/status.ts); one the kit does not know yet reads as the
// server wrote it.
export const statusText = (s: Listed['status']): string => statusOf(s).word;

// addable is an id a model can be made of: listed now, and no model sends it.
export const addable = (l: Listed): boolean => !l.model && l.status !== 'gone';

type Filter = 'all' | 'new' | 'unused' | 'used' | 'gone';
const FILTERS: { value: Filter; label: string }[] = [
  { value: 'all', label: 'All' }, { value: 'new', label: 'New' }, { value: 'unused', label: 'Not in this project' },
  { value: 'used', label: 'In this project' }, { value: 'gone', label: 'Gone' },
];
const SHOWS: Record<Filter, (l: Listed) => boolean> = {
  all: () => true, new: (l) => l.status === 'new', unused: addable, used: (l) => !!l.model, gone: (l) => l.status === 'gone',
};

// addedText is the toast after Add, worded as every add in the app is: "Added the model x.", and for several
// "Added 2 models: a, b.". A second sentence says how many have a price that was copied (or none at all) and so is
// not confirmed: that one is for the person to act on. That nothing uses a new model yet is what its page shows.
export function addedText(res: Omit<Added, 'change_set'>): string {
  const names = res.created.map((c) => c.name);
  const unsure = res.created.filter((c) => !c.price_confirmed).length;
  if (names.length === 1) return `Added the model ${names[0]}.${unsure ? ' Its price is not confirmed.' : ''}`;
  const head = `Added ${count(names.length)} models: ${names.join(', ')}.`;
  if (!unsure) return head;
  return `${head} ${unsure === 1 ? 'One has a price' : `${count(unsure)} have a price`} that is not confirmed.`;
}

// fromChoices is the project's models with a route entry at vendor, on any lane: a new model can copy one.
function fromChoices(r: Registry | undefined, vendor: string): string[] {
  return (r?.models ?? [])
    .filter((o) => (specOf<ModelSpec>(o).route ?? []).some((t) => (t.vendors ?? []).some((v) => v.vendor === vendor)))
    .map((o) => o.name)
    .sort();
}

const columns: Column<Listed>[] = [
  { key: 'id', header: 'Vendor id', mono: true, cell: (l) => l.id },
  // The model that sends the id: the kit's tag for a model, as every list names one.
  { key: 'model', header: 'In this project', cell: (l) => (l.model ? <EntityLink kind="model" name={l.model} variant="tag" /> : '-') },
  { key: 'price', header: 'Price at the vendor', cell: (l) => (l.price ? priceText([l.price]) : <span className="muted">Not known</span>) },
  { key: 'context', header: 'Context', align: 'right', hidePhone: true, cell: (l) => (l.context_window ? tokens(l.context_window) : '-') },
  { key: 'first', header: 'First seen', hidePhone: true, cell: (l) => dateShort(l.first_seen) },
  { key: 'state', header: 'State', cell: (l) => <StatusMark value={l.status} word /> },
];

// notListedText says why bobr does not list a vendor's models. Where the server's reason names catalog.list, it
// names the field a person sets in the app instead: Lister, under Catalog in the vendor's settings.
function notListedText(reason: string): string {
  if (reason.includes('catalog.list is off')) return "bobr does not list this vendor's models: Lister under Catalog in its settings is off.";
  if (reason.includes('catalog.list')) {
    return "This vendor's adapter cannot list its models. To list them, set Lister under Catalog in its settings to an adapter it serves, such as openai.";
  }
  return `bobr does not list this vendor's models: ${reason}.`;
}

// VendorListings is the vendor's own model list as bobr last read it. A person with the change role ticks ids
// and adds them as models; Add counts only the ticked ids that are listed now and that no model sends, and says
// what Add made, with one undo for the models added together. Another vendor's page starts with nothing ticked or
// said.
export function VendorListings({ vendor, r }: { vendor: string; r?: Registry }): ReactElement {
  return <Listings key={vendor} vendor={vendor} r={r} />;
}

function Listings({ vendor, r }: { vendor: string; r?: Registry }): ReactElement {
  const canAdd = can(useSession(), 'change');
  const list = useApi<S['VendorListedModelList']>(vendorModelsPath(vendor));
  // The Show switch is in the address (?show=new), so a reload, Back and a copied link keep it; All is no
  // parameter. It is a filter of the card, so it takes the place of the address, as a list's filters do.
  const asked = useRoute().query.get('show');
  const filter: Filter = FILTERS.find((f) => f.value === asked)?.value ?? 'all';
  const setFilter = (f: Filter) => replaceHash(paramHref(window.location.hash, 'show', f === 'all' ? undefined : f));
  const [picked, setPicked] = useState<Set<string>>(() => new Set());
  const [adding, setAdding] = useState<Listed[]>();
  const [done, setDone] = useState<Added>();
  const all = list.data?.models ?? [];
  const rows = all.filter(SHOWS[filter]);
  const toAdd = all.filter((l) => picked.has(l.id) && addable(l));
  const left = all.filter((l) => picked.has(l.id)).length - toAdd.length;
  const fresh = all.filter((l) => l.status === 'new').length;

  let body: ReactNode = null;
  if (list.error !== undefined) body = <ErrorState error={list.error} onRetry={list.reload} />;
  else if (list.data) {
    const at = list.data.listed_at;
    const read = at ? `Listed ${ago(at)}, ${fresh ? `${count(fresh)} new` : 'nothing new'} this week.` : 'bobr has not read a model list from this vendor yet.';
    // A card with no list says so as the page's other empty card does: the kit's state, with why and where bobr looks.
    body = all.length === 0 ? (
      <EmptyState className="sm" icon="model" title={at && !list.data.not_listed ? `${vendor} lists no models` : `No model list from ${vendor}`}
        action={<Button size="sm" href={href('upstream')}>Where bobr looks</Button>}>
        {list.data.not_listed ? notListedText(list.data.not_listed) : read}
      </EmptyState>
    ) : (
      <>
        <p className="rg-note">{list.data.not_listed ? notListedText(list.data.not_listed) : read}</p>
        {done && (
          <div className="rg-said">
            <SetApplied message={addedText(done)} result={done} onClose={() => setDone(undefined)}
              onUndone={() => { list.reload(); r?.reload(); }} />
          </div>
        )}
        {all.length > 0 && (
          <DataTable label={`Models ${vendor} lists`} rows={rows} rowKey={(l) => l.id} columns={columns}
            selected={canAdd ? picked : undefined} onSelect={canAdd ? setPicked : undefined}
            empty={(
              <EmptyState className="sm" icon="search" title="No listed model matches this filter"
                action={<Button size="sm" onClick={() => setFilter('all')}>Show all</Button>}>
                The rest of this vendor's list is under All.
              </EmptyState>
            )} />
        )}
        {canAdd && left > 0 && (
          <p className="rg-note rg-left">
            {left === 1 ? '1 picked is' : `${count(left)} picked are`} already in the project or gone: Add leaves {left === 1 ? 'it' : 'them'} out.
          </p>
        )}
      </>
    );
  }
  return (
    <Card className="rg-gap">
      <CardHeader className="rg-lh" title={`Models ${vendor} lists`}>
        {canAdd && toAdd.length > 0 && (
          <Button size="sm" icon="plus" onClick={() => setAdding(toAdd)}>Add {count(toAdd.length)} to project</Button>
        )}
        {all.length > 0 && <Segmented<Filter> label="Show" value={filter} options={FILTERS} onChange={setFilter} />}
      </CardHeader>
      {body}
      {adding && (
        <AddModelsDialog
          vendor={vendor}
          rows={adding}
          from={fromChoices(r, vendor)}
          onClose={() => setAdding(undefined)}
          onAdded={(res) => {
            setDone(res);
            setPicked(new Set());
            list.reload();
            r?.reload();
          }}
        />
      )}
    </Card>
  );
}

interface Entry { id: string; name: string; from: string }

// AddModelsDialog asks for each id's name and the model it copies, reviews the write as a dry run (what it would
// create, and which prices are not confirmed) under Review changes, the step's one label on this page, then sends
// it. A refusal shows the server's message.
function AddModelsDialog({ vendor, rows, from, onClose, onAdded }: {
  vendor: string; rows: Listed[]; from: string[]; onClose(): void; onAdded(res: Added): void;
}) {
  const [entries, setEntries] = useState<Entry[]>(() => rows.map((l) => ({ id: l.id, name: '', from: '' })));
  const [note, setNote] = useState('');
  const [noteError, setNoteError] = useState<string>();
  const [review, setReview] = useState<Added>();
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string>();
  const set = (i: number, over: Partial<Entry>) => {
    setReview(undefined);
    setEntries(entries.map((e, j) => (j === i ? { ...e, ...over } : e)));
  };
  const send = async (dryRun: boolean) => {
    if (busy) return;
    const reason = note.trim();
    const problem = reason ? headerProblem(reason) : undefined;
    setNoteError(problem);
    if (problem) return;
    setBusy(true);
    setError(undefined);
    const body = { models: entries.map((e) => ({ id: e.id, ...(e.name.trim() ? { name: e.name.trim() } : {}), ...(e.from ? { from: e.from } : {}) })) };
    try {
      const res = await api.send<Added>('POST', vendorModelsPath(vendor), body, { dryRun, reason: reason || undefined });
      if (dryRun) setReview(res);
      else {
        onAdded(res);
        onClose();
      }
    } catch (e) {
      setError(e instanceof Error ? e.message : 'Something went wrong.');
    } finally {
      setBusy(false);
    }
  };
  const many = rows.length > 1;
  const fromOptions = [{ value: '', label: 'Nothing: build it from the catalog' }, ...from.map((m) => ({ value: m, label: m }))];
  return (
    <Dialog
      title={many ? <>Add {count(rows.length)} models from <span className="mono">{vendor}</span></> : <>Add <span className="mono">{rows[0].id}</span> from <span className="mono">{vendor}</span></>}
      onClose={onClose}
      actions={
        <>
          <Button held={busy} onClick={review ? () => setReview(undefined) : onClose}>{review ? 'Back' : 'Cancel'}</Button>
          <Button variant="primary" held={busy} onClick={() => send(!review)}>
            {review ? (many ? `Add ${count(rows.length)} models` : 'Add model') : 'Review changes'}
          </Button>
        </>
      }
    >
      {review ? (
        <>
          <ul className="rg-add">
            {review.created.map((c) => (
              <li key={c.vendor_model}>
                <span className="mono">{c.name}</span>
                <span className="muted">calls <span className="mono">{c.vendor_model}</span></span>
                {!c.price_confirmed && (
                  <Pill tone="amber" title="Copied from another model, or none known: it is confirmed once a catalog lists a price">Price not confirmed</Pill>
                )}
              </li>
            ))}
          </ul>
          <p className="muted rg-add-note">Nothing uses a new model until someone picks it for an operation.</p>
        </>
      ) : (
        <>
          {entries.map((e, i) => (
            <fieldset key={e.id} className="rg-add-row">
              <legend className="mono">{e.id}</legend>
              <Field label="Name">
                <input className="input mono" aria-label={`Name for ${e.id}`} value={e.name} placeholder="Made from the id"
                  autoComplete="off" spellCheck={false} onChange={(ev) => set(i, { name: ev.target.value })} />
              </Field>
              <Field label="Copy from">
                <Select<string> aria-label={`Copy ${e.id} from`} value={e.from} options={fromOptions} onChange={(v) => set(i, { from: v })} />
              </Field>
            </fieldset>
          ))}
          <p className="muted rg-add-note">A copy keeps that model's route and types. Its price is copied too, and is not confirmed until a catalog lists one.</p>
          <NoteField value={note} error={noteError} onChange={(v) => { setNote(v); setNoteError(undefined); }} />
        </>
      )}
      {error && <div className="dlg-err" role="alert">{error}</div>}
    </Dialog>
  );
}
