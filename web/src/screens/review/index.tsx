// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The review page: the review queue and the retirement map. It is a tab of Models (shell/sections.ts).
import './review.css';
import type { ScreenDef } from '../../shell/screens';
import { Review } from './Review';

export const screens: ScreenDef[] = [
  { path: 'review', render: (_rest, query) => <div className="rv"><Review query={query} /></div> },
];
