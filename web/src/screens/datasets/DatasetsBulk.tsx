// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The datasets list's actions. A dataset is not a registry object: it renames through its own route (the shared
// rename drawer); one dataset deletes through DELETE /admin/v1/eval/datasets/{name}, and two or more through
// POST /admin/v1/eval/datasets/delete, all of them or none, as one change set; Edit description gives the ticked
// datasets one description through POST /admin/v1/eval/datasets/update. No dataset change is undone from history, so
// each drawer says how to go back. A labels dataset keeps its name and its description (the label queue writes it),
// and only an admin deletes one, as the server asks.
import { type ReactElement, useState } from 'react';
import { api } from '../../api/client';
import type { components } from '../../api/schema';
import type { Change } from '../../api/types';
import { type BulkResult, howMany, type SendOptions } from '../../lib/changeSets';
import { count } from '../../lib/format';
import { lookup } from '../../lib/lookup';
import { useObjects } from '../../lib/objects';
import type { ActionProps, ListAction } from '../../ui/BulkBar';
import { BulkDrawer } from '../../ui/BulkDrawer';
import { Field } from '../../ui/kit';
import { renameAction } from '../../ui/RenameDrawer';
import './datasets-bulk.css';

export type Dataset = components['schemas']['Dataset'];

// KIND_WORDS are a dataset's kinds as a person reads them, in sentence case, as every list writes a kind.
export const KIND_WORDS: Record<string, string> = { cases: 'Cases', labels: 'Labels' };
export const kindWord = (kind: string) => lookup(KIND_WORDS, kind) ?? kind;
type ChangeResult = components['schemas']['ChangeResult'];
type BatchResult = components['schemas']['DatasetBatchResult'];

const FOOTNOTE = 'Deleting cannot be undone: its cases close for good, and a new dataset of this name starts empty.';
const FOOTNOTE_MANY = 'Deleting cannot be undone: their cases close for good, and a new dataset of one of these names starts empty.';
const EDIT_FOOTNOTE = 'A dataset change has no undo: to put a description back, edit it again.';
const SHOWN = 12; // the drawers name this many datasets, then "and N more"

// sendDatasetDelete is the delete drawer's send: one DELETE, its one change in the kit's shape. A dataset
// delete is never a change set.
export function sendDatasetDelete(name: string): (o: SendOptions) => Promise<BulkResult> {
  return async ({ dryRun, reason, onBehalfOf }) => {
    const res = await api.send<ChangeResult>('DELETE', `/admin/v1/eval/datasets/${encodeURIComponent(name)}`, undefined, { dryRun, reason, onBehalfOf });
    return { change_set: null, changes: res.change ? [res.change] : [] };
  };
}

// sendDatasets is a batch drawer's send: one POST to /admin/v1/eval/datasets/<route>, all of them or none. The
// drawer's options go to api.send whole, so the dry run, the note and the person a change key writes for (once the
// drawer sends one) all reach the server.
function sendDatasets(route: 'delete' | 'update', body: { names: string[]; description?: string }): (o: SendOptions) => Promise<BulkResult> {
  return (o) => api.send<BatchResult>('POST', `/admin/v1/eval/datasets/${route}`, body, o);
}

function Names({ names }: { names: string[] }) {
  return <>{names.map((n, i) => <span key={n}>{i > 0 && ', '}<span className="mono">{n}</span></span>)}</>;
}

// casesText is a dataset's cases with its sides: "10 cases (7 dev, 3 held out)".
const casesText = (d: { cases: number; dev: number; holdout: number }) =>
  `${howMany(d.cases, 'case')} (${count(d.dev)} dev, ${count(d.holdout)} held out)`;

// quote is a description in a review line, cut at 60 characters, a backtick written as ' so it is never drawn as a name.
const quote = (s: string) => `"${(s.length > 60 ? `${s.slice(0, 60)}...` : s).replace(/`/g, "'")}"`;

interface Snapshot { description?: string; cases?: number; dev?: number; holdout?: number }
const snapshotOf = (v: unknown): Snapshot | undefined =>
  (typeof v === 'object' && v !== null && !Array.isArray(v) ? (v as Snapshot) : undefined);

// datasetLines says a dataset's change in the review from its change row, which holds its settings and counts and
// never case text: a delete with the cases that close with it; a description set, changed or cleared.
export function datasetLines(c: Change): string[] | undefined {
  const b = snapshotOf(c.before);
  if (c.kind !== 'dataset' || !b) return undefined;
  const a = snapshotOf(c.after);
  if (!a) {
    const n = b.cases ?? 0;
    if (!n) return ['Deleted the dataset.', 'It has no cases.'];
    return ['Deleted the dataset.', `Its ${casesText({ cases: n, dev: b.dev ?? 0, holdout: b.holdout ?? 0 })} ${n === 1 ? 'closes' : 'close'} for good.`];
  }
  const [was, now] = [b.description ?? '', a.description ?? ''];
  if (was === now) return undefined;
  if (!now) return [`Cleared the description (was ${quote(was)}).`];
  return [was ? `Changed the description to ${quote(now)} (was ${quote(was)}).` : `Set the description to ${quote(now)}.`];
}

