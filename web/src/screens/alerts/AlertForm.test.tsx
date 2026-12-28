// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { screen, waitFor, within } from '@testing-library/react';
import type { UserEvent } from '@testing-library/user-event';
import type { ApiRequest } from '../../api/client';
import type { FixtureRoute } from '../../fixtures/transport';
import { expectFormFirst } from '../../test/formFirst';
import { renderWithApp } from '../../test/render';
import { dateTime, timeOfDay } from '../../lib/format';
import { PHONE } from '../../lib/usePhone';
import { alertProblem, durationWords, reviewLines } from './AlertForm';
import { type AlertSpec, type AlertStatus, seconds } from './alerts';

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
// wordsFor is what the review says for a change from before (null for a new alert) to after: the form's
// sentences (the shared ones, with the measure by its label), with the backticks the drawer draws as code gone.
const wordsFor = (before: AlertSpec | null, after: AlertSpec) => reviewLines(before ?? undefined, after).map((l) => l.replaceAll('`', ''));
// live is the line that reads the rule back, with plain spaces: it ties a value to its unit with a no-break space.
const live = (drawer: HTMLElement) => drawer.querySelector('.al-live')!.textContent!.replaceAll('\u00a0', ' ');
// moreMetrics is the last choice of the Metric switch. The sheet's bar has a menu button named More too.
const moreMetrics = (drawer: HTMLElement) => within(within(drawer).getByRole('group', { name: 'Metric' })).getByRole('button', { name: 'More' });

