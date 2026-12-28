// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from 'vitest';
import { screen, waitFor, within } from '@testing-library/react';
import { api, type ApiRequest, setTransport } from '../../api/client';
import { changeSetFixtures } from '../../fixtures/changeSets';
import { type FixtureRoute, fixtureTransport } from '../../fixtures/transport';
import { renderWithApp } from '../../test/render';
import { describeLabels, labelWrites, promptActions } from './PromptsBulk';
import { promptFixtures } from './fixtures';
import type { PromptSummary } from './shared/types';

function open(prompts = promptFixtures()) {
  const seen: ApiRequest[] = [];
  const post = changeSetFixtures.find((r) => r.method === 'POST')!;
  const spy: FixtureRoute = { method: 'POST', path: '/admin/v1/change-sets', reply: (req, m) => { seen.push(req); return post.reply(req, m); } };
  const app = renderWithApp({ hash: '#/prompts', routes: [spy, ...changeSetFixtures, ...prompts] });
  return { ...app, seen };
}

const tick = async (user: ReturnType<typeof open>['user'], ...names: string[]) => {
  for (const n of names) await user.click(await screen.findByRole('checkbox', { name: `Select ${n}` }));
};
const bar = () => screen.getByRole('group', { name: 'Selected prompts' });
const pills = (name: string) => [...screen.getByRole('link', { name }).closest('tr')!.querySelectorAll('.pill')].map((p) => p.textContent);

