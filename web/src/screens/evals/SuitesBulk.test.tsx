// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { afterEach, describe, expect, it } from 'vitest';
import { screen, waitFor, within } from '@testing-library/react';
import type { Change } from '../../api/types';
import { changeSetFixtures, sets } from '../../fixtures/changeSets';
import type { FixtureRoute } from '../../fixtures/transport';
import { renderWithApp } from '../../test/render';
import { calibrationRoute, fixtures, suiteObjects } from './fixtures';
import { describeSuite, suiteEditWords, suitePatch, suiteProblem } from './SuitesBulk';

// The routes Suites.test.tsx renders #/suites with, the change-set routes first.
const routes: FixtureRoute[] = [...changeSetFixtures, ...fixtures, calibrationRoute];

// signedInAs answers /admin/v1/me with a person of role.
const signedInAs = (role: 'read' | 'change' | 'admin'): FixtureRoute => ({
  method: 'GET', path: '/admin/v1/me', reply: () => ({ body: { project: 'demo', name: 'bo@example.com', kind: 'user', role } }),
});

// Each test starts from the seed: the demo store is suiteObjects itself, and an apply changes it.
const seed = JSON.parse(JSON.stringify(suiteObjects)) as typeof suiteObjects;
afterEach(() => {
  suiteObjects.splice(0, suiteObjects.length, ...JSON.parse(JSON.stringify(seed)));
});

const box = (name: string) => screen.findByRole('checkbox', { name: new RegExp(`^Select ${name}`) });
const specOf = (name: string) => suiteObjects.find((s) => s.name === name)?.spec as { repeats?: number; cap_usd?: number } | undefined;
const bar = () => screen.getByRole('group', { name: 'Selected suites' });
// said is the toast an apply shows. The list's footer counts its rows in a status of its own, so the toast is
// looked for among the toasts and not by the role alone.
const said = () => waitFor(() => within(document.querySelector('.toasts') as HTMLElement).getByRole('status'));

