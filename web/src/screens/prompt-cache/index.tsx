// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The prompt cache screen: #/prompt-cache lists operations by tier, #/prompt-cache/<operation> opens one.
// It has no sidebar entry of its own: nav highlights the Cache entry.
import type { ScreenDef } from '../../shell/screens';
import { PromptCache } from './PromptCache';
import './prompt-cache.css';

export const screens: ScreenDef[] = [
  { path: 'prompt-cache', nav: 'cache', render: (rest, query) => <PromptCache open={rest[0]} query={query} /> },
];
