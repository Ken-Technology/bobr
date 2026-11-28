// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// EvalActions are the trace and session views' two ways into evals: add the trace (or the session's traces)
// to a dataset of the same subject through the audited from-traces route, or send it to the label queue of a
// rubric of the same subject. Both are off on anything sensitive: no dataset or label keeps its text.
import { useState } from 'react';
import { api } from '../../api/client';
import type { components } from '../../api/schema';
import type { ApiObject } from '../../api/types';
import { useApi } from '../../lib/useApi';
import { Button, ErrorState, Icon, Panel } from '../../ui/kit';

type S = components['schemas'];
type Subject = 'trace' | 'session';
type Choice = { name: string; note?: string };

const DATASETS = '/admin/v1/eval/datasets';
const RUBRICS = '/admin/v1/objects/rubric';

// Pick is a panel that lists the choices and runs act on the one picked, showing its answer or the API's error.
function Pick({ title, choices, empty, act, onClose }: {
  title: string; choices?: Choice[]; empty: string; act(name: string): Promise<string>; onClose(): void;
}) {
  const [state, setState] = useState<{ busy?: boolean; done?: string; error?: unknown }>({});
  const run = async (name: string) => {
    setState({ busy: true });
    try {
      setState({ done: await act(name) });
    } catch (error) {
      setState({ error });
    }
  };
  return (
    <Panel title={title} onClose={onClose}>
      {!choices && <div aria-busy="true" aria-label="Loading" />}
      {choices && !choices.length && <p className="muted">{empty}</p>}
      {choices?.map((c) => (
        <button key={c.name} type="button" className="menu-row" disabled={state.busy} onClick={() => void run(c.name)}>
          <span className="mono">{c.name}</span>
          {c.note && <span className="muted">{c.note}</span>}
        </button>
      ))}
      {state.done && <p role="status">{state.done}</p>}
      {state.error !== undefined && <ErrorState error={state.error} />}
    </Panel>
  );
}

function DatasetPick({ subject, traceIds, name, onClose }: { subject: Subject; traceIds: string[]; name: string; onClose(): void }) {
  const list = useApi<S['DatasetList']>(DATASETS);
  // A labels dataset of the subject is left out: from-traces adds only to a cases dataset.
  const choices = list.data?.datasets.filter((d) => d.subject === subject && d.kind !== 'labels').map((d) => ({ name: d.name, note: `${d.cases} cases` }));
  const act = async (dataset: string) => {
    const c = await api.send<S['TraceCaseCounts']>('POST', `${DATASETS}/${encodeURIComponent(dataset)}/from-traces`,
      { trace_ids: traceIds } satisfies S['TraceCaseSource'], { reason: `add ${subject} ${name} from the app` });
    const skipped = Object.entries(c.skipped ?? {}).map(([why, n]) => `, skipped: ${why} ${n}`).join('');
    return `Added ${c.added}, changed ${c.changed}, unchanged ${c.unchanged}${skipped}`;
  };
  return (
    <Pick title={`Add ${subject} to dataset`} choices={choices} act={act} onClose={onClose}
      empty={`No ${subject} datasets yet: bobr dataset create <name> --subject ${subject}`} />
  );
}

function RubricPick({ subject, traceIds, onClose }: { subject: Subject; traceIds: string[]; onClose(): void }) {
  const list = useApi<ApiObject[]>(RUBRICS);
  const choices = list.data?.filter((o) => (o.spec as { subject?: string }).subject === subject).map((o) => ({ name: o.name }));
  const act = async (rubric: string) => {
    const r = await api.send<S['EnqueueLabelsResult']>('POST', '/admin/v1/eval/labels/enqueue',
      { rubric, traces: { trace_ids: traceIds } } satisfies S['EnqueueLabelsRequest']);
    return r.added > 0 ? 'Queued' : r.duplicates > 0 ? 'Already queued' : 'Skipped';
  };
  return <Pick title="Send to labels" choices={choices} act={act} onClose={onClose} empty={`No ${subject} rubrics yet`} />;
}

export function EvalActions({ subject, traceIds, sensitive, name }: { subject: Subject; traceIds: string[]; sensitive: boolean; name: string }) {
  const [open, setOpen] = useState<'dataset' | 'labels' | null>(null);
  const why = sensitive ? `Sensitive ${subject}: no dataset or label keeps its text` : undefined;
  const close = () => setOpen(null);
  return (
    <>
      {why && (
        <span className="muted ev-why" title={why}>
          <Icon name="lock" size={14} /> <span className="hide-phone">{why}</span><span className="only-phone">Sensitive</span>
        </span>
      )}
      <Button size="sm" icon="layers" disabled={sensitive} title={why} aria-label={`Add ${subject} to dataset`} onClick={() => setOpen('dataset')}>
        <span className="hide-phone">{`Add ${subject} to dataset`}</span>
      </Button>
      <Button size="sm" icon="label" disabled={sensitive} title={why} aria-label="Send to labels" onClick={() => setOpen('labels')}>
        <span className="hide-phone">Send to labels</span>
      </Button>
      {open === 'dataset' && <DatasetPick subject={subject} traceIds={traceIds} name={name || traceIds[0]} onClose={close} />}
      {open === 'labels' && <RubricPick subject={subject} traceIds={traceIds} onClose={close} />}
    </>
  );
}
