// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// EvalActions are the trace and session views' two ways into evals: add the trace (or the session's traces)
// to a dataset of the same subject through the audited from-traces route, or send it to the label queue of a
// rubric of the same subject. Each is a button with a popover under it that lists the datasets or the rubrics;
// the list is read only once the popover opens, and one that cannot be read says why there, with a way to try
// again. A pick that worked closes the popover and says its answer in a toast; the API's error stays in the
// popover. Both are off on anything sensitive: no dataset or label keeps its text.
import { type ReactNode, useState } from 'react';
import { api } from '../../api/client';
import type { components } from '../../api/schema';
import type { ApiObject } from '../../api/types';
import { count } from '../../lib/format';
import { useApi } from '../../lib/useApi';
import { Button, ErrorState, Icon, type IconName } from '../../ui/kit';
import { Popover, type PopoverButton } from '../../ui/Popover';
import { toast } from '../../ui/Toast';

type S = components['schemas'];
type Subject = 'trace' | 'session';
type Choice = { name: string; note?: string };

const DATASETS = '/admin/v1/eval/datasets';
const RUBRICS = '/admin/v1/objects/rubric';

// Choices are a pick's rows, inside its popover: act runs on the one pressed. A pick that worked closes the
// popover and says its answer in a toast; the API's error stays here, under the rows. While the list is read
// the popover holds a loading box; a list that cannot be read (failed) says why in its place, with "Try again"
// (retry).
function Choices({ choices, failed, retry, empty, act, close }: {
  choices?: Choice[]; failed?: unknown; retry(): void; empty: string; act(name: string): Promise<string>; close(): void;
}) {
  const [state, setState] = useState<{ busy?: boolean; error?: unknown }>({});
  const run = async (name: string) => {
    setState({ busy: true });
    try {
      const done = await act(name);
      close();
      toast(done);
    } catch (error) {
      setState({ error });
    }
  };
  return (
    <>
      {!choices && failed === undefined && <div className="ev-wait" aria-busy="true" aria-label="Loading" />}
      {/* The small form: the popover is a menu's size. */}
      {!choices && failed !== undefined && <ErrorState className="sm" role="alert" error={failed} onRetry={retry} />}
      {choices && !choices.length && <p className="muted ev-none">{empty}</p>}
      {choices?.map((c) => (
        <button key={c.name} type="button" className="menu-row" disabled={state.busy} onClick={() => void run(c.name)}>
          <span className="mono pop-t">{c.name}</span>
          {c.note && <span className="muted">{c.note}</span>}
        </button>
      ))}
      {state.error !== undefined && <ErrorState className="sm" error={state.error} />}
    </>
  );
}

function DatasetPick({ subject, traceIds, name, close }: { subject: Subject; traceIds: string[]; name: string; close(): void }) {
  const list = useApi<S['DatasetList']>(DATASETS);
  // A labels dataset of the subject is left out: from-traces adds only to a cases dataset.
  const choices = list.data?.datasets.filter((d) => d.subject === subject && d.kind !== 'labels').map((d) => ({ name: d.name, note: `${d.cases} cases` }));
  const act = async (dataset: string) => {
    const c = await api.send<S['TraceCaseCounts']>('POST', `${DATASETS}/${encodeURIComponent(dataset)}/from-traces`,
      { trace_ids: traceIds } satisfies S['TraceCaseSource'], { reason: `add ${subject} ${name} from the app` });
    const skipped = Object.entries(c.skipped ?? {}).map(([why, n]) => `, ${count(n)} skipped (${why.replace(/_/g, ' ')})`).join('');
    return `Added ${count(c.added)} to ${dataset}. ${count(c.changed)} changed, ${count(c.unchanged)} unchanged${skipped}.`;
  };
  return (
    <Choices choices={choices} failed={list.error} retry={list.reload} act={act} close={close}
      empty={`No ${subject} datasets yet: bobr dataset create <name> --subject ${subject}`} />
  );
}

function RubricPick({ subject, traceIds, close }: { subject: Subject; traceIds: string[]; close(): void }) {
  const list = useApi<ApiObject[]>(RUBRICS);
  const choices = list.data?.filter((o) => (o.spec as { subject?: string }).subject === subject).map((o) => ({ name: o.name }));
  const act = async (rubric: string) => {
    const r = await api.send<S['EnqueueLabelsResult']>('POST', '/admin/v1/eval/labels/enqueue',
      { rubric, traces: { trace_ids: traceIds } } satisfies S['EnqueueLabelsRequest']);
    if (r.added > 0) return `Queued ${count(r.added)} ${r.added === 1 ? 'trace' : 'traces'} for ${rubric}.`;
    return r.duplicates > 0 ? `Queued nothing for ${rubric}: it is already in the queue.` : `Queued nothing for ${rubric}: it was skipped.`;
  };
  return <Choices choices={choices} failed={list.error} retry={list.reload} act={act} close={close} empty={`No ${subject} rubrics yet`} />;
}

// Action is one of the two buttons and the popover under it. A sensitive trace turns the button off.
function Action({ label, icon, off, children }: { label: string; icon: IconName; off?: string; children(close: () => void): ReactNode }) {
  return (
    <Popover label={label} role="dialog" align="end" className="ev-pop"
      button={(b: PopoverButton) => (
        <Button {...b} size="sm" icon={icon} disabled={!!off} title={off} aria-label={label}>
          <span className="hide-phone">{label}</span>
        </Button>
      )}>
      {children}
    </Popover>
  );
}

export function EvalActions({ subject, traceIds, sensitive, name }: { subject: Subject; traceIds: string[]; sensitive: boolean; name: string }) {
  const why = sensitive ? `Sensitive ${subject}: no dataset or label keeps its text` : undefined;
  return (
    <>
      {why && (
        // The sentence is the note's name, so a screen reader says it where only the short form is drawn.
        <span className="muted ev-why" role="note" aria-label={why} title={why}>
          <Icon name="lock" size={14} /> <span className="ev-why-l">{why}</span><span className="ev-why-s">Sensitive</span>
        </span>
      )}
      <Action label={`Add ${subject} to dataset`} icon="layers" off={why}>
        {(close) => <DatasetPick subject={subject} traceIds={traceIds} name={name || traceIds[0]} close={close} />}
      </Action>
      <Action label="Send to labels" icon="label" off={why}>
        {(close) => <RubricPick subject={subject} traceIds={traceIds} close={close} />}
      </Action>
    </>
  );
}
