// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The catalog screen: #/catalog lists the identities, #/catalog/<lab>/<model> opens one. The shell
// decodes each path segment, so the identity is the segments joined again with a slash. An address with one
// part (#/catalog/acme) names no identity: the page says so under that part as it was written, "acme".
import './catalog.css';
import './catalog-list.css';
import type { ScreenDef } from '../../shell/screens';
import { CatalogList } from './Catalog';
import { IdentityPage } from './Identity';

function CatalogScreen({ rest }: { rest: string[] }) {
  if (!rest.length) return <CatalogList />;
  const id = rest.join('/');
  // Keyed by the identity: another one starts fresh.
  return <IdentityPage key={id} id={id} />;
}

export const screens: ScreenDef[] = [
  { path: 'catalog', render: (rest) => <div className="ct"><CatalogScreen rest={rest} /></div> },
];
