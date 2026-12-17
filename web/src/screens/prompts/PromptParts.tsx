// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { PROMPT_TABS } from './tabs';

// PromptParts is the row under the Prompts header that picks its part, the prompts or the variables. It is the
// grey segmented control a filter uses, so the header's tabs stay the only violet row.
export function PromptParts({ value }: { value: 'prompts' | 'variables' }) {
  return (
    <nav className="content pr-parts" aria-label="Prompts">
      <div className="seg">
        {PROMPT_TABS.map((t) => (
          <a key={t.value} href={t.href} className={t.value === value ? 'on' : undefined} aria-current={t.value === value ? 'page' : undefined}>
            {t.label}
          </a>
        ))}
      </div>
    </nav>
  );
}
