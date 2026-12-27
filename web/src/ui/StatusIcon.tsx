// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import type { HTMLAttributes } from 'react';
import { STATUS_TONES, type StatusKind, type StatusTone, statusOf } from './status';
import '../styles/chip.css';

// "running" is the older name of the tone status.ts calls "run": both draw the spinning ring.
type Tone = StatusTone | 'running';

// GLYPH is each tone's mark on a 16px grid: a check, a cross, a dash, a slash. A running or empty icon has none.
const GLYPH: Partial<Record<Tone, string>> = {
  ok: 'M11.3 5.5 6.8 10.1 4.7 8',
  fail: 'm5.5 5.5 5 5M10.5 5.5l-5 5',
  warn: 'M5.1 8h5.8',
  off: 'M5.9 10.1 10.1 5.9',
};

type Size = 14 | 16 | 20;

// A tone in a word, for an icon given no word of its own.
const TONE_WORD = { ...Object.fromEntries(STATUS_TONES.map((s) => [s.tone, s.word])), running: 'Running' } as Record<Tone, string>;

const cls = (size: Size, className?: string) => ['si', size === 14 && 's14', size === 20 && 's20', className].filter(Boolean).join(' ');
const glyphOf = (tone: Tone) => GLYPH[tone] && <svg viewBox="0 0 16 16" aria-hidden="true"><path d={GLYPH[tone]} /></svg>;

// StatusIcon is the state of a row or an object as an icon: a filled circle with a check (ok), a cross (fail), a
// dash (warn) or a slash (off: revoked, paused, disabled), a spinning ring (run) or an empty ring (none). label is
// the state in a word: its accessible name and its tooltip; word is the same, so statusOf's answer spreads in:
// <StatusIcon {...statusOf(span.status, { ended })} />. size 16 is a row's, 14 a tight line's and 20 a header's.
// The tone and the word of a status string come from statusOf (ui/status.ts), never from a screen. The glyph is
// drawn here and not from ui/icons.ts, which holds stroke icons in the text's color. It always has a name: given
// neither a label nor a word, its tone in a word ("Error", "Running"), so a screen reader never meets an image
// that says nothing.
export function StatusIcon({ tone, label, word, size = 16, className, ...rest }:
  { tone: Tone; label?: string; word?: string; size?: Size } & Omit<HTMLAttributes<HTMLSpanElement>, 'children'>) {
  const name = label || word || TONE_WORD[tone];
  return (
    <span title={name} {...rest} role="img" aria-label={name} data-tone={tone} className={cls(size, className)}>
      {glyphOf(tone)}
    </span>
  );
}

// StatusMark is a status string as its icon, and with word also the word beside it: a step's header says
// "Success" in words, a row shows the icon alone. value, ended and of are statusOf's (of "alert" reads ok as
// "OK"). label replaces the word where a
// screen knows more than the status says ("Recovered: 1 step failed"); the tone stays the status's own. With the
// word on the page the icon is decoration, so a screen reader says the status once.
// tone is for a state a screen worked out itself, which no status string says (an agent is stale by its last
// call): the mark is drawn in that tone and statusOf is not asked. word may then be the word itself, drawn
// beside the mark: <StatusMark tone="warn" word="Stale: no calls in 7 days" />. A tone with no word draws the
// icon alone, named by label, or by the tone in a word.
export function StatusMark({ value, ended, of, tone, word, label, size = 16, className, ...rest }: {
  value?: string | undefined; ended?: boolean; of?: StatusKind; tone?: StatusTone; word?: boolean | string; label?: string; size?: Size;
} & Omit<HTMLAttributes<HTMLSpanElement>, 'children'>) {
  const said = typeof word === 'string' ? word : label;
  const read = tone ? { tone, word: said ?? TONE_WORD[tone] } : statusOf(value, { ended, of });
  const text = said ?? read.word;
  if (!word) return <StatusIcon {...rest} tone={read.tone} label={text} size={size} className={className} />;
  return (
    <span {...rest} className={['si-w', className].filter(Boolean).join(' ')} data-tone={read.tone}>
      <span className={cls(size)} data-tone={read.tone} aria-hidden="true">{glyphOf(read.tone)}</span>
      {text}
    </span>
  );
}
