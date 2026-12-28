// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// EvalActions are the trace and session views' two ways into evals: add the trace (or the session's traces)
// to a dataset of the same subject through the audited from-traces route, or send it to the label queue of a
// rubric of the same subject. Each is a button with a popover under it that lists the datasets or the rubrics;
// the list is read only once the popover opens, and one that cannot be read says why there, with a way to try
// again. A pick that worked closes the popover and says its answer in a toast; the API's error stays in the
// popover. Neither is offered on anything sensitive: no dataset or label takes it, so the buttons could do
// nothing, and a button that can do nothing is not drawn. The page says why with a "Sensitive" chip (EvalReason):
// a trace's in its line of totals, a session's after its status. Nor are they offered to a role under change:
// both routes need it, as the other eval buttons' do, and the server would refuse the pick.
import { type ReactElement, type ReactNode, useState } from 'react';
import { api } from '../../api/client';
import type { components } from '../../api/schema';
import type { ApiObject } from '../../api/types';
import { count } from '../../lib/format';
import { useApi } from '../../lib/useApi';
import { can, useSession } from '../../session/session';
import { Button, ErrorState, type IconName } from '../../ui/kit';
import { Popover, type PopoverButton } from '../../ui/Popover';
import { countText } from '../../ui/listTools';
import { toast } from '../../ui/Toast';
import { TraceFlag } from './TraceBody';

type S = components['schemas'];
type Subject = 'trace' | 'session';
type Choice = { name: string; note?: string };

const DATASETS = '/admin/v1/eval/datasets';
// cases is a count of cases in words, by the kit's noun pair: "1 case", "3 cases".
const cases = (n: number) => countText(n, n, 'cases');
const RUBRICS = '/admin/v1/objects/rubric';

// Choices are a pick's rows, inside its popover: act runs on the one pressed. A pick that worked closes the
// popover and says its answer in a toast; the API's error stays here, under the rows. While the list is read
// the popover holds a loading box; a list that cannot be read (failed) says why in its place, with "Try again"
// (retry).
function Choices({ choices, failed, retry, empty, act, close }: {
  choices?: Choice[]; failed?: unknown; retry(): void; empty: ReactNode; act(name: string): Promise<string>; close(): void;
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
  const choices = list.data?.datasets.filter((d) => d.subject === subject && d.kind !== 'labels').map((d) => ({ name: d.name, note: cases(d.cases) }));
  const act = async (dataset: string) => {
    const c = await api.send<S['TraceCaseCounts']>('POST', `${DATASETS}/${encodeURIComponent(dataset)}/from-traces`,
      { trace_ids: traceIds } satisfies S['TraceCaseSource'], { reason: `add ${subject} ${name} from the app` });
    const skipped = Object.entries(c.skipped ?? {}).map(([why, n]) => `, ${count(n)} skipped (${why.replace(/_/g, ' ')})`).join('');
    return `Added ${cases(c.added)} to the dataset ${dataset}. ${count(c.changed)} changed, ${count(c.unchanged)} unchanged${skipped}.`;
  };
  return (
    <Choices choices={choices} failed={list.error} retry={list.reload} act={act} close={close}
      // The flag and its value stay on one line: the popover is narrow, and "--" alone at a line's end reads as a dash.
      empty={<>No {subject} datasets yet: bobr dataset create &lt;name&gt; <span className="ev-flag">--subject {subject}</span></>} />
  );
}

function RubricPick({ subject, traceIds, close }: { subject: Subject; traceIds: string[]; close(): void }) {
  const list = useApi<ApiObject[]>(RUBRICS);
  const choices = list.data?.filter((o) => (o.spec as { subject?: string }).subject === subject).map((o) => ({ name: o.name }));
  const act = async (rubric: string) => {
    const r = await api.send<S['EnqueueLabelsResult']>('POST', '/admin/v1/eval/labels/enqueue',
      { rubric, traces: { trace_ids: traceIds } } satisfies S['EnqueueLabelsRequest']);
    if (r.added > 0) return `Queued ${countText(r.added, r.added, 'traces')} for the rubric ${rubric}.`;
    return r.duplicates > 0 ? `Queued nothing for the rubric ${rubric}: it is already in the queue.` : `Queued nothing for the rubric ${rubric}: it was skipped.`;
  };
  return <Choices choices={choices} failed={list.error} retry={list.reload} act={act} close={close} empty={`No ${subject} rubrics yet`} />;
}

// Action is one of the two buttons and the popover under it.
function Action({ label, icon, children }: { label: string; icon: IconName; children(close: () => void): ReactNode }) {
  return (
    <Popover label={label} role="dialog" align="end" className="ev-pop"
      button={(b: PopoverButton) => (
        <Button {...b} size="sm" icon={icon} aria-label={label}>
          <span className="hide-phone">{label}</span>
        </Button>
      )}>
      {children}
    </Popover>
  );
}

// SENSITIVE is why a sensitive trace or session has no eval action, in a sentence.
const SENSITIVE: Record<Subject, string> = {
  trace: 'A step of this trace is sensitive, so no dataset or label takes the trace.',
  session: 'A trace of this session is sensitive, so no dataset or label takes the session.',
};

// EvalReason is why the two actions are missing: a chip with a shield that says its sentence on hover, on focus and
// on a press, as the other things to know about a trace do (TraceFlag). Not the lock: that is one call's or one
// step's, "Not stored", and the other steps of a sensitive trace still show their text. Nothing for a trace or a
// session that is not sensitive.
export function EvalReason({ subject, sensitive }: { subject: Subject; sensitive: boolean }): ReactElement | null {
  if (!sensitive) return null;
  return <TraceFlag icon="shield" label="Sensitive" help={SENSITIVE[subject]} />;
}

// EvalActions are the two buttons; nothing on anything sensitive, where neither could do a thing, and nothing
// for a role under change, which the from-traces and enqueue routes both need.
export function EvalActions({ subject, traceIds, sensitive, name }: { subject: Subject; traceIds: string[]; sensitive: boolean; name: string }): ReactElement | null {
  const mayChange = can(useSession(), 'change');
  if (sensitive || !mayChange) return null;
  return (
    <>
      <Action label={`Add ${subject} to dataset`} icon="layers">
        {(close) => <DatasetPick subject={subject} traceIds={traceIds} name={name || traceIds[0]} close={close} />}
      </Action>
      <Action label="Send to labels" icon="label">
        {(close) => <RubricPick subject={subject} traceIds={traceIds} close={close} />}
      </Action>
    </>
  );
}
