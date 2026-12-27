// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The dashboards strip: one row of links, the presets first, then the project's own after a rule, then
// whatever the page puts last. The row never wraps: it scrolls sideways, and brings the open one into view.
import { Fragment, type ReactElement, type ReactNode, useEffect, useRef } from 'react';

export interface DashTab { name: string; label: string; href: string; own?: boolean }

export function DashTabs({ current, tabs, end }: { current: string; tabs: DashTab[]; end?: ReactNode }): ReactElement {
  const nav = useRef<HTMLElement>(null);
  useEffect(() => {
    // jsdom has no scrollIntoView, so the call is optional.
    nav.current?.querySelector('[aria-current]')?.scrollIntoView?.({ block: 'nearest', inline: 'nearest' });
  }, [current]);
  const firstOwn = tabs.findIndex((t) => t.own);
  return (
    <nav ref={nav} className="dash-tabs" aria-label="Dashboards">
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
