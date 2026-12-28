// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// JudgeTrustCard is what a judge's page leads with: whether its scores count and why (trustWords), how far
// its held-out labels are from the bar, when it was last calibrated, and the next step: label answers in
// its rubric's queue, or calibrate it. A runner judge and a pairwise one are never calibrated here, so their
// card says why and offers neither. JudgeSteps is the next step's two buttons alone: the judge's page draws
// them in its header, after Edit and with the filled one last, as every record page's header has its
// actions, and the card then keeps the sentence, the bar and the line about a calibration run. The run that
// calibrated it is the kit's tag of a linked record.
import { Fragment, type ReactElement } from 'react';
import { count, dateShort } from '../../lib/format';
import { href } from '../../shell/route';
import { EntityLink } from '../../ui/EntityLink';
import { StatusIcon } from '../../ui/StatusIcon';
import { CalibrateButton } from './Calibrate';
import { heldOutWords, type JudgeOverview, kappaWords, trustWords } from './judges';
import './judge-trust.css';

// MARK_WORD names the card's status mark for each tone of trustWords, as the judge's status reads in the header.
const MARK_WORD = { ok: 'Trusted', warn: 'Not trusted yet', none: 'Not calibrated' } as const;

function TrustStrip({ overview }: { overview: JudgeOverview }): ReactElement {
  const t = overview.trust;
  const share = t.min_labels > 0 ? Math.min(1, t.labels / t.min_labels) : 1;
  const held = heldOutWords(t.labels, t.min_labels);
  // A judge past the bar (34 held-out labels, 30 needed) shows a full bar: its value stays within the range, and the
  // text says how many.
  return (
    <div className="jt-strip">
      <div
        className="jt-track" role="progressbar" aria-label="Held-out labels" aria-valuemin={0}
        aria-valuenow={Math.min(t.labels, t.min_labels)} aria-valuemax={t.min_labels} aria-valuetext={held}
      >
        <i style={{ width: `${share * 100}%` }} />
      </div>
      <div className="jt-facts">
        <span>
          {t.labels < t.min_labels
            ? <><b>{`${count(t.labels)} of ${count(t.min_labels)}`}</b> held-out labels</>
            : <><b>{count(t.labels)}</b>{` held-out ${t.labels === 1 ? 'label' : 'labels'} (${count(t.min_labels)} needed)`}</>}
        </span>
        <span>{t.to_go > 0 ? `${count(t.to_go)} to go` : 'Enough labels'}</span>
        <span>{kappaWords(t.kappa_estimate, t.kappa, t.min_kappa)}</span>
        <span>
          {t.calibrated_at
            ? <>{`Calibrated ${dateShort(t.calibrated_at)}`}{t.run && <> in run <EntityLink kind="run" name={t.run} variant="tag" /></>}</>
            : 'Never calibrated'}
        </span>
      </div>
    </div>
  );
}

// calibratesHere says the server calibrates this judge: not a runner judge, and not one that compares two answers.
const calibratesHere = (what: JudgeOverview['what']) => !what.runner && what.kind !== 'pairwise';

// JudgeSteps are a judge's next steps as buttons: label answers in its rubric's queue, and calibrate it. The
// outline button is first and the filled one last: labelling is the next step while held-out labels are short
// (to_go counts the ones people already gave, before the first calibration too), otherwise calibrating is, unless
// the scores already count, when neither is filled. size is the buttons' (small in a page header). runInto is
// where the line about a calibration run is drawn (CalibrateButton), for buttons that sit where a sentence has
// no room. alsoInto is where a second Calibrate is drawn (CalibrateButton). A runner judge and a pairwise one have
// neither button.
export function JudgeSteps({ overview, onChanged, size, runInto, alsoInto }: {
  overview: JudgeOverview; onChanged(): void; size?: 'md' | 'sm'; runInto?: HTMLElement | null; alsoInto?: HTMLElement | null;
}): ReactElement | null {
  const { trust: t, what } = overview;
  if (!calibratesHere(what)) return null;
  const labelFirst = !t.counts && t.to_go > 0;
  const calibrate = (primary: boolean) => <CalibrateButton overview={overview} primary={primary} size={size} runInto={runInto} alsoInto={alsoInto} onDone={onChanged} />;
  return (
    <>
      {labelFirst && calibrate(false)}
      <a className={['btn', labelFirst ? 'pri' : 'out', size === 'sm' && 'sm'].filter(Boolean).join(' ')} href={href('labels', what.rubric)}>
        {t.calibrated_at && t.to_go > 0 ? `Label ${count(t.to_go)} more` : 'Label answers'}
      </a>
      {!labelFirst && calibrate(!t.counts)}
    </>
  );
}

// whole keeps a word joined by a hyphen on one line ("held-out"): a headline never breaks inside it.
function whole(text: string): ReactElement[] {
  return text.split(/(\b\w+-\w+\b)/).map((part, i) => (i % 2 ? <span key={i} className="jt-nw">{part}</span> : <Fragment key={i}>{part}</Fragment>));
}

// steps false leaves the two buttons to the page's header (JudgeSteps); runSlot is then given the element the
// header's Calibrate draws the line about its run in, under the sentence, where the reason has room.
export function JudgeTrustCard({ overview, onChanged, steps = true, runSlot }: {
  overview: JudgeOverview; onChanged(): void; steps?: boolean; runSlot?(el: HTMLElement | null): void;
}): ReactElement {
  const { trust: t, what } = overview;
  const words = trustWords(t, what);
  const calibrates = calibratesHere(what);
  return (
    <section className={steps ? 'card jt' : 'card jt solo'} aria-label="Whether its scores count">
      <div className="jt-hl">
        {/* The card leads with the judge's status mark, the kit's, as a run's result and an experiment's do. The
            headline says the state in words, so the mark is not read twice. */}
        <span className={`jt-ic ${words.tone}`} aria-hidden="true"><StatusIcon tone={words.tone} label={MARK_WORD[words.tone]} size={20} /></span>
        <div className="jt-text">
          <h2 className="jt-title">{whole(words.title)}</h2>
          <p className="jt-detail">{words.detail}</p>
        </div>
      </div>
      {calibrates && steps && <div className="jt-go"><JudgeSteps overview={overview} onChanged={onChanged} /></div>}
      {calibrates && !steps && <div className="jt-runs" ref={runSlot} />}
      {calibrates && <TrustStrip overview={overview} />}
    </section>
  );
}
