// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The prompt cache screen: #/prompt-cache lists operations by tier, a row per variant and vendor, and
// #/prompt-cache/<operation>/<variant>/<vendor> opens that row's operation beside the list
// (#/prompt-cache/<operation> its first row). It is not a tab of its own: nav lights Calls > Cache.
import type { ScreenDef } from '../../shell/screens';
import { PromptCache } from './PromptCache';
import './prompt-cache.css';

export const screens: ScreenDef[] = [
  { path: 'prompt-cache', nav: 'cache', render: (rest, query) => <PromptCache open={rest[0]} variant={rest[1]} vendor={rest[2]} query={query} /> },
];
