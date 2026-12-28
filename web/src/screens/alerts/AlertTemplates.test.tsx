// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { act, fireEvent, screen, waitFor, within } from '@testing-library/react';
import type { UserEvent } from '@testing-library/user-event';
import type { ApiRequest } from '../../api/client';
import type { FixtureRoute } from '../../fixtures/transport';
import { renderWithApp } from '../../test/render';
import type { AlertSpec, AlertStatus } from './alerts';
import { newHref, TEMPLATES, templateOf } from './templates';

const NOW = new Date('2026-11-25T12:00:00Z');

// The cost of each hour: a measure that adds up, as the server marks it.
const COST = {
  columns: [{ name: 'hour', kind: 'time' }, { name: 'cost_usd', kind: 'measure', unit: 'usd', additive: true }],
  rows: [{ keys: ['2026-11-25T10:00:00Z'], values: [3.2] }, { keys: ['2026-11-25T11:00:00Z'], values: [6.4] }],
  totals: { keys: [], values: [9.6] }, filters: [], source: 'rollup', approximate: false,
};

// routes answers the list (empty until an alert is written), the settings with the channel ops, the chart and
// the alert object's PUT, as the server does.
function routes(): FixtureRoute[] {
  const list: AlertStatus[] = [];
  return [
    { method: 'GET', path: '/admin/v1/alerts', reply: () => ({ body: { alerts: list } }) },
    {
      method: 'GET', path: '/admin/v1/objects/settings',
      reply: () => ({ body: [{ project: 'demo', kind: 'settings', name: 'project', version: 3, spec: { observability: { channels: { ops: { type: 'webhook', url: 'https://hooks.example.com/a' } } } } }] }),
    },
    { method: 'POST', path: '/admin/v1/query', reply: () => ({ body: COST }) },
    {
      method: 'PUT',
      path: /^\/admin\/v1\/objects\/alert\/([^/]+)$/,
      reply: (req, m) => {
        const body = JSON.parse(req.body!) as { spec: AlertSpec; expected_version: number };
        const name = decodeURIComponent(m![1]);
        const object = { project: 'demo', kind: 'alert', name, version: 1, spec: body.spec };
        if (req.query.get('dry_run') !== 'true') list.push({ name, version: 1, spec: body.spec, states: [] });
        return { body: { object, change: { id: 0, project: 'demo', kind: 'alert', name, version: 1, before: null, after: body.spec, reason: '' } } };
      },
    },
  ];
}

const READER: FixtureRoute = {
  method: 'GET', path: '/admin/v1/me', reply: () => ({ body: { project: 'demo', name: 'rae@example.com', kind: 'user', role: 'read' } }),
};
const written = (calls: ApiRequest[]) => calls.filter((c) => c.method === 'PUT' && c.query.get('dry_run') !== 'true');
const sheet = () => screen.findByRole('dialog', { name: 'New alert' });
const go = (drawer: HTMLElement) => within(drawer).getByRole('button', { name: 'Review and create' }) as HTMLButtonElement;

async function setNumber(user: UserEvent, input: HTMLElement, text: string) {
  await user.clear(input);
  await user.type(input, text);
}

// readBack is the line that reads the rule back, with plain spaces: it ties a value to its unit with a no-break space.
const readBack = (drawer: HTMLElement) => drawer.querySelector('.al-live')!.textContent!.replaceAll('\u00a0', ' ');

