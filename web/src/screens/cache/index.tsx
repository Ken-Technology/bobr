// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The cache screen: #/cache shows what the response cache saved, #/cache/<operation> opens one operation
// beside the list. ?range=1h|24h|7d|30d|all keeps the range (?since= and ?until= a custom one; the ?window=
// of an older link still opens its range) and ?sort= the sort.
import type { ScreenDef } from '../../shell/screens';
import { Responses } from './Responses';
import './cache.css';

export const screens: ScreenDef[] = [{ path: 'cache', render: (rest, query) => <Responses open={rest[0]} query={query} /> }];
