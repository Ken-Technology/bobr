// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { screen, waitFor, within } from '@testing-library/react';
import type { UserEvent } from '@testing-library/user-event';
import type { ApiRequest } from '../../api/client';
import type { FixtureRoute } from '../../fixtures/transport';
import { describeChange } from '../../lib/describeChange';
import { expectFormFirst } from '../../test/formFirst';
import { renderWithApp } from '../../test/render';
import { alertProblem, durationWords, seconds } from './AlertForm';
import type { AlertSpec, AlertStatus } from './alerts';

const NOW = new Date('2026-11-25T12:00:00Z');

const QUERY = {
  columns: [{ name: 'hour', kind: 'time' }, { name: 'error_rate', kind: 'measure', unit: 'ratio' }],
  rows: [{ keys: ['2026-11-25T10:00:00Z'], values: [0.02] }, { keys: ['2026-11-25T11:00:00Z'], values: [0.03] }],
  totals: { keys: [], values: [0.025] }, filters: [], source: 'rollup', approximate: false,
};

const SHOP: AlertStatus = {
  name: 'shop-latency', version: 4, states: [],
  spec: {
    measure: 'latency_p95_ms', where: 'operation:shop.*', window: '1h30m', condition: { op: '>', value: 4000 }, min_calls: 20,
    notify: ['ops'], muted_until: '2026-11-25T15:00:00Z', mute_reason: 'planned backfill', disabled: true,
  },
};

const settings = (channels?: Record<string, unknown>) => ({
  project: 'demo', kind: 'settings', name: 'project', version: 3,
  spec: channels ? { observability: { channels } } : {},
});

// routes answers the alerts (none, or SHOP), the settings with the channel ops, the chart (a 400 for a
// filter with "bad:") and the alert object, whose PUT and DELETE answer like the server's.
function routes(opts: { list?: AlertStatus[]; channels?: Record<string, unknown> | null } = {}): FixtureRoute[] {
  const list = [...(opts.list ?? [])];
  const channels = opts.channels === null ? undefined : (opts.channels ?? { ops: { type: 'webhook', url: 'https://hooks.example.com/a' } });
  return [
    { method: 'GET', path: '/admin/v1/alerts', reply: () => ({ body: { alerts: list } }) },
    { method: 'GET', path: '/admin/v1/objects/settings', reply: () => ({ body: [settings(channels)] }) },
    {
      method: 'POST',
      path: '/admin/v1/query',
      reply: (req) => {
        const q = JSON.parse(req.body!) as { where?: string };
        if (q.where?.includes('bad:')) return { status: 400, body: { error: { code: 'invalid', message: 'unknown filter key bad' } } };
        return { body: QUERY };
      },
    },
    {
      method: 'GET',
      path: /^\/admin\/v1\/objects\/alert\/([^/]+)$/,
      reply: (_req, m) => {
        const a = list.find((x) => x.name === decodeURIComponent(m![1]))!;
        return { body: { project: 'demo', kind: 'alert', name: a.name, version: a.version, spec: a.spec, updated_at: '2026-11-25T11:00:00Z' } };
      },
    },
    {
      method: 'PUT',
      path: /^\/admin\/v1\/objects\/alert\/([^/]+)$/,
      reply: (req, m) => {
        const body = JSON.parse(req.body!) as { spec: AlertSpec; expected_version: number };
        const name = decodeURIComponent(m![1]);
        const was = list.find((x) => x.name === name);
        const object = { project: 'demo', kind: 'alert', name, version: body.expected_version + 1, spec: body.spec };
        const change = { id: 0, project: 'demo', kind: 'alert', name, version: object.version, before: was?.spec ?? null, after: body.spec, reason: 'r' };
        if (req.query.get('dry_run') !== 'true' && !was) list.push({ name, version: object.version, spec: body.spec, states: [] });
        return { body: { object, change } };
      },
    },
    {
      method: 'DELETE',
      path: /^\/admin\/v1\/objects\/alert\/([^/]+)$/,
      reply: (req, m) => {
        const name = decodeURIComponent(m![1]);
        const i = list.findIndex((x) => x.name === name);
        const a = list[i];
        if (req.query.get('dry_run') !== 'true') list.splice(i, 1);
        return { body: { object: { project: 'demo', kind: 'alert', name, version: a.version + 1, spec: a.spec }, change: { id: 9, before: a.spec, after: null } } };
      },
    },
  ];
}

