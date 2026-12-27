// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Replace a model everywhere: #/replace?from=<a>[,<b>][&to=<model>][&vendor=<v>&vendor_model=<id>], under
// Models > Models. A new address starts the page over.
import type { ScreenDef } from '../../shell/screens';
import { parseReplace } from './replace';
import { ReplacePage } from './ReplacePage';
import './replace.css';

export const screens: ScreenDef[] = [
  // Keyed by the models to replace and the vendor's id: another pair is another replace. The picked model (to) is
  // no part of the key: the page writes it in the address as the person picks, and stays the same page.
  {
    path: 'replace', nav: 'models',
    render: (_rest, query) => {
      const address = parseReplace(query);
      return <ReplacePage key={[address.from.join(','), address.vendor ?? '', address.vendorModel ?? ''].join(' ')} address={address} />;
    },
  },
];
