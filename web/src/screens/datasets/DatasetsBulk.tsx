// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The datasets list's actions. A dataset is not a registry object: it renames through its own route (the shared
// rename drawer) and deletes through DELETE /admin/v1/eval/datasets/{name}, one dataset at a time, never in a
// change set. A labels dataset keeps its name, labels.<rubric>, and only an admin deletes one, as the server asks.
import type { ReactElement } from 'react';
import { api } from '../../api/client';
import type { components } from '../../api/schema';
import { type BulkResult, howMany, type SendOptions } from '../../lib/changeSets';
import { count } from '../../lib/format';
import { useObjects } from '../../lib/objects';
import type { ActionProps, ListAction } from '../../ui/BulkBar';
import { BulkDrawer } from '../../ui/BulkDrawer';
import { renameAction } from '../../ui/RenameDrawer';
import './datasets-bulk.css';

export type Dataset = components['schemas']['Dataset'];
type ChangeResult = components['schemas']['ChangeResult'];

const FOOTNOTE = 'Deleting cannot be undone: its cases close for good, and a new dataset of this name starts empty.';

// sendDatasetDelete is the delete drawer's send: one DELETE, its one change in the kit's shape. A dataset
// delete is never a change set.
export function sendDatasetDelete(name: string): (o: SendOptions) => Promise<BulkResult> {
  return async ({ dryRun, reason, onBehalfOf }) => {
    const res = await api.send<ChangeResult>('DELETE', `/admin/v1/eval/datasets/${encodeURIComponent(name)}`, undefined, { dryRun, reason, onBehalfOf });
    return { change_set: null, changes: res.change ? [res.change] : [] };
  };
}

function Names({ names }: { names: string[] }) {
  return <>{names.map((n, i) => <span key={n}>{i > 0 && ', '}<span className="mono">{n}</span></span>)}</>;
}

// DeleteDatasetDrawer deletes the one picked dataset. Nothing on the server checks suites, so the drawer names
// the suites that still name the dataset: their runs fail once it is gone.
export function DeleteDatasetDrawer({ picked, onClose, onApplied }: ActionProps<Dataset>): ReactElement {
  const d = picked[0];
  const suites = useObjects('suite');
  const users = (suites.data ?? []).filter((s) => (s.spec as unknown as { dataset?: string }).dataset === d.name).map((s) => s.name).sort();
  return (
    <BulkDrawer title="Delete dataset" noun={d.name} danger footnote={FOOTNOTE}
      send={sendDatasetDelete(d.name)}
      applyLabel={() => 'Delete dataset'}
      onClose={onClose}
      onApplied={(res) => onApplied(res, `Deleted dataset \`${d.name}\`.`)}>
      <p className="dsb-p">
        Deletes <span className="mono">{d.name}</span> and its {howMany(d.cases, 'case')} ({count(d.dev)} dev, {count(d.holdout)} held out).
      </p>
      {users.length > 0 && (
        <p className="dsb-warn">Suites that name it: <Names names={users} />. Their runs fail until each names another dataset.</p>
      )}
    </BulkDrawer>
  );
}

// datasetActions is the datasets list's bar. Both actions take one dataset.
export function datasetActions({ admin }: { admin: boolean }): ListAction<Dataset>[] {
  const one = (picked: Dataset[]) => (picked.length === 1 ? undefined : 'One dataset at a time');
  return [
    {
      ...renameAction<Dataset>({ target: (d) => ({ kind: 'dataset', name: d.name }) }),
      why: (picked) => one(picked) ?? (picked[0].kind === 'labels' ? 'A labels dataset keeps its name, which is how its rubric finds it' : undefined),
    },
    {
      key: 'delete', label: 'Delete', icon: 'trash', danger: true,
      why: (picked) => one(picked) ?? (picked[0].kind === 'labels' && !admin ? 'Only an admin deletes a labels dataset' : undefined),
      Drawer: DeleteDatasetDrawer,
    },
  ];
}