describe('prompts bulk', () => {
  it('points a label at the newest version of two prompts, as one change set', async () => {
    const { user, seen } = open();
    await tick(user, 'support/reply-system', 'support/tone');
    expect(within(bar()).getByText('2 selected')).toBeTruthy();
    await user.click(within(bar()).getByRole('button', { name: 'Move a label' }));
    const drawer = screen.getByRole('dialog', { name: 'Move a label · 2 prompts' });
    expect(within(drawer).getByText('Pick a label.')).toBeTruthy();
    await user.selectOptions(within(drawer).getByLabelText('Label'), 'staging');
    expect(within(drawer).getByRole('button', { name: "Move it to each prompt's newest version" }).getAttribute('aria-pressed')).toBe('true');
    await user.click(within(drawer).getByRole('button', { name: 'Review changes' }));
    const review = await within(drawer).findByRole('list', { name: 'What changes' });
    expect([...review.querySelectorAll(':scope > li')].map((li) => li.textContent)).toEqual([
      'support/reply-systemMoves staging to v3 (was v2).',
      'support/tonePuts staging on v1.',
    ]);
    expect(within(review).getAllByText('staging').every((s) => s.className === 'mono')).toBe(true);
    expect(JSON.parse(seen[0].body!)).toEqual({
      title: 'Move the label staging to the newest version of 2 prompts',
      writes: [
        { kind: 'prompt_labels', name: 'support/reply-system', patch: { labels: { staging: 3 } } },
        { kind: 'prompt_labels', name: 'support/tone', patch: { labels: { staging: 1 } } },
      ],
    });
    await user.click(within(drawer).getByRole('button', { name: 'Apply 2 changes' }));
    const done = await screen.findByText(/^Moved the label staging to the newest version of 2 prompts\./);
    expect(done.closest('[role="status"]')!.textContent).toContain('One entry in history.');
    await waitFor(() => expect(pills('support/reply-system')).toEqual(['production v1', 'staging v3']));
    expect(pills('support/tone')).toEqual(['production v1', 'staging v1']);
  });

  it('removes a label only from the prompts that have it', async () => {
    const { user, seen } = open();
    await tick(user, 'onboarding/welcome', 'support/reply-system', 'support/tone');
    await user.click(within(bar()).getByRole('button', { name: 'Move a label' }));
    const drawer = screen.getByRole('dialog', { name: 'Move a label · 3 prompts' });
    await user.selectOptions(within(drawer).getByLabelText('Label'), 'staging');
    await user.click(within(drawer).getByRole('button', { name: 'Remove it' }));
    await user.click(within(drawer).getByRole('button', { name: 'Review changes' }));
    const review = await within(drawer).findByRole('list', { name: 'What changes' });
    expect([...review.querySelectorAll(':scope > li')].map((li) => li.textContent)).toEqual([
      'onboarding/welcomeRemoves staging (was v3).',
      'support/reply-systemRemoves staging (was v2).',
    ]);
    expect(JSON.parse(seen[0].body!).writes).toEqual([
      { kind: 'prompt_labels', name: 'onboarding/welcome', patch: { labels: { staging: null } } },
      { kind: 'prompt_labels', name: 'support/reply-system', patch: { labels: { staging: null } } },
    ]);
    await user.click(within(drawer).getByRole('button', { name: 'Apply 2 changes' }));
    expect(await screen.findByText(/^Removed the label staging from 2 prompts\./)).toBeTruthy();
    await waitFor(() => expect(pills('support/reply-system')).toEqual(['production v1']));
  });

  it('holds a label move that would break a binding, or that has nothing to do', async () => {
    const { user } = open();
    await tick(user, 'support/reply-system');
    await user.click(within(bar()).getByRole('button', { name: 'Move a label' }));
    let drawer = screen.getByRole('dialog', { name: 'Move a label · support/reply-system' });
    await user.selectOptions(within(drawer).getByLabelText('Label'), 'production');
    await user.click(within(drawer).getByRole('button', { name: 'Remove it' }));
    expect(within(drawer).getByText('support/reply-system is bound at production by operation support.reply. Bind that operation to another label first, or untick it.')).toBeTruthy();
    await user.click(within(drawer).getByRole('button', { name: 'Cancel' }));

    await user.click(within(bar()).getByRole('button', { name: 'Clear' }));
    await tick(user, 'support/tone');
    await user.click(within(bar()).getByRole('button', { name: 'Move a label' }));
    drawer = screen.getByRole('dialog', { name: 'Move a label · support/tone' });
    await user.selectOptions(within(drawer).getByLabelText('Label'), 'staging');
    await user.click(within(drawer).getByRole('button', { name: 'Remove it' }));
    expect(within(drawer).getByText('None of these prompts has the label staging.')).toBeTruthy();
    expect((within(drawer).getByRole('button', { name: 'Review changes' }) as HTMLButtonElement).disabled).toBe(true);
  });

  it('takes Rename for two prompts, and renames one into another folder', async () => {
    const row = (name: string) => ({ name, labels: {}, bindings: [] }) as unknown as PromptSummary;
    const rename = promptActions({ labels: [] }).find((a) => a.label === 'Rename')!;
    expect(rename.why!([row('support/tone'), row('support/triage')])).toBeUndefined();

    const { user } = open();
    await tick(user, 'onboarding/welcome');
    await user.click(within(bar()).getByRole('button', { name: 'Rename' }));
    const drawer = await screen.findByRole('dialog');
    const box = within(drawer).getAllByRole('textbox')[0];
    await user.clear(box);
    await user.type(box, 'growth/welcome');
    await user.click(within(drawer).getByRole('button', { name: 'Review changes' }));
    await user.click(await within(drawer).findByRole('button', { name: 'Apply 1 change' }));
    // The row's link is the table's own, named by the whole name: the new folder before the last part.
    const renamed = await screen.findByRole('link', { name: 'growth/welcome' });
    expect(within(renamed).getByText('growth/').className).toBe('pr-dir');
  });

  it("shows the server's refusal to rename a prompt another prompt includes", async () => {
    const { user } = open();
    await tick(user, 'support/tone');
    await user.click(within(bar()).getByRole('button', { name: 'Rename' }));
    const drawer = await screen.findByRole('dialog');
    const box = within(drawer).getAllByRole('textbox')[0];
    await user.clear(box);
    await user.type(box, 'style/tone');
    await user.click(within(drawer).getByRole('button', { name: 'Review changes' }));
    expect((await within(drawer).findByRole('alert')).textContent).toBe(
      'prompt support/tone is still used by support/triage v1 (an include); prompt support/tone is still used by support/triage v2 (an include)',
    );
    expect(within(drawer).queryByRole('list', { name: 'What changes' })).toBeNull();
  });

  it('holds Delete for a prompt still bound', async () => {
    const { user } = open();
    await tick(user, 'support/tone', 'support/triage');
    await user.click(within(bar()).getByRole('button', { name: 'Delete' }));
    const drawer = screen.getByRole('dialog', { name: 'Delete · 2 prompts' });
    expect(within(drawer).getByText('support/triage is still bound by operation support.classify. Bind another prompt there first, or untick it.')).toBeTruthy();
    // A prompt's name is a name: the text face, as its row in the list has it.
    const names = [...drawer.querySelectorAll('.pr-bulk-names li')];
    expect(names.map((li) => li.textContent)).toEqual(['support/tone', 'support/triage']);
    expect(names.some((li) => li.classList.contains('mono'))).toBe(false);
    expect((within(drawer).getByRole('button', { name: 'Review changes' }) as HTMLButtonElement).disabled).toBe(true);
  });

  it("sends each prompt's delete with its labels, and shows the server's refusal of one another prompt includes", async () => {
    const { user, seen } = open();
    await tick(user, 'onboarding/welcome', 'support/tone');
    await user.click(within(bar()).getByRole('button', { name: 'Delete' }));
    const drawer = screen.getByRole('dialog', { name: 'Delete · 2 prompts' });
    await user.click(within(drawer).getByRole('button', { name: 'Review changes' }));
    expect((await within(drawer).findByRole('alert')).textContent).toBe(
      'prompt support/tone is still used by support/triage v1 (an include); prompt support/tone is still used by support/triage v2 (an include)',
    );
    expect(JSON.parse(seen[0].body!).writes).toEqual([
      { kind: 'prompt', name: 'onboarding/welcome', delete: true, expected_version: 3 },
      { kind: 'prompt_labels', name: 'onboarding/welcome', delete: true },
      { kind: 'prompt', name: 'support/tone', delete: true, expected_version: 1 },
      { kind: 'prompt_labels', name: 'support/tone', delete: true },
    ]);
    expect(screen.getByRole('link', { name: 'support/tone' })).toBeTruthy();
  });

  it('deletes two prompts and their labels as one change set', async () => {
    // A prompt with no labels and nothing that uses it, beside the seeds: its delete has no labels write.
    const prompts = promptFixtures();
    setTransport(fixtureTransport(prompts));
    await api.send('PUT', `/admin/v1/objects/prompt/${encodeURIComponent('notes/old')}`, { spec: { type: 'text', text: 'An old note.' }, expected_version: 0 });
    const { user, seen } = open(prompts);
    await tick(user, 'notes/old', 'onboarding/welcome');
    await user.click(within(bar()).getByRole('button', { name: 'Delete' }));
    const drawer = screen.getByRole('dialog', { name: 'Delete · 2 prompts' });
    await user.click(within(drawer).getByRole('button', { name: 'Review changes' }));
    const apply = await within(drawer).findByRole('button', { name: 'Delete 2 prompts' });
    expect(apply.className).toContain('danger');
    expect([...within(drawer).getByRole('list', { name: 'What changes' }).querySelectorAll(':scope > li')].map((li) => li.textContent)).toEqual([
      'notes/oldpromptDeletes the prompt.',
      'onboarding/welcomepromptDeletes the prompt.',
      'onboarding/welcomeprompt labelsRemoves staging (was v3).',
    ]);
    expect(JSON.parse(seen[0].body!).writes).toEqual([
      { kind: 'prompt', name: 'notes/old', delete: true, expected_version: 1 },
      { kind: 'prompt', name: 'onboarding/welcome', delete: true, expected_version: 3 },
      { kind: 'prompt_labels', name: 'onboarding/welcome', delete: true },
    ]);
    await user.click(apply);
    const done = await screen.findByText(/^Deleted 2 prompts\./);
    expect(done.closest('[role="status"]')!.textContent).toContain('One entry in history.');
    await waitFor(() => expect(screen.queryByRole('link', { name: 'onboarding/welcome' })).toBeNull());
    expect(screen.queryByRole('link', { name: 'notes/old' })).toBeNull();
    expect(screen.getByRole('link', { name: 'support/tone' })).toBeTruthy();
  });

  it('starts a new search from nothing ticked', async () => {
    const { user } = open();
    await tick(user, 'support/tone', 'onboarding/welcome');
    expect(within(bar()).getByText('2 selected')).toBeTruthy();
    await user.type(screen.getByRole('textbox', { name: 'Search prompts' }), 'support/{Enter}');
    await waitFor(() => expect(screen.queryByRole('link', { name: 'onboarding/welcome' })).toBeNull());
    expect(screen.queryByRole('group', { name: 'Selected prompts' })).toBeNull();
    expect((screen.getByRole('checkbox', { name: 'Select support/tone' }) as HTMLInputElement).checked).toBe(false);
  });

  it('shows a read user no checkboxes', async () => {
    const reader: FixtureRoute = {
      method: 'GET', path: '/admin/v1/me', reply: () => ({ body: { project: 'demo', name: 'bo@example.com', kind: 'user', role: 'read' } }),
    };
    renderWithApp({ hash: '#/prompts', routes: [reader, ...promptFixtures()] });
    await screen.findByRole('link', { name: 'support/tone' });
    expect(screen.queryByRole('checkbox')).toBeNull();
  });
});

