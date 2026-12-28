// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from 'vitest';
import { api, setTransport } from '../../api/client';
import type { ApiObject } from '../../api/types';
import { fixtureTransport } from '../../fixtures/transport';
import { fixtures as registry } from '../registry/fixtures';
import { promptFixtures } from './fixtures';
import type { Summaries } from './shared/types';

describe('the demo: what binds a prompt', () => {
  it("lists a binding only where the demo's operation names the prompt in its settings, at the same label or version", async () => {
    setTransport(fixtureTransport([...promptFixtures(), ...registry]));
    const { prompts } = await api.get<Summaries>('/admin/v1/prompts');
    const bound = prompts.flatMap((p) => p.bindings.map((b) => ({ prompt: p.name, ...b })));
    // The list's "+N" is seen in the demo: one prompt has more bindings than a row names.
    expect(prompts.filter((p) => p.bindings.length > 2).map((p) => p.name)).toEqual(['support/reply-system']);
    expect(bound.map((b) => `${b.prompt} < ${b.kind} ${b.name}`)).toEqual([
      'billing/invoice-note < operation billing.note', 'support/reply-system < operation support.reply',
      'support/reply-system < operation support.draft', 'support/reply-system < operation agents.plan', 'support/triage < operation support.classify',
    ]);
    for (const b of bound) {
      const o = await api.get<ApiObject>(`/admin/v1/objects/${b.kind}/${b.name}`);
      const said = (o.spec as { settings?: { prompt?: { name: string; label?: string; version?: number } } }).settings?.prompt;
      expect(said, `${b.kind} ${b.name}`).toEqual({ name: b.prompt, ...(b.label ? { label: b.label } : {}), ...(b.version ? { version: b.version } : {}) });
    }
  });
});
