// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Meter is a used share as a bar: how much of a budget, a quota or a limit is spent. It is the one bar the app
// draws for that, in place of a bar each screen made for itself. value is the share, 1 at the limit: the bar is
// full there and past it, and empty at nothing. label says what is measured, for a screen reader ("ci-bot
// quota used"); text is the share in words when the percent alone is not it ("82% used"). The fill is grey;
// tone warn is amber (an alert's line is passed) and fail is red (the limit is passed and something stops),
// which the caller decides, since only it knows what the limit does. ticks mark places on the bar (where an
// alert fires), each with what it marks as its tooltip. size sm is the 4px bar of a table's cell.
// max is for a caller that holds a count and its limit, not their share (412 of 1,000): value is then counted
// against max, and a max of nothing is an empty bar. tone is one of the kit's status tones (ui/status.ts), so a
// bar can be a row's status: ok and run are green (cases passed, a run under way), and off and none are the grey.
// markTone tints only the part of the fill past mark, a share as value is (0.8 of the limit): a budget's bar is
// grey up to its first alert and amber from there, so the bar says where the spend crossed the line and not only
// that it did. The part up to the mark keeps tone, or the grey. A fill that has not reached the mark is not tinted.
import type { ReactElement } from 'react';
import { percent } from '../lib/format';
import type { StatusTone } from './status';
import '../styles/meter.css';

// FILL is the fill's class by tone: a tone that has no color of its own leaves the grey.
const FILL: Partial<Record<StatusTone, string>> = { warn: 'warn', fail: 'fail', ok: 'ok', run: 'ok' };

export interface MeterTick { at: number; title?: string }

export function Meter({ value, max = 1, label, text, tone, mark, markTone, ticks, size = 'md', className }: {
  value: number;
  max?: number;
  label: string;
  text?: string;
  tone?: StatusTone;
  mark?: number;
  markTone?: StatusTone;
  ticks?: readonly MeterTick[];
  size?: 'md' | 'sm';
  className?: string;
}): ReactElement {
  const share = Number.isFinite(value) && max > 0 ? value / max : 0;
  const fill = tone && FILL[tone];
  const shown = Math.min(1, Math.max(0, share));
  const width = `${shown * 100}%`;
  // The tinted end: the whole fill in the mark's tone, and over it the part up to the mark in the fill's own.
  const past = markTone && FILL[markTone] && mark !== undefined && Number.isFinite(mark) && shown > mark ? FILL[markTone] : undefined;
  const upTo = `${Math.max(0, mark ?? 0) * 100}%`;
  return (
    <span className={['mtr', size === 'sm' && 'sm', className].filter(Boolean).join(' ')} role="meter" aria-label={label}
      aria-valuemin={0} aria-valuemax={100} aria-valuenow={Math.round(share * 100)} aria-valuetext={text ?? percent(share)}>
      {past && <i className={`mtr-fill ${past}`} style={{ width }} />}
      {(!past || (mark ?? 0) > 0) && <i className={fill ? `mtr-fill ${fill}` : 'mtr-fill'} style={{ width: past ? upTo : width }} />}
      {ticks?.filter((t) => t.at >= 0 && t.at <= 1).map((t) => <b key={t.at} className="mtr-tick" title={t.title} style={{ left: `${t.at * 100}%` }} />)}
    </span>
  );
}