describe('a new alert from a template', () => {
  beforeEach(() => {
    vi.useFakeTimers({ toFake: ['Date'] });
    vi.setSystemTime(NOW);
  });
  afterEach(() => vi.useRealTimers());

  // New alert is a step of the history, and so is a pick: Back goes from the sheet to the templates and from them
  // to the list. Cancel on the templates undoes its step: the app goes back to the list New alert was pressed on, so
  // one Back then leaves the list. Cancel on the sheet puts the list in the place of the sheet's entry, so Back goes
  // to the templates and never opens the sheet a second time.
  it('cancels the template page by going back to the list, and the sheet in place of its entry of the history', async () => {
    const back = () => act(async () => {
      const landed = new Promise((done) => window.addEventListener('popstate', done, { once: true }));
      history.back();
      await landed;
    });
    const { user } = renderWithApp({ routes: routes(), hash: '#/alerts' });
    await screen.findAllByRole('button', { name: 'New alert' });
    act(() => {
      window.location.hash = '#/alerts?state=firing';
    });
    await waitFor(() => expect(window.location.hash).toBe('#/alerts?state=firing'));
    await user.click((await screen.findAllByRole('button', { name: 'New alert' }))[0]);
    expect(window.location.hash).toBe('#/alerts?state=firing&new');
    let steps = history.length;
    await user.click(screen.getByRole('button', { name: 'Cancel' }));
    await waitFor(() => expect(window.location.hash).toBe('#/alerts?state=firing'));
    expect(history.length).toBe(steps);
    // The filtered list is in the history once: one Back leaves it for the list before the filter.
    await back();
    expect([window.location.hash, history.length]).toEqual(['#/alerts', steps]);
    act(() => history.forward());
    await waitFor(() => expect(window.location.hash).toBe('#/alerts?state=firing'));

    await user.click((await screen.findAllByRole('button', { name: 'New alert' }))[0]);
    await user.click(await screen.findByRole('button', { name: 'Cost per hour over an amount' }));
    expect(window.location.hash).toBe('#/alerts?state=firing&new=cost');
    steps = history.length;
    await user.click(within(await sheet()).getByRole('button', { name: 'Cancel' }));
    await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull());
    expect([window.location.hash, history.length - steps]).toEqual(['#/alerts?state=firing', 0]);
  });

  it('cost per hour over an amount: set 5, read the sentence, see the line, create it', async () => {
    const { user, calls } = renderWithApp({ routes: routes(), hash: '#/alerts' });
    await user.click((await screen.findAllByRole('button', { name: 'New alert' }))[0]);
    expect(window.location.hash).toBe('#/alerts?new');
    expect(await screen.findByRole('heading', { level: 1, name: 'New alert' })).toBeTruthy();

    await user.click(screen.getByRole('button', { name: 'Cost per hour over an amount' }));
    expect(window.location.hash).toBe('#/alerts?new=cost');
    const drawer = await sheet();
    const d = within(drawer);
    // The bar says where the rule came from, outside the dialog's name.
    expect(drawer.querySelector('.sht-sub')!.textContent).toBe('From the template Cost per hour over an amount');
    expect((d.getByLabelText('Name') as HTMLInputElement).value).toBe('cost-per-hour');
    expect(d.getByRole('button', { name: 'Cost' }).getAttribute('aria-pressed')).toBe('true');
    expect((d.getByRole('spinbutton', { name: 'Over the last' }) as HTMLInputElement).value).toBe('60');
    // An amount has its dollar sign before the number, inside the field.
    expect(drawer.querySelector('[data-field="condition.value"] .numf-u.pre')!.textContent).toBe('$');
    // The template filled the name and the rule, so the filled button is on at once.
    expect(go(drawer).disabled).toBe(false);

    await setNumber(user, d.getByRole('spinbutton', { name: 'Value' }), '5');
    expect(d.getByText('Cost is over $5.00 in the last 60 minutes')).toBeTruthy();
    expect(readBack(drawer)).toBe('Cost is over $5.00 in the last 60 minutes, across the whole project. Checked every minute.');
    // The preview, beside the form: the last hours and the line at $5.00, and the values as a table for a screen reader.
    const preview = within(d.getByRole('complementary', { name: 'Preview' }));
    expect(preview.getByRole('heading', { name: 'Preview' })).toBeTruthy();
    expect(preview.getByRole('heading', { name: 'Cost by hour' })).toBeTruthy();
    expect(await preview.findByText('Threshold $5.00')).toBeTruthy();
    expect(preview.getAllByRole('table', { name: /^cost over the last 24 hours/ })).toHaveLength(1);

    await user.click(go(drawer));
    const steps = history.length;
    await user.click(await d.findByRole('button', { name: 'Create alert' }));
    await waitFor(() => expect(window.location.hash).toBe('#/alerts/cost-per-hour'));
    // The new alert takes the sheet's place in the history: Back does not open the sheet again, filled.
    expect(history.length).toBe(steps);
    // The editor's own toast: a sentence, verb first, with a period.
    expect((await screen.findByText(/^Created (the )?alert/)).textContent).toMatch(/^Created (the )?alert cost-per-hour\.$/);
    expect(screen.queryByRole('dialog', { name: /New alert/ })).toBeNull();
    const table = within(await screen.findByRole('table', { name: 'Alerts' }));
    expect(await table.findByRole('link', { name: 'cost-per-hour' })).toBeTruthy();
    expect(table.getByText('Cost is over $5.00 in the last 60 minutes')).toBeTruthy();
    expect(written(calls)).toHaveLength(1);
    expect(JSON.parse(written(calls)[0].body!)).toEqual({ spec: { measure: 'cost_usd', window: '60m', condition: { op: '>', value: 5 } }, expected_version: 0 });
  });

  it('a cost counted over 30 minutes has no line, and says why', async () => {
    const { user } = renderWithApp({ routes: routes(), hash: '#/alerts?new=cost' });
    const d = within(await sheet());
    expect(await d.findByText('Threshold $10.00')).toBeTruthy();
    await setNumber(user, d.getByRole('spinbutton', { name: 'Over the last' }), '30');
    await waitFor(() => expect(d.queryByText(/^Threshold/)).toBeNull());
    expect(d.getByText('Each point is an hour of cost and the rule counts 30 minutes, so the chart has no threshold line.')).toBeTruthy();
  });

  it('the page lists the templates, the budget card goes to Budgets, and Cancel to the list', async () => {
    const { user } = renderWithApp({ routes: routes(), hash: '#/alerts?new' });
    const group = within(await screen.findByRole('group', { name: 'Start from a template' }));
    expect(group.getAllByRole('button').map((b) => b.querySelector('b')!.textContent)).toEqual(TEMPLATES.map((t) => t.title));
    expect(screen.getByRole('heading', { level: 2, name: 'What should the alert watch?' })).toBeTruthy();
    expect(screen.getAllByRole('link', { name: 'Alerts' }).map((a) => a.getAttribute('href'))).toContain('#/alerts');
    // From scratch has its own column, and says what is left to the person.
    const scratch = within(screen.getByRole('group', { name: 'Start from scratch' })).getByRole('button', { name: 'Custom rule' });
    expect(scratch.textContent).toBe('Custom rulePick the metric, the rule and the scope yourself.');
    // The page has no filled button: Cancel is the one button of its header.
    expect(document.querySelector('.hdr .btn.pri')).toBeNull();
    expect(screen.queryByRole('dialog')).toBeNull();
    // The one card that leaves for another page ends in the kit's arrow (TemplateGrid leaves), an icon and no
    // character of the hint; no other card has it.
    const leaving = group.getAllByRole('button').filter((b) => b.querySelector('.tcard-go svg'));
    expect(leaving.map((b) => b.querySelector('small')!.textContent)).toEqual(['Set on the budget itself. Opens Spend, Budgets']);
    expect(TEMPLATES.filter((t) => t.to).map((t) => t.title)).toEqual(['A budget near its limit']);
    expect(document.querySelector('.tgrid')!.textContent).not.toContain('\u2192');
    expect(scratch.querySelector('.tcard-go')).toBeNull();
    // Nothing is picked on this page, so no card says it is the current one: "Custom rule" has the templates' border.
    expect(document.querySelector('.tcard.on, .tcard[aria-current]')).toBeNull();

    await user.click(screen.getByRole('button', { name: 'Cancel' }));
    expect(window.location.hash).toBe('#/alerts');
    await user.click((await screen.findAllByRole('button', { name: 'New alert' }))[0]);
    await user.click(await screen.findByRole('button', { name: 'A budget near its limit' }));
    expect(window.location.hash).toBe('#/budgets');
  });

  it('the list filter rides along: the page, the sheet and Cancel keep it', async () => {
    const { user } = renderWithApp({ routes: routes(), hash: '#/alerts?state=firing&new' });
    await user.click(await screen.findByRole('button', { name: 'Custom rule' }));
    expect(window.location.hash).toBe('#/alerts?state=firing&new=custom');
    const drawer = await sheet();
    const d = within(drawer);
    // Custom rule is the starting rule with no name, so the filled button waits for one. It came from no template.
    expect((d.getByLabelText('Name') as HTMLInputElement).value).toBe('');
    expect(drawer.querySelector('.sht-sub')).toBeNull();
    expect(d.getByText('Error rate is over 5.0% in the last 10 minutes')).toBeTruthy();
    expect(go(drawer).disabled).toBe(true);
    await user.click(d.getByRole('button', { name: 'Cancel' }));
    expect(window.location.hash).toBe('#/alerts?state=firing');
  });

  it('Cancel on the page keeps the filter too, and a key with no rule is the page', async () => {
    const { user } = renderWithApp({ routes: routes(), hash: '#/alerts?q=cost&new=budget' });
    expect(await screen.findByRole('group', { name: 'Start from a template' })).toBeTruthy();
    expect(screen.queryByRole('dialog')).toBeNull();
    // The budget card is a template: the page says nothing about its key.
    expect(screen.queryByText(/There is no template named/)).toBeNull();
    await user.click(screen.getByRole('button', { name: 'Cancel' }));
    expect(window.location.hash).toBe('#/alerts?q=cost');
  });

  it('a key no template has is the page, with a line that names the key', async () => {
    renderWithApp({ routes: routes(), hash: '#/alerts?new=costs' });
    expect(await screen.findByRole('group', { name: 'Start from a template' })).toBeTruthy();
    const line = screen.getByText(/There is no template named/).closest('.note')!;
    expect(line.textContent).toBe('There is no template named costs. Pick one of these, or start from a custom rule.');
    expect(line.querySelector('.mono')!.textContent).toBe('costs');
    expect(screen.queryByRole('dialog')).toBeNull();
    // The page with no key has no such line.
    window.location.hash = '#/alerts?new';
    await waitFor(() => expect(screen.queryByText(/There is no template named/)).toBeNull());
    expect(screen.getByRole('group', { name: 'Start from a template' })).toBeTruthy();
  });

  it('Escape on the page goes back to the list, the filter kept, and a key held with Ctrl does nothing', async () => {
    const { user } = renderWithApp({ routes: routes(), hash: '#/alerts?q=cost&new' });
    expect(await screen.findByRole('group', { name: 'Start from a template' })).toBeTruthy();
    await user.keyboard('{Control>}{Escape}{/Control}');
    expect(window.location.hash).toBe('#/alerts?q=cost&new');
    await user.keyboard('{Escape}');
    await waitFor(() => expect(window.location.hash).toBe('#/alerts?q=cost'));
    expect(screen.queryByRole('group', { name: 'Start from a template' })).toBeNull();
  });

  it('Escape in the command palette closes the palette and leaves the page open', async () => {
    const { user } = renderWithApp({ routes: routes(), hash: '#/alerts?new' });
    await screen.findByRole('group', { name: 'Start from a template' });
    await user.keyboard('{Control>}k{/Control}');
    const palette = await screen.findByRole('dialog');
    await user.keyboard('{Escape}');
    await waitFor(() => expect(palette.isConnected).toBe(false));
    expect(window.location.hash).toBe('#/alerts?new');
    expect(screen.getByRole('group', { name: 'Start from a template' })).toBeTruthy();
  });

  it('an Escape something on the page already used leaves the page open', async () => {
    renderWithApp({ routes: routes(), hash: '#/alerts?new' });
    const group = await screen.findByRole('group', { name: 'Start from a template' });
    const used = (e: KeyboardEvent) => e.key === 'Escape' && e.preventDefault();
    group.addEventListener('keydown', used);
    fireEvent.keyDown(within(group).getAllByRole('button')[0], { key: 'Escape' });
    expect(window.location.hash).toBe('#/alerts?new');
    group.removeEventListener('keydown', used);
  });

  it('Escape on the sheet goes back to the list, the filter kept', async () => {
    const { user } = renderWithApp({ routes: routes(), hash: '#/alerts?q=cost&new=cost' });
    await sheet();
    await user.keyboard('{Escape}');
    await waitFor(() => expect(window.location.hash).toBe('#/alerts?q=cost'));
    expect(screen.queryByRole('dialog')).toBeNull();
  });

  it.each(TEMPLATES.filter((t) => t.spec).map((t) => [t.key, t.name]))('the template %s opens with its name, a sentence and the button on', async (key, name) => {
    renderWithApp({ routes: routes(), hash: `#/alerts?new=${key}` });
    const drawer = await sheet();
    const d = within(drawer);
    expect((d.getByLabelText('Name') as HTMLInputElement).value).toBe(name);
    expect(d.getByText(/ (is|are) over .+ in the last \d+ minutes$/)).toBeTruthy();
    expect(go(drawer).disabled).toBe(false);
  });

  it('the vendor template counts errors for each vendor, over 5 minutes, so its chart has no line', async () => {
    renderWithApp({ routes: routes(), hash: '#/alerts?new=vendor' });
    const drawer = await sheet();
    expect(readBack(drawer)).toBe('Errors are over 10 in the last 5 minutes, across the whole project, for each vendor. Checked every minute.');
    expect(await within(drawer).findByText('Each point is an hour of errors and the rule counts 5 minutes, so the chart has no threshold line.')).toBeTruthy();
  });

  it('a reader gets the list, not the page or the sheet', async () => {
    renderWithApp({ routes: [READER, ...routes()], hash: '#/alerts?new=cost' });
    expect(await screen.findByText('Create your first alert')).toBeTruthy();
    expect(screen.queryByRole('dialog')).toBeNull();
    expect(screen.queryByRole('group', { name: 'Start from a template' })).toBeNull();
  });

  it('writes the address of the page and of the sheet on the list address', () => {
    expect(newHref('#/alerts')).toBe('#/alerts?new');
    expect(newHref('#/alerts', 'cost')).toBe('#/alerts?new=cost');
    expect(newHref('#/alerts?state=firing&q=cost')).toBe('#/alerts?state=firing&q=cost&new');
    expect(newHref('#/alerts?state=firing', 'error-rate')).toBe('#/alerts?state=firing&new=error-rate');
    // The budget card has no rule: it leaves for the budgets.
    expect([templateOf('budget')!.spec, templateOf('budget')!.to, templateOf('nope')]).toEqual([undefined, '#/budgets', undefined]);
  });
});
