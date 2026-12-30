// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// StatTile is one number of a page: what it is, the number, and under it what it changed by and against
// what. The caller writes every text with lib/format.ts; the tile only lays them out. With href the whole
// tile is a link to the dashboard that explains the number: a chevron by its label shows on hover and on
// keyboard focus (cards.css), never the arrow of a link that leaves the app.
import type { CSSProperties, ReactElement } from 'react';
import { NONE } from '../lib/format';
import { Icon } from './kit';
import '../styles/cards.css';

// digits is how wide a value is, counted in digits: a comma, a point, a colon or a space is half of one.
// cards.css reads it as --ch and draws a value too long for its tile one or two sizes smaller.
function digits(value: string): number {
  return value.length - (value.match(/[.,:' ]/g)?.length ?? 0) / 2;
}

// delta.tone says what the change means, not its sign: ok is green (fewer errors), fail is red (more
// errors), neutral or none is plain. hint follows the change: "vs $533.75". note is a caption line of its own under
// them, for what the tile's link holds: "96 calls with a failed attempt". A value that is NONE (nothing to show
// yet) is drawn faint. loading draws a skeleton in place of the number and the line under it. A number
// is never cut silently: a long one is drawn smaller, then wraps at a space, and one that still does not fit
// ends in an ellipsis; the value's tooltip always holds it whole. tone colors the value itself, for a number that
// is itself the news: fail is red (a saving that is a loss), warn amber and ok green; with none it is the text's.
// noteTitle is the note's tooltip: a second fact about what the link holds, which then needs no line of its own
// ("587 calls with a failed attempt" over "2.6% before"). It is in the tile's name too, and is said only with a note.
// noteBeside draws the note on the change's line, a dot between the two: "\u22123.5% \u00b7 13,040 before". The note
// takes a line of its own again only in a tile too narrow for both (cards.css). Without it nothing changes.
export function StatTile({ label, value, tone, delta, hint, note, noteTitle, noteBeside, href, loading }: {
  label: string;
  value: string;
  tone?: 'ok' | 'warn' | 'fail';
  delta?: { text: string; tone?: 'ok' | 'fail' | 'neutral' };
  hint?: string;
  note?: string;
  noteTitle?: string;
  noteBeside?: boolean;
  href?: string;
  loading?: boolean;
}): ReactElement {
  const name = loading ? `${label}, loading` : [label, value, delta?.text, hint, note, note && noteTitle].filter(Boolean).join(', ');
  const body = (
    <>
      <span className="tile-l">
        {label}
        {href && <Icon name="chevr" size={14} className="go" />}
      </span>
      {loading ? <span className="tile-load" /> : <span className={tone ? `tile-v ${tone}` : 'tile-v'} title={value} style={{ '--ch': digits(value) } as CSSProperties}>{value}</span>}
      {!loading && (delta || hint) && (
        <span className="tile-d">
          {delta && <b className={delta.tone === 'ok' ? 'good' : delta.tone === 'fail' ? 'bad' : ''}>{delta.text}</b>}
          {hint}
        </span>
      )}
      {!loading && note && <span className="tile-d" title={noteTitle || undefined}>{note}</span>}
    </>
  );
  // Not "empty": that class is the kit's empty state, which centers what it holds.
  const cls = `${!loading && value === NONE ? 'tile blank' : 'tile'}${noteBeside ? ' beside' : ''}`;
  return href
    ? <a className={cls} href={href} aria-label={name} aria-busy={loading || undefined}>{body}</a>
    : <div className={cls} role="group" aria-label={name} aria-busy={loading || undefined}>{body}</div>;
}
