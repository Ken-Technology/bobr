// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it, vi } from 'vitest';
import { act, cleanup, screen, waitFor, within } from '@testing-library/react';
import type { ApiRequest } from '../../api/client';
import type { ApiObject } from '../../api/types';
import type { FixtureRoute } from '../../fixtures/transport';
import { expectFormFirst } from '../../test/formFirst';
import { renderWithApp } from '../../test/render';

const SETTINGS = '/admin/v1/objects/settings/project';
const NOW = Date.now();
const minutesAgo = (m: number) => new Date(NOW - m * 60e3).toISOString();

const SEED = {
  defaults: { thinking: 'low' },
  capture_days: 14,
  members: { 'ana@example.com': 'admin', '@example.com': 'read' },
  observability: {
    exporters: {
      local: { endpoint: 'http://collector:4318/v1/traces' },
      tempo: { endpoint: 'https://tempo.example.com/v1/traces', protocol: 'http/json', content: 'none', sample: 0.25, headers_ref: 'tempo-headers' },
    },
    channels: {
      'ops-hook': { type: 'webhook', url: 'https://hooks.example.com/bobr', secret_ref: 'hook-secret' },
      'team-slack': { type: 'slack', url_ref: 'slack-url' },
    },
    trace_url: 'http://localhost:16686/trace/{trace_id}',
    health_channel: 'ops-hook',
  },
};

const health = (exporter: string, instance: string, h: object) => ({
  project: 'demo', exporter, instance, sent: 0, dropped: 0, failed: 0, updated_at: minutesAgo(0), ...h,
});

const STATUS = {
  exporters: [
    health('local', 'bobr-1', { sent: 1204, dropped: 2, last_success_at: minutesAgo(1) }),
    health('local', 'bobr-2', { sent: 980, last_success_at: minutesAgo(2) }),
    health('tempo', 'bobr-1', { failed: 12, last_success_at: minutesAgo(180), last_error_at: minutesAgo(3), last_error: 'the endpoint answered HTTP 401' }),
  ],
  ingest: { day: '2026-11-25', counts: { rejected_limit: 1, accepted: 412, mystery_outcome: 2, skipped_gateway: 230 } },
};

const CALLS = [
  { call_id: 'c3', operation: 'notes.summarize', group: 'unsorted', source: 'otel', started_at: minutesAgo(2) },
  { call_id: 'c2', operation: 'import.parse', group: 'unsorted', source: 'otel', started_at: minutesAgo(30) },
  { call_id: 'c1', operation: 'notes.summarize', group: 'unsorted', source: 'otel', started_at: minutesAgo(90) },
];

// Server is the settings object behind the routes; answer, when set, replaces the PUT's answer,
// hold, while it is pending, keeps the settings read from answering, and status replaces STATUS.
interface Server { version: number; spec: unknown; puts: ApiRequest[]; answer?: { status: number; body: unknown }; hold?: Promise<void>; status?: unknown }
const server = (version = 4, spec: unknown = SEED): Server => ({ version, spec: JSON.parse(JSON.stringify(spec)), puts: [] });

function routes(s: Server): FixtureRoute[] {
  const object = () => ({ project: 'demo', kind: 'settings', name: 'project', version: s.version, spec: s.spec, updated_at: minutesAgo(60), updated_by: 'ana@example.com' });
  return [
    {
      method: 'GET',
      path: SETTINGS,
      reply: async () => {
        await s.hold;
        return { body: object() };
      },
    },
    {
      method: 'PUT',
      path: SETTINGS,
      reply: (req) => {
        s.puts.push(req);
        if (s.answer) return s.answer;
        const body = JSON.parse(req.body!);
        if (body.expected_version !== s.version) return { status: 409, body: { error: { code: 'conflict', message: 'settings project changed' } } };
        s.version++;
        s.spec = body.spec;
        return { body: { object: object(), change: { id: 7 } } };
      },
    },
    { method: 'GET', path: '/admin/v1/otel/status', reply: () => ({ body: s.status ?? STATUS }) },
    {
      method: 'POST',
      path: /^\/admin\/v1\/otel\/exporters\/([^/]+)\/test$/,
      reply: (_req, m) => ({
        body: m![1] === 'local'
          ? { exporter: 'local', ok: true, status: 200 }
          : { exporter: m![1], ok: false, status: 401, message: 'the endpoint refused the headers' },
      }),
    },
    {
      method: 'POST',
      path: /^\/admin\/v1\/channels\/([^/]+)\/test$/,
      reply: (_req, m) => (m![1] === 'ops-hook'
        ? { body: { channel: 'ops-hook', ok: true, status: 200 } }
        : { status: 502, body: { error: { code: 'channel_failed', message: 'the channel answered HTTP 404' } } }),
    },
    { method: 'GET', path: '/admin/v1/calls', reply: () => ({ body: { calls: CALLS, next_cursor: '' } }) },
    // The registry holds no operation yet: the Ingest tab reads it to tell Register from Registered.
    { method: 'GET', path: '/admin/v1/objects/operation', reply: () => ({ body: [] }) },
    {
      method: 'GET', path: '/admin/v1/secrets',
      reply: () => ({ body: { secrets: ['alerts-slack-url', 'hook-secret', 'slack-url', 'tempo-headers'].map((name) => ({ name, updated_at: minutesAgo(600) })) } }),
    },
  ];
}

const readUser: FixtureRoute = {
  method: 'GET', path: '/admin/v1/me', reply: () => ({ body: { project: 'demo', name: 'bo@example.com', kind: 'user', role: 'read' } }),
};

// A list is the kit's table: a row is found by its name, the row's header cell.
const row = async (name: string) => (await screen.findByRole('rowheader', { name })).closest('tr') as HTMLElement;
const noRow = (name: string) => screen.queryByRole('rowheader', { name });
// under is the line a row says under itself, across the table: its last error, a failed test.
const under = (r: HTMLElement) => (r.nextElementSibling?.classList.contains('dtbl-sub') ? r.nextElementSibling as HTMLElement : null);
// said is a header as a person reads it: its name without the kit's help mark after it.
const said = (el: Element | null | undefined) => {
  const c = el?.cloneNode(true) as Element | undefined;
  c?.querySelector('.dtbl-help')?.remove();
  return c?.textContent?.trim();
};
// cell is what a row says in the column of that header.
const cell = (r: HTMLElement, header: string) =>
  [...r.querySelectorAll('td')].find((td) => said(td.querySelector('.dtbl-lbl')) === header)?.querySelector('.dtbl-v')?.textContent ?? undefined;
// A form opens in a sheet and a confirm in a small dialog: both are dialogs.
const panel = (name: string) => screen.getByRole('dialog', { name });
const sheet = (name: string) => screen.findByRole('dialog', { name });
type User = { click(el: Element): Promise<void> };
// pick opens a row's More menu and presses one of its lines: Edit, Send test, Delete.
const pick = async (user: User, kind: 'exporter' | 'channel', name: string, item: string) => {
  await user.click(await screen.findByRole('button', { name: `More for ${kind} ${name}` }));
  await user.click(await screen.findByRole('menuitem', { name: item }));
};
// The page's one filled button is in its header; an emptied list has it in its empty state, and the header then
// draws none (filled).
const inHeader = (name: string) => waitFor(() => within(document.querySelector('header.hdr') as HTMLElement).getByRole('button', { name }));
// filled is the page's one filled button, wherever it stands.
const filled = (name: string) => waitFor(() => {
  const all = [...document.querySelectorAll<HTMLElement>('.view .btn.pri')];
  expect(all.map((b) => b.textContent)).toEqual([name]);
  return all[0];
});
const toasts = () => within(document.querySelector('.toasts') as HTMLElement);
// traceLink is the trace link's field, once it holds the stored link: the field takes it when the settings load, and
// an edit made before that would be overwritten by the load.
const traceLink = async (stored = SEED.observability.trace_url) => {
  const link = await screen.findByLabelText<HTMLInputElement>('Trace link');
  await waitFor(() => expect(link.value).toBe(stored));
  return link;
};
const putBody = (s: Server, i = 0) => JSON.parse(s.puts[i].body!);
// toChannels goes from any Settings page to Notifications > Channels, the channels page.
const toChannels = async (user: { click(el: Element): Promise<void> }) => {
  await user.click(within(screen.getByRole('navigation', { name: 'Settings' })).getByRole('link', { name: 'Channels' }));
};

