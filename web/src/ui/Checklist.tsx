// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Checklist is a get-started row: a title with its progress, the done steps as one line each with their
// check and their fact ("3 vendors"), then a card per step still to do. The first step that is not done is
// the one filled card; the later ones are plain. The caller decides what is done and where a step leads.
import { type ReactElement, useId } from 'react';
import { count } from '../lib/format';
import { ICONS } from './icons';
import { Button, Icon, type IconName } from './kit';
import { StatusIcon } from './StatusIcon';
import '../styles/checklist.css';

// A step. done shows its fact in place of its hint. href makes the card a link; without one it is a
// button when the checklist has onStep. action is a last line on a step that is not done: what a press does.
export interface ChecklistStep { key: string; title: string; hint?: string; done: boolean; fact?: string; href?: string; action?: string }

// The mark of a step that leads somewhere. `arrow` is not one of the icons yet; until it is, the chevron
// stands in.
const GO = ('arrow' in ICONS ? 'arrow' : 'chevr') as IconName;

// StepCard is one step: n is its number, next says it is the first one not done. The words "Step N" and
// "Next" are for a screen reader; the eye has the number, the check and the fill.
export function StepCard({ step, n, next, onStep }: { step: ChecklistStep; n: number; next?: boolean; onStep?(key: string): void }): ReactElement {
  const cls = step.done ? 'stepc done' : next ? 'stepc next' : 'stepc';
  const note = step.done ? step.fact ?? step.hint : step.hint;
  const press = onStep && (() => onStep(step.key));
  const leads = step.href !== undefined || press !== undefined;
  const body = (
    <>
      <span className="stepc-n">
        {step.done ? <StatusIcon tone="ok" label="Done" /> : <span className="num">{count(n)}</span>}
        <span>{next && !step.done ? 'Next' : `Step ${count(n)}`}</span>
      </span>
      <b>{step.title}</b>
      {note && <span className="stepc-p">{note}</span>}
      {!step.done && step.action && <span className="stepc-a">{step.action}</span>}
      {!step.done && leads && <Icon name={GO} className="go" />}
    </>
  );
  if (step.href !== undefined) return <a className={cls} href={step.href} onClick={press}>{body}</a>;
  if (press) return <button type="button" className={cls} onClick={press}>{body}</button>;
  return <div className={cls}>{body}</div>;
}

// title names the row. onStep hears the key of a pressed step. onDismiss adds the Dismiss button.
export function Checklist({ title, steps, onStep, onDismiss }: {
  title: string;
  steps: ChecklistStep[];
  onStep?(key: string): void;
  onDismiss?(): void;
}): ReactElement {
  const id = useId();
  const next = steps.find((s) => !s.done)?.key;
  // A step keeps its number in whichever row it is drawn. role="list": a browser may drop it with the markers.
  const cards = (done: boolean) => steps.flatMap((s, i) => (s.done === done
    ? [<li key={s.key}><StepCard step={s} n={i + 1} next={s.key === next} onStep={onStep} /></li>]
    : []));
  const done = cards(true);
  const todo = cards(false);
  return (
    <section className="cl" aria-labelledby={id}>
      <div className="cl-h">
        <h2 id={id}>{title}</h2>
        <span className="cl-prog">
          <span className="cl-segs" aria-hidden="true">{steps.map((s) => <i key={s.key} className={s.done ? 'on' : undefined} />)}</span>
          {`${count(done.length)} of ${count(steps.length)} done`}
        </span>
        <span className="cl-sp" />
        {onDismiss && <Button variant="ghost" size="sm" onClick={onDismiss}>Dismiss</Button>}
      </div>
      {done.length > 0 && <ol className="cl-done" role="list" aria-label="Done">{done}</ol>}
      {todo.length > 0 && <ol className="cl-steps" role="list" aria-label="To do">{todo}</ol>}
    </section>
  );
}
