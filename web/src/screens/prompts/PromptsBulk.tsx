// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The prompts list's bulk actions: Move a label (move one to each prompt's newest version, or remove it),
// Rename (one, or many at once) and Delete (the prompt and its labels, in one change set). The drawers hold what
// the server would refuse for a reason they can name: a label a binding uses, a prompt still bound. The
// rest (an include that still uses a prompt or a label, a protected label's checks) is the server's
// refusal, which the drawer shows.
import { type ReactElement, useState } from 'react';
import type { Change, ChangeSetWriteItem } from '../../api/types';
import { howMany, sendWrites } from '../../lib/changeSets';
import { code } from '../../lib/describeChange';
import { lookup } from '../../lib/lookup';
import type { ActionProps, ListAction } from '../../ui/BulkBar';
import { BulkDrawer } from '../../ui/BulkDrawer';
import { Select } from '../../ui/form';
import { Field, Segmented } from '../../ui/kit';
import { renameAction } from '../../ui/RenameDrawer';
import type { PromptBinding, PromptSummary } from './shared/types';

type Move = 'point' | 'remove';

// labelWrites are the prompt_labels writes that move label to each prompt's newest version, or remove it
// from each prompt that has it. A prompt with labels has a prompt_labels object to patch; one with none
// gets a whole spec, which makes it.
export function labelWrites(picked: PromptSummary[], label: string, move: Move): ChangeSetWriteItem[] {
  return picked.flatMap((p): object[] => {
    const labels = p.labels ?? {};
    if (move === 'remove') return label in labels ? [{ kind: 'prompt_labels', name: p.name, patch: { labels: { [label]: null } } }] : [];
    const to = { labels: { [label]: p.newest_version } };
    return [Object.keys(labels).length ? { kind: 'prompt_labels', name: p.name, patch: to } : { kind: 'prompt_labels', name: p.name, spec: to }];
  }) as ChangeSetWriteItem[];
}

// describeLabels words a change of a prompt's labels in the review label by label, in the words the prompt page's
// sheet moves one with: "Moved `staging` to v3 (was v2).", "Put `staging` on v1.", "Removed `staging` (was v2).".
export function describeLabels(c: Change): string[] | undefined {
  if (c.kind !== 'prompt_labels') return undefined;
  const of = (spec: unknown) => (spec as { labels?: Record<string, number> } | null | undefined)?.labels ?? {};
  const before = of(c.before);
  const after = of(c.after);
  return [...new Set([...Object.keys(before), ...Object.keys(after)])].sort().flatMap((l) => {
    const [was, now] = [lookup(before, l), lookup(after, l)];
    if (was === now) return [];
    if (now === undefined) return [`Removed ${code(l)} (was v${was}).`];
    return [was === undefined ? `Put ${code(l)} on v${now}.` : `Moved ${code(l)} to v${now} (was v${was}).`];
  });
}

// usesLabel says whether a binding follows label: it names it, or names neither a label nor a version and
// so follows production.
const usesLabel = (b: PromptBinding, label: string) => b.label === label || (!b.label && !b.version && label === 'production');

function LabelDrawer({ picked, onClose, onApplied, known }: ActionProps<PromptSummary> & { known: string[] }): ReactElement {
  const [label, setLabel] = useState('');
  const [move, setMove] = useState<Move>('point');
  const options = [...new Set([...known, ...picked.flatMap((p) => Object.keys(p.labels ?? {}))])].sort();
  const writes = label ? labelWrites(picked, label, move) : [];
  const blocked = move === 'remove' && label
    ? picked.flatMap((p) => p.bindings.filter((b) => usesLabel(b, label)).map((b) => ({ p, b })))[0]
    : undefined;
  const problem = !label ? 'Pick a label.'
    : move === 'remove' && writes.length === 0 ? `None of these prompts has the label ${label}.`
    : blocked ? `${blocked.p.name} is bound at ${label} by ${blocked.b.kind} ${blocked.b.name}. Bind that ${blocked.b.kind} to another label first, or untick it.`
    : undefined;
  const n = howMany(picked.length, 'prompt');
  const title = move === 'point' ? `Move the label ${label} to the newest version of ${n}` : `Remove the label ${label} from ${n}`;
  return (
    <BulkDrawer title="Move a label" noun={n} problem={problem} send={sendWrites(writes, title)} describe={describeLabels} onClose={onClose}
      onApplied={(res) => {
        const k = howMany(res.changes.length, 'prompt');
        onApplied(res, move === 'point' ? `Moved the label ${label} to the newest version of ${k}.` : `Removed the label ${label} from ${k}.`);
      }}>
      <Field label="Label">
        <Select value={label} onChange={setLabel} placeholder="Pick a label" options={options.map((l) => ({ value: l, label: l }))} />
      </Field>
      <Segmented<Move> label="What to do" value={move} onChange={setMove} options={[
        { value: 'point', label: "Move it to each prompt's newest version" }, { value: 'remove', label: 'Remove it' },
      ]} />
    </BulkDrawer>
  );
}

function DeleteDrawer({ picked, onClose, onApplied }: ActionProps<PromptSummary>): ReactElement {
  const n = howMany(picked.length, 'prompt');
  const bound = picked.find((p) => p.bindings.length > 0);
  const problem = bound
    ? `${bound.name} is still bound by ${bound.bindings[0].kind} ${bound.bindings[0].name}. Bind another prompt there first, or untick it.`
    : undefined;
  // Each delete is pinned to the newest version the list read; its labels go in the same set, since the
  // server refuses deleting a prompt that still has labels.
  const writes = picked.flatMap((p) => [
    { kind: 'prompt', name: p.name, delete: true, expected_version: p.newest_version },
    ...(Object.keys(p.labels ?? {}).length ? [{ kind: 'prompt_labels', name: p.name, delete: true }] : []),
  ]) as ChangeSetWriteItem[];
  // The review counts a prompt and its labels apart, so the button names the prompts ticked instead.
  return (
    <BulkDrawer title="Delete" noun={n} danger problem={problem} send={sendWrites(writes, `Delete ${n}`)} describe={describeLabels} onClose={onClose}
      applyLabel={() => `Delete ${n}`}
      onApplied={(res) => onApplied(res, `Deleted ${howMany(res.changes.filter((c) => c.kind === 'prompt').length, 'prompt')}.`)}>
      <p className="pr-plain">Each prompt goes with its labels. Its versions stay in its history.</p>
      <ul className="pr-bulk-names">{picked.map((p) => <li key={p.name} className="mono">{p.name}</li>)}</ul>
    </BulkDrawer>
  );
}

// promptActions are the bar's actions on ticked prompts; labels are the labels the list has seen.
export function promptActions(o: { labels: string[] }): ListAction<PromptSummary>[] {
  return [
    { key: 'label', label: 'Move a label', Drawer: (p) => <LabelDrawer {...p} known={o.labels} /> },
    renameAction<PromptSummary>({ target: (p) => ({ kind: 'prompt', name: p.name }) }),
    { key: 'delete', label: 'Delete', icon: 'trash', danger: true, Drawer: DeleteDrawer },
  ];
}