describe('suites bulk edits', () => {
  it('sets repeats and a spend cap on two suites in one change set', async () => {
    const { user } = renderWithApp({ routes, hash: '#/suites' });
    await user.click(await box('support-quality'));
    await user.click(await box('support-smoke'));
    expect(within(bar()).getByText('2 selected')).toBeTruthy();
    expect(within(bar()).getAllByRole('button').map((b) => b.textContent)).toEqual(['Edit settings', 'Rename', 'Delete', 'Clear']);

    await user.click(within(bar()).getByRole('button', { name: 'Edit settings' }));
    const dialog = screen.getByRole('dialog', { name: 'Edit settings · 2 suites' });
    expect(within(dialog).getByText('Change at least one field.')).toBeTruthy();
    expect((within(dialog).getByRole('button', { name: 'Review changes' }) as HTMLButtonElement).disabled).toBe(true);
    // The Now block names each ticked suite with its repeats and cap as a run reads them.
    expect(within(dialog).getByText('support-smoke').closest('li')!.textContent).toContain("1 run of each case, the project's cap");
    expect((within(dialog).getByLabelText('Runs each case') as HTMLInputElement).placeholder).toBe('Leave as is');
    expect(within(dialog).queryByLabelText('Cap per run')).toBeNull();

    await user.type(within(dialog).getByLabelText('Runs each case'), '3');
    await user.selectOptions(within(dialog).getByLabelText('Spend cap'), 'set');
    expect(within(dialog).getByText('A spend cap is more than $0 and at most $1,000,000.00.')).toBeTruthy();
    await user.type(within(dialog).getByLabelText('Cap per run'), '5');
    await user.click(within(dialog).getByRole('button', { name: 'Review changes' }));

    const list = await within(dialog).findByRole('list', { name: 'What changes' });
    const item = (name: string) => within(list).getByText(name).closest('li')!.textContent;
    expect(item('support-quality')).toContain('Raises how many times each case runs to 3 (was 1).');
    expect(item('support-quality')).toContain("Sets a spend cap of $5.00 (was the project's cap).");
    expect(item('support-smoke')).toContain('Raises how many times each case runs to 3 (was 1).');
    await user.click(within(dialog).getByRole('button', { name: 'Apply 2 changes' }));

    const status = await said();
    expect(status.textContent).toContain('Set 3 runs of each case and a spend cap of $5.00 on 2 suites.');
    expect(status.textContent).toContain('One entry in history.');
    expect(specOf('support-quality')).toMatchObject({ repeats: 3, cap_usd: 5 });
    expect(specOf('support-smoke')).toMatchObject({ repeats: 3, cap_usd: 5 });
    expect(specOf('support-pairwise')).not.toHaveProperty('repeats');
    const last = [...sets.values()].at(-1)!;
    expect(last.set.title).toBe('Set 3 runs of each case and a spend cap of $5.00 on 2 suites');
    expect(last.changes.map((c) => c.name).sort()).toEqual(['support-quality', 'support-smoke']);
    expect(screen.queryByRole('group', { name: 'Selected suites' })).toBeNull();
  });

  it('takes Rename for two suites, and opens it on one', async () => {
    const { user } = renderWithApp({ routes, hash: '#/suites' });
    await user.click(await box('support-quality'));
    await user.click(await box('support-smoke'));
    const rename = within(bar()).getByRole('button', { name: 'Rename' }) as HTMLButtonElement;
    expect(rename.disabled).toBe(false);
    expect(rename.title).toBe('');
    await user.click(await box('support-quality'));
    expect(rename.disabled).toBe(false);
    await user.click(rename);
    const dialog = await screen.findByRole('dialog', { name: 'Rename · suite support-smoke' });
    const field = within(dialog).getByLabelText('New name');
    await user.clear(field);
    await user.type(field, 'smoke-check');
    await user.click(within(dialog).getByRole('button', { name: 'Review changes' }));
    await user.click(await within(dialog).findByRole('button', { name: 'Apply 1 change' }));
    expect((await said()).textContent).toContain('Renamed suite support-smoke to smoke-check.');
    expect(await box('smoke-check')).toBeTruthy();
    expect(screen.queryByRole('checkbox', { name: /^Select support-smoke/ })).toBeNull();
  });

  it('deletes two suites as one change set', async () => {
    const { user } = renderWithApp({ routes, hash: '#/suites' });
    await user.click(await box('support-pairwise'));
    await user.click(await box('support-smoke'));
    await user.click(within(bar()).getByRole('button', { name: 'Delete' }));
    const dialog = screen.getByRole('dialog', { name: 'Delete · 2 suites' });
    expect(dialog.textContent).toContain('Deletes support-pairwise and support-smoke.');
    expect(dialog.textContent).toContain('Runs already made stay in the runs list.');
    await user.click(within(dialog).getByRole('button', { name: 'Review changes' }));
    const apply = await within(dialog).findByRole('button', { name: 'Delete 2 suites' });
    expect(apply.className).toContain('danger');
    await user.click(apply);
    const status = await said();
    expect(status.textContent).toContain('Deleted 2 suites.');
    expect(status.textContent).toContain('One entry in history.');
    expect(suiteObjects.map((s) => s.name)).toEqual(['support-quality']);
    await screen.findByRole('checkbox', { name: /^Select support-quality/ });
    expect(screen.queryByRole('checkbox', { name: /^Select support-smoke/ })).toBeNull();
    expect(screen.queryByRole('checkbox', { name: /^Select support-pairwise/ })).toBeNull();
  });

  it('shows no checkboxes and no bar to a read person', async () => {
    renderWithApp({ routes: [signedInAs('read'), ...routes], hash: '#/suites' });
    expect(await screen.findByRole('link', { name: 'support-quality' })).toBeTruthy();
    expect(screen.queryAllByRole('checkbox')).toHaveLength(0);
    expect(screen.queryByRole('group', { name: 'Selected suites' })).toBeNull();
  });

  it('shows checkboxes to a change person', async () => {
    renderWithApp({ routes: [signedInAs('change'), ...routes], hash: '#/suites' });
    expect(await box('support-quality')).toBeTruthy();
  });
});

