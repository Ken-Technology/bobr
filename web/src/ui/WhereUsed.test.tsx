// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from 'vitest';
import { cleanup, render, screen, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { type ApiRequest, setTransport } from '../api/client';
import type { Reference } from '../api/types';
import { fixtureTransport } from '../fixtures/transport';
import { howUsed, referenceGroups, WhereUsed } from './WhereUsed';

const ref = (kind: string, name: string, path: string, field: string, role: string, follows?: string[]): Reference => ({
  id: `${kind}/${name}#${path}`, kind: kind as Reference['kind'], name, path, field, role, ...(follows ? { follows } : {}),
});

// Every holder that can name a model, in the server's order (by id).
const SMALL: Reference[] = [
  ref('budget', 'tenant-cap', '/switch_to', 'switch to', 'budget_switch_to'),
  ref('family', 'small', '/current', 'current model', 'family_current'),
  ref('group', 'support', '/settings/model', 'model', 'model', ['operation/lead.fit', 'operation/support.classify']),
  ref('judge', 'helpful', '/model', 'judge model', 'judge_model'),
  ref('operation', 'support.reply', '/budget_model', 'budget model', 'budget_model'),
  ref('operation', 'support.reply', '/variants/1/settings/model', 'variant low-thinking model', 'model'),
  ref('override', 'tenant-7.support.reply', '/settings/model', 'model', 'model'),
  ref('settings', 'project', '/defaults/model', 'default model', 'model', ['operation/search.embed']),
];

let seen: ApiRequest[] = [];
function serve(answer: () => { status?: number; body?: unknown }) {
  seen = [];
  setTransport(fixtureTransport([{ method: 'GET', path: /\/references$/, reply: (req) => {
    seen.push(req);
    return answer();
  } }]));
}

describe('referenceGroups', () => {
  it('groups each place by what holds it, in a fixed order', () => {
    expect(referenceGroups(SMALL).map((g) => [g.label, g.refs.length])).toEqual([
      ['Operations', 1], ['Variants', 1], ['Group defaults', 1], ['Project settings', 1],
      ['Overrides', 1], ['Budgets', 1], ['Families', 1], ['Judges', 1],
    ]);
  });

  it('puts the holders a model never has in their own groups, after the rest', () => {
    const others = [
      ref('alert', 'errors', '/notify/0', 'notify channel ops-hook', 'alert_channel'),
      ref('experiment', 'reply-thinking', '/operation', 'operation', 'experiment_operation'),
      ref('model', 'large-1', '/route/0/vendors/0/vendor', 'route tier 0', 'route'),
      ref('rate_limit', 'slow', '/match/model/0', 'match models', 'rate_limit_match'),
      ref('suite', 'reply', '/operation', 'operation', 'suite_operation'),
    ];
    expect(referenceGroups(others).map((g) => g.label)).toEqual(['Rate limits', 'Suites', 'Experiments', 'Models', 'Alerts']);
  });
});

describe('WhereUsed', () => {
  it('says how each place uses the object, in a short phrase', async () => {
    serve(() => ({ body: { references: SMALL } }));
    render(<WhereUsed kind="model" name="small-1" />);
    await screen.findByRole('list', { name: 'Operations' });
    const card = screen.getByRole('heading', { name: 'Used by' }).closest('.card') as HTMLElement;
    expect([...card.querySelectorAll('.wu-row')].map((row) => `${row.querySelector('.wu-nm')?.textContent}: ${row.querySelector('.wu-wh')?.textContent}`)).toEqual([
      'support.reply: switches to it when spent',
      'support.reply: runs it in variant low-thinking',
      'support: default for its operations',
      'project: default for every operation',
      'tenant-7.support.reply: runs it',
      'tenant-cap: switches to it when spent',
      'small: has it as its current model',
      'helpful: judges with it',
    ]);
  });

  it('names the tier, the variant and the channel a phrase is about, and keeps a field it does not know', () => {
    const words = (r: Reference) => {
      const { container, unmount } = render(<>{howUsed(r)}</>);
      const text = container.textContent;
      unmount();
      return text;
    };
    expect(words(ref('model', 'large-1', '/route/1/vendors/0/vendor', 'route tier 1', 'route'))).toBe('routes to it in tier 1');
    expect(words(ref('override', 'tenant-7.support.reply', '/operation', 'operation', 'override_operation'))).toBe('overrides its settings');
    expect(words(ref('suite', 'support-quality', '/operation', 'operation', 'suite_operation'))).toBe('runs it in a suite');
    expect(words(ref('experiment', 'reply-thinking', '/operation', 'operation', 'experiment_operation'))).toBe('tests it in an experiment');
    expect(words(ref('budget', 'tenant-cap', '/match/operation/0', 'match operations', 'budget_match'))).toBe('counts it in a budget');
    expect(words(ref('alert', 'errors', '/notify/0', 'notify channel ops-hook', 'alert_channel'))).toBe('notifies channel ops-hook');
    expect(words(ref('operation', 'support.reply', '/variants/1/settings/vendors/0', 'variant low-thinking vendor order', 'vendor_order')))
      .toBe('puts it in its vendor order in variant low-thinking');
    expect(words(ref('operation', 'x', '/y', 'some new field', 'new_role'))).toBe('Some new field');
  });

  it('links a suite to its runs', async () => {
    serve(() => ({ body: { references: [ref('suite', 'support-quality', '/operation', 'operation', 'suite_operation')] } }));
    render(<WhereUsed kind="operation" name="support.reply" />);
    const suites = await screen.findByRole('list', { name: 'Suites' });
    const a = within(suites).getByRole('link', { name: 'support-quality' });
    expect(a.getAttribute('href')).toBe('#/evals?suite=support-quality');
    // A suite's name is a name, not an id: the text's font.
    expect(a.className).toBe('ent');
  });

  it("reads the object's references and lists each group with its rows", async () => {
    serve(() => ({ body: { references: SMALL } }));
    render(<WhereUsed kind="model" name="small-1" />);
    const ops = await screen.findByRole('list', { name: 'Operations' });
    expect(seen[0].path).toBe('/admin/v1/objects/model/small-1/references');
    expect(screen.getByRole('heading', { name: 'Used by' })).toBeTruthy();
    expect(screen.getByText('8 places name this model')).toBeTruthy();
    expect(within(ops).getByRole('link', { name: 'support.reply' }).getAttribute('href')).toBe('#/operations/support.reply');
    expect(within(ops).getByText('switches to it when spent')).toBeTruthy();
    expect(within(screen.getByRole('list', { name: 'Variants' })).getByRole('listitem').querySelector('.wu-wh')?.textContent).toBe('runs it in variant low-thinking');
    // A variant's name is a name: the text face.
    expect(screen.getByRole('list', { name: 'Variants' }).querySelector('.wu-wh .nm')?.textContent).toBe('low-thinking');
    expect(document.querySelector('.wu-wh .mono')).toBeNull();
    const groups = screen.getByRole('list', { name: 'Group defaults' });
    expect(within(groups).getByRole('link', { name: 'support' }).getAttribute('href')).toBe('#/operations?group=support');
    expect(within(screen.getByRole('list', { name: 'Budgets' })).getByRole('link', { name: 'tenant-cap' }).getAttribute('href')).toBe('#/budget/tenant-cap');
    expect(within(screen.getByRole('list', { name: 'Judges' })).getByRole('link', { name: 'helpful' }).getAttribute('href')).toBe('#/judges/helpful');
    expect(within(screen.getByRole('list', { name: 'Project settings' })).getByRole('link', { name: 'project' }).getAttribute('href')).toBe('#/settings');
    const overrides = screen.getByRole('list', { name: 'Overrides' });
    expect(within(overrides).getByText('tenant-7.support.reply')).toBeTruthy();
    expect(within(overrides).queryByRole('link')).toBeNull();
    expect(within(screen.getByRole('list', { name: 'Families' })).queryByRole('link')).toBeNull();
  });

  it('heads each group with its label and count', async () => {
    serve(() => ({ body: { references: SMALL } }));
    render(<WhereUsed kind="model" name="small-1" />);
    await screen.findByRole('list', { name: 'Operations' });
    expect(screen.getAllByRole('heading', { level: 3 }).map((h) => h.textContent)).toEqual([
      'Operations 1', 'Variants 1', 'Group defaults 1', 'Project settings 1', 'Overrides 1', 'Budgets 1', 'Families 1', 'Judges 1',
    ]);
  });

  it('says which operations take their model from a default', async () => {
    serve(() => ({ body: { references: SMALL } }));
    render(<WhereUsed kind="model" name="small-1" />);
    const groups = await screen.findByRole('list', { name: 'Group defaults' });
    expect(within(groups).getByText(/take their model from here/).textContent).toBe('lead.fit and support.classify take their model from here.');
    expect(within(groups).getByRole('link', { name: 'lead.fit' }).getAttribute('href')).toBe('#/operations/lead.fit');
    const project = screen.getByRole('list', { name: 'Project settings' });
    expect(within(project).getByText(/takes its model from here/).textContent).toBe('search.embed takes its model from here.');
  });

  it('names three followers by name, with an and before the last', async () => {
    const three = ['a.one', 'a.two', 'b.three'].map((n) => `operation/${n}`);
    serve(() => ({ body: { references: [ref('group', 'support', '/settings/model', 'model', 'model', three)] } }));
    render(<WhereUsed kind="model" name="small-1" />);
    const groups = await screen.findByRole('list', { name: 'Group defaults' });
    expect(within(groups).getByText(/take their model from here/).textContent).toBe('a.one, a.two and b.three take their model from here.');
  });

  it('names three followers, then counts the rest', async () => {
    const five = ['a.one', 'a.two', 'b.three', 'c.four', 'd.five'].map((n) => `operation/${n}`);
    serve(() => ({ body: { references: [ref('group', 'support', '/settings/model', 'model', 'model', five)] } }));
    render(<WhereUsed kind="model" name="small-1" />);
    const groups = await screen.findByRole('list', { name: 'Group defaults' });
    expect(within(groups).getByText(/take their model from here/).textContent).toBe('a.one, a.two, b.three and 2 more take their model from here.');
  });

  it('shows the first 14 rows of a group, then the rest on demand', async () => {
    const many = Array.from({ length: 16 }, (_, i) => ref('operation', `op.${String(i).padStart(2, '0')}`, '/settings/model', 'model', 'model'));
    serve(() => ({ body: { references: many } }));
    render(<WhereUsed kind="model" name="small-1" />);
    const ops = await screen.findByRole('list', { name: 'Operations' });
    expect(within(ops).getAllByRole('listitem')).toHaveLength(14);
    expect(screen.getByText('16 places name this model')).toBeTruthy();
    await userEvent.click(screen.getByRole('button', { name: 'Show 2 more' }));
    expect(within(ops).getAllByRole('listitem')).toHaveLength(16);
    await userEvent.click(screen.getByRole('button', { name: 'Show fewer' }));
    expect(within(ops).getAllByRole('listitem')).toHaveLength(14);
  });

  it('gives each group its own first 14 rows and its own button, and starts closed for another object', async () => {
    const rows = (kind: string, n: number, path: string, field: string, role: string) =>
      Array.from({ length: n }, (_, i) => ref(kind, `${kind}.${String(i).padStart(2, '0')}`, path, field, role));
    serve(() => ({ body: { references: [...rows('budget', 15, '/switch_to', 'switch to', 'budget_switch_to'),
      ...rows('operation', 16, '/settings/model', 'model', 'model')] } }));
    const { rerender } = render(<WhereUsed kind="model" name="small-1" />);
    const ops = await screen.findByRole('list', { name: 'Operations' });
    const budgets = screen.getByRole('list', { name: 'Budgets' });
    expect(within(budgets).getAllByRole('listitem')).toHaveLength(14);
    await userEvent.click(screen.getByRole('button', { name: 'Show 2 more' }));
    expect(within(ops).getAllByRole('listitem')).toHaveLength(16);
    expect(within(budgets).getAllByRole('listitem')).toHaveLength(14);
    expect(screen.getByRole('button', { name: 'Show 1 more' })).toBeTruthy();
    rerender(<WhereUsed kind="model" name="large-1" />);
    expect(within(await screen.findByRole('list', { name: 'Operations' })).getAllByRole('listitem')).toHaveLength(14);
    expect(seen.map((r) => r.path)).toEqual(['/admin/v1/objects/model/small-1/references', '/admin/v1/objects/model/large-1/references']);
  });

  it('counts one place in the singular, and says when nothing uses the object', async () => {
    serve(() => ({ body: { references: [SMALL[0]] } }));
    render(<WhereUsed kind="vendor" name="fake-a" />);
    expect(await screen.findByText('1 place names this vendor')).toBeTruthy();
    cleanup();
    serve(() => ({ body: { references: [] } }));
    render(<WhereUsed kind="rate_limit" name="slow" />);
    expect(await screen.findByText('Nothing uses this rate limit.')).toBeTruthy();
    expect(screen.queryByText(/names? this/)).toBeNull();
  });

  it('says when the list cannot be read, and tries again', async () => {
    let fail = true;
    serve(() => (fail ? { status: 500, body: { error: { code: 'internal', message: 'boom' } } } : { body: { references: [] } }));
    render(<WhereUsed kind="model" name="small-1" />);
    expect((await screen.findByRole('alert')).textContent).toContain('Could not read where this model is used.');
    fail = false;
    await userEvent.click(screen.getByRole('button', { name: 'Try again' }));
    expect(await screen.findByText('Nothing uses this model.')).toBeTruthy();
    expect(seen).toHaveLength(2);
  });

  it('takes a title of its own and draws the action on the right', async () => {
    serve(() => ({ body: { references: [] } }));
    render(<WhereUsed kind="model" name="small-1" title="Where used" action={<button type="button">Replace everywhere</button>} />);
    expect(screen.getByRole('heading', { name: 'Where used' })).toBeTruthy();
    expect(screen.getByRole('button', { name: 'Replace everywhere' })).toBeTruthy();
    await screen.findByText('Nothing uses this model.');
  });

  it("sends a prompt's name as one path segment", async () => {
    serve(() => ({ body: { references: [] } }));
    render(<WhereUsed kind="prompt" name="support/reply-system" />);
    await screen.findByText('Nothing uses this prompt.');
    expect(seen[0].path).toBe('/admin/v1/objects/prompt/support%2Freply-system/references');
  });
});
