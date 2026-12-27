// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Progress is a bar of how far work has come: the rows of a batch job done, the cases of a run scored. A used
// share of a limit (a quota, a budget) is ui/Meter.tsx's, which has the tones and the ticks a limit needs. It
// fills value of max (100 unless said) of its track, and is a progressbar named by label, so a screen reader says
// "Rows done, 38%"; the page writes the numbers beside it in words. The bar is neutral: it says how much, and a
// status beside it says how it goes. A value under zero is none and one over max is all of it; with no max to
// fill, the track is empty. It takes the room its row leaves, never under 60px. Extra props go to the element.
import type { HTMLAttributes, ReactElement } from 'react';
import '../styles/kit-more.css';

export function Progress({ value, max = 100, label, className, ...rest }:
  { value: number; max?: number; label: string } & Omit<HTMLAttributes<HTMLDivElement>, 'role'>): ReactElement {
  const top = max > 0 ? max : 0;
  const at = value > 0 ? Math.min(value, top) : 0;
  return (
    <div {...rest} className={className ? `prog ${className}` : 'prog'} role="progressbar" aria-label={label}
      aria-valuemin={0} aria-valuemax={top} aria-valuenow={at}>
      <i style={{ width: `${top ? (at / top) * 100 : 0}%` }} />
    </div>
  );
}
