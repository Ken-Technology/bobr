// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { beforeAll, describe, expect, it } from 'vitest';
import { screen, waitFor, within } from '@testing-library/react';
import type { ApiRequest } from '../../api/client';
import { renderWithApp } from '../../test/render';
import type { FixtureRoute } from '../../fixtures/transport';
import { promptFixtures } from './fixtures';
import type { CheckResult } from './shared/types';

// jsdom has no layout: CodeMirror (the version view's editor) measures text through ranges, so they
// answer empty rects.
beforeAll(() => {
  const none = () => ({ x: 0, y: 0, top: 0, left: 0, right: 0, bottom: 0, width: 0, height: 0, toJSON: () => ({}) }) as DOMRect;
  Range.prototype.getBoundingClientRect = none;
  Range.prototype.getClientRects = () => ({ length: 0, item: () => null, [Symbol.iterator]: [][Symbol.iterator] }) as unknown as DOMRectList;
});

const LABELS = '#/prompts/support%2Freply-system?tab=labels';

const signedInAs = (role: 'read' | 'change' | 'admin'): FixtureRoute => ({
  method: 'GET', path: '/admin/v1/me', reply: () => ({ body: { project: 'demo', name: 'bo@example.com', kind: 'user', role } }),
});

// checkAnswer answers every check with checks, ok when no check that is not advisory failed.
const checkAnswer = (label: string, checks: CheckResult[]): FixtureRoute => ({
  method: 'POST',
  path: '/admin/v1/prompts/support%2Freply-system/check',
  reply: (req) => {
    const body = JSON.parse(req.body!);
    return {
      body: {
        name: 'support/reply-system', label, from_version: 2, version: body.version, protected: label === 'production',
        ok: checks.every((c) => c.ok || c.advisory), checks,
      },
    };
  },
});

const PASSING: CheckResult[] = [
  { name: 'render', ok: true, message: 'v3 renders with each of its examples.' },
  { name: 'variables', ok: true, message: 'No new required variable.' },
  { name: 'includes', ok: true, message: 'Every include resolves.' },
];

const dialog = () => screen.getByRole('complementary', { name: 'Move a label of support/reply-system' });
const moves = (calls: ApiRequest[]) => calls.filter((c) => c.method === 'PUT' && c.path.includes('/labels/'));
const checkLine = (name: string) => within(dialog()).getByText(name, { selector: '.pr-check > .mono' }).closest('li') as HTMLElement;
const toasts = () => document.querySelector('.toasts') as HTMLElement;

async function open(label: string, routes: FixtureRoute[]) {
  const out = renderWithApp({ routes: [...routes, ...promptFixtures()], hash: LABELS });
  await out.user.click(await screen.findByRole('button', { name: `Promote ${label}` }));
  await within(dialog()).findByText(/protected/);
  return out;
}