const puts = (calls: ApiRequest[]) => calls.filter((c) => c.method === 'PUT');
const dryRuns = (calls: ApiRequest[]) => puts(calls).filter((c) => c.query.get('dry_run') === 'true');
const queries = (calls: ApiRequest[]) => calls.filter((c) => c.method === 'POST' && c.path === '/admin/v1/query');
const specOf = (req: ApiRequest) => (JSON.parse(req.body!) as { spec: AlertSpec }).spec;
const footerOf = (drawer: HTMLElement) => drawer.querySelector('.oe-foot') as HTMLElement;
const spin = (drawer: HTMLElement, name: string) => within(drawer).getByRole('spinbutton', { name }) as HTMLInputElement;
const select = (drawer: HTMLElement, name: string) => within(drawer).getByRole('combobox', { name }) as HTMLSelectElement;
// linesOf is the review's lines as the drawer shows them.
const linesOf = (drawer: HTMLElement) => [...drawer.querySelectorAll('.oe-lines li')].map((li) => li.textContent);
// wordsFor is what the review says for a change from before (null for a new alert) to after: the shared
// sentences, with the backticks the drawer draws as code gone.
const wordsFor = (before: unknown, after: unknown) => describeChange('alert', before, after).map((l) => l.replaceAll('`', ''));
const live = (drawer: HTMLElement) => drawer.querySelector('.al-live')!.textContent;

async function openNew(user: UserEvent): Promise<HTMLElement> {
  await user.click((await screen.findAllByRole('button', { name: 'New alert' }))[0]);
  return screen.findByRole('dialog', { name: 'New alert' });
}

async function openEdit(user: UserEvent, name: string): Promise<HTMLElement> {
  const panel = await screen.findByRole('complementary', { name });
  await user.click(await within(panel).findByRole('button', { name: 'Edit' }));
  return screen.findByRole('dialog', { name: `alert ${name}` });
}

async function setNumber(user: UserEvent, input: HTMLElement, text: string) {
  await user.clear(input);
  if (text) await user.type(input, text);
}

// review runs Review changes and waits for the dry run's review.
async function review(user: UserEvent, drawer: HTMLElement) {
  await user.click(within(drawer).getByRole('button', { name: /^Review (changes|and create)$/ }));
  await within(drawer).findByText(/dry run/);
}