describe('suitePatch, suiteProblem and suiteEditWords', () => {
  const none = { repeats: null, capMode: 'leave', capUsd: null } as const;

  it('sends only what changes, and null to take the project cap again', () => {
    expect(suitePatch(none)).toEqual({});
    expect(suitePatch({ ...none, repeats: 2, capMode: 'project' })).toEqual({ repeats: 2, cap_usd: null });
    expect(suitePatch({ ...none, capMode: 'set', capUsd: 12.5 })).toEqual({ cap_usd: 12.5 });
  });

  it('holds the review back with the server bounds', () => {
    expect(suiteProblem(none)).toBe('Change at least one field.');
    expect(suiteProblem({ ...none, repeats: 11 })).toBe('Runs each case takes a whole number from 1 to 10.');
    expect(suiteProblem({ ...none, repeats: 0 })).toBe('Runs each case takes a whole number from 1 to 10.');
    expect(suiteProblem({ ...none, capMode: 'set', capUsd: null })).toBe('A spend cap is more than $0 and at most $1,000,000.00.');
    expect(suiteProblem({ ...none, capMode: 'set', capUsd: 0 })).toBe('A spend cap is more than $0 and at most $1,000,000.00.');
    expect(suiteProblem({ ...none, capMode: 'set', capUsd: 1_000_001 })).toBe('A spend cap is more than $0 and at most $1,000,000.00.');
    expect(suiteProblem({ ...none, capMode: 'set', capUsd: 5 })).toBeUndefined();
    expect(suiteProblem({ ...none, capMode: 'project' })).toBeUndefined();
  });

  it('says what the edit sets', () => {
    expect(suiteEditWords(none)).toEqual([]);
    expect(suiteEditWords({ repeats: 3, capMode: 'set', capUsd: 5 })).toEqual(['3 runs of each case', 'a spend cap of $5.00']);
    expect(suiteEditWords({ ...none, capMode: 'project' })).toEqual(["the project's spend cap"]);
  });
});

describe('describeSuite', () => {
  const change = (before: unknown, after: unknown): Change => ({
    id: 0, project: 'demo', kind: 'suite', name: 'support-smoke', version: 2, before: before as never, after: after as never,
    reason: '', actor: 'ana@example.com', actor_kind: 'user', created_at: '2026-11-20T00:00:00Z',
  });
  const base = { operation: 'support.reply', dataset: 'support-gold', scorers: [] };

  it('says repeats and the cap as a run reads them', () => {
    expect(describeSuite(change({ ...base, repeats: 4, cap_usd: 10 }, { ...base, repeats: 2, cap_usd: 20 }))).toEqual([
      'Lowered how many times each case runs to 2 (was 4).', 'Raised the spend cap to $20.00 (was $10.00).',
    ]);
    expect(describeSuite(change({ ...base, cap_usd: 10 }, base))).toEqual(["Took the project's spend cap again (was $10.00)."]);
    // 0 or no repeats is 1, so writing 1 over it changes nothing a run sees, but the stored spec changes: the review
    // says so in words rather than the kit's bare "Changed.".
    expect(describeSuite(change({ ...base, repeats: 0 }, { ...base, repeats: 1 }))).toEqual(['Set how many times each case runs to 1, as runs already read it.']);
    expect(describeSuite(change(base, { ...base, repeats: 1 }))).toEqual(['Set how many times each case runs to 1, as runs already read it.']);
    expect(describeSuite(change({ ...base, cap_usd: 0 }, base))).toEqual(["Took the project's spend cap, as runs already read it."]);
    expect(describeSuite(change(base, base))).toEqual([]);
  });

  it('leaves a delete to the kit', () => {
    expect(describeSuite(change(base, null))).toBeUndefined();
  });
});

describe('the edit review', () => {
  it('says a repeats of 1 written over none in words', async () => {
    const { user } = renderWithApp({ routes, hash: '#/suites' });
    await user.click(await box('support-quality'));
    await user.click(await box('support-smoke'));
    await user.click(within(bar()).getByRole('button', { name: 'Edit settings' }));
    const dialog = screen.getByRole('dialog', { name: 'Edit settings · 2 suites' });
    await user.type(within(dialog).getByLabelText('Runs each case'), '1');
    await user.click(within(dialog).getByRole('button', { name: 'Review changes' }));
    const list = await within(dialog).findByRole('list', { name: 'What changes' });
    const text = within(list).getByText('support-smoke').closest('li')!.textContent!;
    expect(text).not.toContain('Changes it.');
    expect(text).toContain('Sets how many times each case runs to 1, as runs already read it.');
  });
});

