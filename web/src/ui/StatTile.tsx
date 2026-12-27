// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// StatTile is one number of a page: what it is, the number, and under it what it changed by and against
// what. The caller writes every text with lib/format.ts; the tile only lays them out. With href the whole
// tile is a link to the dashboard that explains the number.
import type { ReactElement } from 'react';
import { NONE } from '../lib/format';
import { ICONS } from './icons';
import { Icon, type IconName } from './kit';
import '../styles/cards.css';

// The arrow by the label of a tile that is a link. `ext` is not one of the icons yet; until it is, the
// chevron stands in.
const GO = ('ext' in ICONS ? 'ext' : 'chevr') as IconName;

// delta.tone says what the change means, not its sign: ok is green (fewer errors), fail is red (more
// errors), neutral or none is plain. hint follows the change: "vs $533.75". A value that is NONE (nothing to
// show yet) is drawn faint. loading draws a skeleton in place of the number and the line under it.
export function StatTile({ label, value, delta, hint, href, loading }: {
  label: string;
  value: string;
  delta?: { text: string; tone?: 'ok' | 'fail' | 'neutral' };
  hint?: string;
  href?: string;
  loading?: boolean;
}): ReactElement {
  const name = loading ? `${label}, loading` : [label, value, delta?.text, hint].filter(Boolean).join(', ');
  const body = (
    <>
      <span className="tile-l">
        {label}
        {href && <Icon name={GO} size={14} />}
      </span>
      {loading ? <span className="tile-load" /> : <span className="tile-v">{value}</span>}
      {!loading && (delta || hint) && (
        <span className="tile-d">
          {delta && <b className={delta.tone === 'ok' ? 'good' : delta.tone === 'fail' ? 'bad' : ''}>{delta.text}</b>}
          {hint}
        </span>
      )}
    </>
  );
  // Not "empty": that class is the kit's empty state, which centers what it holds.
  const cls = !loading && value === NONE ? 'tile blank' : 'tile';
  return href
    ? <a className={cls} href={href} aria-label={name} aria-busy={loading || undefined}>{body}</a>
    : <div className={cls} role="group" aria-label={name} aria-busy={loading || undefined}>{body}</div>;
}
