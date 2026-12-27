// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { navigate } from '../../shell/route';
import { Segmented } from '../../ui/kit';
import { PROMPT_TABS } from './tabs';

// PromptParts is the scope switch of the two lists of Operations > Prompts, the first control of each one's
// toolbar: the prompts, or every variable across them. It is the kit's grey segmented control, as on Traces, so
// the header's tabs stay the only violet row.
export function PromptParts({ value }: { value: 'prompts' | 'variables' }) {
  return (
    <Segmented<string> className="pk-hide" label="Prompts" value={value} options={PROMPT_TABS}
      onChange={(v) => navigate(PROMPT_TABS.find((t) => t.value === v)!.href)} />
  );
}
