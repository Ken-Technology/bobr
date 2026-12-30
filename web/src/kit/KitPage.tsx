// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The kit page of the fixtures demo: every primitive of web/src/ui in each of its states, for screenshots and
// review. A group is one file web/src/ui/<slug>.kit.tsx that exports `kit`; #/kit shows every group and
// #/kit/<slug> one. web/src/fixtures/install.ts registers the page, so the production build has none.
import { type ReactNode, useLayoutEffect } from 'react';
import { EmptyState, PageHeader } from '../ui/kit';
import './kit.css';

export interface KitEntry { title: string; render(): ReactNode }

const modules = import.meta.glob<{ kit?: KitEntry[] }>('../ui/*.kit.tsx', { eager: true });

// kitGroups is each file's entries under its slug, the file's name before ".kit.tsx", in slug order.
export const kitGroups: { slug: string; entries: KitEntry[] }[] = Object.entries(modules)
  .map(([file, m]) => ({ slug: file.slice(file.lastIndexOf('/') + 1, -'.kit.tsx'.length), entries: m.kit ?? [] }))
  .sort((a, b) => a.slug.localeCompare(b.slug));

// Entry draws one entry as a component of its own, so an entry's render may use hooks.
function Entry({ entry }: { entry: KitEntry }) {
  return <>{entry.render()}</>;
}

export function KitPage({ slug }: { slug?: string }) {
  const shown = slug ? kitGroups.filter((g) => g.slug === slug) : kitGroups;
  // The app scrolls inside its page; here the document grows, so a full-page screenshot holds every entry.
  useLayoutEffect(() => {
    document.documentElement.classList.add('kit-tall');
    return () => document.documentElement.classList.remove('kit-tall');
  }, []);
  return (
    <>
      <PageHeader icon="grid" title="Kit" />
      <div className="scroll">
        <div className="kit">
          <nav className="kit-nav" aria-label="Kit groups">
            <a className="qlink" href="#/kit" aria-current={slug ? undefined : 'page'}>All</a>
            {kitGroups.map((g) => (
              <a key={g.slug} className="qlink" href={`#/kit/${g.slug}`} aria-current={g.slug === slug ? 'page' : undefined}>{g.slug}</a>
            ))}
          </nav>
          {shown.flatMap((g) => g.entries.map((entry) => (
            <section key={`${g.slug}/${entry.title}`} className="kit-sec" data-kit={g.slug}>
              <h2>{entry.title}</h2>
              <Entry entry={entry} />
            </section>
          )))}
          {!shown.length && <EmptyState gone icon="grid" title={`No kit group named ${slug}`} link={{ label: 'Show every group', href: '#/kit' }} />}
        </div>
      </div>
    </>
  );
}