async function openNew(user: UserEvent): Promise<HTMLElement> {
  await user.click((await screen.findAllByRole('button', { name: 'New alert' }))[0]);
  await user.click(await screen.findByRole('button', { name: 'Custom rule' }));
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
  afterEach(() => {
    vi.useRealTimers();
    vi.unstubAllGlobals();
  });

  it('New alert, Custom rule opens on the form and reads the sentence', async () => {
    const { user, calls } = renderWithApp({ routes: routes(), hash: '#/alerts' });
    const drawer = await openNew(user);
    expectFormFirst(drawer);
    const d = within(drawer);
    expect(live(drawer)).toBe('Error rate is over 5.0% in the last 10 minutes, across the whole project. Checked every minute.');
    expect(d.getByText('Lowercase letters, digits, dot, dash and underscore. Like checkout-errors.')).toBeTruthy();
    for (const h of ['Metric', 'Rule', 'Scope', 'Notify', 'Preview']) expect(d.getByRole('heading', { name: h })).toBeTruthy();
    expect(d.getByRole('button', { name: 'Error rate' }).getAttribute('aria-pressed')).toBe('true');
    expect(d.queryByRole('combobox', { name: 'Measure' })).toBeNull();
    expect((d.getByRole('radio', { name: 'The whole project' }) as HTMLInputElement).checked).toBe(true);
    expect((d.getByRole('radio', { name: 'Inbox only' }) as HTMLInputElement).checked).toBe(true);
    expect(spin(drawer, 'Value').value).toBe('5');
    expect(drawer.querySelector('[data-field="condition"] .numf-u')!.textContent).toBe('%');
    // The window is a number and its unit, minutes or hours.
    expect(spin(drawer, 'Over the last').value).toBe('10');
    expect(select(drawer, 'Over the last, unit').value).toBe('m');
    // In the sentence the unit is the app's short word for it, and its tooltip the whole one.
    expect([...select(drawer, 'Over the last, unit').options].map((o) => o.textContent)).toEqual(['min', 'h']);
    expect(select(drawer, 'Over the last, unit').title).toBe('minutes');
    // Compare is one line: a select of its three choices, on the value itself.
    expect(select(drawer, 'Compare').value).toBe('value');
    expect([...select(drawer, 'Compare').options].map((o) => o.textContent)).toEqual(['The value', 'Change from the window before', 'Change from a week ago']);
    // The scope's filter is named for the pages that use it: the Analytics page is gone.
    await user.click(d.getByRole('radio', { name: 'A filter' }));
    expect(d.getByText('The calls a filter matches.')).toBeTruthy();
    expect(d.getByText('The filter Calls and Dashboards use, like operation:support.* status:error.')).toBeTruthy();
    expect(drawer.textContent).not.toContain('Analytics');
    await user.click(d.getByRole('radio', { name: 'The whole project' }));
    expect(spin(drawer, 'For at least').placeholder).toBe('at once');
    expect(spin(drawer, 'Only with at least').placeholder).toBe('20 (default)');
    expect(spin(drawer, 'Remind every').placeholder).toBe('never');
    // The preview draws the draft: one query, and the threshold at 5.0%.
    expect(await d.findByText('Threshold 5.0%')).toBeTruthy();
    expect(queries(calls)).toHaveLength(1);
    expect(JSON.parse(queries(calls)[0].body!)).toMatchObject({ measures: ['error_rate', 'calls'], by: [], interval: 'hour', grain: 'calls', limit: 50 });
  });

  it('creates demo-errors that tells ops', async () => {
    const { user, calls } = renderWithApp({ routes: routes(), hash: '#/alerts' });
    const drawer = await openNew(user);
    const d = within(drawer);
    await user.type(d.getByLabelText('Name'), 'demo-errors');
    await user.click(d.getByRole('radio', { name: 'Channels' }));
    await user.type(d.getByRole('combobox', { name: 'Channels' }), 'ops');
    await user.keyboard('{Enter}');
    expect((d.getByRole('radio', { name: 'Channels' }) as HTMLInputElement).checked).toBe(true);

    await review(user, drawer);
    expect(linesOf(drawer)).toEqual(wordsFor(null, specOf(dryRuns(calls).at(-1)!)));
    // The review names the measure as the form does, not by its identifier.
    expect(linesOf(drawer)).toContain('Sets the measure to Error rate.');
    expect(linesOf(drawer).join(' ')).not.toContain('error_rate');
    await user.type(d.getByLabelText('Note (optional)'), 'page on checkout errors');
    await user.click(d.getByRole('button', { name: 'Create alert' }));

    await waitFor(() => expect(window.location.hash).toBe('#/alerts/demo-errors'));
    // The panel opens with the alert and its chart.
    const panel = within(await screen.findByRole('complementary', { name: 'demo-errors' }));
    expect(await panel.findByText('Error rate is over 5.0% in the last 10 minutes')).toBeTruthy();
    expect(await panel.findByText('Threshold 5.0%')).toBeTruthy();
    expect(screen.queryByRole('dialog', { name: /New alert|Review (changes|the alert)/ })).toBeNull();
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
    expect(live(drawer)).toBe('Error rate is over 20% in the last 10 minutes, across the whole project. Checked every minute.');
    await review(user, drawer);
    expect(specOf(dryRuns(calls).at(-1)!).condition).toEqual({ op: '>', value: 0.2 });

    await user.click(d.getByRole('button', { name: 'Back' }));
    await user.selectOptions(select(drawer, 'Compare'), 'Change from the window before');
    expect(drawer.querySelector('[data-field="condition"] .numf-u')!.textContent).toBe('%');
    await setNumber(user, spin(drawer, 'Value'), '50');
    await user.selectOptions(select(drawer, 'Comparison'), 'at or over');
    expect(live(drawer)).toBe('Error rate change is at or over 50% against the 10 minutes before, across the whole project. Checked every minute.');
    await review(user, drawer);
    const spec = specOf(dryRuns(calls).at(-1)!);
    expect(spec.compare).toBe('previous');
    expect(spec.condition).toEqual({ op: '>=', value: 50 });

    // The value removes compare again.
    await user.click(d.getByRole('button', { name: 'Back' }));
    await user.selectOptions(select(drawer, 'Compare'), 'The value');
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
    await setNumber(user, spin(drawer, 'Over the last'), '120');
    await setNumber(user, spin(drawer, 'For at least'), '90');
    await user.selectOptions(select(drawer, 'For at least, unit'), 'seconds');
    await review(user, drawer);
    const spec = specOf(dryRuns(calls).at(-1)!);
    expect(spec.window).toBe('120m');
    expect(spec.for).toBe('90s');
    expect(linesOf(drawer)).toEqual(wordsFor(null, spec));

    // The window takes hours too: the number stays, the sentence reads in hours and the spec is written in them.
    await user.click(within(drawer).getByRole('button', { name: 'Back' }));
    await user.selectOptions(select(drawer, 'Over the last, unit'), 'h');
    expect(spin(drawer, 'Over the last').value).toBe('120');
    await setNumber(user, spin(drawer, 'Over the last'), '2');
    expect(live(drawer)).toBe('Error rate is over 5.0% in the last 2 hours, for at least 90 seconds, across the whole project. Checked every minute.');
    await review(user, drawer);
    expect(specOf(dryRuns(calls).at(-1)!).window).toBe('2h');
    // The unit picked stays while the number is empty, and minutes write minutes again.
    await user.click(within(drawer).getByRole('button', { name: 'Back' }));
    await setNumber(user, spin(drawer, 'Over the last'), '');
    expect(select(drawer, 'Over the last, unit').value).toBe('h');
    await user.selectOptions(select(drawer, 'Over the last, unit'), 'min');

    await setNumber(user, spin(drawer, 'Over the last'), '1500');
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
    await d.findByText('Threshold 5.0%');
    expect(queries(calls)).toHaveLength(1);

    // The threshold follows the condition without a query.
    await setNumber(user, spin(drawer, 'Value'), '10');
    expect(await d.findByText('Threshold 10%')).toBeTruthy();

    await user.click(d.getByRole('radio', { name: 'A filter' }));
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

  it('the rule sentence keeps its selects as wide as their choice, its value as wide as its unit, and its window one field', async () => {
    const { user } = renderWithApp({ routes: routes(), hash: '#/alerts' });
    const drawer = await openNew(user);
    const sent = drawer.querySelector('.al-sent')!;
    // A select says how many letters its choice has, and the sheet sizes it by them: "over" leaves the line to the rest.
    const width = (el: Element) => (el as HTMLElement).style.getPropertyValue('--al-w');
    expect(width(select(drawer, 'Comparison'))).toBe('4');
    await user.selectOptions(select(drawer, 'Comparison'), 'at or under');
    expect(width(select(drawer, 'Comparison'))).toBe('11');
    // The window's number and its unit are one joined field, the unit as wide as its word.
    const span = sent.querySelector('.al-span')!;
    expect([...span.children]).toEqual([spin(drawer, 'Over the last').closest('.numf'), select(drawer, 'Over the last, unit')]);
    // A short word with a wide letter gets a letter's room more than it has.
    expect(width(select(drawer, 'Over the last, unit'))).toBe('4');
    await user.selectOptions(select(drawer, 'Over the last, unit'), 'h');
    expect(width(select(drawer, 'Over the last, unit'))).toBe('2');
    expect(select(drawer, 'Over the last, unit').title).toBe('hours');
    // The value's box says its unit, which the sheet gives its width by: a percent, a time, a change.
    const value = () => sent.querySelector('.al-val')!.getAttribute('data-unit');
    expect(value()).toBe('ratio');
    await user.click(within(within(drawer).getByRole('group', { name: 'Metric' })).getByRole('button', { name: 'Latency p95' }));
    expect(value()).toBe('ms');
    await user.selectOptions(select(drawer, 'Compare'), 'Change from the window before');
    expect(value()).toBe('change');
  });

  it('the rule sentence has words short enough for one line: the same few for the value and for a change', async () => {
    const { user } = renderWithApp({ routes: routes(), hash: '#/alerts' });
    const drawer = await openNew(user);
    await user.click(within(within(drawer).getByRole('group', { name: 'Metric' })).getByRole('button', { name: 'Latency p95' }));
    // The words of the sentence, without its fields' own text.
    const words = () => [...drawer.querySelectorAll('.al-sent .al-sent-w')].map((w) => w.textContent);
    const unit = () => drawer.querySelector('[data-field="condition"] .numf-u')?.textContent;
    await setNumber(user, spin(drawer, 'Value'), '5000');
    expect(words()).toEqual(['Latency p95 is', 'in']);
    expect(unit()).toBe('ms');
    // A change says so before the comparison, and its number is a percent. What it is against is read back whole.
    await user.selectOptions(select(drawer, 'Compare'), 'Change from the window before');
    expect(words()).toEqual(['Latency p95 change is', 'in']);
    expect(unit()).toBe('%');
    expect(live(drawer)).toContain('Latency p95 change is over 5000% against the 10 minutes before');
    await user.selectOptions(select(drawer, 'Compare'), 'Change from a week ago');
    expect(words()).toEqual(['Latency p95 change is', 'in']);
    expect(live(drawer)).toContain('against the same 10 minutes a week ago');
    // Where the rule is read back, a value and its unit never break in two: a no-break space ties them.
    await user.selectOptions(select(drawer, 'Compare'), 'The value');
    await setNumber(user, spin(drawer, 'For at least'), '5');
    expect(drawer.querySelector('.al-live')!.textContent).toBe(
      'Latency p95 is over 5.0\u00a0s in the last 10\u00a0minutes, for at least 5\u00a0minutes, across the whole project. Checked every minute.');
  });

  it('an alert on a trace or span measure counts its minimum in traces or spans, in the field and in the preview', async () => {
    const quiet = counted([['', '2026-11-25T10:00:00Z', 0.02, 40], ['', '2026-11-25T11:00:00Z', 0.03, 40]]);
    const { user, calls } = renderWithApp({ routes: [quiet, ...routes()], hash: '#/alerts' });
    const drawer = await openNew(user);
    const d = within(drawer);
    const field = () => drawer.querySelector('[data-field="min_calls"]') as HTMLElement;
    // A calls measure counts calls.
    expect(field().querySelector('.numf-u')!.textContent).toBe('calls');
    expect(within(field()).getByText('With fewer calls in the window it decides nothing. 0 always decides.')).toBeTruthy();
    const pick = async (label: string) => {
      const measure = d.getByRole('combobox', { name: 'Measure' });
      await user.clear(measure);
      await user.type(measure, label);
      await user.keyboard('{Enter}');
    };
    await user.click(moreMetrics(drawer));
    await pick('Trace error rate');
    expect(field().querySelector('.numf-u')!.textContent).toBe('traces');
    expect(within(field()).getByText('With fewer traces in the window it decides nothing. 0 always decides.')).toBeTruthy();
    expect(await d.findByText('No hour of the last 24 with at least 20 traces was over 5.0%.')).toBeTruthy();
    expect(JSON.parse(queries(calls).at(-1)!.body!)).toMatchObject({ measures: ['trace_error_rate', 'traces'] });
    // One is one: "1 trace".
    await setNumber(user, spin(drawer, 'Only with at least'), '1');
    await setNumber(user, spin(drawer, 'Value'), '100');
    expect(await d.findByText('No hour of the last 24 with at least 1 trace was over 100%.')).toBeTruthy();
    await pick('Tool error rate');
    expect(field().querySelector('.numf-u')!.textContent).toBe('spans');
    expect(await d.findByText('No hour of the last 24 with at least 1 span was over 100%.')).toBeTruthy();
    expect(drawer.textContent).not.toContain('fewer calls');
  });

  it('the preview reads an hour with no row as the rule does: as 0, when the rule has no minimum', async () => {
    // Two hours with calls, at 40% and 30%, and nothing in the 22 others.
    const sparse = counted([['', '2026-11-25T10:00:00Z', 0.4, 40], ['', '2026-11-25T11:00:00Z', 0.3, 40]]);
    const { user } = renderWithApp({ routes: [sparse, ...routes()], hash: '#/alerts' });
    const drawer = await openNew(user);
    const d = within(drawer);
    await user.selectOptions(select(drawer, 'Comparison'), 'under');
    // With the default minimum an hour with no call decides nothing: no hour was under 5.0%.
    expect(await d.findByText('No hour of the last 24 with at least 20 calls was under 5.0%.')).toBeTruthy();
    // With no minimum the rule reads those hours as 0, which is under 5.0%: one run, up to the first hour with calls.
    await setNumber(user, spin(drawer, 'Only with at least'), '0');
    expect(await d.findByRole('heading', { name: 'Would have fired once' })).toBeTruthy();
    expect(d.getByText(/^In the last 24 hours/).textContent)
      .toContain(`from ${dateTime('2026-11-24T12:00:00Z')} to ${timeOfDay('2026-11-25T10:00:00Z').slice(0, 5)}, with error rate at 0% at its lowest.`);
  });

  it('the legend explains the dashed step into the hour that still runs', async () => {
    // Twenty past: the last hour of the chart still runs.
    vi.setSystemTime(new Date('2026-11-25T12:20:00Z'));
    const running = counted([['', '2026-11-25T11:00:00Z', 0.02, 40], ['', '2026-11-25T12:00:00Z', 0.03, 12]]);
    const { user } = renderWithApp({ routes: [running, ...routes()], hash: '#/alerts' });
    const drawer = await openNew(user);
    const d = within(drawer);
    await d.findByText('Threshold 5.0%');
    const legend = () => d.getByRole('list', { name: 'Legend' });
    expect([...legend().querySelectorAll('li')].map((l) => l.textContent)).toEqual(['Error rate', 'This hour so far', 'Threshold 5.0%']);
    // The one line's own color, dashed as the step is drawn.
    expect(legend().querySelectorAll('li i')[1].className).toBe('ch-s1 al-step-k');
    // With no threshold line (a change) the legend still says it, for the one line.
    await user.selectOptions(select(drawer, 'Compare'), 'Change from the window before');
    await waitFor(() => expect([...legend().querySelectorAll('li')].map((l) => l.textContent)).toEqual(['Error rate', 'This hour so far']));
  });

  it('on a phone the rule says how often it would have fired, under its sentence, and beside the preview it does not', async () => {
    const { user } = renderWithApp({ routes: routes(), hash: '#/alerts' });
    let drawer = await openNew(user);
    await setNumber(user, spin(drawer, 'Value'), '1');
    expect(await within(drawer).findByRole('heading', { name: 'Would have fired once' })).toBeTruthy();
    // Beside the preview the heading says it: the rule's box does not say it twice.
    expect(drawer.querySelector('.al-live-f')).toBeNull();
    expect(live(drawer)).toBe('Error rate is over 1.0% in the last 10 minutes, across the whole project. Checked every minute.');
    await user.click(within(drawer).getByRole('button', { name: 'Cancel' }));
    await user.click(await screen.findByRole('button', { name: /Discard/ }));

    // A phone draws the preview under the whole form, so the box under the sentence says it too.
    vi.stubGlobal('matchMedia', (q: string) => ({ matches: q === PHONE, addEventListener: () => {}, removeEventListener: () => {} }));
    window.location.hash = '#/alerts?new=custom';
    drawer = await screen.findByRole('dialog', { name: 'New alert' });
    await setNumber(user, spin(drawer, 'Value'), '1');
    await waitFor(() => expect(drawer.querySelector('.al-live-f')?.textContent).toBe('Would have fired once in the last 24 hours.'));
    expect(drawer.querySelector('.al-live-f')!.closest('.al-live')).not.toBeNull();
    // It follows the number as the preview does, and is gone when there is nothing to read the hours against.
    await setNumber(user, spin(drawer, 'Value'), '5');
    await waitFor(() => expect(drawer.querySelector('.al-live-f')?.textContent).toBe('Would not have fired in the last 24 hours.'));
    await user.selectOptions(select(drawer, 'Compare'), 'Change from the window before');
    await waitFor(() => expect(drawer.querySelector('.al-live-f')).toBeNull());
  });

  it('the preview names the threshold in its legend and says how often the rule would have fired, with a link to those calls', async () => {
    const { user, calls } = renderWithApp({ routes: routes(), hash: '#/alerts' });
    const drawer = await openNew(user);
    const d = within(drawer);
    await d.findByText('Threshold 5.0%');
    // The legend is under the plot, in the chart's card: the line by the measure's name, then the threshold.
    const legend = d.getByRole('list', { name: 'Legend' });
    expect(legend.closest('.cc')).not.toBeNull();
    expect([...legend.querySelectorAll('li')].map((l) => l.textContent)).toEqual(['Error rate', 'Threshold 5.0%']);
    // One line is told by its stroke, and the threshold by its own dashed one. A new alert is a warning, so its
    // threshold is amber, on the plot and in the legend.
    expect([...legend.querySelectorAll('li i')].map((i) => i.className)).toEqual(['ch-s1 ch-sw ch-ln', 'al-thr-k al-thr-warn']);
    const line = () => drawer.querySelector('.ch-thr line') as SVGLineElement;
    expect(line().getAttribute('style')).toContain('var(--amber-dot)');
    // A critical alert's threshold is red, the plot's own color for a line that fails.
    await user.click(within(d.getByRole('group', { name: 'Severity' })).getByRole('button', { name: 'Critical' }));
    await waitFor(() => expect(line().getAttribute('style') ?? '').toBe(''));
    expect(d.getByRole('list', { name: 'Legend' }).querySelector('li:last-child i')!.className).toBe('al-thr-k');
    await user.click(within(d.getByRole('group', { name: 'Severity' })).getByRole('button', { name: 'Warning' }));
    await waitFor(() => expect(line().getAttribute('style')).toContain('var(--amber-dot)'));
    // The hours hold 2.0% and 3.0%: neither is over 5.0%.
    expect(d.getByRole('heading', { name: 'Would not have fired' })).toBeTruthy();
    expect(d.getByText('No hour of the last 24 was over 5.0%.')).toBeTruthy();
    expect(d.queryByRole('link', { name: /^View the calls/ })).toBeNull();

    // It follows the condition without a query: both hours are over 1.0%, one run.
    await setNumber(user, spin(drawer, 'Value'), '1');
    expect(await d.findByRole('heading', { name: 'Would have fired once' })).toBeTruthy();
    expect(queries(calls)).toHaveLength(1);
    const from = '2026-11-25T10:00:00Z';
    const until = '2026-11-25T12:00:00Z';
    const hm = (at: string) => timeOfDay(at).slice(0, 5);
    expect(d.getByText(/^In the last 24 hours/).textContent)
      .toBe(`In the last 24 hours, read by the hour. The last time was from ${dateTime(from)} to ${hm(until)}, with error rate at 3.0% at its peak.`);
    // The link is to the calls of those hours with an attempt that failed, and says so, in a new tab: the draft stays as it is.
    const link = d.getByRole('link', { name: `View the calls with a failed attempt from ${hm(from)} to ${hm(until)}` });
    expect(link.getAttribute('href')).toBe(`#/calls?q=${encodeURIComponent('-status:ok')}&since=${encodeURIComponent(from)}&until=${encodeURIComponent(until)}`);
    expect(link.getAttribute('target')).toBe('_blank');
    expect(link.className).toBe('qlink');

    // Under 2.5% it is the first hour alone, and the words say its lowest value.
    await user.selectOptions(select(drawer, 'Comparison'), 'under');
    await setNumber(user, spin(drawer, 'Value'), '2.5');
    expect(await d.findByRole('heading', { name: 'Would have fired once' })).toBeTruthy();
    expect(d.getByText(/^In the last 24 hours/).textContent).toContain(`from ${dateTime(from)} to ${hm('2026-11-25T11:00:00Z')}, with error rate at 2.0% at its lowest.`);

    // A percent change has no threshold to read the hours against: the preview says nothing of firing.
    await user.selectOptions(select(drawer, 'Compare'), 'Change from the window before');
    await waitFor(() => expect(d.queryByRole('heading', { name: /^Would/ })).toBeNull());
    expect(d.queryByRole('list', { name: 'Legend' })).toBeNull();
  });

  // counted answers the chart's query as the server does: a column for each measure asked, so the calls of an
  // hour only when the query asks for them. rows are [key, hour, value, calls].
  const COUNTS = ['calls', 'traces', 'spans'];
  const counted = (rows: [string, string, number, number][], by?: string): FixtureRoute => ({
    method: 'POST',
    path: '/admin/v1/query',
    reply: (req) => {
      const q = JSON.parse(req.body!) as { measures: string[]; limit?: number };
      const keys = [...new Set(rows.map((r) => r[0]))].slice(0, q.limit || 10);
      return { body: {
        ...QUERY,
        columns: [...(by ? [{ name: by, kind: 'key' }] : []), { name: 'hour', kind: 'time' }, ...q.measures.map((name) => ({ name, kind: 'measure', ...(COUNTS.includes(name) ? { additive: true } : { unit: 'ratio' }) }))],
        rows: rows.filter((r) => keys.includes(r[0])).map(([key, hour, value, calls]) => ({ keys: [...(by ? [key] : []), hour], values: q.measures.map((m) => (COUNTS.includes(m) ? calls : value)) })),
      } };
    },
  });

  it('the preview applies the minimum of calls, as the rule does: an hour with fewer decides nothing', async () => {
    // One call at night, and it failed: 100% of an hour the rule never decides on.
    const night = counted([['', '2026-11-25T03:00:00Z', 1, 1], ['', '2026-11-25T10:00:00Z', 0.02, 40], ['', '2026-11-25T11:00:00Z', 0.03, 40]]);
    const { user, calls } = renderWithApp({ routes: [night, ...routes()], hash: '#/alerts' });
    const drawer = await openNew(user);
    const d = within(drawer);
    await d.findByText('Threshold 5.0%');
    expect(spin(drawer, 'Only with at least').placeholder).toBe('20 (default)');
    expect(d.getByRole('heading', { name: 'Would not have fired' })).toBeTruthy();
    expect(d.getByText('No hour of the last 24 with at least 20 calls was over 5.0%.')).toBeTruthy();
    expect(JSON.parse(queries(calls)[0].body!)).toMatchObject({ measures: ['error_rate', 'calls'] });
    // The minimum is the draft's: with 1 call enough, that hour fires. No query is asked for it.
    await setNumber(user, spin(drawer, 'Only with at least'), '1');
    expect(await d.findByRole('heading', { name: 'Would have fired once' })).toBeTruthy();
    expect(d.getByText(/^In the last 24 hours/).textContent).toContain(`from ${dateTime('2026-11-25T03:00:00Z')} to ${timeOfDay('2026-11-25T04:00:00Z').slice(0, 5)}, with error rate at 100% at its peak.`);
    expect(queries(calls)).toHaveLength(1);
    // With no minimum the line under the heading names none.
    await setNumber(user, spin(drawer, 'Only with at least'), '0');
    await setNumber(user, spin(drawer, 'Value'), '100');
    expect(await d.findByText('No hour of the last 24 was over 100%.')).toBeTruthy();
  });

  it('the preview reads every series the rule watches, and the chart draws the first 8', async () => {
    // Twelve vendors, in the order of their rank: only the tenth was ever over the threshold.
    const vendors = Array.from({ length: 12 }, (_, i) => `fake-${String.fromCharCode(97 + i)}`);
    const twelve = counted(vendors.map((v, i) => [v, '2026-11-25T10:00:00Z', i === 9 ? 0.4 : 0.01, 100]), 'vendor');
    const { user, calls } = renderWithApp({ routes: [twelve, ...routes()], hash: '#/alerts' });
    const drawer = await openNew(user);
    const d = within(drawer);
    await user.type(d.getByRole('combobox', { name: 'One line per' }), 'vendor');
    await user.keyboard('{Enter}');
    expect(await d.findByRole('heading', { name: 'Would have fired once' })).toBeTruthy();
    expect(JSON.parse(queries(calls).at(-1)!.body!)).toMatchObject({ by: ['vendor'], limit: 50 });
    expect(d.getByText(/^In the last 24 hours/).textContent).toContain('for fake-j, with error rate at 40% at its peak.');
    expect([...d.getByRole('list', { name: 'Legend' }).querySelectorAll('li')].map((l) => l.textContent)).toEqual([...vendors.slice(0, 8), 'Threshold 5.0%']);
  });

  it('a filter typed and not left yet is a change: Escape asks before it is lost', async () => {
    const { user, calls } = renderWithApp({ routes: routes(), hash: '#/alerts' });
    const drawer = await openNew(user);
    const d = within(drawer);
    await d.findByText('Threshold 5.0%');
    await user.click(d.getByRole('radio', { name: 'A filter' }));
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
    const { user, calls } = renderWithApp({ routes: routes({ list: [SHOP] }), hash: '#/alerts/shop-latency' });
    const drawer = await openEdit(user, 'shop-latency');
    await setNumber(user, spin(drawer, 'Value'), '');
    await setNumber(user, spin(drawer, 'Over the last'), '1500');
    await user.click(within(drawer).getByRole('button', { name: 'Review changes' }));
    expect(within(footerOf(drawer)).getByText('Enter the number it fires at. 1 more problem to fix.')).toBeTruthy();
    // Each problem marks its own field; the value, not the comparison beside it, takes the focus.
    expect(drawer.querySelector('[data-field="condition"] .field-err')!.textContent).toBe('Enter the number it fires at.');
    expect(spin(drawer, 'Value').getAttribute('aria-invalid')).toBe('true');
    expect(select(drawer, 'Comparison').getAttribute('aria-invalid')).toBeNull();
    expect(drawer.querySelector('[data-field="window"] .field-err')!.textContent).toBe('Enter a window from 1 minute to 24 hours.');
    expect(document.activeElement).toBe(spin(drawer, 'Value'));
    expect(puts(calls)).toHaveLength(0);
  });

  it('Review and create waits for a name and for the rule to be whole', async () => {
    const { user, calls } = renderWithApp({ routes: routes(), hash: '#/alerts?new=custom' });
    const drawer = await screen.findByRole('dialog', { name: 'New alert' });
    const go = () => within(drawer).getByRole('button', { name: 'Review and create' }) as HTMLButtonElement;
    expect(go().disabled).toBe(true);
    await user.type(within(drawer).getByLabelText('Name'), 'demo-errors');
    expect(go().disabled).toBe(false);
    await setNumber(user, spin(drawer, 'Value'), '');
    expect(go().disabled).toBe(true);
    expect(live(drawer)).toBe('Pick a metric, a comparison, a number and a window to read the rule here.');
    await setNumber(user, spin(drawer, 'Value'), '5');
    expect(go().disabled).toBe(false);
    // A filled window that is out of range still reviews, and says so.
    await setNumber(user, spin(drawer, 'Over the last'), '1500');
    await user.click(go());
    expect(within(footerOf(drawer)).getByText('Enter a window from 1 minute to 24 hours.')).toBeTruthy();
    expect(puts(calls)).toHaveLength(0);
  });

  it('the metric switch picks one of five, and More opens every measure', async () => {
    const { user, calls } = renderWithApp({ routes: routes(), hash: '#/alerts?new=custom' });
    const drawer = await screen.findByRole('dialog', { name: 'New alert' });
    const d = within(drawer);
    await user.type(d.getByLabelText('Name'), 'demo-cost');
    expect(within(d.getByRole('group', { name: 'Metric' })).getAllByRole('button').map((b) => b.textContent))
      .toEqual(['Error rate', 'Cost', 'Latency p95', 'Calls', 'Fallback rate', 'More']);
    await user.click(d.getByRole('button', { name: 'Cost' }));
    // An amount has its dollar sign before the number and no unit after it.
    expect([...drawer.querySelectorAll('[data-field="condition"] .numf-u')].map((u) => [u.className, u.textContent])).toEqual([['numf-u pre', '$']]);
    await user.click(d.getByRole('button', { name: 'Calls' }));
    expect(drawer.querySelector('[data-field="condition"] .numf-u')).toBeNull();
    await setNumber(user, spin(drawer, 'Value'), '20');
    expect(live(drawer)).toBe('Calls are over 20 in the last 10 minutes, across the whole project. Checked every minute.');
    await user.click(moreMetrics(drawer));
    // More keeps the measure until another is picked from the list.
    expect((d.getByRole('combobox', { name: 'Measure' }) as HTMLInputElement).value).toBe('Calls');
    await review(user, drawer);
    expect(specOf(dryRuns(calls).at(-1)!).measure).toBe('calls');
  });

  it('a stored alert on a measure outside the five opens on More, and one operation is its scope', async () => {
    const one: AlertStatus = { ...SHOP, name: 'reply-waste', spec: { measure: 'wasted_cost_usd', where: 'operation:support.reply', window: '1h', condition: { op: '>', value: 2 } } };
    const { user, calls } = renderWithApp({ routes: routes({ list: [one] }), hash: '#/alerts/reply-waste' });
    const drawer = await openEdit(user, 'reply-waste');
    const d = within(drawer);
    expect(moreMetrics(drawer).getAttribute('aria-pressed')).toBe('true');
    expect((d.getByRole('combobox', { name: 'Measure' }) as HTMLInputElement).value).toBe('Wasted cost');
    expect((d.getByRole('radio', { name: 'One operation' }) as HTMLInputElement).checked).toBe(true);
    expect((d.getByRole('combobox', { name: 'Operation' }) as HTMLInputElement).value).toBe('support.reply');
    // A window stored in hours opens in hours.
    expect(spin(drawer, 'Over the last').value).toBe('1');
    expect(select(drawer, 'Over the last, unit').value).toBe('h');
    expect(live(drawer)).toBe('Wasted cost is over $2.00 in the last 1 hour, for the operation support.reply. Checked every minute.');
    // A stored alert came from no template: the bar holds its version line alone.
    expect(drawer.querySelector('.sht-sub')!.textContent).toMatch(/^Version 4/);
    expect(drawer.querySelector('.oe-sub')).toBeNull();
    // Nothing changed yet, so there is nothing to review.
    expect((d.getByRole('button', { name: 'Review changes' }) as HTMLButtonElement).disabled).toBe(true);
    // The whole project drops the filter; the window was not touched, so it stays as stored.
    await user.click(d.getByRole('radio', { name: 'The whole project' }));
    await review(user, drawer);
    const spec = specOf(dryRuns(calls).at(-1)!);
    expect(Object.hasOwn(spec, 'where')).toBe(false);
    expect(spec.window).toBe('1h');
  });

  it('a filter that is more than one operation opens on A filter and reads back as written', async () => {
    const { user, calls } = renderWithApp({ routes: routes({ list: [SHOP] }), hash: '#/alerts/shop-latency' });
    const drawer = await openEdit(user, 'shop-latency');
    const d = within(drawer);
    expect((d.getByRole('radio', { name: 'A filter' }) as HTMLInputElement).checked).toBe(true);
    expect((d.getByRole('textbox', { name: 'Which calls' }) as HTMLInputElement).value).toBe('operation:shop.*');
    expect((d.getByRole('radio', { name: 'Channels' }) as HTMLInputElement).checked).toBe(true);
    expect(live(drawer)).toBe('Latency p95 is over 4.0 s in the last 90 minutes, for the calls that match operation:shop.*. Checked every minute.');
    // One operation does not carry a filter that is not one operation's; picking one writes its filter.
    await user.click(d.getByRole('radio', { name: 'One operation' }));
    expect(live(drawer)).toBe('Latency p95 is over 4.0 s in the last 90 minutes, across the whole project. Checked every minute.');
    await user.type(d.getByRole('combobox', { name: 'Operation' }), 'support.reply');
    await user.keyboard('{Enter}');
    await review(user, drawer);
    expect(specOf(dryRuns(calls).at(-1)!).where).toBe('operation:support.reply');
  });

  it('Send a test sends one test to each picked channel, for an admin only', async () => {
    const hook = { type: 'webhook', url: 'https://hooks.example.com/a' };
    const tests: FixtureRoute = {
      method: 'POST', path: /^\/admin\/v1\/channels\/([^/]+)\/test$/,
      reply: (_req, m) => (m![1] === 'ops' ? { body: { channel: 'ops', ok: true, status: 200 } }
        : { status: 502, body: { error: { code: 'channel_failed', message: 'channel pager: answered HTTP 503' } } }),
    };
    const { user, calls } = renderWithApp({ routes: [tests, ...routes({ channels: { ops: hook, pager: hook } })], hash: '#/alerts?new=custom' });
    const d = within(await screen.findByRole('dialog', { name: 'New alert' }));
    expect((d.getByRole('radio', { name: 'Inbox only' }) as HTMLInputElement).checked).toBe(true);
    await user.click(d.getByRole('radio', { name: 'Channels' }));
    // Nothing to test until a channel is picked.
    expect(d.queryByRole('button', { name: 'Send a test' })).toBeNull();
    for (const name of ['ops', 'pager']) {
      await user.type(d.getByRole('combobox', { name: 'Channels' }), name);
      await user.keyboard('{Enter}');
    }
    expect(d.getByText('Sends a sample notice to ops, pager now.')).toBeTruthy();
    await user.click(d.getByRole('button', { name: 'Send a test' }));
    expect(await d.findByText('ops: Sent: HTTP 200')).toBeTruthy();
    expect((await d.findByText('pager: channel pager: answered HTTP 503')).className).toBe('al-test-bad');
    expect(calls.filter((c) => c.path.endsWith('/test')).map((c) => c.path)).toEqual(['/admin/v1/channels/ops/test', '/admin/v1/channels/pager/test']);
    // The answers stay under the button: no toast says them again.
    expect(document.querySelector('.toasts')?.textContent ?? '').toBe('');

    // Inbox only empties the channels, and the answers go with them.
    await user.click(d.getByRole('radio', { name: 'Inbox only' }));
    expect(d.queryByRole('button', { name: 'Send a test' })).toBeNull();
    await user.click(d.getByRole('radio', { name: 'Channels' }));
    await user.type(d.getByRole('combobox', { name: 'Channels' }), 'ops');
    await user.keyboard('{Enter}');
    expect(d.getByText('Sends a sample notice to ops now.')).toBeTruthy();
    expect(d.queryByText('ops: Sent: HTTP 200')).toBeNull();
  });

  it('a person with the change role picks channels and gets no Send a test', async () => {
    const changer: FixtureRoute = {
      method: 'GET', path: '/admin/v1/me', reply: () => ({ body: { project: 'demo', name: 'cho@example.com', kind: 'user', role: 'change' } }),
    };
    const { user } = renderWithApp({ routes: [changer, ...routes()], hash: '#/alerts?new=custom' });
    const d = within(await screen.findByRole('dialog', { name: 'New alert' }));
    await user.click(d.getByRole('radio', { name: 'Channels' }));
    await user.type(d.getByRole('combobox', { name: 'Channels' }), 'ops');
    await user.keyboard('{Enter}');
    // The channel is picked: the read of who is told is the card, and no test is offered.
    expect(d.getAllByText('ops').length).toBeGreaterThan(0);
    expect(d.queryByRole('button', { name: 'Send a test' })).toBeNull();
  });

  it('a notify name that is not a channel is a problem', async () => {
    const { user, calls } = renderWithApp({ routes: routes(), hash: '#/alerts' });
    const drawer = await openNew(user);
    const d = within(drawer);
    await user.type(d.getByLabelText('Name'), 'demo-errors');
    await user.click(d.getByRole('radio', { name: 'Channels' }));
    await user.type(d.getByRole('combobox', { name: 'Channels' }), 'pager');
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
    await user.click(moreMetrics(drawer));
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
    await user.click(moreMetrics(drawer));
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
    await user.click(within(drawer).getByRole('button', { name: 'More', expanded: false }));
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
  it('says a change with the measure by the name the form gives it', () => {
    const cost: AlertSpec = { measure: 'cost_usd', window: '60m', condition: { op: '>', value: 5 } };
    expect(reviewLines(undefined, cost).slice(0, 2)).toEqual(['Creates the alert.', 'Sets the measure to Cost.']);
    expect(reviewLines(cost, { ...cost, measure: 'latency_p95_ms' })).toEqual(['Changes the measure to Latency p95 (was Cost).']);
    // A measure the form has no name for stays as it is written, and a line about another field is not touched.
    expect(reviewLines(cost, { ...cost, measure: 'made_up' })).toEqual(['Changes the measure to `made_up` (was Cost).']);
    expect(reviewLines(cost, { ...cost, where: 'operation:cost_usd' })).toEqual(['Sets the filter to `operation:cost_usd`.']);
  });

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
    // The minimum counts what the measure is of.
    expect(alertProblem({ ...ok, measure: 'trace_error_rate', min_calls: -1 })).toEqual([{ field: 'min_calls', message: 'Enter a whole number of traces, 0 or more.' }]);
    expect(alertProblem({ ...ok, measure: 'tool_error_rate', min_calls: -1 })).toEqual([{ field: 'min_calls', message: 'Enter a whole number of spans, 0 or more.' }]);
    expect(alertProblem({ ...ok, condition: { op: '>' } as AlertSpec['condition'] }).map((p) => (typeof p === 'string' ? p : p.field))).toEqual(['condition.value']);
  });
});