describe('observability', () => {
  it('opens as Settings > Integrations > Observability, with Exporters and Ingest', async () => {
    renderWithApp({ routes: routes(server()), hash: '#/observability' });
    expect(await screen.findByRole('heading', { level: 1, name: 'Observability' })).toBeTruthy();
    // Settings is a page of its own: its menu stands where the sidebar is.
    expect(screen.queryByRole('navigation', { name: 'Sections' })).toBeNull();
    const group = within(screen.getByRole('navigation', { name: 'Settings' })).getByRole('group', { name: 'Integrations' });
    const line = within(group).getByRole('link', { name: 'Observability' });
    expect(line.getAttribute('href')).toBe('#/observability');
    expect(line.getAttribute('aria-current')).toBe('page');
    // Exporters and Ingest are the header's tabs: no second row is under it.
    const tabs = within(document.querySelector('header.hdr') as HTMLElement).getByRole('navigation', { name: 'Observability' });
    expect(document.querySelector('.subnav')).toBeNull();
    expect(screen.queryByRole('navigation', { name: 'Integrations' })).toBeNull();
    expect([...tabs.querySelectorAll('a')].map((a) => [a.textContent, a.getAttribute('href')])).toEqual([
      ['Exporters', '#/observability'], ['Ingest', '#/observability/ingest'],
    ]);
    expect(tabs.querySelector('[aria-current="page"]')?.textContent).toBe('Exporters');
  });

  it('opens the channels as Settings > Notifications > Channels, and sends the old address there', async () => {
    renderWithApp({ routes: routes(server()), hash: '#/observability/channels' });
    await waitFor(() => expect(window.location.hash).toBe('#/channels'));
    expect((await row('ops-hook')).textContent).toContain('https://hooks.example.com/bobr');
    expect(screen.getByText('Alerts and health notifications go to these. An alert rule picks its channels in its Notify field, a budget in its Send alerts to field.')).toBeTruthy();
    // The rules that send to these are Monitoring > Alerts: the page links there.
    expect(screen.getByRole('link', { name: 'Open Alerts' }).getAttribute('href')).toBe('#/alerts');
    expect(screen.getByRole('heading', { level: 1, name: 'Channels' })).toBeTruthy();
    const tab = within(screen.getByRole('navigation', { name: 'Settings' })).getByRole('link', { name: 'Channels' });
    expect(tab.getAttribute('aria-current')).toBe('page');
    expect(tab.getAttribute('href')).toBe('#/channels');
    expect(screen.queryByRole('navigation', { name: 'Notifications' })).toBeNull();
    expect(screen.queryByRole('link', { name: 'Alert rules' })).toBeNull();
  });

  it('shows each exporter with merged health, as a row of the kit table', async () => {
    const { user } = renderWithApp({ routes: routes(server()), hash: '#/observability/exporters' });
    const table = await screen.findByRole('table', { name: 'Exporters' });
    expect([...table.querySelectorAll('thead .dtbl-hd th')].map((th) => said(th))).toEqual([
      'State', 'Name', 'Endpoint', 'Protocol', 'Content', 'Sample', 'Sent', 'Dropped', 'Failed', 'Last success', '',
    ]);
    // The three counts stand under one header that says which day they are of, and Sample has the kit's help mark
    // after it, as a header that needs a sentence has on every list, and no dotted underline.
    expect(table.querySelector('thead .dtbl-grp th')!.textContent).toBe('Today, UTC');
    expect(within(table.querySelector('thead .dtbl-hd') as HTMLElement).getByRole('tooltip', { hidden: true }).textContent).toBe('The share of clean calls kept.');
    expect(table.querySelector('.dtbl-help')!.closest('th')!.textContent).toMatch(/^Sample/);
    expect([...table.querySelectorAll('.term')].filter((x) => !x.closest('.dtbl-help'))).toEqual([]);
    const local = await row('local');
    expect(cell(local, 'Endpoint')).toBe('http://collector:4318/v1/traces');
    expect(cell(local, 'Protocol')).toBe('http/protobuf');
    expect(cell(local, 'Sent')).toBe('2,184');
    expect(cell(local, 'Dropped')).toBe('2');
    expect(cell(local, 'Failed')).toBe('0');
    expect(cell(local, 'Content')).toBe('Link');
    expect(cell(local, 'Sample')).toBe('100%');
    expect(cell(local, 'Last success')).toBe('1\u00a0min\u00a0ago');
    expect(within(local).getByRole('img', { name: 'Healthy' }).getAttribute('data-tone')).toBe('ok');
    expect(local.querySelector('.st')).toBeNull();
    // A healthy row says nothing under itself, and shows no chip beside its name.
    expect(under(local)).toBeNull();
    expect(local.querySelector('.chip')).toBeNull();
    const tempo = await row('tempo');
    expect(within(tempo).getByRole('img', { name: 'Failing' }).getAttribute('data-tone')).toBe('fail');
    // The state is written beside the name too, since the mark alone would be a tooltip: as a plain word, not a
    // chip. The one chip of the row is the count that failed, red while the exporter is failing.
    expect([...tempo.querySelectorAll('th .obs-state')].map((c) => [c.textContent, c.className, c.getAttribute('aria-hidden')])).toEqual([['Failing', 'obs-state', 'true']]);
    expect([...tempo.querySelectorAll('.chip')].map((c) => [c.textContent, c.className])).toEqual([['12', 'chip fail']]);
    // The last error is one line under the row, with when it was: in the text color while the exporter is failing,
    // never a second red line.
    expect(under(tempo)!.textContent).toBe('Last error 3\u00a0min\u00a0ago: the endpoint answered HTTP 401');
    expect(under(tempo)!.querySelector('p')!.className).toBe('obs-last now');
    // Once it is healthy again, its last error is a quiet line.
    expect(under(local)).toBeNull();
    expect(cell(tempo, 'Content')).toBe('No text');
    expect(cell(tempo, 'Sample')).toBe('25%');
    expect(cell(tempo, 'Protocol')).toBe('http/json');
    expect(cell(tempo, 'Failed')).toBe('12');
    // No article, no pair of ghost buttons: a row's actions are one menu.
    expect(document.querySelector('.obs-row')).toBeNull();
    expect(screen.queryByRole('button', { name: 'Edit' })).toBeNull();
    await user.click(screen.getByRole('button', { name: 'More for exporter tempo' }));
    expect(screen.getAllByRole('menuitem').map((m) => m.textContent)).toEqual(['Edit', 'Send test', 'Delete']);
    expect(screen.getByLabelText('Trace link')).toHaveProperty('value', 'http://localhost:16686/trace/{trace_id}');
  });

  it('moves the columns a narrow window has no room for to a line under the row, and none on a phone', async () => {
    // The window is width px wide for the queries a list reads: (max-width: Npx) matches up to N.
    const at = (width: number) => vi.stubGlobal('matchMedia', (query: string) => ({
      matches: width <= Number(/^\(max-width: (\d+)px\)$/.exec(query)?.[1] ?? 0), addEventListener: () => {}, removeEventListener: () => {},
    }));
    const heads = (table: string) => [...screen.getByRole('table', { name: table }).querySelectorAll('thead .dtbl-hd th')].map((th) => said(th)).filter(Boolean);
    const open = async (width: number, hash: string, name: string) => {
      cleanup();
      at(width);
      renderWithApp({ routes: routes(server()), hash });
      return row(name);
    };
    try {
      const all = ['State', 'Name', 'Endpoint', 'Protocol', 'Content', 'Sample', 'Sent', 'Dropped', 'Failed', 'Last success'];
      expect(under(await open(1280, '#/observability', 'local'))).toBeNull();
      expect(heads('Exporters')).toEqual(all);
      expect(under(await open(1279, '#/observability', 'local'))!.textContent).toBe('Protocol: http/protobuf \u00b7 Content: Link');
      expect(heads('Exporters')).toEqual(all.filter((h) => h !== 'Protocol' && h !== 'Content'));
      expect(under(await open(1024, '#/observability', 'local'))!.textContent).toBe('Protocol: http/protobuf \u00b7 Content: Link \u00b7 Sample: 100%');
      expect(heads('Exporters')).toEqual(['State', 'Name', 'Endpoint', 'Sent', 'Dropped', 'Failed', 'Last success']);
      expect(under(await open(899, '#/observability', 'local'))!.textContent).toMatch(/ \u00b7 Last success: 1\u00a0min\u00a0ago$/);
      expect(under(await open(767, '#/observability', 'local'))).toBeNull();
      expect(heads('Exporters')).toEqual(all);
      expect(under(await open(1110, '#/channels', 'ops-hook'))).toBeNull();
      expect(heads('Channels')).toEqual(['State', 'Name', 'Type', 'Sends to', 'Signed with', 'Used by']);
      expect(under(await open(1109, '#/channels', 'ops-hook'))!.textContent).toBe('Signed with secret hook-secret');
      expect(under(await open(952, '#/channels', 'ops-hook'))!.textContent).toBe('Type: Webhook \u00b7 Signed with secret hook-secret');
      expect(heads('Channels')).toEqual(['State', 'Name', 'Sends to', 'Used by']);
    } finally {
      vi.unstubAllGlobals();
    }
  });

  it('says a sent test in a toast, and a failed one in its row', async () => {
    const { user, calls } = renderWithApp({ routes: routes(server()), hash: '#/observability' });
    await pick(user, 'exporter', 'local', 'Send test');
    expect(await toasts().findByText('Sent a test to the exporter local. It answered HTTP 200.')).toBeTruthy();
    expect(under(await row('local'))).toBeNull();
    expect(calls.some((c) => c.method === 'POST' && c.path === '/admin/v1/otel/exporters/local/test')).toBe(true);
    await pick(user, 'exporter', 'tempo', 'Send test');
    const line = await screen.findByText('Failed: the endpoint refused the headers');
    expect(under(await row('tempo'))!.contains(line)).toBe(true);
    // The kit's note, not a red line of the screen's own.
    expect(line.closest('.note')!.className).toBe('note warn');
    expect(toasts().queryByText(/tempo/)).toBeNull();
  });

  it('repeats no title inside a card: the page header says Observability and Channels', async () => {
    const { user } = renderWithApp({ routes: routes(server()), hash: '#/observability' });
    await row('local');
    expect(document.querySelectorAll('.obs .card-h')).toHaveLength(0);
    expect(screen.getByText('Each call goes out as OpenTelemetry spans to every exporter. Counts are for today, in UTC.').className).toBe('obs-note obs-lead');
    await toChannels(user);
    await row('ops-hook');
    expect(document.querySelectorAll('.obs .card-h')).toHaveLength(0);
    expect(screen.getByText(/^Alerts and health notifications go to these\./).closest('p')!.className).toBe('obs-note obs-lead');
    expect(screen.getAllByRole('heading').map((h) => h.textContent)).toEqual(['Channels']);
  });

  it('adding an exporter puts the whole spec with expected_version', async () => {
    const s = server();
    const { user } = renderWithApp({ routes: routes(s), hash: '#/observability' });
    await user.click(await inHeader('New exporter'));
    const form = await sheet('New exporter');
    await user.type(within(form).getByLabelText('Name'), 'jaeger');
    await user.type(within(form).getByLabelText('Endpoint'), 'http://jaeger:4318/v1/traces');
    await user.type(within(form).getByLabelText('Note (optional)'), 'send to jaeger');
    await user.click(within(form).getByRole('button', { name: 'Create exporter' }));
    await waitFor(() => expect(s.puts).toHaveLength(1));
    expect(putBody(s)).toEqual({
      spec: { ...SEED, observability: { ...SEED.observability, exporters: { ...SEED.observability.exporters, jaeger: { endpoint: 'http://jaeger:4318/v1/traces' } } } },
      expected_version: 4,
    });
    expect(s.puts[0].headers['X-Bobr-Reason']).toBe('send to jaeger');
    expect(await row('jaeger')).toBeTruthy();
    expect(await within(document.querySelector('.toasts') as HTMLElement).findByText('Created the exporter jaeger.')).toBeTruthy();
    expect(screen.queryByRole('dialog', { name: 'New exporter' })).toBeNull();
  });

  it('the first write on a new project sends version 0', async () => {
    const s = server(0, {});
    const { user } = renderWithApp({ routes: routes(s), hash: '#/observability' });
    expect(await screen.findByText('No exporters yet')).toBeTruthy();
    await user.click(await filled('New exporter'));
    const form = await sheet('New exporter');
    await user.type(within(form).getByLabelText('Name'), 'local');
    await user.type(within(form).getByLabelText('Endpoint'), 'http://collector:4318/v1/traces');
    await user.type(within(form).getByLabelText('Note (optional)'), 'first exporter');
    await user.click(within(form).getByRole('button', { name: 'Create exporter' }));
    await waitFor(() => expect(s.puts).toHaveLength(1));
    expect(putBody(s)).toEqual({ spec: { observability: { exporters: { local: { endpoint: 'http://collector:4318/v1/traces' } } } }, expected_version: 0 });
  });

  it('checks the exporter form before sending, and sends an empty note as no header', async () => {
    const s = server();
    const { user } = renderWithApp({ routes: routes(s), hash: '#/observability' });
    await pick(user, 'exporter', 'tempo', 'Edit');
    const form = await sheet('Edit exporter tempo');
    expect(within(form).queryByLabelText('Name')).toBeNull();
    await waitFor(() => expect(within(form).getByRole('combobox', { name: 'Headers secret' })).toHaveProperty('value', 'tempo-headers'));
    expect(form.textContent).not.toContain('bobr secret');
    expect(within(form).getAllByRole('button', { name: 'Store a new one' }).length).toBeGreaterThan(0);
    await user.clear(within(form).getByLabelText('Sample'));
    await user.type(within(form).getByLabelText('Sample'), '2');
    // The kit's parts, none of the browser's bare ones: a select, a stack of cards, two switches.
    expect(within(form).getByLabelText('Protocol').className).toBe('input sel-in');
    const content = within(form).getByRole('radiogroup', { name: 'Content' });
    expect(content.className).toBe('rcards');
    expect(within(content).getAllByRole('radio').map((r) => [(r as HTMLInputElement).value, (r as HTMLInputElement).checked])).toEqual([['ref', false], ['none', true], ['full', false]]);
    expect(within(form).queryAllByRole('checkbox')).toEqual([]);
    expect(within(form).getAllByRole('switch').map((b) => [b.getAttribute('aria-checked'), b.parentElement!.textContent])).toEqual([
      ['false', 'Legacy attributesAlso write gen_ai.system and the older usage names.'],
      ['true', 'OnWhile off, nothing is sent to this exporter.'],
    ]);
    expect(form.textContent).not.toContain('call text leaves bobr');
    await user.click(within(content).getByRole('radio', { name: 'Full text' }));
    expect(form.textContent).toContain('call text leaves bobr');
    expect(within(form).getByText(/call text leaves bobr/).closest('.note')!.className).toBe('note warn');
    await user.click(within(form).getByRole('button', { name: 'Save exporter' }));
    expect(within(form).getByText('The sample is a number more than 0 and at most 1.')).toBeTruthy();
    expect(s.puts).toHaveLength(0);
    expect(within(form).getByLabelText('Note (optional)').getAttribute('placeholder')).toBe('Why, for whoever reads the history');
    await user.clear(within(form).getByLabelText('Sample'));
    await user.type(within(form).getByLabelText('Sample'), '0.5');
    await user.click(within(form).getByRole('button', { name: 'Save exporter' }));
    await waitFor(() => expect(s.puts).toHaveLength(1));
    expect(s.puts[0].headers).not.toHaveProperty('X-Bobr-Reason');
    expect(putBody(s).spec.observability.exporters.tempo).toEqual({ ...SEED.observability.exporters.tempo, content: 'full', sample: 0.5 });
    expect(await within(document.querySelector('.toasts') as HTMLElement).findByText('Saved the exporter tempo.')).toBeTruthy();
  });

  it('delete removes the exporter', async () => {
    const s = server();
    const { user } = renderWithApp({ routes: routes(s), hash: '#/observability' });
    await pick(user, 'exporter', 'tempo', 'Delete');
    const form = panel('Delete exporter tempo');
    // What goes is a name: in the text face, not the code font.
    const said = within(form).getByText(/^This removes the exporter/);
    expect(said.textContent).toBe('This removes the exporter tempo from the settings. A revert of the change brings it back.');
    expect(said.querySelector('.nm')!.textContent).toBe('tempo');
    expect(said.querySelector('.mono')).toBeNull();
    // The kit's confirm, its button in the failing red.
    expect(within(form).getByRole('button', { name: 'Delete' }).className).toBe('btn pri danger');
    await user.type(within(form).getByLabelText('Note (optional)'), 'tempo is gone');
    await user.click(within(form).getByRole('button', { name: 'Delete' }));
    await waitFor(() => expect(s.puts).toHaveLength(1));
    expect(s.puts[0].headers['X-Bobr-Reason']).toBe('tempo is gone');
    expect(putBody(s).spec.observability.exporters).toEqual({ local: SEED.observability.exporters.local });
    expect(putBody(s).spec.capture_days).toBe(14);
    await waitFor(() => expect(noRow('tempo')).toBeNull());
    expect(await within(document.querySelector('.toasts') as HTMLElement).findByText('Deleted the exporter tempo.')).toBeTruthy();
  });

  it('a 409 reloads and says so', async () => {
    const s = server();
    const { user, calls } = renderWithApp({ routes: routes(s), hash: '#/observability' });
    await pick(user, 'exporter', 'local', 'Edit');
    s.version = 5; // someone else saved meanwhile
    const form = await sheet('Edit exporter local');
    await user.type(within(form).getByLabelText('Note (optional)'), 'json please');
    await user.selectOptions(within(form).getByLabelText('Protocol'), 'http/json');
    const reads = calls.filter((c) => c.method === 'GET' && c.path === SETTINGS).length;
    await user.click(within(form).getByRole('button', { name: 'Save exporter' }));
    expect(await within(form).findByText('The settings changed meanwhile. They have been reloaded; try again.')).toBeTruthy();
    await waitFor(() => expect(calls.filter((c) => c.method === 'GET' && c.path === SETTINGS).length).toBe(reads + 1));
    await user.click(within(form).getByRole('button', { name: 'Save exporter' }));
    await waitFor(() => expect(s.puts).toHaveLength(2));
    expect(putBody(s, 1).expected_version).toBe(5);
  });

  // The trace link is a row as Settings > General draws one, saved by the page's own Save in the header: no Save
  // and no note field of the card's.
  it('lays the trace link out as a row of Settings > General, with no Save and no note field of its own', async () => {
    renderWithApp({ routes: routes(server()), hash: '#/observability' });
    const link = await traceLink();
    const field = link.closest('.field') as HTMLElement;
    // The kit's field with its label at the left: the label and its line of help, then the control.
    expect(field.className).toBe('field field-row');
    expect([...field.children].map((c) => c.className)).toEqual(['field-t', 'field-c']);
    expect(field.querySelector('.field-t')!.textContent).toBe("Trace linkUsed by the call detail's Open trace, e.g. http://localhost:16686/trace/{trace_id}");
    const card = link.closest('.card') as HTMLElement;
    expect(within(card).queryByRole('button')).toBeNull();
    expect(within(card).queryByLabelText('Note (optional)')).toBeNull();
    // Nothing changed yet: Save changes stands in the header all the same, off, as on Settings > General, so the
    // page says how the field is saved; a press saves nothing. New exporter is the page's filled button.
    expect([...document.querySelectorAll('header.hdr .btn')].map((x) => [x.textContent, x.className, x.getAttribute('aria-disabled'), x.getAttribute('title')])).toEqual([
      ['Save changes', 'btn out', 'true', 'Nothing changed yet.'], ['New exporter', 'btn pri', null, null],
    ]);
  });

  it("saves the trace link with the header's Save changes, after a dialog that takes a note; an empty note is sent as no header", async () => {
    const s = server();
    const { user } = renderWithApp({ routes: routes(s), hash: '#/observability' });
    const link = await traceLink();
    await user.clear(link);
    // Something changed: Discard and Save changes stand in the header, neither filled. The page keeps one filled button.
    expect([...document.querySelectorAll('header.hdr .btn')].map((x) => [x.textContent, x.className])).toEqual([
      ['Discard', 'btn out'], ['Save changes', 'btn out'], ['New exporter', 'btn pri'],
    ]);
    await user.click(await inHeader('Save changes'));
    const ask = await sheet('Save the trace link?');
    expect(within(ask).getByText('Clears the trace link.')).toBeTruthy();
    expect(s.puts).toHaveLength(0);
    await user.click(within(ask).getByRole('button', { name: 'Save trace link' }));
    await waitFor(() => expect(s.puts).toHaveLength(1));
    expect(await toasts().findByText('Saved the trace link.')).toBeTruthy();
    expect(s.puts[0].headers).not.toHaveProperty('X-Bobr-Reason');
    expect('trace_url' in putBody(s).spec.observability).toBe(false);
    // Saved: the dialog and Discard are gone, and Save changes is off again.
    await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull());
    await waitFor(() => expect([...document.querySelectorAll('header.hdr .btn')].map((x) => [x.textContent, x.getAttribute('aria-disabled')])).toEqual([['Save changes', 'true'], ['New exporter', null]]));
  });

  it('sends the note of a saved trace link, opens the dialog on Enter in the field, and Discard puts the stored link back', async () => {
    const s = server();
    const { user } = renderWithApp({ routes: routes(s), hash: '#/observability' });
    const link = await traceLink();
    await user.clear(link);
    await user.type(link, 'https://tempo.example.com/trace/{{trace_id}');
    await user.click(await inHeader('Discard'));
    expect(link.value).toBe('http://localhost:16686/trace/{trace_id}');
    expect(screen.getByRole('button', { name: 'Save changes' }).getAttribute('aria-disabled')).toBe('true');
    await user.clear(link);
    await user.type(link, 'https://tempo.example.com/trace/{{trace_id}{Enter}');
    const ask = await sheet('Save the trace link?');
    // The link is an address: the dialog writes it in the code font.
    expect(ask.querySelector('.obs-ask')!.textContent).toBe('Sets the trace link to https://tempo.example.com/trace/{trace_id}.');
    expect(ask.querySelector('.obs-ask .mono')!.textContent).toBe('https://tempo.example.com/trace/{trace_id}');
    await user.type(within(ask).getByLabelText('Note (optional)'), 'moved to tempo');
    await user.click(within(ask).getByRole('button', { name: 'Save trace link' }));
    await waitFor(() => expect(s.puts).toHaveLength(1));
    expect(s.puts[0].headers['X-Bobr-Reason']).toBe('moved to tempo');
    expect(putBody(s).spec.observability.trace_url).toBe('https://tempo.example.com/trace/{trace_id}');
    await waitFor(() => expect(link.value).toBe('https://tempo.example.com/trace/{trace_id}'));
  });

  it('says in the dialog why a trace link was not saved, and keeps what was typed', async () => {
    const s = server();
    s.answer = { status: 400, body: { error: { code: 'invalid', message: 'trace_url: not a URL' } } };
    const { user } = renderWithApp({ routes: routes(s), hash: '#/observability' });
    const link = await traceLink();
    await user.type(link, '?x=1');
    await user.click(await inHeader('Save changes'));
    const ask = await sheet('Save the trace link?');
    await user.click(within(ask).getByRole('button', { name: 'Save trace link' }));
    expect(await within(ask).findByText('trace_url: not a URL')).toBeTruthy();
    await user.click(within(ask).getByRole('button', { name: 'Cancel' }));
    expect(link.value).toBe('http://localhost:16686/trace/{trace_id}?x=1');
    expect(await inHeader('Save changes')).toBeTruthy();
    // The next ask starts clean: the last refusal is not said again before the save is tried.
    await user.click(await inHeader('Save changes'));
    expect(within(await sheet('Save the trace link?')).queryByText('trace_url: not a URL')).toBeNull();
  });

  it("keeps the focus on the header's Save changes, off again, once the trace link is saved", async () => {
    const s = server();
    const { user } = renderWithApp({ routes: routes(s), hash: '#/observability' });
    const link = await traceLink();
    await user.type(link, '?x=1');
    await user.click(await inHeader('Save changes'));
    await user.click(within(await sheet('Save the trace link?')).getByRole('button', { name: 'Save trace link' }));
    // The dialog gives the focus back to Save changes, which is off once the save has landed and still holds it:
    // the focus is never left on the page's body. A press on it there saves nothing and asks nothing.
    const save = await inHeader('Save changes');
    await waitFor(() => expect(save.getAttribute('aria-disabled')).toBe('true'));
    expect(screen.queryByRole('button', { name: 'Discard' })).toBeNull();
    await waitFor(() => expect(document.activeElement).toBe(save));
    expect(link.value).toBe('http://localhost:16686/trace/{trace_id}?x=1');
    await user.click(save);
    expect(screen.queryByRole('dialog')).toBeNull();
    expect(s.puts).toHaveLength(1);
  });

  it("puts the focus on the trace link's field when the header's Discard goes", async () => {
    const { user } = renderWithApp({ routes: routes(server()), hash: '#/observability' });
    const link = await traceLink();
    await user.type(link, '?x=1');
    const discard = await inHeader('Discard');
    await user.click(discard);
    expect(discard.isConnected).toBe(false);
    await waitFor(() => expect(document.activeElement).toBe(link));
    expect(link.value).toBe('http://localhost:16686/trace/{trace_id}');
  });

  it('keeps the typed trace link, in the field and in the dialog, when the save meets a conflict', async () => {
    const s = server();
    const { user } = renderWithApp({ routes: routes(s), hash: '#/observability' });
    const link = await traceLink();
    await user.clear(link);
    await user.type(link, 'https://tempo.example.com/trace/{{trace_id}');
    await user.click(await inHeader('Save changes'));
    const ask = await sheet('Save the trace link?');
    // Someone else saved another trace link, and an exporter, while the dialog was open.
    const theirs = 'https://other.example.com/t/{trace_id}';
    s.version = 5;
    s.spec = { observability: { ...SEED.observability, trace_url: theirs, exporters: { ...SEED.observability.exporters, zipkin: { endpoint: 'http://zipkin:9411/v1/traces' } } } };
    await user.click(within(ask).getByRole('button', { name: 'Save trace link' }));
    expect(await within(ask).findByText('The settings changed meanwhile. They have been reloaded; try again.')).toBeTruthy();
    // The reload is back: the page behind the dialog lists their exporter.
    await waitFor(() => expect(document.querySelector('.obs')!.textContent).toContain('zipkin'));
    // The dialog still asks about the link it was opened with, and the field still holds it.
    expect(ask.querySelector('.obs-ask')!.textContent).toBe('Sets the trace link to https://tempo.example.com/trace/{trace_id}.');
    expect(link.value).toBe('https://tempo.example.com/trace/{trace_id}');
    // Trying again saves the typed link over theirs, and keeps their exporter.
    await user.click(within(ask).getByRole('button', { name: 'Save trace link' }));
    await waitFor(() => expect(s.puts).toHaveLength(2));
    expect(putBody(s, 1).expected_version).toBe(5);
    expect(putBody(s, 1).spec.observability.trace_url).toBe('https://tempo.example.com/trace/{trace_id}');
    expect(Object.keys(putBody(s, 1).spec.observability.exporters)).toContain('zipkin');
    await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull());
    expect(link.value).toBe('https://tempo.example.com/trace/{trace_id}');
  });

  it('a reload that brings another trace link leaves a changed field alone, and Discard then takes the new one', async () => {
    const s = server();
    const { user } = renderWithApp({ routes: routes(s), hash: '#/observability' });
    const link = await traceLink();
    await user.type(link, '?mine=1');
    // Someone else saves another link; a write of this page meets the conflict, which reloads the settings.
    const theirs = 'https://other.example.com/t/{trace_id}';
    s.version = 5;
    s.spec = { observability: { ...SEED.observability, trace_url: theirs, exporters: { ...SEED.observability.exporters, zipkin: { endpoint: 'http://zipkin:9411/v1/traces' } } } };
    await pick(user, 'exporter', 'local', 'Edit');
    const form = await sheet('Edit exporter local');
    await user.click(within(form).getByRole('button', { name: 'Save exporter' }));
    expect(await within(form).findByText('The settings changed meanwhile. They have been reloaded; try again.')).toBeTruthy();
    await waitFor(() => expect(document.querySelector('.obs')!.textContent).toContain('zipkin'));
    await user.click(within(form).getByRole('button', { name: 'Cancel' }));
    // The field is changed, so the reload did not take it: the stored link is theirs now, and Discard puts it there.
    expect(link.value).toBe('http://localhost:16686/trace/{trace_id}?mine=1');
    await user.click(await inHeader('Discard'));
    expect(link.value).toBe(theirs);
  });

  it('a save that went through ends the edit: the field takes what is stored, also when that is a later save of someone else', async () => {
    const s = server();
    const theirs = 'https://other.example.com/t/{trace_id}';
    const all = routes(s);
    const put = all.find((r) => r.method === 'PUT' && r.path === SETTINGS)!;
    const store = put.reply;
    // Right after this page's save, someone else saves another link: the reload brings theirs.
    put.reply = (req, m) => {
      const answer = store(req, m);
      s.version++;
      s.spec = { observability: { ...SEED.observability, trace_url: theirs } };
      return answer;
    };
    const { user } = renderWithApp({ routes: all, hash: '#/observability' });
    const link = await traceLink();
    await user.type(link, '?mine=1');
    await user.click(await inHeader('Save changes'));
    await user.click(within(await sheet('Save the trace link?')).getByRole('button', { name: 'Save trace link' }));
    await waitFor(() => expect(link.value).toBe(theirs));
    // Nothing of this page's is unsaved: Discard is gone, and Save changes is off again.
    await waitFor(() => expect([...document.querySelectorAll('header.hdr .btn')].map((x) => x.textContent)).toEqual(['Save changes', 'New exporter']));
    expect((await inHeader('Save changes')).getAttribute('aria-disabled')).toBe('true');
  });

  it('a second save before the reload is back builds on the first', async () => {
    const s = server();
    const { user } = renderWithApp({ routes: routes(s), hash: '#/observability' });
    const link = await screen.findByLabelText('Trace link');
    await waitFor(() => expect((link as HTMLInputElement).value).toBe('http://localhost:16686/trace/{trace_id}'));
    let release = () => {};
    s.hold = new Promise((r) => {
      release = r;
    }); // the reload after the first save does not answer yet
    await user.click(await inHeader('New exporter'));
    const form = await sheet('New exporter');
    await user.type(within(form).getByLabelText('Name'), 'jaeger');
    await user.type(within(form).getByLabelText('Endpoint'), 'http://jaeger:4318/v1/traces');
    await user.type(within(form).getByLabelText('Note (optional)'), 'send to jaeger');
    await user.click(within(form).getByRole('button', { name: 'Create exporter' }));
    await waitFor(() => expect(screen.queryByRole('dialog', { name: 'New exporter' })).toBeNull());
    await user.clear(link);
    await user.click(await inHeader('Save changes'));
    const ask = await sheet('Save the trace link?');
    await user.type(within(ask).getByLabelText('Note (optional)'), 'no trace tool');
    await user.click(within(ask).getByRole('button', { name: 'Save trace link' }));
    await waitFor(() => expect(s.puts).toHaveLength(2));
    // The second save starts from the version and spec the first one answered, not the old read.
    expect(putBody(s, 1).expected_version).toBe(5);
    expect(putBody(s, 1).spec.observability.exporters.jaeger).toEqual({ endpoint: 'http://jaeger:4318/v1/traces' });
    expect('trace_url' in putBody(s, 1).spec.observability).toBe(false);
    expect(screen.queryByText(/changed meanwhile/)).toBeNull();
    release();
  });

  it('the add forms check the name', async () => {
    const s = server();
    const { user } = renderWithApp({ routes: routes(s), hash: '#/observability' });
    await user.click(await inHeader('New exporter'));
    const form = await sheet('New exporter');
    await user.type(within(form).getByLabelText('Endpoint'), 'http://x:4318/v1/traces');
    await user.type(within(form).getByLabelText('Note (optional)'), 'check the name');
    await user.type(within(form).getByLabelText('Name'), 'Bad Name');
    await user.click(within(form).getByRole('button', { name: 'Create exporter' }));
    expect(within(form).getByText('A name is 1 to 128 characters of a-z, 0-9, dot, dash and underscore, and starts with a letter or digit.')).toBeTruthy();
    await user.clear(within(form).getByLabelText('Name'));
    await user.type(within(form).getByLabelText('Name'), 'local');
    await user.click(within(form).getByRole('button', { name: 'Create exporter' }));
    expect(within(form).getByText('There is an exporter named local already.')).toBeTruthy();
    await user.click(within(form).getByRole('button', { name: 'Cancel' }));

    await toChannels(user);
    await user.click(await inHeader('New channel'));
    const ch = await sheet('New channel');
    await user.type(within(ch).getByLabelText('Name'), 'ops-hook');
    await user.type(within(ch).getByLabelText('URL'), 'https://hooks.example.com/other');
    await user.type(within(ch).getByLabelText('Note (optional)'), 'check the name');
    await user.click(within(ch).getByRole('button', { name: 'Create channel' }));
    expect(within(ch).getByText('There is a channel named ops-hook already.')).toBeTruthy();
    expect(s.puts).toHaveLength(0);
  });

  it('a name like constructor is only a name', async () => {
    const s = server();
    const { user } = renderWithApp({ routes: routes(s), hash: '#/observability' });
    await user.click(await inHeader('New exporter'));
    const form = await sheet('New exporter');
    await user.type(within(form).getByLabelText('Name'), 'constructor');
    await user.type(within(form).getByLabelText('Endpoint'), 'http://c:4318/v1/traces');
    await user.type(within(form).getByLabelText('Note (optional)'), 'odd name');
    await user.click(within(form).getByRole('button', { name: 'Create exporter' }));
    await waitFor(() => expect(s.puts).toHaveLength(1));
    expect(Object.hasOwn(putBody(s).spec.observability.exporters, 'constructor')).toBe(true);
    // No process reported it, so its row has no health, not the counts of the built-in Object.
    const c = await row('constructor');
    expect(under(c)!.textContent).toBe('No process reported this exporter today.');
    expect(within(c).getByRole('img', { name: 'No data yet' })).toBeTruthy();
    expect(cell(c, 'Sent')).toBe('–');

    await toChannels(user);
    await user.click(await inHeader('New channel'));
    const ch = await sheet('New channel');
    await user.type(within(ch).getByLabelText('Name'), 'constructor');
    await user.type(within(ch).getByLabelText('URL'), 'https://hooks.example.com/c');
    await user.type(within(ch).getByLabelText('Note (optional)'), 'odd name');
    await user.click(within(ch).getByRole('button', { name: 'Create channel' }));
    await waitFor(() => expect(s.puts).toHaveLength(2));
    expect(putBody(s, 1).spec.observability.channels.constructor).toEqual({ type: 'webhook', url: 'https://hooks.example.com/c' });
  });

  it.each([
    '#/observability/exporters/x?new', '#/observability/exporters/x?edit=local', '#/observability/ingest/x?edit', '#/observability/nope?new', '#/channels/x?new',
  ])('says "Nothing here" at %s, and draws no sheet, which could not close there', async (hash) => {
    renderWithApp({ routes: routes(server()), hash });
    const empty = (await screen.findByText('Nothing here')).closest('.empty') as HTMLElement;
    expect(within(empty).getByText('No page has this address. The link may be old, or mistyped.')).toBeTruthy();
    expect(within(empty).getByRole('link', { name: 'Go to Home' }).getAttribute('href')).toBe('#/home');
    expect(screen.getByRole('heading', { level: 1, name: 'Not found' })).toBeTruthy();
    expect(screen.queryByRole('dialog')).toBeNull();
    // Nothing of the page it is under: no tab, no list.
    expect(screen.queryByRole('navigation', { name: 'Observability' })).toBeNull();
    expect(screen.queryByRole('table')).toBeNull();
  });

  it('a disabled exporter is Off, and one no process reported has no data yet', async () => {
    const exporters = { ...SEED.observability.exporters, old: { endpoint: 'http://old:4318/v1/traces', disabled: true }, quiet: { endpoint: 'http://quiet:4318/v1/traces' } };
    renderWithApp({ routes: routes(server(4, { ...SEED, observability: { ...SEED.observability, exporters } })), hash: '#/observability' });
    const old = await row('old');
    expect(within(old).getByRole('img', { name: 'Off' }).getAttribute('data-tone')).toBe('off');
    // One state, one word: the mark, the plain word beside the name and the form's switch all say Off and On.
    expect(old.querySelector('th .obs-state')!.textContent).toBe('Off');
    expect(old.querySelector('.chip')).toBeNull();
    const quiet = await row('quiet');
    expect(within(quiet).getByRole('img', { name: 'No data yet' }).getAttribute('data-tone')).toBe('none');
    expect(quiet.querySelector('th .obs-state')!.textContent).toBe('No data yet');
    expect(under(quiet)!.textContent).toBe('No process reported this exporter today.');
  });

  it('a 400 shows the server message in the form', async () => {
    const s = server();
    s.answer = { status: 400, body: { error: { code: 'invalid', message: 'observability.exporters.local.endpoint: the host is not allowed' } } };
    const { user } = renderWithApp({ routes: routes(s), hash: '#/observability' });
    await pick(user, 'exporter', 'local', 'Edit');
    const form = await sheet('Edit exporter local');
    await user.type(within(form).getByLabelText('Note (optional)'), 'try it');
    await user.click(within(form).getByRole('button', { name: 'Save exporter' }));
    const refused = await within(form).findByText('observability.exporters.local.endpoint: the host is not allowed');
    expect(refused.closest('[role="alert"]')!.className).toBe('note warn obs-refused');
  });

  it('a trace link without {trace_id} is not sent', async () => {
    const s = server();
    const { user } = renderWithApp({ routes: routes(s), hash: '#/observability' });
    const link = await traceLink();
    const field = link.closest('.field') as HTMLElement;
    await user.clear(link);
    await user.type(link, 'http://localhost:16686/trace/');
    await user.click(await inHeader('Save changes'));
    // The problem is said under the field, and no dialog asks to save it.
    expect((await within(field).findByText('The link must hold {trace_id}')).className).toBe('field-err');
    expect(screen.queryByRole('dialog')).toBeNull();
    expect(s.puts).toHaveLength(0);
    await user.clear(link);
    expect(within(field).queryByText('The link must hold {trace_id}')).toBeNull();
    await user.click(await inHeader('Save changes'));
    await user.click(within(await sheet('Save the trace link?')).getByRole('button', { name: 'Save trace link' }));
    await waitFor(() => expect(s.puts).toHaveLength(1));
    expect('trace_url' in putBody(s).spec.observability).toBe(false);
    expect(putBody(s).spec.observability.health_channel).toBe('ops-hook');
  });

  it('a read user sees no edit or test buttons', async () => {
    const { user } = renderWithApp({ routes: [readUser, ...routes(server())], hash: '#/observability' });
    const local = await row('local');
    expect(cell(local, 'Sent')).toBe('2,184');
    // No menu on a row, and its name is no link: a reader opens no form.
    expect(screen.queryByRole('button', { name: /^More for/ })).toBeNull();
    expect(local.querySelector('a')).toBeNull();
    expect(screen.queryByRole('button', { name: 'New exporter' })).toBeNull();
    expect(screen.queryByLabelText('Trace link')).toBeNull();
    expect(screen.getByText('http://localhost:16686/trace/{trace_id}')).toBeTruthy();
    await toChannels(user);
    expect((await row('ops-hook')).textContent).toContain('https://hooks.example.com/bobr');
    expect(screen.queryByRole('button', { name: /^More for/ })).toBeNull();
    expect(screen.queryByRole('button', { name: 'New channel' })).toBeNull();
    expect(screen.queryByRole('button', { name: 'Change' })).toBeNull();
  });

  it('channels list and send test', async () => {
    const { user } = renderWithApp({ routes: routes(server()), hash: '#/channels' });
    const table = await screen.findByRole('table', { name: 'Channels' });
    expect([...table.querySelectorAll('thead .dtbl-hd th')].map((th) => th.textContent)).toEqual(['State', 'Name', 'Type', 'Sends to', 'Signed with', 'Used by', '']);
    const hook = await row('ops-hook');
    expect(cell(hook, 'Type')).toBe('Webhook');
    expect(cell(hook, 'Sends to')).toBe('https://hooks.example.com/bobr');
    expect(cell(hook, 'Signed with')).toBe('Secret hook-secret');
    const slack = await row('team-slack');
    expect(cell(slack, 'Type')).toBe('Slack');
    expect(cell(slack, 'Sends to')).toBe('URL in secret slack-url');
    expect(cell(slack, 'Signed with')).toBe('–');
    expect(screen.getByText(/Health notifications go to/).textContent).toBe('Health notifications go to ops-hook.');
    expect(document.querySelector('.obs-health .mono')).toBeNull(); // a channel's name is in the text face
    await user.click(screen.getByRole('button', { name: 'More for channel ops-hook' }));
    expect(screen.getAllByRole('menuitem').map((m) => m.textContent)).toEqual(['Edit', 'Send test', 'Delete']);
    await user.click(screen.getByRole('menuitem', { name: 'Send test' }));
    expect(await toasts().findByText('Sent a test to the channel ops-hook. It answered HTTP 200.')).toBeTruthy();
    expect(under(hook)).toBeNull();
    await pick(user, 'channel', 'team-slack', 'Send test');
    const line = await screen.findByText('the channel answered HTTP 404');
    expect(under(await row('team-slack'))!.contains(line)).toBe(true);
  });

  it('names no channel that is not there: a health channel that is gone reads as nowhere', async () => {
    const spec = { observability: { channels: { 'team-slack': SEED.observability.channels['team-slack'] }, health_channel: 'ops-hook' } };
    renderWithApp({ routes: routes(server(4, spec)), hash: '#/channels' });
    expect((await screen.findByText(/^Health notifications/)).textContent)
      .toBe('Health notifications are not sent anywhere: the channel picked for them is gone.');
    expect(screen.getByRole('button', { name: 'Pick a channel' })).toBeTruthy();
    expect(document.querySelector('.obs-health')?.textContent).not.toContain('ops-hook');
  });

  it('says when health notifications go nowhere, with no command', async () => {
    const spec = { observability: { channels: SEED.observability.channels } };
    renderWithApp({ routes: routes(server(2, spec)), hash: '#/channels' });
    expect(await screen.findByText('Health notifications are not sent anywhere yet.')).toBeTruthy();
    expect(screen.getByRole('button', { name: 'Pick a channel' })).toBeTruthy();
    expect(document.body.textContent).not.toContain('bobr set');
  });

  it('an admin picks where health notifications go, and Nowhere removes it', async () => {
    const s = server();
    const { user } = renderWithApp({ routes: routes(s), hash: '#/channels' });
    expect((await screen.findByText(/Health notifications go to/)).textContent).toBe('Health notifications go to ops-hook.');
    await user.click(screen.getByRole('button', { name: 'Change' }));
    const select = within(panel('Health notifications')).getByLabelText('Send them to') as HTMLSelectElement;
    expect([...select.options].map((o) => o.textContent)).toEqual(['Nowhere', 'ops-hook', 'team-slack']);
    expect(select.value).toBe('ops-hook');
    await user.selectOptions(select, 'team-slack');
    await user.click(within(panel('Health notifications')).getByRole('button', { name: 'Save' }));
    await waitFor(() => expect(s.puts).toHaveLength(1));
    expect(putBody(s)).toEqual({ spec: { ...SEED, observability: { ...SEED.observability, health_channel: 'team-slack' } }, expected_version: 4 });
    await waitFor(() => expect(screen.getByText(/Health notifications go to/).textContent).toBe('Health notifications go to team-slack.'));
    expect(await within(document.querySelector('.toasts') as HTMLElement).findByText('Saved where health notifications go.')).toBeTruthy();
    await user.click(screen.getByRole('button', { name: 'Change' }));
    await user.selectOptions(within(panel('Health notifications')).getByLabelText('Send them to'), '');
    await user.click(within(panel('Health notifications')).getByRole('button', { name: 'Save' }));
    await waitFor(() => expect(s.puts).toHaveLength(2));
    expect(putBody(s, 1).spec.observability).not.toHaveProperty('health_channel');
    expect(await screen.findByText('Health notifications are not sent anywhere yet.')).toBeTruthy();
  });

  it('a slack channel needs a URL secret', async () => {
    const s = server();
    const { user } = renderWithApp({ routes: routes(s), hash: '#/channels' });
    await user.click(await inHeader('New channel'));
    const form = await sheet('New channel');
    await user.type(within(form).getByLabelText('Name'), 'alerts-slack');
    await user.selectOptions(within(form).getByLabelText('Type'), 'slack');
    await user.type(within(form).getByLabelText('Note (optional)'), 'team alerts');
    // The filled button waits for the secret, and the sheet says why in words: a button that is off says nothing.
    const create = within(form).getByRole('button', { name: 'Create channel' });
    expect(create).toHaveProperty('disabled', true);
    const why = within(form).getByText('A Slack channel needs a URL secret.');
    expect(why.closest('.note')).toBeTruthy();
    expect(create.getAttribute('aria-describedby')).toBe(why.closest('.note')!.id);
    expect(within(form).queryByLabelText('URL')).toBeNull();
    expect(s.puts).toHaveLength(0);
    expect(form.textContent).not.toContain('bobr secret');
    await user.click(within(form).getByRole('combobox', { name: 'URL secret' }));
    await user.click(await within(form).findByRole('option', { name: /^alerts-slack-url/ }));
    // With the secret picked the sentence goes and the button is on.
    expect(within(form).queryByText('A Slack channel needs a URL secret.')).toBeNull();
    expect(create).toHaveProperty('disabled', false);
    await user.click(create);
    await waitFor(() => expect(s.puts).toHaveLength(1));
    expect(putBody(s).spec.observability.channels['alerts-slack']).toEqual({ type: 'slack', url_ref: 'alerts-slack-url' });
    expect(await within(document.querySelector('.toasts') as HTMLElement).findByText('Created the channel alerts-slack.')).toBeTruthy();
  });

  it("deleting a channel an alert names shows the server's message", async () => {
    const s = server();
    s.answer = { status: 400, body: { error: { code: 'invalid', message: 'channel ops-hook is named by alert error-spike' } } };
    const { user } = renderWithApp({ routes: routes(s), hash: '#/channels' });
    await pick(user, 'channel', 'ops-hook', 'Delete');
    const form = panel('Delete channel ops-hook');
    await user.type(within(form).getByLabelText('Note (optional)'), 'not used');
    await user.click(within(form).getByRole('button', { name: 'Delete' }));
    expect(await within(form).findByText('channel ops-hook is named by alert error-spike')).toBeTruthy();
    // The refusal keeps the dialog, and no toast says the channel went.
    expect(toasts().queryByText(/Deleted/)).toBeNull();
    expect(putBody(s).spec.observability.channels).toEqual({ 'team-slack': SEED.observability.channels['team-slack'] });
  });

  it('ingest shows the endpoint and a placeholder key', async () => {
    const { user } = renderWithApp({ routes: routes(server()), hash: '#/observability/ingest' });
    const endpoint = `${location.origin}/otlp/v1/traces`;
    // The OTel spec wants the header's value percent-encoded: a raw space breaks SDKs that check it.
    const variables = `OTEL_EXPORTER_OTLP_TRACES_ENDPOINT=${endpoint}\nOTEL_EXPORTER_OTLP_HEADERS=Authorization=Bearer%20bobr_...`;
    // Two of the kit's snippets: the address alone, and the two variables an app's environment takes.
    const address = await screen.findByRole('group', { name: 'Endpoint' });
    expect(address.className).toBe('snip');
    expect(address.querySelector('pre')!.textContent).toBe(endpoint);
    const env = screen.getByRole('group', { name: 'Environment variables' });
    expect(env.querySelector('pre')!.textContent).toBe(variables);
    // The server's address is the value bobr filled in: the snippet marks it.
    expect([...env.querySelectorAll('mark')].map((m) => m.textContent)).toEqual([endpoint]);
    expect(document.querySelector('.obs-copy')).toBeNull();
    expect(screen.getByText('Any key of this project works, a call key is enough.')).toBeTruthy();
    expect(document.body.textContent).not.toMatch(/bobr_[A-Za-z0-9]{8,}/);
    await user.click(within(address).getByRole('button', { name: 'Copy code' }));
    expect(await navigator.clipboard.readText()).toBe(endpoint);
    await user.click(within(env).getByRole('button', { name: 'Copy code' }));
    expect(await navigator.clipboard.readText()).toBe(variables);
  });

  // The screen's own copy line drew no button without a clipboard. The kit's snippet copies through a hidden field
  // there, so its button stays and says how the copy went.
  it('ingest keeps its Copy buttons without a clipboard', async () => {
    renderWithApp({ routes: routes(server()), hash: '#/observability/ingest' });
    const was = Object.getOwnPropertyDescriptor(navigator, 'clipboard');
    // The screen draws after the settings answer, so it reads this.
    Object.defineProperty(navigator, 'clipboard', { configurable: true, get: () => undefined });
    try {
      const address = await screen.findByRole('group', { name: 'Endpoint' });
      expect(address.querySelector('pre')!.textContent).toBe(`${location.origin}/otlp/v1/traces`);
      expect(screen.getAllByRole('button', { name: 'Copy code' })).toHaveLength(2);
    } finally {
      if (was) Object.defineProperty(navigator, 'clipboard', was);
    }
  });

  it('says no spans today when ingest counted nothing', async () => {
    const s = server();
    s.status = { exporters: [], ingest: { day: '2026-11-25', counts: {} } };
    renderWithApp({ routes: routes(s), hash: '#/observability/ingest' });
    expect(await screen.findByText('No spans today.')).toBeTruthy();
    expect(document.querySelector('.obs-funnel')).toBeNull();
  });

  it('the funnel lists outcomes in order with words', async () => {
    renderWithApp({ routes: routes(server()), hash: '#/observability/ingest' });
    await screen.findByText('Stored');
    // The day the counts are of, as the app writes a date, and its zone.
    expect((screen.getByRole('heading', { name: 'Today' }).closest('.card-h') as HTMLElement).textContent).toBe('TodayNov 25, UTC');
    const lines = [...document.querySelectorAll('.obs-funnel li')].map((li) => [...li.children].map((c) => c.textContent));
    expect(lines).toEqual([
      ['Stored', '412'], ['Already stored', '0'], ['Skipped: already recorded by the gateway', '230'], ['Skipped: not a model call', '0'],
      ['Skipped: outer AI SDK span', '0'], ['Text dropped: sensitive operation', '0'], ['Rejected: invalid', '0'], ['Rejected: over a limit', '1'],
      ['Spans stored', '0'], ['Spans already stored', '0'], ['Spans dropped: sampled out', '0'], ["Spans dropped: over the trace's span limit", '0'],
      ['Spans dropped: outside the time window', '0'], ['Span text dropped: sensitive operation', '0'], ['Scores imported', '0'],
      ['mystery_outcome', '2'],
    ]);
  });

  it('unknown operations are distinct and newest first', async () => {
    const { calls } = renderWithApp({ routes: routes(server()), hash: '#/observability/ingest' });
    const first = await screen.findByRole('link', { name: 'notes.summarize' });
    const links = [...document.querySelectorAll<HTMLAnchorElement>('.obs-ops a')];
    expect(links.map((a) => [a.textContent, a.getAttribute('href')])).toEqual([
      ['notes.summarize', '#/calls?q=operation%3Anotes.summarize%20source%3Aotel&range=all'],
      ['import.parse', '#/calls?q=operation%3Aimport.parse%20source%3Aotel&range=all'],
    ]);
    // An operation's name is in the text face, as everywhere else.
    expect(links.map((a) => a.className)).toEqual(['ent', 'ent']);
    expect(first.closest('li')!.textContent).toContain('2\u00a0min\u00a0ago');
    expect(screen.getByText(/to give it a group/).textContent).toBe('Register one to give it a group: its next ingested calls are filed under it.');
    expect(document.body.textContent).not.toContain('bobr op add');
    const req = calls.find((c) => c.path === '/admin/v1/calls')!;
    expect(Object.fromEntries(req.query)).toEqual({ source: 'otel', group: 'unsorted', limit: '100' });
  });

  it('registers an operation ingest saw in the operation form, then links it', async () => {
    const ops: ApiObject[] = [];
    const opPuts: ApiRequest[] = [];
    const opObject = (name: string, spec: unknown): ApiObject =>
      ({ project: 'demo', kind: 'operation', name, version: 1, spec, updated_at: minutesAgo(0), updated_by: 'ana@example.com' }) as ApiObject;
    const registry: FixtureRoute[] = [
      { method: 'GET', path: /^\/admin\/v1\/objects\/(operation|model|vendor|group|override|family)$/, reply: (_req, m) => ({ body: m![1] === 'operation' ? ops : [] }) },
      { method: 'GET', path: '/admin/v1/objects/settings', reply: () => ({ body: [] }) },
      {
        method: 'PUT', path: /^\/admin\/v1\/objects\/operation\/([^/]+)$/,
        reply: (req, m) => {
          opPuts.push(req);
          const object = opObject(m![1], JSON.parse(req.body!).spec);
          const dry = req.query.get('dry_run') === 'true';
          if (!dry) ops.push(object);
          return { body: { object, change: { id: dry ? 0 : 8, project: 'demo', kind: 'operation', name: m![1], version: 1, before: null, after: object.spec,
            reason: '', actor: 'ana@example.com', actor_kind: 'user', created_at: minutesAgo(0) } } };
        },
      },
    ];
    const { user } = renderWithApp({ routes: [...registry, ...routes(server())], hash: '#/observability/ingest' });
    const li = (await screen.findByRole('link', { name: 'notes.summarize' })).closest('li') as HTMLElement;
    expect(screen.getByText(/to give it a group/).textContent).toBe('Register one to give it a group: its next ingested calls are filed under it.');
    await user.click(within(li).getByRole('button', { name: 'Register notes.summarize' }));
    const drawer = await screen.findByRole('dialog', { name: /^New operation notes\.summarize/ });
    expectFormFirst(drawer);
    await user.type(within(drawer).getByRole('combobox', { name: 'Group' }), 'notes');
    await user.keyboard('{Enter}');
    // A new operation's review has one label in the kit: "Review and create".
    await user.click(within(drawer).getByRole('button', { name: 'Review and create' }));
    await within(drawer).findByText(/dry run/);
    await user.click(within(drawer).getByRole('button', { name: 'Create operation' }));
    await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull());
    expect(opPuts.map((r) => [r.path, r.query.get('dry_run')])).toEqual([
      ['/admin/v1/objects/operation/notes.summarize', 'true'],
      ['/admin/v1/objects/operation/notes.summarize', null],
    ]);
    expect(JSON.parse(opPuts[1].body!).spec.group).toBe('notes');
    const done = await within(li).findByRole('link', { name: 'Registered' });
    expect(done.getAttribute('href')).toBe('#/operations/notes.summarize');
    expect(within(li).queryByRole('button', { name: 'Register notes.summarize' })).toBeNull();
  });

  it('offers no Register while the registry\'s operations did not load, says so with a retry, and opens the form once they have', async () => {
    let down = true;
    const registry: FixtureRoute[] = [
      {
        method: 'GET', path: '/admin/v1/objects/operation',
        reply: () => (down ? { status: 500, body: { error: { code: 'internal', message: 'the registry did not answer' } } } : { body: [] }),
      },
      { method: 'GET', path: /^\/admin\/v1\/objects\/(model|vendor|group|override|family)$/, reply: () => ({ body: [] }) },
      { method: 'GET', path: '/admin/v1/objects/settings', reply: () => ({ body: [] }) },
    ];
    // The address already asks for the form, as a press on Register would write it.
    const { user } = renderWithApp({ routes: [...registry, ...routes(server())], hash: '#/observability/ingest?register=notes.summarize' });
    const li = (await screen.findByRole('link', { name: 'notes.summarize' })).closest('li') as HTMLElement;
    const card = li.closest('.card') as HTMLElement;
    // Without the registry's list no row can say Register or Registered: a press would open nothing.
    const note = await within(card).findByText(/did not load/);
    expect(note.textContent).toBe('The registered operations did not load, so none can be registered here: the registry did not answer');
    expect(note.closest('.note')!.classList.contains('warn')).toBe(true);
    expect(screen.queryByRole('button', { name: /^Register / })).toBeNull();
    expect(screen.queryByRole('link', { name: 'Registered' })).toBeNull();
    expect(screen.queryByText(/to give it a group/)).toBeNull();
    expect(screen.queryByRole('dialog')).toBeNull();
    // The operations ingest saw are still listed, each with its calls.
    expect(within(card).getAllByRole('listitem').map((x) => within(x).getAllByRole('link')[0].textContent)).toEqual(['notes.summarize', 'import.parse']);

    down = false;
    await user.click(within(card).getByRole('button', { name: 'Try again' }));
    expect(await screen.findByRole('dialog', { name: /^New operation notes\.summarize/ })).toBeTruthy();
    expect(within(card).queryByText(/did not load/)).toBeNull();
    expect(within(li).getByRole('button', { name: 'Register notes.summarize' })).toBeTruthy();
  });

  it('a save answered after the person opened another page\'s sheet leaves that sheet open', async () => {
    // The PUT waits until the test lets it go, so the person is elsewhere when it answers.
    const held = (s: Server) => {
      let release = () => {};
      const gate = new Promise<void>((r) => {
        release = r;
      });
      const all = routes(s).map((r): FixtureRoute => (r.method === 'PUT' && r.path === SETTINGS ? { ...r, reply: async (req, m) => {
        await gate;
        return r.reply(req, m);
      } } : r));
      return { all, release };
    };
    // An exporter's form, then the channels page's own new form.
    const s = server();
    const a = held(s);
    const { user } = renderWithApp({ routes: a.all, hash: '#/observability?new' });
    const form = await sheet('New exporter');
    await user.type(within(form).getByLabelText('Name'), 'jaeger');
    await user.type(within(form).getByLabelText('Endpoint'), 'http://jaeger:4318/v1/traces');
    await user.click(within(form).getByRole('button', { name: 'Create exporter' }));
    window.location.hash = '#/channels?new';
    expect(await sheet('New channel')).toBeTruthy();
    a.release();
    await waitFor(() => expect(s.puts).toHaveLength(1));
    expect(await toasts().findByText(/jaeger/)).toBeTruthy();
    expect(window.location.hash).toBe('#/channels?new');
    expect(panel('New channel')).toBeTruthy();
    cleanup();

    // The ingest settings' form, then the exporters tab's new form: another tab of this page is another list.
    const s2 = server();
    const b = held(s2);
    const second = renderWithApp({ routes: b.all, hash: '#/observability/ingest?edit' });
    const ingest = await sheet('Ingest settings');
    await second.user.type(within(ingest).getByRole('combobox', { name: 'Gateway hosts' }), 'bobr.example.com');
    await second.user.keyboard('{Enter}');
    await second.user.click(within(ingest).getByRole('button', { name: 'Save ingest settings' }));
    window.location.hash = '#/observability?new';
    expect(await sheet('New exporter')).toBeTruthy();
    b.release();
    await waitFor(() => expect(s2.puts).toHaveLength(1));
    expect(await toasts().findByText('Saved the ingest settings.')).toBeTruthy();
    expect(window.location.hash).toBe('#/observability?new');
    expect(panel('New exporter')).toBeTruthy();
    cleanup();

    // And the other way: an exporter's save answered on the ingest tab's form.
    const s3 = server();
    const c = held(s3);
    const third = renderWithApp({ routes: c.all, hash: '#/observability?new' });
    const again = await sheet('New exporter');
    await third.user.type(within(again).getByLabelText('Name'), 'jaeger');
    await third.user.type(within(again).getByLabelText('Endpoint'), 'http://jaeger:4318/v1/traces');
    await third.user.click(within(again).getByRole('button', { name: 'Create exporter' }));
    window.location.hash = '#/observability/ingest?edit';
    expect(await sheet('Ingest settings')).toBeTruthy();
    c.release();
    await waitFor(() => expect(s3.puts).toHaveLength(1));
    expect(await toasts().findByText(/jaeger/)).toBeTruthy();
    expect(window.location.hash).toBe('#/observability/ingest?edit');
  });

  it('an admin edits the ingest settings as fields', async () => {
    const s = server();
    const { user } = renderWithApp({ routes: routes(s), hash: '#/observability/ingest' });
    const card = (await screen.findByRole('heading', { name: 'Ingest settings' })).closest('.card') as HTMLElement;
    expect(card.textContent).not.toContain('bobr set');
    // The values are the kit's key and value list, the keys in plain words.
    expect(card.querySelector('dl')!.className).toBe('kv plain');
    expect([...card.querySelectorAll('dl > dt, dl > dd')].map((el) => el.textContent)).toEqual([
      'Gateway hosts', 'Only the host of BOBR_PUBLIC_URL', 'Operation attributes', 'The built-in list', 'Spans per minute, per process', '60,000',
    ]);
    await user.click(within(card).getByRole('button', { name: 'Edit' }));
    // The sheet is in the address, so a reload keeps it.
    expect(window.location.hash).toBe('#/observability/ingest?edit');
    const form = await sheet('Ingest settings');
    const hosts = within(form).getByRole('combobox', { name: 'Gateway hosts' });
    await user.type(hosts, 'https://bobr.example.com');
    await user.keyboard('{Enter}');
    await user.click(within(form).getByRole('button', { name: 'Save ingest settings' }));
    expect(within(form).getByText('A gateway host is a host name only, like bobr.example.com: no scheme, port or path.')).toBeTruthy();
    expect(s.puts).toHaveLength(0);
    await user.click(within(form).getByRole('button', { name: 'Remove https://bobr.example.com' }));
    await user.type(hosts, 'bobr.example.com');
    await user.keyboard('{Enter}');
    await user.type(within(form).getByRole('combobox', { name: 'Operation attributes' }), 'app.operation');
    await user.keyboard('{Enter}');
    await user.type(within(form).getByLabelText('Spans per minute, per process'), '1000');
    await user.click(within(form).getByRole('button', { name: 'Save ingest settings' }));
    await waitFor(() => expect(s.puts).toHaveLength(1));
    expect(putBody(s).spec.observability.ingest).toEqual({ gateway_hosts: ['bobr.example.com'], operation_attributes: ['app.operation'], max_spans_per_minute: 1000 });
    expect(putBody(s).spec.observability.channels).toEqual(SEED.observability.channels);
    await waitFor(() => expect(card.textContent).toContain('bobr.example.com'));
    expect(card.textContent).toContain('1,000');
    expect(await within(document.querySelector('.toasts') as HTMLElement).findByText('Saved the ingest settings.')).toBeTruthy();
    expect(window.location.hash).toBe('#/observability/ingest');
    // Ingest has no filled button on the page: Edit is an outline one, and the header's "New exporter" is Exporters'.
    expect(document.querySelector('.view .btn.pri')).toBeNull();
  });

  it('clearing every ingest field removes ingest, and a reader sees no Edit or Register', async () => {
    const s = server(4, { ...SEED, observability: { ...SEED.observability, ingest: { gateway_hosts: ['bobr.example.com'] } } });
    const { user } = renderWithApp({ routes: routes(s), hash: '#/observability/ingest' });
    const card = (await screen.findByRole('heading', { name: 'Ingest settings' })).closest('.card') as HTMLElement;
    await user.click(within(card).getByRole('button', { name: 'Edit' }));
    const form = await sheet('Ingest settings');
    await user.click(within(form).getByRole('button', { name: 'Remove bobr.example.com' }));
    await user.click(within(form).getByRole('button', { name: 'Save ingest settings' }));
    await waitFor(() => expect(s.puts).toHaveLength(1));
    expect(putBody(s).spec.observability).not.toHaveProperty('ingest');
    cleanup();
    renderWithApp({ routes: [readUser, ...routes(server())], hash: '#/observability/ingest' });
    expect(await screen.findByText('An admin changes these here.')).toBeTruthy();
    expect(screen.getByText('A person with the change role registers one here to give it a group.')).toBeTruthy();
    expect(screen.queryByRole('button', { name: 'Edit' })).toBeNull();
    expect(screen.queryByRole('button', { name: /^Register / })).toBeNull();
  });

  it('offers no Register for a name the registry cannot hold', async () => {
    const calls: FixtureRoute = {
      method: 'GET', path: '/admin/v1/calls',
      reply: () => ({ body: { calls: [{ call_id: 'c9', operation: 'ShopApi.Chat', group: 'unsorted', source: 'otel', started_at: minutesAgo(5) }], next_cursor: '' } }),
    };
    renderWithApp({ routes: [calls, ...routes(server())], hash: '#/observability/ingest' });
    const li = (await screen.findByRole('link', { name: 'ShopApi.Chat' })).closest('li') as HTMLElement;
    expect(within(li).queryByRole('button')).toBeNull();
  });

  it('holds Save while a gateway host or an attribute is typed but not added', async () => {
    const s = server(4, { ...SEED, observability: { ...SEED.observability, ingest: { gateway_hosts: ['old.example.com'] } } });
    const { user } = renderWithApp({ routes: routes(s), hash: '#/observability/ingest' });
    const card = (await screen.findByRole('heading', { name: 'Ingest settings' })).closest('.card') as HTMLElement;
    await user.click(within(card).getByRole('button', { name: 'Edit' }));
    const form = await sheet('Ingest settings');
    await user.type(within(form).getByRole('combobox', { name: 'Gateway hosts' }), 'bobr.example.com');
    await user.click(within(form).getByRole('button', { name: 'Save ingest settings' }));
    expect(within(form).getAllByText('Press Enter to add "bobr.example.com", or clear it.').length).toBeGreaterThan(0);
    expect(s.puts).toHaveLength(0);
    await user.click(within(form).getByRole('combobox', { name: 'Gateway hosts' }));
    await user.keyboard('{Enter}');
    await user.type(within(form).getByRole('combobox', { name: 'Operation attributes' }), 'app.operation');
    await user.click(within(form).getByRole('button', { name: 'Save ingest settings' }));
    expect(within(form).getAllByText('Press Enter to add "app.operation", or clear it.').length).toBeGreaterThan(0);
    expect(s.puts).toHaveLength(0);
    await user.clear(within(form).getByRole('combobox', { name: 'Operation attributes' }));
    await user.click(within(form).getByRole('button', { name: 'Save ingest settings' }));
    await waitFor(() => expect(s.puts).toHaveLength(1));
    expect(putBody(s).spec.observability.ingest).toEqual({ gateway_hosts: ['old.example.com', 'bobr.example.com'] });
  });

  it('saving the ingest settings keeps the rest of the settings, and the health channel too', async () => {
    const s = server();
    const { user } = renderWithApp({ routes: routes(s), hash: '#/observability/ingest' });
    const card = (await screen.findByRole('heading', { name: 'Ingest settings' })).closest('.card') as HTMLElement;
    await user.click(within(card).getByRole('button', { name: 'Edit' }));
    const form = await sheet('Ingest settings');
    await user.type(within(form).getByLabelText('Spans per minute, per process'), '500');
    await user.click(within(form).getByRole('button', { name: 'Save ingest settings' }));
    await waitFor(() => expect(s.puts).toHaveLength(1));
    expect(putBody(s)).toEqual({ spec: { ...SEED, observability: { ...SEED.observability, ingest: { max_spans_per_minute: 500 } } }, expected_version: 4 });
  });

  it('says on the channels card where an alert rule and a budget pick their channels', async () => {
    renderWithApp({ routes: routes(server()), hash: '#/channels' });
    expect(await screen.findByText('Alerts and health notifications go to these. An alert rule picks its channels in its Notify field, a budget in '
      + 'its Send alerts to field.')).toBeTruthy();
  });

  it('opens a new channel in a sheet, whose filled button waits for a name and a URL', async () => {
    const s = server();
    const { user } = renderWithApp({ routes: routes(s), hash: '#/channels' });
    const hook = await row('ops-hook');
    // A row starts with its status mark, then the name, which opens its sheet, and the type in plain words.
    expect(hook.firstElementChild!.contains(within(hook).getByRole('img', { name: 'On' }))).toBe(true);
    expect(within(hook).getByRole('link', { name: 'ops-hook' }).getAttribute('href')).toBe('#/channels?edit=ops-hook');
    expect(within(hook).getByText('Webhook').className).toBe('muted');
    // One filled button on the page, the header's; the card has none of its own.
    const header = document.querySelector('header.hdr') as HTMLElement;
    expect([...document.querySelectorAll('.view .btn.pri')].map((b) => [b.textContent, header.contains(b)])).toEqual([['New channel', true]]);
    expect(screen.queryByRole('button', { name: 'Add channel' })).toBeNull();
    await user.click(within(header).getByRole('button', { name: 'New channel' }));
    expect(window.location.hash).toBe('#/channels?new');
    const form = await sheet('New channel');
    expect(form.className).toContain('sht');
    // The type is the kit's select, in the words the list writes.
    const type = within(form).getByLabelText('Type') as HTMLSelectElement;
    expect(type.className).toBe('input sel-in');
    expect([...type.options].map((o) => [o.value, o.textContent])).toEqual([['webhook', 'Webhook'], ['slack', 'Slack']]);
    expect(within(form).getByRole('heading', { level: 3, name: 'Channel' })).toBeTruthy();
    const create = within(form).getByRole('button', { name: 'Create channel' });
    expect(create).toHaveProperty('disabled', true);
    await user.type(within(form).getByLabelText('Name'), 'pager');
    expect(create).toHaveProperty('disabled', true);
    await user.type(within(form).getByLabelText('URL'), 'https://hooks.example.com/pager');
    expect(create).toHaveProperty('disabled', false);
    await user.click(create);
    await waitFor(() => expect(s.puts).toHaveLength(1));
    expect(putBody(s).spec.observability.channels.pager).toEqual({ type: 'webhook', url: 'https://hooks.example.com/pager' });
    expect(await within(document.querySelector('.toasts') as HTMLElement).findByText('Created the channel pager.')).toBeTruthy();
    expect(screen.queryByRole('dialog', { name: 'New channel' })).toBeNull();
    expect(window.location.hash).toBe('#/channels');
    expect(await row('pager')).toBeTruthy();
  });

  it('edits a channel in a sheet and deletes one in a small dialog, and says each in a toast', async () => {
    const s = server();
    const { user } = renderWithApp({ routes: routes(s), hash: '#/channels' });
    await pick(user, 'channel', 'team-slack', 'Edit');
    expect(window.location.hash).toBe('#/channels?edit=team-slack');
    const form = await sheet('Edit channel team-slack');
    expect(form.className).toContain('sht');
    // On is the kit's switch, in the word the row's mark says; no checkbox says "Disabled".
    expect(within(form).queryByRole('checkbox')).toBeNull();
    const on = within(form).getByRole('switch', { name: 'On' });
    expect(on.getAttribute('aria-checked')).toBe('true');
    await user.click(on);
    await user.click(within(form).getByRole('button', { name: 'Save channel' }));
    await waitFor(() => expect(s.puts).toHaveLength(1));
    expect(putBody(s).spec.observability.channels['team-slack']).toEqual({ type: 'slack', url_ref: 'slack-url', disabled: true });
    expect(await toasts().findByText('Saved the channel team-slack.')).toBeTruthy();
    expect(window.location.hash).toBe('#/channels');
    expect(await within(await row('team-slack')).findByRole('img', { name: 'Off' })).toBeTruthy();
    // Off is a plain word beside the name, as on an exporter's row: no grey chip repeats the mark.
    expect([...(await row('team-slack')).querySelectorAll('th .obs-state')].map((c) => c.textContent)).toEqual(['Off']);
    expect((await row('team-slack')).querySelector('th .chip')).toBeNull();
    await pick(user, 'channel', 'team-slack', 'Delete');
    const confirm = panel('Delete channel team-slack');
    expect(confirm.className).not.toContain('sht');
    expect(within(confirm).getByRole('button', { name: 'Delete' }).className).toBe('btn pri danger');
    await user.click(within(confirm).getByRole('button', { name: 'Delete' }));
    expect(await toasts().findByText('Deleted the channel team-slack.')).toBeTruthy();
    await waitFor(() => expect(noRow('team-slack')).toBeNull());
  });

  it('says what to do on an emptied page: an icon, a title, one sentence and the one filled button', async () => {
    // The settings still name a health channel, as after its channel was deleted.
    const { user } = renderWithApp({ routes: routes(server(4, { observability: { health_channel: 'ops-hook' } })), hash: '#/channels' });
    const none = (await screen.findByText('No channels yet')).closest('.empty') as HTMLElement;
    expect(none.querySelector('.empty-i svg')).toBeTruthy();
    expect(none.textContent).toContain('Add a webhook or a Slack channel to get notifications.');
    // The empty state's button is the page's filled one: the header draws no second New channel.
    expect(within(none).getByRole('button', { name: 'New channel' }).className).toBe('btn pri');
    expect(screen.getAllByRole('button', { name: 'New channel' })).toHaveLength(1);
    // The rules that would send to a channel are one quiet link away.
    expect(within(none).getByRole('link', { name: 'Open Alerts' }).getAttribute('href')).toBe('#/alerts');
    // The page still says where health notifications go: nowhere. It names no channel that is gone, and offers no
    // pick while there is none to pick.
    expect(document.querySelector('.view')?.textContent).not.toContain('ops-hook');
    expect(screen.getByText(/^Health notifications/).textContent).toBe('Health notifications are not sent anywhere: the channel picked for them is gone.');
    expect(screen.queryByRole('button', { name: 'Pick a channel' })).toBeNull();
    await user.click(within(none).getByRole('button', { name: 'New channel' }));
    expect(await sheet('New channel')).toBeTruthy();
    await user.click(within(panel('New channel')).getByRole('button', { name: 'Cancel' }));
    await user.click(within(screen.getByRole('navigation', { name: 'Settings' })).getByRole('link', { name: 'Observability' }));
    const exporters = (await screen.findByText('No exporters yet')).closest('.empty') as HTMLElement;
    expect(exporters.querySelector('.empty-i svg')).toBeTruthy();
    expect(exporters.textContent).toContain('Add one to send each call as spans to your trace tool.');
    expect(within(exporters).getByRole('button', { name: 'New exporter' }).className).toBe('btn pri');
    expect(screen.getAllByRole('button', { name: 'New exporter' })).toHaveLength(1);
    // The trace link has no button of its own: the page's one filled button is the empty state's.
    expect(within(screen.getByLabelText('Trace link').closest('.card') as HTMLElement).queryByRole('button')).toBeNull();
    expect([...document.querySelectorAll('.view .btn.pri')].map((b) => b.textContent)).toEqual(['New exporter']);
  });

  it('holds the filled button of a new exporter until it has a name and an endpoint', async () => {
    const { user } = renderWithApp({ routes: routes(server()), hash: '#/observability' });
    await user.click(await inHeader('New exporter'));
    const form = await sheet('New exporter');
    const create = within(form).getByRole('button', { name: 'Create exporter' });
    expect(create).toHaveProperty('disabled', true);
    await user.type(within(form).getByLabelText('Name'), 'jaeger');
    expect(create).toHaveProperty('disabled', true);
    await user.type(within(form).getByLabelText('Endpoint'), 'http://jaeger:4318/v1/traces');
    expect(create).toHaveProperty('disabled', false);
  });

  it('keeps the health line when the last channel is deleted, and says none is set', async () => {
    const s = server(4, { observability: { channels: { 'team-slack': SEED.observability.channels['team-slack'] } } });
    const { user } = renderWithApp({ routes: routes(s), hash: '#/channels' });
    expect(await screen.findByText('Health notifications are not sent anywhere yet.')).toBeTruthy();
    await pick(user, 'channel', 'team-slack', 'Delete');
    await user.click(within(panel('Delete channel team-slack')).getByRole('button', { name: 'Delete' }));
    expect(await toasts().findByText('Deleted the channel team-slack.')).toBeTruthy();
    expect(await screen.findByText('No channels yet')).toBeTruthy();
    expect(putBody(s).spec).toEqual({});
    expect(screen.getByText('Health notifications are not sent anywhere yet.')).toBeTruthy();
    expect(screen.queryByRole('button', { name: 'Pick a channel' })).toBeNull();
  });

  // Opening a sheet is a step of the history, so Back closes it. Closing it adds none: the app goes back to the page
  // that opened it, or puts the page's address in the place of a sheet the address alone opened.
  it('closes a sheet with no entry more in the history, on Cancel and on a save', async () => {
    // closed says what closing did to the address and to the number of entries, counted with the sheet open.
    const closed = async (entries: number) => {
      await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull());
      return [window.location.hash, history.length - entries];
    };
    // A new exporter, cancelled.
    const exporters = renderWithApp({ routes: routes(server()), hash: '#/observability' });
    await exporters.user.click(await inHeader('New exporter'));
    let entries = history.length;
    await exporters.user.click(within(await sheet('New exporter')).getByRole('button', { name: 'Cancel' }));
    expect(await closed(entries)).toEqual(['#/observability', 0]);
    cleanup();

    // A new channel, saved.
    const s = server();
    const channels = renderWithApp({ routes: routes(s), hash: '#/channels' });
    await channels.user.click(await inHeader('New channel'));
    entries = history.length;
    const form = await sheet('New channel');
    await channels.user.type(within(form).getByLabelText('Name'), 'pager');
    await channels.user.type(within(form).getByLabelText('URL'), 'https://hooks.example.com/pager');
    await channels.user.click(within(form).getByRole('button', { name: 'Create channel' }));
    await waitFor(() => expect(s.puts).toHaveLength(1));
    expect(await closed(entries)).toEqual(['#/channels', 0]);
    cleanup();

    // The ingest settings, closed by Escape. The registry holds no operation, so the one ingest saw can be registered.
    const none: FixtureRoute = { method: 'GET', path: /^\/admin\/v1\/objects\/(operation|model|vendor|group|override|family|settings)$/, reply: () => ({ body: [] }) };
    const ingest = renderWithApp({ routes: [none, ...routes(server())], hash: '#/observability/ingest' });
    const card = (await screen.findByRole('heading', { name: 'Ingest settings' })).closest('.card') as HTMLElement;
    await ingest.user.click(within(card).getByRole('button', { name: 'Edit' }));
    entries = history.length;
    await sheet('Ingest settings');
    await ingest.user.keyboard('{Escape}');
    expect(await closed(entries)).toEqual(['#/observability/ingest', 0]);
    // And the form that registers an operation ingest saw, cancelled.
    const li = (await screen.findByRole('link', { name: 'notes.summarize' })).closest('li') as HTMLElement;
    await ingest.user.click(within(li).getByRole('button', { name: 'Register notes.summarize' }));
    expect(window.location.hash).toBe('#/observability/ingest?register=notes.summarize');
    entries = history.length;
    await ingest.user.click(within(await screen.findByRole('dialog', { name: /^New operation notes\.summarize/ })).getByRole('button', { name: 'Cancel' }));
    expect(await closed(entries)).toEqual(['#/observability/ingest', 0]);
  });

  it('closes a sheet its page opened by going back, so one Back then leaves the page; one the address opened, in place', async () => {
    // back presses the browser's Back once and waits for the entry it lands on.
    const back = () => act(async () => {
      const landed = new Promise((done) => window.addEventListener('popstate', done, { once: true }));
      history.back();
      await landed;
    });
    // go moves to an address as a link does: a new entry of the history.
    const go = (to: string) => act(() => {
      window.location.hash = to;
    });
    const gone = () => waitFor(() => expect(screen.queryByRole('dialog')).toBeNull());
    const app = renderWithApp({ routes: routes(server()), hash: '#/observability' });
    await inHeader('New exporter');
    // The channel list, reached from the exporters; its New channel, cancelled.
    go('#/channels');
    await app.user.click(await inHeader('New channel'));
    expect(window.location.hash).toBe('#/channels?new');
    let entries = history.length;
    await app.user.click(within(await sheet('New channel')).getByRole('button', { name: 'Cancel' }));
    await gone();
    expect([window.location.hash, history.length - entries]).toEqual(['#/channels', 0]);
    await back();
    expect([window.location.hash, history.length - entries]).toEqual(['#/observability', 0]);
    // The ingest settings, opened by the page's Edit and closed by Escape.
    go('#/observability/ingest');
    const card = (await screen.findByRole('heading', { name: 'Ingest settings' })).closest('.card') as HTMLElement;
    await app.user.click(within(card).getByRole('button', { name: 'Edit' }));
    entries = history.length;
    await sheet('Ingest settings');
    await app.user.keyboard('{Escape}');
    await gone();
    expect([window.location.hash, history.length - entries]).toEqual(['#/observability/ingest', 0]);
    await back();
    expect(window.location.hash).toBe('#/observability');
    // A sheet the address alone opened (a link to it from another page): the list takes its entry, and Back skips it.
    go('#/channels?new');
    entries = history.length;
    await app.user.click(within(await sheet('New channel')).getByRole('button', { name: 'Cancel' }));
    await gone();
    expect([window.location.hash, history.length - entries]).toEqual(['#/channels', 0]);
    await back();
    expect(window.location.hash).toBe('#/observability');
  });

  it('keeps an open sheet in the address: a reload draws it again, and closing it leaves the address', async () => {
    // A new exporter, as a reload of #/observability?new finds it.
    const first = renderWithApp({ routes: routes(server()), hash: '#/observability?new' });
    const fresh = await sheet('New exporter');
    await first.user.click(within(fresh).getByRole('button', { name: 'Cancel' }));
    expect(window.location.hash).toBe('#/observability');
    expect(screen.queryByRole('dialog')).toBeNull();
    // The name of a row is the link to its sheet.
    const link = within(await row('tempo')).getByRole('link', { name: 'tempo' });
    expect(link.getAttribute('href')).toBe('#/observability?edit=tempo');
    await first.user.click(link);
    expect(window.location.hash).toBe('#/observability?edit=tempo');
    expect(within(await sheet('Edit exporter tempo')).getByLabelText('Endpoint')).toHaveProperty('value', 'https://tempo.example.com/v1/traces');
    cleanup();

    // An exporter's and a channel's edit sheet, from their addresses alone.
    renderWithApp({ routes: routes(server()), hash: '#/observability?edit=local' });
    expect(within(await sheet('Edit exporter local')).getByLabelText('Endpoint')).toHaveProperty('value', 'http://collector:4318/v1/traces');
    cleanup();
    renderWithApp({ routes: routes(server()), hash: '#/channels?edit=team-slack' });
    expect(within(await sheet('Edit channel team-slack')).getByLabelText('Type')).toHaveProperty('value', 'slack');
    cleanup();
    renderWithApp({ routes: routes(server()), hash: '#/channels?new' });
    expect(await sheet('New channel')).toBeTruthy();
    cleanup();
    renderWithApp({ routes: routes(server()), hash: '#/observability/ingest?edit' });
    expect(await sheet('Ingest settings')).toBeTruthy();
    cleanup();

    // A name the settings do not hold opens nothing, and a reader opens no sheet at all.
    renderWithApp({ routes: routes(server()), hash: '#/observability?edit=gone' });
    await row('local');
    expect(screen.queryByRole('dialog')).toBeNull();
    cleanup();
    renderWithApp({ routes: [readUser, ...routes(server())], hash: '#/channels?new' });
    await row('ops-hook');
    expect(screen.queryByRole('dialog')).toBeNull();
    cleanup();
    renderWithApp({ routes: [readUser, ...routes(server())], hash: '#/observability/ingest?edit' });
    await screen.findByRole('heading', { name: 'Ingest settings' });
    expect(screen.queryByRole('dialog')).toBeNull();
  });

  // #/observability/exporters names the Exporters tab too (docs/web.md): a sheet opened there closes there.
  it('closes an exporter sheet opened at #/observability/exporters, on Cancel and after a save', async () => {
    const gone = () => waitFor(() => expect(screen.queryByRole('dialog')).toBeNull());
    // The address alone opened it: Cancel puts the tab's address in its place.
    const first = renderWithApp({ routes: routes(server()), hash: '#/observability/exporters?new' });
    await first.user.click(within(await sheet('New exporter')).getByRole('button', { name: 'Cancel' }));
    await gone();
    expect(window.location.hash).toBe('#/observability/exporters');
    // The page's own button opens the sheet on the address it is at, and Escape goes back to it.
    await first.user.click(await inHeader('New exporter'));
    expect(window.location.hash).toBe('#/observability/exporters?new');
    const entries = history.length;
    await sheet('New exporter');
    await first.user.keyboard('{Escape}');
    await gone();
    expect([window.location.hash, history.length - entries]).toEqual(['#/observability/exporters', 0]);
    // A row's name links to its sheet at the same address.
    expect(within(await row('tempo')).getByRole('link', { name: 'tempo' }).getAttribute('href')).toBe('#/observability/exporters?edit=tempo');
    cleanup();

    // An edit that is saved closes its sheet.
    const s = server();
    const second = renderWithApp({ routes: routes(s), hash: '#/observability/exporters?edit=tempo' });
    const form = await sheet('Edit exporter tempo');
    await second.user.click(within(form).getByRole('button', { name: 'Save exporter' }));
    await waitFor(() => expect(s.puts).toHaveLength(1));
    await gone();
    expect(window.location.hash).toBe('#/observability/exporters');
  });

  it('says when the health of the exporters did not load, in the kit note', async () => {
    const failing: FixtureRoute = { method: 'GET', path: '/admin/v1/otel/status', reply: () => ({ status: 500, body: { error: { code: 'internal', message: 'the status store is down' } } }) };
    renderWithApp({ routes: [failing, ...routes(server())], hash: '#/observability' });
    const line = await screen.findByText('Health did not load: the status store is down');
    expect(line.closest('.note')!.className).toBe('note warn');
    expect(document.querySelector('.obs-err')).toBeNull();
    // No health was read, so no row says that no process reported it: that would be a claim about today.
    expect(document.querySelector('.dtbl')!.textContent).not.toContain('No process reported');
    cleanup();
    renderWithApp({ routes: [failing, ...routes(server())], hash: '#/observability/ingest' });
    expect((await screen.findByText('The funnel did not load: the status store is down')).closest('.note')!.className).toBe('note warn');
  });

  it('gives a reader of an emptied page one outline way on', async () => {
    renderWithApp({ routes: [readUser, ...routes(server(4, {}))], hash: '#/channels' });
    const none = (await screen.findByText('No channels yet')).closest('.empty') as HTMLElement;
    expect(none.textContent).toContain('An admin adds one here.');
    expect(within(none).getByRole('link', { name: 'Open Alerts' }).className).toBe('btn out');
    expect(document.querySelector('.view .btn.pri')).toBeNull();
  });
});
