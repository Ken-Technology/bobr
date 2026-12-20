// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { href } from '../../shell/route';

// PROMPT_TABS are the parts of Operations > Prompts, the row under its header: the prompts, and every variable
// across them.
export const PROMPT_TABS: { value: 'prompts' | 'variables'; label: string; href: string }[] = [
  { value: 'prompts', label: 'All prompts', href: href('prompts') },
  { value: 'variables', label: 'Variables', href: href('prompt-variables') },
];