describe('alert form', () => {
  beforeEach(() => {
    vi.useFakeTimers({ toFake: ['Date'] });
    vi.setSystemTime(NOW);
  });
  afterEach(() => vi.useRealTimers());

  it('New alert opens on the form and reads error rate above 5.0% over 10 minutes', async () => {
    const { user, calls } = renderWithApp({ routes: routes(), hash: '#/alerts' });
    const drawer = await openNew(user);
    expectFormFirst(drawer);
    const d = within(drawer);
    expect(d.getByText('error rate above 5.0% over 10 minutes · tells no one, shows here only')).toBeTruthy();
    expect(d.getByText('Lowercase letters, digits, dot, dash and underscore. Like checkout-errors.')).toBeTruthy();
    for (const h of ['What to watch', 'When it fires', 'Who to tell', 'Last 24 hours']) expect(d.getByRole('heading', { name: h })).toBeTruthy();
    expect((d.getByRole('combobox', { name: 'Measure' }) as HTMLInputElement).value).toBe('Error rate');
    expect(spin(drawer, 'Value').value).toBe('5');
    expect(drawer.querySelector('[data-field="condition"] .numf-u')!.textContent).toBe('%');
    expect(spin(drawer, 'Over the last').value).toBe('10');
    expect(select(drawer, 'Over the last, unit').value).toBe('m');
    expect(spin(drawer, 'For at least').placeholder).toBe('at once');
    expect(spin(drawer, 'Only with at least').placeholder).toBe('20 (default)');
    expect(spin(drawer, 'Remind every').placeholder).toBe('never');
    // The preview draws the draft: one query, and the threshold at 5.0%.
    expect(await d.findByLabelText('Threshold 5.0%')).toBeTruthy();
    expect(queries(calls)).toHaveLength(1);
    expect(JSON.parse(queries(calls)[0].body!)).toMatchObject({ measures: ['error_rate'], by: [], interval: 'hour', grain: 'calls' });
  });

  it('creates demo-errors that tells ops', async () => {
    const { user, calls } = renderWithApp({ routes: routes(), hash: '#/alerts' });
    const drawer = await openNew(user);
    const d = within(drawer);
    await user.type(d.getByLabelText('Name'), 'demo-errors');
    await user.type(d.getByRole('combobox', { name: 'Notify' }), 'ops');
    await user.keyboard('{Enter}');
    expect(d.getByText('error rate above 5.0% over 10 minutes · tells ops')).toBeTruthy();

    await review(user, drawer);
    expect(linesOf(drawer)).toEqual(wordsFor(null, specOf(dryRuns(calls).at(-1)!)));
    await user.type(d.getByLabelText('Note (optional)'), 'page on checkout errors');
    await user.click(d.getByRole('button', { name: 'Create alert' }));

    await waitFor(() => expect(window.location.hash).toBe('#/alerts/demo-errors'));
    // The panel opens with the alert and its chart.
    const panel = within(await screen.findByRole('complementary', { name: 'demo-errors' }));
    expect(await panel.findByText('error rate above 5.0% over 10 minutes')).toBeTruthy();
    expect(await panel.findByLabelText('Threshold 5.0%')).toBeTruthy();
    expect(screen.queryByRole('dialog', { name: /New alert|Review changes/ })).toBeNull();
    const put = puts(calls).filter((c) => c.query.get('dry_run') !== 'true');
    expect(put).toHaveLength(1);
    expect(put[0].path).toBe('/admin/v1/objects/alert/demo-errors');
    expect(put[0].headers['X-Bobr-Reason']).toBe('page on checkout errors');
    expect(JSON.parse(put[0].body!)).toEqual({
      spec: { measure: 'error_rate', window: '10m', condition: { op: '>', value: 0.05 }, notify: ['ops'] }, expected_version: 0,
    });
  });

  it('writes the value in the measure\'s unit, and a change as it is', async () => {
    const { user, calls } = renderWithApp({ routes: routes(), hash: '#/alerts' });
    const drawer = await openNew(user);
    const d = within(drawer);
    await user.type(d.getByLabelText('Name'), 'demo-errors');
    await setNumber(user, spin(drawer, 'Value'), '20');
    expect(d.getByText('error rate above 20% over 10 minutes · tells no one, shows here only')).toBeTruthy();
    await review(user, drawer);
    expect(specOf(dryRuns(calls).at(-1)!).condition).toEqual({ op: '>', value: 0.2 });

    await user.click(d.getByRole('button', { name: 'Back' }));
    await user.click(d.getByRole('button', { name: 'Change from the window before' }));
    expect(drawer.querySelector('[data-field="condition"] .numf-u')!.textContent).toBe('% change');
    await setNumber(user, spin(drawer, 'Value'), '50');
    await user.selectOptions(select(drawer, 'Comparison'), 'at or above');
    expect(live(drawer)).toBe('error rate change at or above 50% against the previous 10 minutes · tells no one, shows here only');
    await review(user, drawer);
    const spec = specOf(dryRuns(calls).at(-1)!);
    expect(spec.compare).toBe('previous');
    expect(spec.condition).toEqual({ op: '>=', value: 50 });

    // The value removes compare again.
    await user.click(d.getByRole('button', { name: 'Back' }));
    await user.click(d.getByRole('button', { name: 'The value' }));
    await review(user, drawer);
    expect(Object.hasOwn(specOf(dryRuns(calls).at(-1)!), 'compare')).toBe(false);
  });

  it('reads and writes durations in whole units', async () => {
    const { user, calls } = renderWithApp({ routes: routes({ list: [SHOP] }), hash: '#/alerts/shop-latency' });
    const edit = await openEdit(user, 'shop-latency');
    expectFormFirst(edit);
    // 1h30m is not a whole number of hours, so it reads as 90 minutes.
    expect(spin(edit, 'Over the last').value).toBe('90');
    expect(select(edit, 'Over the last, unit').value).toBe('m');
    await user.click(within(edit).getByRole('button', { name: 'Cancel' }));

    window.location.hash = '#/alerts';
    const drawer = await openNew(user);
    await user.type(within(drawer).getByLabelText('Name'), 'demo-errors');
    await setNumber(user, spin(drawer, 'Over the last'), '2');
    await user.selectOptions(select(drawer, 'Over the last, unit'), 'hours');
    await setNumber(user, spin(drawer, 'For at least'), '90');
    await user.selectOptions(select(drawer, 'For at least, unit'), 'seconds');
    await review(user, drawer);
    const spec = specOf(dryRuns(calls).at(-1)!);
    expect(spec.window).toBe('2h');
    expect(spec.for).toBe('90s');
    expect(linesOf(drawer)).toEqual(wordsFor(null, spec));

    await user.click(within(drawer).getByRole('button', { name: 'Back' }));
    await setNumber(user, spin(drawer, 'Over the last'), '25');
    const before = puts(calls).length;
    await user.click(within(drawer).getByRole('button', { name: /^Review (changes|and create)$/ }));
    expect(within(footerOf(drawer)).getByText('Enter a window from 1 minute to 24 hours.')).toBeTruthy();
    expect(drawer.querySelector('[data-field="window"] .field-err')!.textContent).toBe('Enter a window from 1 minute to 24 hours.');
    expect(puts(calls)).toHaveLength(before);
  });

  it('asks for the chart again only when the filter is applied', async () => {
    const { user, calls } = renderWithApp({ routes: routes(), hash: '#/alerts' });
    const drawer = await openNew(user);
    const d = within(drawer);
    await d.findByLabelText('Threshold 5.0%');
    expect(queries(calls)).toHaveLength(1);

    // The threshold follows the condition without a query.
    await setNumber(user, spin(drawer, 'Value'), '10');
    expect(await d.findByLabelText('Threshold 10%')).toBeTruthy();

    const where = d.getByRole('textbox', { name: 'Which calls' });
    await user.type(where, 'operation:support.*');
    expect(queries(calls)).toHaveLength(1);
    await user.tab();
    await waitFor(() => expect(queries(calls)).toHaveLength(2));
    expect(JSON.parse(queries(calls)[1].body!).where).toBe('operation:support.*');

    await user.clear(where);
    await user.type(where, 'bad:1{Enter}');
    expect(await d.findByText('The filter could not run: unknown filter key bad')).toBeTruthy();
    expect(queries(calls)).toHaveLength(3);
    // The server does not check a filter on save, so a bad one still reviews.
    await user.type(d.getByLabelText('Name'), 'demo-errors');
    await review(user, drawer);
    expect(specOf(dryRuns(calls).at(-1)!).where).toBe('bad:1');
  });

  it('a filter typed and not left yet is a change: Escape asks before it is lost', async () => {
    const { user, calls } = renderWithApp({ routes: routes(), hash: '#/alerts' });
    const drawer = await openNew(user);
    const d = within(drawer);
    await d.findByLabelText('Threshold 5.0%');
    await user.type(d.getByRole('textbox', { name: 'Which calls' }), 'operation:support.* status:error ');
    // The draft has the filter as typed, trimmed, while the field keeps the space being typed.
    expect((d.getByRole('textbox', { name: 'Which calls' }) as HTMLInputElement).value).toBe('operation:support.* status:error ');
    await user.keyboard('{Escape}');
    const ask = await screen.findByRole('dialog', { name: 'Discard your changes?' });
    await user.click(within(ask).getByRole('button', { name: 'Cancel' }));
    expect(screen.getByRole('dialog', { name: 'New alert' })).toBe(drawer);
    // The chart asks once the typing stops, not once per key.
    await waitFor(() => expect(queries(calls)).toHaveLength(2));
    expect(JSON.parse(queries(calls)[1].body!).where).toBe('operation:support.* status:error');
    await user.type(d.getByLabelText('Name'), 'demo-errors');
    await review(user, drawer);
    expect(specOf(dryRuns(calls).at(-1)!).where).toBe('operation:support.* status:error');
  });

  it('says every problem at once and focuses the first', async () => {
    const { user, calls } = renderWithApp({ routes: routes(), hash: '#/alerts' });
    const drawer = await openNew(user);
    await user.type(within(drawer).getByLabelText('Name'), 'demo-errors');
    await setNumber(user, spin(drawer, 'Value'), '');
    await setNumber(user, spin(drawer, 'Over the last'), '25');
    await user.selectOptions(select(drawer, 'Over the last, unit'), 'hours');
    await user.click(within(drawer).getByRole('button', { name: /^Review (changes|and create)$/ }));
    expect(within(footerOf(drawer)).getByText('Enter the number it fires at. 1 more problem to fix.')).toBeTruthy();
    // Each problem marks its own field; the value, not the comparison beside it, takes the focus.
    expect(drawer.querySelector('[data-field="condition"] .field-err')!.textContent).toBe('Enter the number it fires at.');
    expect(spin(drawer, 'Value').getAttribute('aria-invalid')).toBe('true');
    expect(select(drawer, 'Comparison').getAttribute('aria-invalid')).toBeNull();
    expect(drawer.querySelector('[data-field="window"] .field-err')!.textContent).toBe('Enter a window from 1 minute to 24 hours.');
    expect(document.activeElement).toBe(spin(drawer, 'Value'));
    expect(puts(calls)).toHaveLength(0);
  });

  it('a notify name that is not a channel is a problem', async () => {
    const { user, calls } = renderWithApp({ routes: routes(), hash: '#/alerts' });
    const drawer = await openNew(user);
    const d = within(drawer);
    await user.type(d.getByLabelText('Name'), 'demo-errors');
    await user.type(d.getByRole('combobox', { name: 'Notify' }), 'pager');
    await user.keyboard('{Enter}');
    await user.click(d.getByRole('button', { name: /^Review (changes|and create)$/ }));
    expect(within(footerOf(drawer)).getByText('No channel named pager. Add it on Notifications, under Channels, first.')).toBeTruthy();
    expect(puts(calls)).toHaveLength(0);
    expect(d.queryByText(/This project has no channels yet/)).toBeNull();
  });

  it('with no channels, says so and still saves', async () => {
    const { user, calls } = renderWithApp({ routes: routes({ channels: null }), hash: '#/alerts' });
    const drawer = await openNew(user);
    const d = within(drawer);
    const note = await d.findByText(/This project has no channels yet\. Without one, the alert still fires and shows on this page\./);
    expect(within(note).queryByRole('link')).toBeNull();
    // Nothing in it opens another form: it says where an admin adds a channel.
    expect(note.textContent).toContain('An admin adds channels on Notifications, under Channels.');
    expect(d.queryByRole('button', { name: 'Add a channel' })).toBeNull();
    await user.type(d.getByLabelText('Name'), 'quiet-errors');
    await review(user, drawer);
    await user.click(d.getByRole('button', { name: 'Create alert' }));
    await waitFor(() => expect(window.location.hash).toBe('#/alerts/quiet-errors'));
    expect(Object.hasOwn(specOf(puts(calls).at(-1)!), 'notify')).toBe(false);
  });

  it('an edit keeps the mute and disabled, and min_calls follows its field', async () => {
    const { user, calls } = renderWithApp({ routes: routes({ list: [SHOP] }), hash: '#/alerts/shop-latency' });
    const drawer = await openEdit(user, 'shop-latency');
    const d = within(drawer);
    expect(d.getByText(/^Version 4/)).toBeTruthy();
    expect(drawer.querySelector('[data-field="condition"] .numf-u')!.textContent).toBe('ms');

    await setNumber(user, spin(drawer, 'Over the last'), '30');
    await setNumber(user, spin(drawer, 'Only with at least'), '');
    await review(user, drawer);
    let spec = specOf(dryRuns(calls).at(-1)!);
    expect(spec).toEqual({
      measure: 'latency_p95_ms', where: 'operation:shop.*', window: '30m', condition: { op: '>', value: 4000 }, notify: ['ops'],
      muted_until: '2026-11-25T15:00:00Z', mute_reason: 'planned backfill', disabled: true,
    });
    expect(linesOf(drawer)).toEqual(wordsFor(SHOP.spec, spec));

    await user.click(d.getByRole('button', { name: 'Back' }));
    await setNumber(user, spin(drawer, 'Only with at least'), '0');
    await review(user, drawer);
    spec = specOf(dryRuns(calls).at(-1)!);
    expect(spec.min_calls).toBe(0);
    expect(spec.disabled).toBe(true);
  });

  it('offers the measures of Analytics and of traces, and the lines per value of the measure picked', async () => {
    const { user, calls } = renderWithApp({ routes: routes(), hash: '#/alerts' });
    const drawer = await openNew(user);
    const d = within(drawer);
    const measure = d.getByRole('combobox', { name: 'Measure' });
    await user.click(measure);
    const measures = screen.getAllByRole('option').map((o) => o.textContent);
    expect(measures).toEqual(expect.arrayContaining(['Error rate', 'Cost', 'Trace error rate', 'Tool error rate']));
    // A calls measure splits by the ledger's dimensions. (No Escape here: on a new, unchanged draft an
    // Escape the list does not take would close the drawer.)
    await user.click(d.getByRole('combobox', { name: 'One line per' }));
    expect(screen.getAllByRole('option').map((o) => o.textContent)).toEqual(expect.arrayContaining(['vendor', 'operation', 'tenant']));

    // A span measure splits by the dimensions of spans only.
    await user.clear(measure);
    await user.type(measure, 'Tool error rate');
    await user.keyboard('{Enter}');
    await user.click(d.getByRole('combobox', { name: 'One line per' }));
    const bys = screen.getAllByRole('option').map((o) => o.textContent);
    expect(bys).toEqual(expect.arrayContaining(['span name', 'tool']));
    expect(bys).not.toContain('vendor');
    await user.type(d.getByRole('combobox', { name: 'One line per' }), 'tool');
    await user.keyboard('{Enter}');
    await user.type(d.getByLabelText('Name'), 'tool-errors');
    await review(user, drawer);
    expect(specOf(dryRuns(calls).at(-1)!)).toMatchObject({ measure: 'tool_error_rate', by: 'tool' });
    // No request reads a catalog.
    expect(calls.some((c) => c.path.includes('catalog'))).toBe(false);
  });

  it('a measure that does not split by the value picked empties One line per, and one that does keeps it', async () => {
    const { user, calls } = renderWithApp({ routes: routes(), hash: '#/alerts' });
    const drawer = await openNew(user);
    const d = within(drawer);
    const by = () => d.getByRole('combobox', { name: 'One line per' }) as HTMLInputElement;
    await user.type(by(), 'vendor');
    await user.keyboard('{Enter}');
    expect(by().value).toBe('vendor');
    const pick = async (label: string) => {
      const measure = d.getByRole('combobox', { name: 'Measure' });
      await user.clear(measure);
      await user.type(measure, label);
      await user.keyboard('{Enter}');
    };
    // Another calls measure splits by vendor too.
    await pick('Cost');
    expect(by().value).toBe('vendor');
    // A span measure does not, and the server would refuse the pair: the field empties.
    await pick('Tool error rate');
    expect(by().value).toBe('');
    await user.type(d.getByLabelText('Name'), 'tool-errors');
    await review(user, drawer);
    const spec = specOf(dryRuns(calls).at(-1)!);
    expect(spec.measure).toBe('tool_error_rate');
    expect(Object.hasOwn(spec, 'by')).toBe(false);
  });

  it('deletes an alert from the More menu, at the version it read', async () => {
    const { user, calls } = renderWithApp({ routes: routes({ list: [SHOP] }), hash: '#/alerts/shop-latency' });
    const drawer = await openEdit(user, 'shop-latency');
    await user.click(within(drawer).getByRole('button', { name: 'More' }));
    await user.click(await screen.findByRole('menuitem', { name: 'Delete alert' }));
    const dialog = await screen.findByRole('dialog', { name: 'Delete alert shop-latency?' });
    await user.click(within(dialog).getByRole('button', { name: 'Delete alert' }));
    await waitFor(() => expect(window.location.hash).toBe('#/alerts'));
    const del = calls.find((c) => c.method === 'DELETE')!;
    expect(del.path).toBe('/admin/v1/objects/alert/shop-latency');
    expect(del.query.get('expected_version')).toBe('4');
    expect(del.headers['X-Bobr-Reason']).toBeUndefined();
    expect(screen.queryByRole('dialog', { name: 'alert shop-latency' })).toBeNull();
    expect(screen.queryByRole('complementary', { name: 'shop-latency' })).toBeNull();
  });
});