const P = (name: string, labels: Record<string, number>, newest: number) =>
  ({ name, type: 'text', newest_version: newest, labels, updated_at: '2026-12-01T10:00:00Z', updated_by: 'ana@example.com', bindings: [] }) as PromptSummary;

describe('labelWrites', () => {
  it('points a label with a patch, or makes the labels of a prompt that has none', () => {
    expect(labelWrites([P('support/tone', { production: 1 }, 3), P('support/new', {}, 2)], 'staging', 'point')).toEqual([
      { kind: 'prompt_labels', name: 'support/tone', patch: { labels: { staging: 3 } } },
      { kind: 'prompt_labels', name: 'support/new', spec: { labels: { staging: 2 } } },
    ]);
  });

  it('removes a label only where it is', () => {
    expect(labelWrites([P('a/one', { production: 1, staging: 2 }, 3), P('a/two', { production: 1 }, 1)], 'staging', 'remove')).toEqual([
      { kind: 'prompt_labels', name: 'a/one', patch: { labels: { staging: null } } },
    ]);
  });
});

describe('describeLabels', () => {
  const change = (before: Record<string, number>, after: Record<string, number>) =>
    ({ kind: 'prompt_labels', before: { labels: before }, after: { labels: after } }) as unknown as Parameters<typeof describeLabels>[0];

  it('says each label put on a version, moved or removed, in the one word the page uses for it', () => {
    expect(describeLabels(change({ staging: 1, canary: 2 }, { staging: 3, production: 3 }))).toEqual([
      'Removed `canary` (was v2).', 'Put `production` on v3.', 'Moved `staging` to v3 (was v1).',
    ]);
  });

  it('reads a label named constructor on the side that holds it only', () => {
    expect(describeLabels(change({}, { constructor: 3 }))).toEqual(['Put `constructor` on v3.']);
    expect(describeLabels(change({ constructor: 3 }, {}))).toEqual(['Removed `constructor` (was v3).']);
  });
});
