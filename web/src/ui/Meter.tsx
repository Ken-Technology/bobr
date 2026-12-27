// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Meter is how much of a limit is used, as a bar: a quota, a budget, a share of anything counted against a
// most. value is what is used and max the limit, on one scale (a share of 1 unless max says otherwise); the bar
// fills to value over max and never past its ends, while a screen reader still gets the true value. label names
// it for a screen reader ("support-bot quota used"): the bar itself holds no words, so the amount in words
// stands beside it on the page. tone is one of the kit's status tones (ui/status.ts): fail is red, for a limit
// that is spent and blocks; warn amber, from an alert mark on; ok and run green; without one, or with off or
// none, the fill is the neutral grey. size sm is the 4px bar of a table row; the default is 6px. marks are
// ticks on the same scale (a budget's alert marks); one past the end is not drawn. The bar is as wide as its
// place: the caller's box sets the width. Styled by styles/parts.css.
import type { CSSProperties, HTMLAttributes, ReactElement } from 'react';
import type { StatusTone } from './status';
import '../styles/parts.css';

function cx(...names: (string | false | undefined)[]): string {
  return names.filter(Boolean).join(' ');
}

// share is n over max as a percent of the bar, inside its ends; a limit of nothing, or no number, is an empty bar.
function share(n: number, max: number): number {
  if (!(max > 0) || Number.isNaN(n)) return 0;
  return Math.round(Math.min(1, Math.max(0, n / max)) * 1000) / 10;
}

export function Meter({ value, max = 1, tone, label, size = 'md', marks, className, ...rest }: {
  value: number;
  max?: number;
  tone?: StatusTone;
  label: string;
  size?: 'md' | 'sm';
  marks?: readonly number[];
} & Omit<HTMLAttributes<HTMLSpanElement>, 'children'>): ReactElement {
  const now = Number.isNaN(value) ? 0 : value;
  return (
    <span {...rest} className={cx('meter', size === 'sm' && 'sm', className)} role="meter" aria-label={label}
      aria-valuenow={now} aria-valuemin={0} aria-valuemax={max} data-tone={tone}>
      <span className="meter-fill" aria-hidden="true" style={{ width: `${share(now, max)}%` }} />
      {marks?.filter((m) => max > 0 && m >= 0 && m <= max).map((m) => (
        <span key={m} className="meter-mark" aria-hidden="true" style={{ left: `${share(m, max)}%` } as CSSProperties} />
      ))}
    </span>
  );
}
