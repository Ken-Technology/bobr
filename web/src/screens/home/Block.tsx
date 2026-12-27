// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Block is one titled part of Home: an icon, a heading, a muted line beside it and a quiet link to the whole list.
import type { ReactElement, ReactNode } from 'react';
import { Icon, type IconName } from '../../ui/kit';

export function Block({ id, icon, title, sub, all, children }: {
  id: string; icon: IconName; title: string; sub?: string; all?: { label: string; href: string }; children: ReactNode;
}): ReactElement {
  return (
    <section className="hm-blk" aria-labelledby={id}>
      <div className="hm-blk-h">
        <Icon name={icon} size={16} />
        <h2 id={id}>{title}</h2>
        {sub && <span className="hm-sub">{sub}</span>}
        {all && <a className="qlink" href={all.href}>{all.label}<Icon name="chevr" size={14} /></a>}
      </div>
      {children}
    </section>
  );
}
