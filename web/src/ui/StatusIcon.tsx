// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import type { HTMLAttributes } from 'react';
import '../styles/chip.css';

type Tone = 'ok' | 'fail' | 'warn' | 'running' | 'none';

// GLYPH is each tone's mark on a 16px grid: a check, a cross, a dash. A running or empty icon has none.
const GLYPH: Partial<Record<Tone, string>> = {
  ok: 'M11.3 5.5 6.8 10.1 4.7 8',
  fail: 'm5.5 5.5 5 5M10.5 5.5l-5 5',
  warn: 'M5.1 8h5.8',
};

// StatusIcon is the state of a row or an object as an icon: a filled circle with a check (ok), a cross (fail) or a
// dash (warn), a spinning ring (running) or an empty ring (none). label is the state in a word: its accessible name
// and its tooltip. The glyph is drawn here and not from ui/icons.ts, which holds stroke icons in the text's color.
export function StatusIcon({ tone, label, size = 16, className, ...rest }:
  { tone: Tone; label: string; size?: 14 | 16 } & Omit<HTMLAttributes<HTMLSpanElement>, 'children'>) {
  const glyph = GLYPH[tone];
  return (
    <span title={label} {...rest} role="img" aria-label={label} data-tone={tone}
      className={['si', size === 14 && 's14', className].filter(Boolean).join(' ')}>
      {glyph && <svg viewBox="0 0 16 16" aria-hidden="true"><path d={glyph} /></svg>}
    </span>
  );
}
