// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Checklist is a get-started block: a title with its progress, then one grid of the steps in their order, three
// to a row. A step is done (quiet: its check and its fact, "3 vendors"), next (the first one not done, the one
// filled card) or still to do (a plain card). Every card is two lines: the name, then the fact or one short
// sentence. On a phone a done step folds to a chip of its fact.
// folded is the block of a project that already has calls: one row. The done steps are chips of their fact, each
// still a link; the next step is one filled button at the right with its sentence to its left; a later step is
// an outline chip with its number. The caller decides what is done and where a step leads.
import { type ReactElement, useId } from 'react';
import { count } from '../lib/format';
import { ICONS } from './icons';
import { Button, Icon, type IconName } from './kit';
import { StatusIcon } from './StatusIcon';
import '../styles/checklist.css';

// A step. done shows its fact in place of its hint. href makes the card a link; without one it is a
// button when the checklist has onStep. action is one more line on a step that is not done, what a press
// does; the cards of Home have none, so each stays two lines.
export interface ChecklistStep { key: string; title: string; hint?: string; done: boolean; fact?: string; href?: string; action?: string }

// The mark of a step that leads somewhere. `arrow` is not one of the icons yet; until it is, the chevron
// stands in.
const GO = ('arrow' in ICONS ? 'arrow' : 'chevr') as IconName;

// StepCard is one step: n is its number, next says it is the first one not done. The words "Step N" and
// "Next" are for a screen reader; the eye has the number, the check and the fill. A name too long for its
// card is cut, and its title holds it whole. A done step with no fact keeps its sentence as its second line,
// marked data-hint: where a done step is a chip, the chip shows the name in its place.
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
      <b title={step.title}>{step.title}</b>
      {note && <span className="stepc-p" data-hint={step.done && step.fact === undefined ? '' : undefined}>{note}</span>}
      {!step.done && step.action && <span className="stepc-a">{step.action}</span>}
      {!step.done && leads && <Icon name={GO} className="go" />}
    </>
  );
  if (step.href !== undefined) return <a className={cls} href={step.href} onClick={press}>{body}</a>;
  if (press) return <button type="button" className={cls} onClick={press}>{body}</button>;
  return <div className={cls}>{body}</div>;
}

// title names the block. onStep hears the key of a pressed step. onDismiss adds the Dismiss button. folded
// draws the one row of a project that has calls.
export function Checklist({ title, steps, onStep, onDismiss, folded }: {
  title: string;
  steps: ChecklistStep[];
  onStep?(key: string): void;
  onDismiss?(): void;
  folded?: boolean;
}): ReactElement {
  const id = useId();
  const next = steps.find((s) => !s.done)?.key;
  const done = steps.filter((s) => s.done).length;
  return (
    <section className={folded ? 'cl fold' : 'cl'} aria-labelledby={id}>
      <div className="cl-h">
        <Icon name="check" />
        <h2 id={id}>{title}</h2>
        <span className="cl-prog">
          <span className="cl-segs" aria-hidden="true">{steps.map((s) => <i key={s.key} className={s.done ? 'on' : undefined} />)}</span>
          {`${count(done)} of ${count(steps.length)} done`}
        </span>
        {onDismiss && <Button variant="ghost" size="sm" onClick={onDismiss}>Dismiss</Button>}
      </div>
      {/* role="list": a browser may drop it with the markers. */}
      <ol className="cl-steps" role="list">
        {steps.map((s, i) => <li key={s.key}><StepCard step={s} n={i + 1} next={s.key === next} onStep={onStep} /></li>)}
      </ol>
    </section>
  );
}