describe('alert form helpers', () => {
  it('reads a Go duration in seconds, and words it in its largest whole unit', () => {
    expect(seconds('90s')).toBe(90);
    expect(seconds('1h30m')).toBe(5400);
    expect(seconds('1.5h')).toBe(5400);
    expect(seconds('0')).toBe(0);
    expect(seconds('10 minutes')).toBeUndefined();
    expect(seconds(undefined)).toBeUndefined();
    expect(durationWords('1h30m')).toBe('90 minutes');
    expect(durationWords('2h')).toBe('2 hours');
    expect(durationWords('1m')).toBe('1 minute');
    expect(durationWords('soon')).toBe('soon');
  });

  it('says every problem of a draft in the form\'s order', () => {
    const ok: AlertSpec = { measure: 'error_rate', window: '10m', condition: { op: '>', value: 0.05 } };
    expect(alertProblem(ok, ['ops'], ['error_rate'])).toEqual([]);
    expect(alertProblem({ ...ok, measure: 'nope' }, undefined, ['error_rate'])).toEqual([
      { field: 'measure', message: 'bobr has no measure named nope. Pick one from the list.' },
    ]);
    // A list not read yet refuses nothing.
    expect(alertProblem({ ...ok, measure: 'nope', notify: ['pager'] })).toEqual([]);
    expect(alertProblem({ ...ok, window: '25h', notify: ['pager'], min_calls: 1.5 }, ['ops'])).toEqual([
      { field: 'window', message: 'Enter a window from 1 minute to 24 hours.' },
      { field: 'min_calls', message: 'Enter a whole number of calls, 0 or more.' },
      { field: 'notify', message: 'No channel named pager. Add it on Notifications, under Channels, first.' },
    ]);
    expect(alertProblem({ ...ok, condition: { op: '>' } as AlertSpec['condition'] }).map((p) => (typeof p === 'string' ? p : p.field))).toEqual(['condition.value']);
  });
});