describe('promote dialog', () => {
  it('runs the checks before a move and keeps Move off for a change person when one fails', async () => {
    const { calls } = await open('production', [signedInAs('change')]);
    const check = calls.find((c) => c.path.endsWith('/check'))!;
    expect(JSON.parse(check.body!)).toEqual({ version: 3, label: 'production' });
    expect(within(dialog()).getByText('Moves production from v1 to v3. production is protected: a failed check stops the move, unless an admin moves it anyway.')).toBeTruthy();
    const variables = checkLine('variables');
    expect(within(variables).getByRole('img', { name: 'Failed' })).toBeTruthy();
    expect(variables.textContent).toContain('v3 needs plan, which v1 does not.');
    expect(within(checkLine('render')).getByRole('img', { name: 'Passed' })).toBeTruthy();
    // The mark is the kit's, first in the line; no dot with a word.
    expect([variables.firstElementChild!.getAttribute('role'), variables.querySelector('.st')]).toEqual(['img', null]);
    expect(within(dialog()).getByText('A check failed. Only an admin can move this label anyway.')).toBeTruthy();
    expect((within(dialog()).getByRole('button', { name: 'Move' }) as HTMLButtonElement).disabled).toBe(true);
    expect(within(dialog()).queryByRole('button', { name: 'Move anyway' })).toBeNull();
  });

  it('lets an admin move anyway, with force and the note', async () => {
    const { calls, user } = await open('production', []);
    await user.type(within(dialog()).getByLabelText('Note (optional)'), 'Plan is sent now');
    await user.click(within(dialog()).getByRole('button', { name: 'Move anyway' }));
    await waitFor(() => expect(screen.queryByRole('complementary', { name: 'Move a label of support/reply-system' })).toBeNull());
    const [move] = moves(calls);
    expect(move.path).toBe('/admin/v1/prompts/support%2Freply-system/labels/production');
    expect(JSON.parse(move.body!)).toEqual({ version: 3, force: true });
    expect(move.headers['X-Bobr-Reason']).toBe('Plan is sent now');
    // The detail loads again: production names v3 now.
    expect(await screen.findByRole('link', { name: 'v3' })).toBeTruthy();
    expect(within(toasts()).getByText('Moved the label production to v3.')).toBeTruthy();
  });

  it('moves a label whose checks pass without force, an empty note sent as no header', async () => {
    const { calls, user } = await open('staging', [signedInAs('change'), checkAnswer('staging', PASSING)]);
    expect([...within(dialog()).getAllByRole('listitem')].map((li) => li.textContent)).toEqual([
      'renderv3 renders with each of its examples.',
      'variablesNo new required variable.',
      'includesEvery include resolves.',
    ]);
    expect(within(dialog()).getAllByRole('img', { name: 'Passed' })).toHaveLength(3);
    await user.click(within(dialog()).getByRole('button', { name: 'Move' }));
    await waitFor(() => expect(moves(calls)).toHaveLength(1));
    expect(moves(calls)[0].path).toBe('/admin/v1/prompts/support%2Freply-system/labels/staging');
    expect(JSON.parse(moves(calls)[0].body!)).toEqual({ version: 3, force: false });
    expect(moves(calls)[0].headers).not.toHaveProperty('X-Bobr-Reason');
    expect(await within(toasts()).findByText('Moved the label staging to v3.')).toBeTruthy();
  });

  it('says no toast when the label already names the version: the panel stays open with the answer', async () => {
    const { user } = await open('staging', [signedInAs('change'), checkAnswer('staging', PASSING)]);
    await user.selectOptions(within(dialog()).getByLabelText('Version'), 'v2');
    await waitFor(() => expect((within(dialog()).getByRole('button', { name: 'Move' }) as HTMLButtonElement).disabled).toBe(false));
    await user.click(within(dialog()).getByRole('button', { name: 'Move' }));
    expect(await within(dialog()).findByText('staging already names v2.')).toBeTruthy();
    expect(screen.queryByText(/^Moved the label /)).toBeNull();
  });

  it('moves a label that is not protected even when a check fails, as the server does', async () => {
    const failed: CheckResult = { name: 'variables', ok: false, message: 'v3 needs plan, which v2 does not.' };
    const { calls, user } = await open('staging', [signedInAs('change'), checkAnswer('staging', [PASSING[0], failed])]);
    expect(within(dialog()).getByText('Moves staging from v2 to v3. staging is not protected.')).toBeTruthy();
    expect(within(checkLine('variables')).getByRole('img', { name: 'Failed' })).toBeTruthy();
    expect(within(dialog()).queryByText('A check failed. Only an admin can move this label anyway.')).toBeNull();
    await user.type(within(dialog()).getByLabelText('Note (optional)'), 'Try the plan on staging');
    await user.click(within(dialog()).getByRole('button', { name: 'Move' }));
    await waitFor(() => expect(moves(calls)).toHaveLength(1));
    expect(JSON.parse(moves(calls)[0].body!)).toEqual({ version: 3, force: false });
  });

  it('shows a failed advisory check as a warning that does not stop the move', async () => {
    const advisory: CheckResult = { name: 'evals', ok: false, advisory: true, message: 'The eval score fell from 0.91 to 0.88.' };
    const { calls, user } = await open('production', [signedInAs('change'), checkAnswer('production', [...PASSING, advisory])]);
    const evals = checkLine('evals');
    const mark = within(evals).getByRole('img', { name: 'Warning' });
    expect(mark.getAttribute('data-tone')).toBe('warn');
    expect(within(dialog()).queryByText('A check failed. Only an admin can move this label anyway.')).toBeNull();
    await user.type(within(dialog()).getByLabelText('Note (optional)'), 'Small drop is fine');
    await user.click(within(dialog()).getByRole('button', { name: 'Move' }));
    await waitFor(() => expect(moves(calls)).toHaveLength(1));
    expect(JSON.parse(moves(calls)[0].body!)).toEqual({ version: 3, force: false });
  });

  it('shows the message of a refused move', async () => {
    const refused: FixtureRoute = {
      method: 'PUT',
      path: '/admin/v1/prompts/support%2Freply-system/labels/staging',
      reply: () => ({ status: 409, body: { error: { code: 'check_failed', message: 'moving staging to v3 failed a check: includes', checks: [] } } }),
    };
    const { user } = await open('staging', [refused, checkAnswer('staging', PASSING)]);
    await user.type(within(dialog()).getByLabelText('Note (optional)'), 'Try it');
    await user.click(within(dialog()).getByRole('button', { name: 'Move' }));
    expect(await within(dialog()).findByText('moving staging to v3 failed a check: includes')).toBeTruthy();
    expect(screen.queryByText(/^Moved the label /)).toBeNull();
  });

  it('runs the checks again when the server refuses the move for a failed check', async () => {
    let asked = 0;
    const failed: CheckResult = { name: 'variables', ok: false, message: 'v3 needs plan, which v1 does not.' };
    const changing: FixtureRoute = {
      method: 'POST',
      path: '/admin/v1/prompts/support%2Freply-system/check',
      reply: () => {
        // The first answer passed; by the move, an include of the prompt changed and a check fails.
        const checks = asked++ === 0 ? PASSING : [PASSING[0], failed];
        return { body: { name: 'support/reply-system', label: 'production', from_version: 1, version: 3, protected: true, ok: asked === 1, checks } };
      },
    };
    const refused: FixtureRoute = {
      method: 'PUT',
      path: '/admin/v1/prompts/support%2Freply-system/labels/production',
      reply: () => ({ status: 409, body: { error: { code: 'check_failed', message: 'moving production to v3 failed a check: variables', checks: [] } } }),
    };
    const { user } = await open('production', [signedInAs('change'), changing, refused]);
    expect(within(checkLine('variables')).getByRole('img', { name: 'Passed' })).toBeTruthy();
    await user.type(within(dialog()).getByLabelText('Note (optional)'), 'Plan is sent now');
    await user.click(within(dialog()).getByRole('button', { name: 'Move' }));
    expect(await within(dialog()).findByText('moving production to v3 failed a check: variables')).toBeTruthy();
    await waitFor(() => expect(within(checkLine('variables')).getByRole('img', { name: 'Failed' })).toBeTruthy());
    expect(asked).toBe(2);
    expect(within(dialog()).getByText('A check failed. Only an admin can move this label anyway.')).toBeTruthy();
    expect((within(dialog()).getByRole('button', { name: 'Move' }) as HTMLButtonElement).disabled).toBe(true);
  });

  it('checks again when the version or the label changes, and offers the labels to pick', async () => {
    const { calls, user } = await open('staging', []);
    await user.selectOptions(within(dialog()).getByLabelText('Version'), 'v1');
    await waitFor(() => expect(calls.filter((c) => c.path.endsWith('/check')).map((c) => JSON.parse(c.body!))).toContainEqual({ version: 1, label: 'staging' }));
    const label = within(dialog()).getByLabelText('Label');
    expect([...document.querySelectorAll(`#${CSS.escape(label.getAttribute('list')!)} option`)].map((o) => o.getAttribute('value'))).toEqual(['production', 'staging']);
    await user.clear(label);
    await user.type(label, 'canary');
    await waitFor(() => expect(calls.filter((c) => c.path.endsWith('/check')).map((c) => JSON.parse(c.body!))).toContainEqual({ version: 1, label: 'canary' }));
    expect(await within(dialog()).findByText('Puts canary on v1. canary is not protected.')).toBeTruthy();
    expect(within(dialog()).getByText('No checks run for this move.')).toBeTruthy();
  });

  it('opens from the version view as Promote v<N>, at that version', async () => {
    const { user } = renderWithApp({ routes: promptFixtures(), hash: '#/prompts/support%2Freply-system?version=2' });
    await user.click(await screen.findByRole('button', { name: 'Promote v2' }));
    expect((within(dialog()).getByLabelText('Version') as HTMLSelectElement).value).toBe('2');
    expect((within(dialog()).getByLabelText('Label') as HTMLInputElement).value).toBe('production');
  });

  it('offers no move to a read person', async () => {
    renderWithApp({ routes: [signedInAs('read'), ...promptFixtures()], hash: LABELS });
    expect(await screen.findByText('production')).toBeTruthy();
    expect(screen.queryByRole('button', { name: 'Promote production' })).toBeNull();
    expect(screen.queryByRole('button', { name: 'Move a label' })).toBeNull();
  });
});
