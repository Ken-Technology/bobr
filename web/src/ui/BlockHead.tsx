// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// BlockHead is the heading of a block of a page or of a card: an icon, the title, how many rows the block is
// about, a muted line beside them, and at the right a quiet link to the whole list. Home's blocks and an
// agent's page had one each; this is the one look. The heading's name is the title alone (id is the heading's,
// for the block's aria-labelledby): the icon is decoration, and the count stands beside the title, written by
// lib/format. all is the link: it reads "See all" on every block, never with a count of its own (the count is
// the heading's), and a screen reader hears which list it opens ("See all Agents"); a label of its own
// replaces both. children are drawn before the link, at the right: a switch, a small button. level 3 is for a
// heading inside a card that has an h2 above it. Styled by styles/parts.css.
import type { ReactElement, ReactNode } from 'react';
import { count as n } from '../lib/format';
import { Icon, type IconName } from './Icon';
import '../styles/parts.css';

export function BlockHead({ id, icon, title, count, sub, all, level = 2, children }: {
  id?: string;
  icon?: IconName;
  title: string;
  count?: number;
  sub?: ReactNode;
  all?: { href: string; label?: string };
  level?: 2 | 3;
  children?: ReactNode;
}): ReactElement {
  const H = level === 3 ? 'h3' : 'h2';
  const shown = (x: ReactNode) => x !== undefined && x !== null && x !== false && x !== '';
  return (
    <div className="blk-h">
      {icon && <Icon name={icon} size={16} />}
      <H id={id}>{title}</H>
      {count !== undefined && <span className="blk-n">{n(count)}</span>}
      {shown(sub) && <span className="blk-sub">{sub}</span>}
      {shown(children) && <span className="blk-end">{children}</span>}
      {all && (
        <a className="qlink" href={all.href} aria-label={all.label ? undefined : `See all ${title}`}>
          {all.label ?? 'See all'}
          <Icon name="chevr" size={14} />
        </a>
      )}
    </div>
  );
}
