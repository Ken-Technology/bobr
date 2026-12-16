// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// JudgeTrustCard is what a judge's page leads with: whether its scores count and why (trustWords), how far
// its held-out labels are from the bar, when it was last calibrated, and the next step: label answers in
// its rubric's queue, or calibrate it. A runner judge and a pairwise one are never calibrated here, so their
// card says why and offers neither.
import type { ReactElement } from 'react';
import { count, dateShort } from '../../lib/format';
import { href } from '../../shell/route';
import { EntityLink } from '../../ui/EntityLink';
import { Icon } from '../../ui/kit';
import { CalibrateButton } from './Calibrate';
import { heldOutWords, type JudgeOverview, kappaWords, trustWords } from './judges';
import './judge-trust.css';

const ICON = { ok: 'check', warn: 'info', none: 'info' } as const;

// splitLead splits "Not trusted yet: it agrees ..." into the part the tone colours, up to and with its
// first colon, and the rest. A title with no colon is all lead.
export function splitLead(title: string): [string, string] {
  const i = title.indexOf(': ');
  return i < 0 ? [title, ''] : [title.slice(0, i + 1), title.slice(i + 2)];
}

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
            ? <>{`Calibrated ${dateShort(t.calibrated_at)}`}{t.run && <> in run <EntityLink kind="run" name={t.run} /></>}</>
            : 'Never calibrated'}
        </span>
      </div>
    </div>
  );
}

export function JudgeTrustCard({ overview, onChanged }: { overview: JudgeOverview; onChanged(): void }): ReactElement {
  const { trust: t, what } = overview;
  const words = trustWords(t, what);
  const [lead, rest] = splitLead(words.title);
  const calibrates = !what.runner && what.kind !== 'pairwise';
  // Labelling is the next step while held-out labels are short (to_go counts the ones people already gave, before
  // the first calibration too). Otherwise calibrating is, unless the scores already count.
  const labelFirst = !t.counts && t.to_go > 0;
  return (
    <section className="card jt" aria-label="Whether its scores count">
      <div className="jt-hl">
        <span className={`jt-ic ${words.tone}`} aria-hidden="true"><Icon name={ICON[words.tone]} size={18} /></span>
        <div className="jt-text">
          <h2 className="jt-title"><span className={`jt-lead ${words.tone}`}>{lead}</span>{rest && ` ${rest}`}</h2>
          <p className="jt-detail">{words.detail}</p>
        </div>
      </div>
      {calibrates && (
        <div className="jt-go">
          <a className={`btn ${labelFirst ? 'pri' : 'out'}`} href={href('labels', what.rubric)}>
            {t.calibrated_at && t.to_go > 0 ? `Label ${count(t.to_go)} more` : 'Label answers'}
          </a>
          <CalibrateButton overview={overview} primary={!t.counts && !labelFirst} onDone={onChanged} />
        </div>
      )}
      {calibrates && <TrustStrip overview={overview} />}
    </section>
  );
}
