// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The catalog screen: #/catalog lists the identities, #/catalog/<lab>/<model> opens one. The shell
// decodes each path segment, so the identity is the segments joined again with a slash.
import './catalog.css';
import type { NavEntry, ScreenDef } from '../../shell/screens';
import { CatalogList } from './Catalog';
import { IdentityPage } from './Identity';

function CatalogScreen({ rest, query }: { rest: string[]; query: URLSearchParams }) {
  if (!rest.length) return <CatalogList query={query} />;
  const id = `${rest[0]}/${rest.slice(1).join('/')}`;
  // Keyed by the identity: another one starts fresh.
  return <IdentityPage key={id} id={id} />;
}

export const screens: ScreenDef[] = [
  { path: 'catalog', render: (rest, query) => <div className="ct"><CatalogScreen rest={rest} query={query} /></div> },
];

export const nav: NavEntry[] = [{ path: 'catalog', label: 'Catalog', icon: 'book', order: 32 }];
