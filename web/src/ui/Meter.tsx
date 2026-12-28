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
// limit shows how far past its limit a bar is. The bar then stands for all that was used, so it is still full, and
// the limit is a mark of its own as far in from the end as the share is over: at 103% just short of the end, at
// 130% a quarter in, and never more than three quarters in (OVER_MOST), since a bar ten times over would leave the
// limit no room. The ticks and mark move in with it. limit is the limit in words ("$5.00") for that mark's
// tooltip, or true where there are none. Without limit a bar past its limit is only full.
// A tick with a title, and the limit's mark, is reached by a pointer from 12px around it (styles/meter.css).
import type { ReactElement } from 'react';
import { percent } from '../lib/format';
import type { StatusTone } from './status';
import '../styles/meter.css';

// FILL is the fill's class by tone: a tone that has no color of its own leaves the grey.
const FILL: Partial<Record<StatusTone, string>> = { warn: 'warn', fail: 'fail', ok: 'ok', run: 'ok' };

export interface MeterTick { at: number; title?: string }

// OVER_MOST is how many times its limit a bar that shows its limit can stand for.
const OVER_MOST = 4;

export function Meter({ value, max = 1, label, text, tone, mark, markTone, ticks, limit, size = 'md', className }: {
  value: number;
  max?: number;
  label: string;
  text?: string;
  tone?: StatusTone;
  mark?: number;
  markTone?: StatusTone;
  ticks?: readonly MeterTick[];
  limit?: string | boolean;
  size?: 'md' | 'sm';
  className?: string;
}): ReactElement {
  const share = Number.isFinite(value) && max > 0 ? value / max : 0;
  const fill = tone && FILL[tone];
  const shown = Math.min(1, Math.max(0, share));
  const width = `${shown * 100}%`;
  // What the whole bar stands for, in limits: one, or all that was used on a bar that shows its limit.
  const scale = limit && share > 1 ? Math.min(share, OVER_MOST) : 1;
  const left = (f: number) => (scale === 1 ? `${f * 100}%` : `${Number(((f / scale) * 100).toFixed(2))}%`);
  // The tinted end: the whole fill in the mark's tone, and over it the part up to the mark in the fill's own.
  const past = markTone && FILL[markTone] && mark !== undefined && Number.isFinite(mark) && shown > mark / scale ? FILL[markTone] : undefined;
  const upTo = left(Math.max(0, mark ?? 0));
  return (
    <span className={['mtr', size === 'sm' && 'sm', className].filter(Boolean).join(' ')} role="meter" aria-label={label}
      aria-valuemin={0} aria-valuemax={100} aria-valuenow={Math.round(share * 100)} aria-valuetext={text ?? percent(share)}>
      {past && <i className={`mtr-fill ${past}`} style={{ width }} />}
      {(!past || (mark ?? 0) > 0) && <i className={fill ? `mtr-fill ${fill}` : 'mtr-fill'} style={{ width: past ? upTo : width }} />}
      {ticks?.filter((t) => t.at >= 0 && t.at <= scale).map((t) => <b key={t.at} className="mtr-tick" title={t.title} style={{ left: left(t.at) }} />)}
      {scale > 1 && <b className="mtr-cap" title={typeof limit === 'string' ? `The limit, ${limit}` : 'The limit'} style={{ left: left(1) }} />}
    </span>
  );
}

// MeterKey is the key to a bar's marks, for a header or a page to show once over its bars: the thin tick is where
// an alert fires and the thick mark is the limit of a bar that is past it. alert and limit are each mark's word; a
// caller words one its own way, or passes false for a mark its bars never draw. The words are drawn by the
// stylesheet from data-word, so a column header that holds the key still reads as the header's own word, and
// the key is hidden from a screen reader, which has each bar's share in words and each mark's tooltip.
export function MeterKey({ alert = 'alert', limit = 'limit', className }: { alert?: string | false; limit?: string | false; className?: string }): ReactElement {
  return (
    <span className={['mtr-key', className].filter(Boolean).join(' ')} aria-hidden="true">
      {alert && <i className="mtr-ka" data-word={alert} />}
      {limit && <i className="mtr-kl" data-word={limit} />}
    </span>
  );
}
