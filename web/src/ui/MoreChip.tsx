// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import type { ReactElement } from 'react';
import { count } from '../lib/format';
import { Chip } from './Chip';

// MoreChip is the count of what a line had no room to name, after the ones it names: "+2", a ring chip as the
// tags before it are. hidden is what it stands for, in the line's order: its tooltip lists them, and a screen
// reader hears the count, the kind (noun: "2 more vendors") and the names. With href it is a link to where they are
// all listed, and opens says what that is ("Used by"), for the link's name: a phone and a keyboard have no hover.
// size sm is for a line of small chips. Nothing hidden draws nothing.
export function MoreChip({ hidden, noun, href, opens, size }: {
  hidden: readonly string[];
  noun?: readonly [one: string, many: string];
  href?: string;
  opens?: string;
  size?: 'md' | 'sm';
}): ReactElement | null {
  const n = hidden.length;
  if (n === 0) return null;
  const names = hidden.join(', ');
  const kind = noun ? ` ${n === 1 ? noun[0] : noun[1]}` : '';
  const label = `${count(n)} more${kind}: ${names}${opens ? `. Open ${opens}` : ''}`;
  return <Chip outline size={size} href={href} title={names} role={href === undefined ? 'img' : undefined} aria-label={label}>+{count(n)}</Chip>;
}
