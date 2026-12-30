// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The dashboards strip: one row of links, the presets first, then the project's own after a rule, then
// whatever the page puts last. The row never wraps: it scrolls sideways as the kit's tabs do (ui/sideScroll.ts),
// which brings the open one into view and fades an end that has more past it. The kit has no strip of pills with
// a rule and a last item, so the links are this screen's own.
import { Fragment, type ReactElement, type ReactNode, useRef } from 'react';
import { useSideScroll } from '../../ui/sideScroll';

export interface DashTab { name: string; label: string; href: string; own?: boolean }

export function DashTabs({ current, tabs, end }: { current: string; tabs: DashTab[]; end?: ReactNode }): ReactElement {
  const nav = useRef<HTMLElement>(null);
  const more = useSideScroll(nav, '[aria-current]', current);
  const firstOwn = tabs.findIndex((t) => t.own);
  return (
    <nav ref={nav} className="dash-tabs" aria-label="Dashboards" data-more={more}>
      {tabs.map((t, i) => (
        <Fragment key={`${t.own ? 'own' : 'preset'} ${t.name}`}>
          {i === firstOwn && <span className="dash-sep" title="The project's own dashboards" />}
          <a className={t.name === current ? 'dash-tab on' : 'dash-tab'} href={t.href} aria-current={t.name === current ? 'page' : undefined}>{t.label}</a>
        </Fragment>
      ))}
      {end}
    </nav>
  );
}
