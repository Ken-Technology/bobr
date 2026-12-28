// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Block is one titled part of Home: the kit's block heading (ui/BlockHead: an icon, the title, a muted line beside
// it and a quiet link to the whole list) over its content.
import type { ReactElement, ReactNode } from 'react';
import { BlockHead } from '../../ui/BlockHead';
import type { IconName } from '../../ui/kit';

// SEE_ALL is the link to a block's whole list, the same words on every block. None carries a count: the
// operations and the traces are read five rows at a time, so their blocks do not know how many there are, and a
// number on some links and not on others reads as if the other lists were short.
export const SEE_ALL = 'See all';

// all is the link at the right of the heading. With no label it is the kit's "See all", which a screen reader
// hears with the block's title ("See all Agents"); a label of its own is the link's whole name, for a link that
// leads somewhere the title does not name ("All calls" behind the day's numbers, or Needs you, whose list is the
// Inbox). end is what stands before that link: a second quiet link, for what the block's list is not.
export function Block({ id, icon, title, sub, all, end, children }: {
  id: string; icon: IconName; title: string; sub?: string; all?: { label?: string; href: string }; end?: ReactNode; children: ReactNode;
}): ReactElement {
  return (
    <section className="hm-blk" aria-labelledby={id}>
      <BlockHead id={id} icon={icon} title={title} sub={sub} all={all}>{end}</BlockHead>
      {children}
    </section>
  );
}
