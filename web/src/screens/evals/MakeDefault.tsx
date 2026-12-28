// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Make it the default, on a run's result: for a passed candidate of a run of a suite of calls, a button that opens a
// drawer with the one write that makes the candidate what every call of the suite's operation runs (makeDefault.ts).
// The drawer reads the operation and its running experiments, reviews the server's dry run and applies it as every
// bulk write is applied: one entry in the operation's history, reverted from its Changes tab. Needs the role change.
import { type ReactElement, useState } from 'react';
import { ApiError } from '../../api/client';
import type { components } from '../../api/schema';
import type { ApiObject, GroupSpec, OperationSpec, SettingsSpec } from '../../api/types';
import { sendWrites } from '../../lib/changeSets';
import { useApi } from '../../lib/useApi';
import { can, useSession } from '../../session/session';
import { href, navigate } from '../../shell/route';
import { BulkDrawer } from '../../ui/BulkDrawer';
import { ChangeLine } from '../../ui/ChangeLine';
import type { EntityKind } from '../../ui/EntityLink';
import { Button } from '../../ui/kit';
import { toast } from '../../ui/Toast';
import { type EvalRunDetail, operationOf, type RunVerdict } from './evals';
import { type Candidate, defaultWrite, promotable } from './makeDefault';

type ExperimentList = components['schemas']['ExperimentList'];

// canMakeDefault says a verdict's candidate may be made the default: it passed as a candidate, on a run of kind run or
// rescore whose suite tests an operation, and its kind has a default to write.
export function canMakeDefault(run: EvalRunDetail, v: RunVerdict): boolean {
  if (v.result !== 'passed' || v.role !== 'candidate') return false;
  if ((run.kind !== 'run' && run.kind !== 'rescore') || !run.specs?.suite?.operation) return false;
  const c = run.candidates.find((x) => x.raw === v.candidate);
  return !!c && promotable(c);
}

// MakeDefaultButton is the button, for the role change: primary with its line under the lead verdict, small on
// another candidate's line. After the write a toast says so and stays, with the way to the change, and the button is
// gone until the page is opened again.
export function MakeDefaultButton({ run, candidate, lead }: { run: EvalRunDetail; candidate: string; lead?: boolean }): ReactElement | null {
  const session = useSession();
  const [open, setOpen] = useState(false);
  const [done, setDone] = useState(false);
  const op = operationOf(run);
  const cand = run.candidates.find((c) => c.raw === candidate);
  if (!can(session, 'change') || !op || !cand) return null;
  // Applied: the toast said so, with the way to the change. The button is back when the page is opened again,
  // and the drawer then says the operation already runs the candidate.
  if (done) return null;
  return (
    <div className={lead ? 'rr-go' : 'rr-go sm'}>
      <Button size={lead ? 'md' : 'xs'} variant={lead ? 'primary' : 'outline'} onClick={() => setOpen(true)}>Make it the default</Button>
      {lead && (
        <span className="s"><ChangeLine names={new Map<string, EntityKind>([[op, 'operation']])} links={false} text={`Every call of \`${op}\` then runs \`${candidate}\`. One entry in history, undone with Revert.`} /></span>
      )}
      {open && (
        <MakeDefaultDrawer op={op} candidate={cand} onClose={() => setOpen(false)}
          onApplied={() => {
            setOpen(false);
            setDone(true);
            // It stays until dismissed: See the change is the way to undo it.
            toast({
              message: `Made ${candidate} the default of ${op}.`,
              action: { label: 'See the change', run: () => navigate(href('operations', op, 'changes')) },
            });
          }} />
      )}
    </div>
  );
}

// MakeDefaultDrawer reads the operation, its group, the project's settings and the operation's running experiments,
// says what the write does or why there is none, and leaves the review and the write to BulkDrawer. The group and the
// project's settings say which model is in force. The write is pinned to the version read here; a read that failed
// offers nothing to review, even with an older answer at hand.
function MakeDefaultDrawer({ op, candidate, onClose, onApplied }: { op: string; candidate: Candidate; onClose(): void; onApplied(): void }): ReactElement {
  const obj = useApi<ApiObject>(`/admin/v1/objects/operation/${encodeURIComponent(op)}`);
  const exps = useApi<ExperimentList>('/admin/v1/experiments', { operation: op, state: 'running' });
  const spec = obj.data?.spec as unknown as OperationSpec | undefined;
  const group = useApi<ApiObject>(spec?.group ? `/admin/v1/objects/group/${encodeURIComponent(spec.group)}` : null);
  const project = useApi<ApiObject>('/admin/v1/objects/settings/project');
  // A project with no settings object answers 404: that is no project default, not a failure.
  const noProject = project.error instanceof ApiError && project.error.status === 404;
  const failed = obj.error ?? exps.error ?? group.error ?? (noProject ? undefined : project.error);
  const above = { group: group.data?.spec as unknown as GroupSpec | undefined, project: project.data?.spec as unknown as SettingsSpec | undefined };
  const settled = !!obj.data && !!exps.data && (!spec?.group || !!group.data) && (!!project.data || noProject);
  const plan = !failed && settled ? defaultWrite(obj.data!, candidate, exps.data!.experiments.map((e) => e.name), above) : undefined;
  const line = failed
    ? `Could not read \`${op}\`: ${failed instanceof ApiError ? failed.message : 'the server did not answer'}.`
    : plan?.says ?? `Reading \`${op}\` and its experiments.`;
  return (
    <BulkDrawer title="Make it the default" noun={candidate.raw}
      problem={plan?.kind === 'write' ? undefined : plan || failed ? 'Nothing to review.' : 'Reading the operation.'}
      send={(o) => (plan?.kind === 'write'
        ? sendWrites([plan.write], `Make ${candidate.raw} the default of ${op}`)(o)
        : Promise.reject(new Error('nothing to write')))}
      applyLabel={() => 'Make it the default'}
      footnote="One entry in the operation's history, undone with Revert on its Changes tab"
      onClose={onClose} onApplied={() => onApplied()}>
      {/* The operation is a name; a candidate ("variant:concise") is written as the run wrote it, in the code font. */}
      <p className="rr-plan"><ChangeLine names={new Map<string, EntityKind>([[op, 'operation']])} links={false} text={line} /></p>
      {plan?.kind === 'none' && exps.data && exps.data.experiments.length > 0 && (
        <p className="rr-plan">
          <a className="link" href={href('experiments', exps.data.experiments[0].name)}>
            Open experiment <span className="mono">{exps.data.experiments[0].name}</span>
          </a>
        </p>
      )}
    </BulkDrawer>
  );
}