describe('suites bulk edits, more', () => {
  const setSpec = (name: string, more: Record<string, unknown>) => {
    const s = suiteObjects.find((o) => o.name === name)!;
    s.spec = { ...(s.spec as object), ...more } as typeof s.spec;
  };

  it("takes the project's cap again on suites with their own", async () => {
    setSpec('support-quality', { cap_usd: 20 });
    setSpec('support-smoke', { cap_usd: 10 });
    const { user } = renderWithApp({ routes, hash: '#/suites' });
    await user.click(await box('support-quality'));
    await user.click(await box('support-smoke'));
    await user.click(within(bar()).getByRole('button', { name: 'Edit settings' }));
    const dialog = screen.getByRole('dialog', { name: 'Edit settings · 2 suites' });
    expect(within(dialog).getByText('support-smoke').closest('li')!.textContent).toContain('1 run of each case, a cap of $10.00');
    await user.selectOptions(within(dialog).getByLabelText('Spend cap'), 'project');
    await user.click(within(dialog).getByRole('button', { name: 'Review changes' }));
    const list = await within(dialog).findByRole('list', { name: 'What changes' });
    expect(within(list).getByText('support-smoke').closest('li')!.textContent).toContain("Takes the project's spend cap again (was $10.00).");
    await user.click(within(dialog).getByRole('button', { name: 'Apply 2 changes' }));
    expect((await said()).textContent).toContain("Set the project's spend cap on 2 suites.");
    expect(specOf('support-quality')).not.toHaveProperty('cap_usd');
    expect(specOf('support-smoke')).not.toHaveProperty('cap_usd');
  });

  it('leaves a suite already as asked, and counts only the one that changed', async () => {
    setSpec('support-smoke', { repeats: 3 });
    const { user } = renderWithApp({ routes, hash: '#/suites' });
    await user.click(await box('support-quality'));
    await user.click(await box('support-smoke'));
    await user.click(within(bar()).getByRole('button', { name: 'Edit settings' }));
    const dialog = screen.getByRole('dialog', { name: 'Edit settings · 2 suites' });
    await user.type(within(dialog).getByLabelText('Runs each case'), '3');
    await user.click(within(dialog).getByRole('button', { name: 'Review changes' }));
    const list = await within(dialog).findByRole('list', { name: 'What changes' });
    expect(within(list).queryByText('support-smoke')).toBeNull();
    expect(dialog.textContent).toContain('Already as asked, left as is: support-smoke.');
    await user.click(within(dialog).getByRole('button', { name: 'Apply 1 change' }));
    const status = await said();
    expect(status.textContent).toContain('Set 3 runs of each case on 1 suite.');
    expect(status.textContent).not.toContain('One entry in history.');
  });

  it('keeps the banner over the empty state when a delete leaves no suite, and undoes it', async () => {
    const { user } = renderWithApp({ routes, hash: '#/suites' });
    await user.click(await screen.findByRole('checkbox', { name: 'Select all shown rows' }));
    expect(within(bar()).getByText('3 selected')).toBeTruthy();
    await user.click(within(bar()).getByRole('button', { name: 'Delete' }));
    const dialog = screen.getByRole('dialog', { name: 'Delete · 3 suites' });
    await user.click(within(dialog).getByRole('button', { name: 'Review changes' }));
    await user.click(await within(dialog).findByRole('button', { name: 'Delete 3 suites' }));
    expect(await screen.findByText('No suites yet')).toBeTruthy();
    const status = await said();
    expect(status.textContent).toContain('Deleted 3 suites. One entry in history.');
    await user.click(within(status).getByRole('button', { name: 'Undo all 3' }));
    const undo = await screen.findByRole('dialog', { name: /^Undo · / });
    await user.click(await within(undo).findByRole('button', { name: 'Undo 3 changes' }));
    expect(await box('support-quality')).toBeTruthy();
    expect(suiteObjects.map((s) => s.name)).toEqual(['support-pairwise', 'support-quality', 'support-smoke']);
  });
});