// DeleteDatasetDrawer deletes the ticked datasets, all of them or none: one through its own route, two or more in one
// change set. Nothing on the server checks suites, so the drawer names the suites that still name one of them: their
// runs fail once it is gone.
export function DeleteDatasetDrawer({ picked, onClose, onApplied }: ActionProps<Dataset>): ReactElement {
  const one = picked.length === 1 ? picked[0] : undefined;
  const names = picked.map((d) => d.name);
  const suites = useObjects('suite');
  const users = (suites.data ?? []).filter((s) => names.includes((s.spec as unknown as { dataset?: string }).dataset ?? '')).map((s) => s.name).sort();
  const noun = one ? one.name : howMany(picked.length, 'dataset');
  return (
    <BulkDrawer title={one ? 'Delete dataset' : 'Delete'} noun={noun} danger footnote={one ? FOOTNOTE : FOOTNOTE_MANY}
      describe={datasetLines}
      send={one ? sendDatasetDelete(one.name) : sendDatasets('delete', { names })}
      applyLabel={(n) => (one ? 'Delete dataset' : `Delete ${howMany(n, 'dataset')}`)}
      onClose={onClose}
      onApplied={(res) => onApplied(res, one ? `Deleted the dataset ${one.name}.` : `Deleted ${howMany(res.changes.length, 'dataset')}.`)}>
      {one ? (
        <p className="dsb-p">Deletes <span className="mono">{one.name}</span> and its {casesText(one)}.</p>
      ) : (
        <div className="dsb-list">
          <p className="dsb-p">Deletes {noun} and every case they hold:</p>
          <ul>
            {picked.slice(0, SHOWN).map((d) => (
              <li key={d.name}><span className="mono">{d.name}</span> <span className="muted">{casesText(d)}</span></li>
            ))}
          </ul>
          {picked.length > SHOWN && <p className="muted">and {count(picked.length - SHOWN)} more</p>}
        </div>
      )}
      {users.length > 0 && (
        <p className="dsb-warn">Suites that name {one ? 'it' : 'one of them'}: <Names names={users} />. Their runs fail until each names another dataset.</p>
      )}
    </BulkDrawer>
  );
}

// EditDescriptionDrawer gives the ticked datasets one description; an empty one clears it. A dataset that has it
// already is left as is, and the review names it. One ticked dataset starts from its own description.
export function EditDescriptionDrawer({ picked, onClose, onApplied }: ActionProps<Dataset>): ReactElement {
  const [text, setText] = useState(picked.length === 1 ? picked[0].description ?? '' : '');
  const description = text.trim();
  const noun = picked.length === 1 ? picked[0].name : howMany(picked.length, 'dataset');
  return (
    <BulkDrawer title="Edit description" noun={noun} describe={datasetLines} footnote={EDIT_FOOTNOTE}
      send={sendDatasets('update', { names: picked.map((d) => d.name), description })}
      onClose={onClose}
      onApplied={(res) => onApplied(res, `${description ? 'Set' : 'Cleared'} the description of ${howMany(res.changes.length, 'dataset')}.`)}>
      <div className="dsb-list">
        <p className="dsb-lbl">Now</p>
        <ul>
          {picked.slice(0, SHOWN).map((d) => (
            <li key={d.name}><span className="mono">{d.name}</span> <span className="muted">{d.description || 'No description'}</span></li>
          ))}
        </ul>
        {picked.length > SHOWN && <p className="muted">and {count(picked.length - SHOWN)} more</p>}
      </div>
      <Field label="Description" hint="What the cases are, in a line. Every ticked dataset gets this one; empty clears it.">
        <input className="input" value={text} onChange={(e) => setText(e.target.value)} autoComplete="off" />
      </Field>
    </BulkDrawer>
  );
}

// datasetActions is the datasets list's bar, in this order. Edit description and Delete take many datasets.
export function datasetActions({ admin }: { admin: boolean }): ListAction<Dataset>[] {
  const one = (picked: Dataset[]) => (picked.length === 1 ? undefined : 'One dataset at a time');
  return [
    {
      key: 'edit', label: 'Edit description', Drawer: EditDescriptionDrawer,
      why: (picked) => (picked.some((d) => d.kind === 'labels') ? 'A labels dataset is written only by the label queue' : undefined),
    },
    {
      ...renameAction<Dataset>({ target: (d) => ({ kind: 'dataset', name: d.name }), oneAtATime: true }),
      why: (picked) => one(picked) ?? (picked[0].kind === 'labels' ? 'A labels dataset keeps its name, which is how its rubric finds it' : undefined),
    },
    {
      key: 'delete', label: 'Delete', icon: 'trash', danger: true,
      why: (picked) => (!admin && picked.some((d) => d.kind === 'labels') ? 'Only an admin deletes a labels dataset' : undefined),
      Drawer: DeleteDatasetDrawer,
    },
  ];
}
