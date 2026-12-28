// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from 'vitest';
import { api, setTransport } from '../../api/client';
import { changeSetFixtures } from '../../fixtures/changeSets';
import { fixtureTransport } from '../../fixtures/transport';
import { promptFixtures } from './fixtures';
import type { Summaries } from './shared/types';

const rename = (name: string, to: string, dryRun = false) => api.send<{ changes: { name: string; renamed_from?: string }[] }>(
  'POST', `/admin/v1/objects/prompt/${encodeURIComponent(name)}/rename`, { to }, { dryRun });

describe('prompt rename (fixture)', () => {
  it('moves the prompt with its labels and bindings, and refuses as the server does', async () => {
    setTransport(fixtureTransport(promptFixtures()));
    const dry = await rename('support/reply-system', 'support/reply', true);
    expect(dry.changes[0]).toMatchObject({ name: 'support/reply', renamed_from: 'support/reply-system' });
    await rename('support/reply-system', 'support/reply');
    const list = await api.get<Summaries>('/admin/v1/prompts');
    const moved = list.prompts.find((p) => p.name === 'support/reply')!;
    expect(moved.labels).toEqual({ production: 1, staging: 2 });
    expect(moved.bindings.map((b) => b.name)).toEqual(['support.reply', 'support.draft', 'agents.plan']);
    expect(list.prompts.some((p) => p.name === 'support/reply-system')).toBe(false);
    await expect(rename('support/gone', 'support/x')).rejects.toMatchObject({ status: 404 });
    await expect(rename('support/tone', 'support/triage')).rejects.toMatchObject({ status: 409 });
    await expect(rename('support/tone', 'support/tone')).rejects.toMatchObject({ status: 400 });
    await expect(rename('support/tone', 'Support/Tone')).rejects.toMatchObject({ status: 400 });
    // support/triage includes support/tone, and a rename ends the old name.
    await expect(rename('support/tone', 'style/tone', true)).rejects.toMatchObject({
      status: 409,
      message: 'prompt support/tone is still used by support/triage v1 (an include); prompt support/tone is still used by support/triage v2 (an include)',
    });
  });
});

describe('prompt change sets (fixture)', () => {
  type Result = { change_set: { id: number } | null };
  const labelsOf = async (name: string) => (await api.get<Summaries>('/admin/v1/prompts')).prompts.find((p) => p.name === name)?.labels;

  it('undoes a set of label moves in one step', async () => {
    setTransport(fixtureTransport([...changeSetFixtures, ...promptFixtures()]));
    const set = await api.send<Result>('POST', '/admin/v1/change-sets', {
      writes: [
        { kind: 'prompt_labels', name: 'support/reply-system', patch: { labels: { staging: 3 } } },
        { kind: 'prompt_labels', name: 'support/tone', patch: { labels: { staging: 1 } } },
      ],
    });
    expect(await labelsOf('support/tone')).toEqual({ production: 1, staging: 1 });
    await api.send('POST', `/admin/v1/change-sets/${set.change_set!.id}/revert`);
    expect(await labelsOf('support/reply-system')).toEqual({ production: 1, staging: 2 });
    expect(await labelsOf('support/tone')).toEqual({ production: 1 });
  });

  it('refuses deleting a prompt, or removing a label, that an include uses, as the server does', async () => {
    setTransport(fixtureTransport([...changeSetFixtures, ...promptFixtures()]));
    const send = (writes: unknown[]) => api.send<Result>('POST', '/admin/v1/change-sets', { writes }, { dryRun: true });
    await expect(send([
      { kind: 'prompt', name: 'support/tone', delete: true },
      { kind: 'prompt_labels', name: 'support/tone', delete: true },
    ])).rejects.toMatchObject({ status: 409, message: expect.stringMatching(/^prompt support\/tone is still used by support\/triage v1 \(an include\);/) });
    // support/triage holds {{> support/tone@production}}, which follows production; a label no include uses goes.
    await expect(send([{ kind: 'prompt_labels', name: 'support/tone', patch: { labels: { production: null } } }])).rejects.toMatchObject({
      status: 409,
      message: 'label production of support/tone is still used by support/triage v1 (an include); label production of support/tone is still used by support/triage v2 (an include)',
    });
    await send([{ kind: 'prompt_labels', name: 'support/reply-system', patch: { labels: { staging: null } } }]);
  });

  it('brings a deleted prompt back with its labels', async () => {
    setTransport(fixtureTransport([...changeSetFixtures, ...promptFixtures()]));
    const set = await api.send<Result>('POST', '/admin/v1/change-sets', {
      writes: [
        { kind: 'prompt', name: 'onboarding/welcome', delete: true, expected_version: 3 },
        { kind: 'prompt_labels', name: 'onboarding/welcome', delete: true },
      ],
    });
    expect(await labelsOf('onboarding/welcome')).toBeUndefined();
    await api.send('POST', `/admin/v1/change-sets/${set.change_set!.id}/revert`);
    expect(await labelsOf('onboarding/welcome')).toEqual({ staging: 3 });
  });
});
