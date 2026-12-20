// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Replace a model everywhere: #/replace?from=<a>[,<b>][&to=<model>][&vendor=<v>&vendor_model=<id>], under
// Models > Models. A new address starts the page over.
import type { ScreenDef } from '../../shell/screens';
import { parseReplace } from './replace';
import { ReplacePage } from './ReplacePage';
import './replace.css';

export const screens: ScreenDef[] = [
  { path: 'replace', nav: 'models', render: (_rest, query) => <ReplacePage key={query.toString()} address={parseReplace(query)} /> },
];
