// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from 'vitest';
import { cleanup, screen, waitFor, within } from '@testing-library/react';
import type { UserEvent } from '@testing-library/user-event';
import type { ApiRequest } from '../../api/client';
import type { FixtureRoute } from '../../fixtures/transport';
import { headerProblem } from '../../lib/objects';
import { renderWithApp } from '../../test/render';
import { inboxItems, inboxRoutes } from '../inbox/fixtures';
import { openHref, openLabel } from '../inbox/links';
import type { InboxItem } from '../inbox/types';
import { fixtures as registry } from '../registry/fixtures';
import { sourceRoutes, sources } from './fixtures';
import { RULE_KINDS } from './rules';
import { errorWords, every, sourceState, statParts, statText, switchedText, switchSentence, syncText, vendorState } from './sources';

const signedInAs = (role: 'read' | 'change' | 'admin'): FixtureRoute => ({
  method: 'GET', path: '/admin/v1/me', reply: () => ({ body: { project: 'demo', name: 'bo@example.com', kind: 'user', role } }),
});
const NOW = new Date('2026-12-15T12:00:00Z');
const at = (min: number) => new Date(NOW.getTime() - min * 60e3).toISOString();
const named = (n: string) => sources().find((s) => s.name === n)!;
const syncs = (calls: ApiRequest[]) => calls.filter((c) => c.method === 'POST' && c.path === '/admin/v1/catalog/sync');
// countCell is the rule row's Last 30 days cell that reads text: its value, after the label the kit's table draws
// before it on a phone.
const countCell = (text: string) => waitFor(() => {
  const td = [...within(screen.getByRole('table', { name: 'Project rules' })).getAllByRole('cell')].find((c) => c.querySelector('.dtbl-v')?.textContent === text);
  if (!td) throw new Error(`no count cell reads ${text}`);
  return td;
});
const DOT = '\u00a0· ';

describe('sources in words', () => {
  it('says how often', () => {
    expect(every(3600)).toBe('Every hour');
    expect(every(21600)).toBe('Every 6 hours');
    expect(every(900)).toBe('Every 15 minutes');
  });

  it('says how the last check went', () => {
    expect(sourceState({ ...named('modelsdev'), state: { name: 'modelsdev', failures: 0, last_ok_at: at(120) } }, NOW))
      .toEqual({ text: 'Checked 2\u00a0h\u00a0ago', tone: 'ok' });
    expect(sourceState({ ...named('demo'), state: { name: 'demo', failures: 2, last_error: 'demo.yaml: bad price', last_ok_at: at(90) } }, NOW))
      .toEqual({ text: 'Failed: demo.yaml: bad price. Last good check 1\u00a0h\u00a0ago.', tone: 'fail' });
    expect(sourceState(named('openrouter'), NOW)).toEqual({ text: 'Off', tone: 'none' });
    expect(sourceState({ ...named('modelsdev'), skipped: 'offline' }, NOW)).toEqual({ text: 'Off: this server fetches nothing (offline)', tone: 'none' });
    expect(sourceState({ ...named('modelsdev'), last_status: '' }, NOW)).toEqual({ text: 'Never checked', tone: 'none' });
    expect(vendorState({ vendor: 'fake-c', failures: 3, last_error: 'GET https://fake-c.example.com/v1/models: HTTP 401', listed: 14, last_ok_at: at(60 * 3) }, NOW))
      .toEqual({ text: 'Failed: the key was refused (HTTP 401). Last listed 3\u00a0h\u00a0ago.', tone: 'fail' });
    expect(sourceState({ ...named('modelsdev'), last_status: 'failed', state: { name: 'modelsdev', failures: 3, last_error: 'GET https://models.dev/api.json: HTTP 401' } }, NOW))
      .toEqual({ text: 'Failed: access was refused (HTTP 401).', tone: 'fail' });
    expect(sourceState({ ...named('vendors'), last_status: 'failed', state: { name: 'vendors', failures: 3,
      last_error: 'fake-b: GET https://fake-b.example.com/v1/models: HTTP 503; fake-c: dial tcp: connection refused' } }, NOW))
      .toEqual({ text: 'Failed: fake-b: could not be read (HTTP 503); fake-c: dial tcp: connection refused.', tone: 'fail' });
  });

  it('puts an HTTP answer into words, as the inbox titles do', () => {
    expect(errorWords('fake-b: GET https://fake-b.example.com/v1/models: HTTP 403; fake-c: dial tcp: connection refused', true))
      .toBe('fake-b: the key was refused (HTTP 403); fake-c: dial tcp: connection refused');
    expect(errorWords('GET https://models.dev/api.json: HTTP 403', false)).toBe('access was refused (HTTP 403)');
    expect(errorWords('GET https://models.dev/api.json: HTTP 503', false)).toBe('could not be read (HTTP 503)');
    expect(errorWords('demo.yaml: bad price', false)).toBe('demo.yaml: bad price');
    expect(errorWords(undefined, true)).toBeUndefined();
  });

  it('says how a sync went', () => {
    expect(syncText({
      runs: [
        { id: 1, source: 'modelsdev', project: '', started_at: at(0), status: 'ok' },
        { id: 2, source: 'litellm', project: '', started_at: at(0), status: 'not_modified' },
        { id: 3, source: 'demo', project: '', started_at: at(0), status: 'failed', error: 'demo.yaml: bad price' },
      ],
      moves: [], notices: [], running: ['vendors'],
    })).toBe("models.dev: checked. LiteLLM: no change since the last check. demo: failed, demo.yaml: bad price. Your vendors' lists: already running.");
    expect(syncText({
      runs: [{ id: 4, source: 'litellm', project: '', started_at: at(0), status: 'failed', error: 'GET https://litellm.example.com/prices.json: HTTP 502' }],
      moves: [], notices: [], running: [],
    })).toBe('LiteLLM: failed, could not be read (HTTP 502).');
  });

  it('says how many prices an ok run held back', () => {
    const run = (n: number) => ({ id: 5, source: 'demo', project: '', started_at: at(0), status: 'ok' as const, counts: { prices_held: n } });
    expect(syncText({ runs: [run(2)], moves: [], notices: [], running: [] })).toBe('demo: checked, 2 prices held back.');
    expect(syncText({ runs: [run(1)], moves: [], notices: [], running: [] })).toBe('demo: checked, 1 price held back.');
    expect(syncText({ runs: [run(0)], moves: [], notices: [], running: [] })).toBe('demo: checked.');
  });

  it('says what turning a source on or off does', () => {
    expect(switchSentence(named('modelsdev'), false)).toBe(
      'bobr stops fetching models.dev for every project on this server. What it already wrote stays as it is.');
    expect(switchSentence(named('openrouter'), true)).toBe(
      "bobr fetches OpenRouter every 6 hours, for every project on this server. Read OpenRouter's terms first: bobr fetches its list and never ships it.");
    expect(switchSentence(named('demo'), true)).toBe('bobr reads demo every 6 hours, for every project on this server.');
    expect(switchSentence(named('vendors'), false)).toBe(
      "bobr stops reading every vendor's model list, in every project on this server: no new model, newer version or gone id is found until they are on again. What bobr already found stays.");
    expect(switchSentence(named('vendors'), true)).toBe("bobr reads every vendor's model list every hour again, in every project on this server.");
    // The toast after a switch: a sentence, the verb first.
    expect(switchedText(named('modelsdev'), false)).toBe('Turned off models.dev.');
    expect(switchedText(named('vendors'), true)).toBe("Turned on the vendors' lists.");
  });

  it('counts 30 days per kind', () => {
    const zero = { waiting: 0, applied: 0, auto_applied: 0, dismissed: 0, closed_by_bobr: 0, undone: 0 };
    const stats = { days: 30, kinds: [
      { ...zero, kind: 'price_change', seen: 6, waiting: 2, applied: 2, auto_applied: 1, dismissed: 1 },
      { ...zero, kind: 'new_version', seen: 2, auto_applied: 1, undone: 1 },
      { ...zero, kind: 'new_model', seen: 38, waiting: 5, applied: 3, dismissed: 4, closed_by_bobr: 26 },
      { ...zero, kind: 'limits_change', seen: 0 }] };
    expect(statText(stats, 'price_change')).toBe(`6 seen: 2 waiting${DOT}2 applied${DOT}1 applied automatically${DOT}1 dismissed`);
    expect(statText(stats, 'new_version')).toBe(`2 seen: 1 applied automatically${DOT}1 undone`);
    expect(statText(stats, 'new_model')).toBe(`38 seen: 5 waiting${DOT}3 applied${DOT}4 dismissed${DOT}26 closed by bobr`);
    expect(statText(stats, 'limits_change')).toBe('None');
    expect(statText(undefined, 'price_change')).toBe('–');
  });

  it('gives each count the inbox tab that lists its items, and none to applied or undone', () => {
    const stats = { days: 30, kinds: [
      { kind: 'price_change', seen: 6, waiting: 1, applied: 1, auto_applied: 1, dismissed: 1, closed_by_bobr: 1, undone: 1 }] };
    expect(statParts(stats, 'price_change')).toEqual({ seen: '6 seen', parts: [
      { text: '1 waiting', state: 'open' }, { text: '1 applied' }, { text: '1 applied automatically', state: 'auto_applied' },
      { text: '1 dismissed', state: 'dismissed' }, { text: '1 closed by bobr', state: 'dismissed' }, { text: '1 undone' },
    ] });
    const parts = (statParts(stats, 'price_change') as { parts: { text: string; state?: string }[] }).parts;
    expect(parts.filter((p) => p.state === undefined).map((p) => p.text)).toEqual(['1 applied', '1 undone']);
    expect(statText(stats, 'price_change')).toBe(`6 seen: 1 waiting${DOT}1 applied${DOT}1 applied automatically${DOT}1 dismissed${DOT}1 closed by bobr${DOT}1 undone`);
    expect([statParts(undefined, 'price_change'), statParts({ kinds: [{ ...stats.kinds[0], seen: 0 }] }, 'price_change')]).toEqual(['–', 'None']);
  });

  it('opens a failing source item on this page', () => {
    const it0 = { ...inboxItems(new Date())[0], kind: 'source_failing', subject: { kind: 'source', name: 'modelsdev' } } as InboxItem;
    expect(openHref(it0)).toBe('#/upstream');
    expect(openLabel(it0)).toBe('Open sources');
  });

  it("still opens a failing vendor list on the vendor's page, and a catalog review on the queue", () => {
    const base = inboxItems(new Date())[0];
    const list = { ...base, kind: 'source_failing', subject: { kind: 'vendor', name: 'fake-c' } } as InboxItem;
    expect(openHref(list)).toBe('#/vendors/fake-c');
    expect(openLabel(list)).toBe('Open vendor');
    const review = { ...base, kind: 'catalog_review', subject: { kind: 'source', name: 'modelsdev' } } as InboxItem;
    expect(openHref(review)).toBe('#/review');
    expect(openLabel(review)).toBe('Open the review queue');
  });
});

describe('where bobr looks', () => {
  it('lists each vendor list and each catalog with its last check', async () => {
    renderWithApp({ hash: '#/upstream', routes: [...sourceRoutes(), ...registry] });
    const lists = await screen.findByRole('table', { name: 'Vendor lists' });
    const c = within(lists).getByText('fake-c').closest('tr') as HTMLElement;
    const failed = within(c).getByText(/^Failed: the key was refused \(HTTP 401\)/);
    // A last check starts with the status mark; the words beside it say it, so the mark is decoration.
    expect(failed.getAttribute('data-tone')).toBe('fail');
    expect(failed.firstElementChild!.getAttribute('aria-hidden')).toBe('true');
    expect(lists.querySelector('.st')).toBeNull();
    // fake-a lists 7 ids that are not gone: the ids its page lists.
    expect(within(within(lists).getByText('fake-a').closest('tr') as HTMLElement).getByText('7')).toBeTruthy();
    const catalogs = screen.getByRole('table', { name: 'Catalog sources' });
    const md = within(catalogs).getByText('models.dev').closest('tr') as HTMLElement;
    expect(within(md).getByText('Every 6 hours')).toBeTruthy();
    expect(within(md).getByRole('button', { name: 'Check models.dev now' })).toBeTruthy();
    expect(within(within(catalogs).getByText('OpenRouter').closest('tr') as HTMLElement).queryByRole('button', { name: /^Check/ })).toBeNull();
    expect(within(within(catalogs).getByText('Built-in snapshot').closest('tr') as HTMLElement).queryByRole('button')).toBeNull();
    // A file source goes by its catalog_source object's name, in the text face as every object's name is and as a
    // built-in one's label beside it; the file it reads is a path, in the code font.
    const demo = within(catalogs).getByText('demo');
    expect(demo.closest('.mono')).toBeNull();
    expect([...demo.closest('tr')!.querySelectorAll('.mono')].map((m) => m.textContent)).toEqual(['demo.yaml']);
    expect(md.querySelector('.mono')).toBeNull();
  });

  // emptyIn is the empty state a table draws in place of its rows: its title, its sentence and its one button.
  const emptyIn = async (table: string) => {
    const box = (await screen.findByRole('table', { name: table })).querySelector<HTMLElement>('tr.dtbl-empty .empty')!;
    const buttons = box.querySelectorAll<HTMLElement>('.btn');
    expect(buttons).toHaveLength(1);
    expect(box.querySelector('.empty-i')).toBeTruthy();
    return { title: box.querySelector('.empty-t')!.textContent, says: box.querySelector('.empty-b')!.textContent, button: buttons[0] };
  };
  // noLists answers the sources with no vendor list and no catalog, as a server whose vendors publish none.
  const noLists: FixtureRoute = {
    method: 'GET', path: '/admin/v1/catalog/sources', reply: () => ({ body: { sources: [{ ...named('vendors'), vendors: [] }] } }),
  };

  it('says that no vendor has a list bobr can read, and leads to the vendors', async () => {
    renderWithApp({ hash: '#/upstream', routes: [noLists, ...sourceRoutes(), ...registry] });
    const lists = await emptyIn('Vendor lists');
    expect(lists.title).toBe('No vendor list to read');
    expect(lists.says).toBe('No vendor of this project has a list bobr can read.');
    expect(lists.button.textContent).toBe('Open Vendors');
    expect(lists.button.getAttribute('href')).toBe('#/vendors');
  });

  it('says what a catalog source is when there is none, and leads to how sources work', async () => {
    renderWithApp({ hash: '#/upstream', routes: [noLists, ...sourceRoutes(), ...registry] });
    const catalogs = await emptyIn('Catalog sources');
    expect(catalogs.title).toBe('No catalog sources');
    expect(catalogs.says).toBe('A public catalog or a catalog file fills in what a vendor does not publish.');
    expect(catalogs.button.textContent).toBe('How sources work');
    expect(catalogs.button.getAttribute('href')).toBe('https://github.com/Ken-Technology/bobr/blob/main/docs/upstream.md#sources-and-their-status');
    expect(catalogs.button.getAttribute('target')).toBe('_blank');
    expect(document.body.textContent).not.toContain('No catalog sources.');
  });

  it('offers to add a vendor in a project that has none, and only names the page to a person who cannot add one', async () => {
    // The emptied demo: no vendor, no vendor list, no catalog.
    renderWithApp({ hash: '#/upstream', search: '?fixture=empty', routes: [...sourceRoutes(), ...registry] });
    const lists = await emptyIn('Vendor lists');
    expect(lists.title).toBe('No vendor lists yet');
    expect(lists.says).toBe('bobr reads the model list of each vendor that publishes one.');
    expect(lists.button.textContent).toBe('Add a vendor');
    expect(lists.button.getAttribute('href')).toBe('#/vendors');
    const rules = await emptyIn('Vendor rules');
    expect(rules.title).toBe('No vendors yet');
    expect(rules.says).toBe('A vendor can have its own rule for each kind of change.');
    expect(rules.button.textContent).toBe('Add a vendor');
    expect(rules.button.getAttribute('href')).toBe('#/vendors');
    cleanup();
    renderWithApp({ hash: '#/upstream', search: '?fixture=empty', routes: [signedInAs('read'), ...sourceRoutes(), ...registry] });
    expect((await emptyIn('Vendor lists')).button.textContent).toBe('Open Vendors');
    expect((await emptyIn('Vendor rules')).button.textContent).toBe('Open Vendors');
  });

  it('checks one source, every vendor, or everything, with no note', async () => {
    const { user, calls } = renderWithApp({ hash: '#/upstream', routes: [...sourceRoutes(), ...registry] });
    await user.click(await screen.findByRole('button', { name: 'Check models.dev now' }));
    expect(await screen.findByText('models.dev: checked.')).toBeTruthy();
    expect(screen.getByRole('button', { name: 'Check every vendor now' }).textContent).toBe('Check now');
    await user.click(screen.getByRole('button', { name: 'Check every vendor now' }));
    expect(await screen.findByText("Your vendors' lists: checked.")).toBeTruthy(); // a button is held while a sync runs
    await user.click(screen.getByRole('button', { name: 'Check everything now' }));
    await waitFor(() => expect(syncs(calls)).toHaveLength(3));
    const [one, vendors, all] = syncs(calls);
    expect(one.query.getAll('source')).toEqual(['modelsdev']);
    expect(vendors.query.getAll('source')).toEqual(['vendors']);
    expect(all.query.getAll('source')).toEqual([]);
    expect(one.headers['X-Bobr-Reason']).toBeUndefined();
    // the sources are read again after each sync
    await waitFor(() => expect(calls.filter((c) => c.path === '/admin/v1/catalog/sources').length).toBeGreaterThanOrEqual(4));
  });

  it('says which check runs, and holds the others until it ends', async () => {
    let release = () => {};
    const slow: FixtureRoute = {
      method: 'POST', path: '/admin/v1/catalog/sync',
      reply: () => new Promise((done) => {
        release = () => done({ body: { runs: [{ id: 1, source: 'modelsdev', project: '', started_at: at(0), status: 'ok' }], moves: [], notices: [], running: [] } });
      }),
    };
    const { user } = renderWithApp({ hash: '#/upstream', routes: [slow, ...sourceRoutes(), ...registry] });
    await user.click(await screen.findByRole('button', { name: 'Check models.dev now' }));
    await waitFor(() => expect(screen.getByRole('button', { name: 'Check models.dev now' }).textContent).toBe('Checking...'));
    expect(screen.getByRole('button', { name: 'Check LiteLLM now' }).textContent).toBe('Check now');
    expect(screen.getByRole('button', { name: 'Check LiteLLM now' }).getAttribute('aria-disabled')).toBe('true');
    expect(screen.getByRole('button', { name: 'Check everything now' }).getAttribute('aria-disabled')).toBe('true');
    release();
    expect(await screen.findByText('models.dev: checked.')).toBeTruthy();
    expect(screen.getByRole('button', { name: 'Check models.dev now' }).textContent).toBe('Check now');
    expect(screen.getByRole('button', { name: 'Check everything now' }).getAttribute('aria-disabled')).toBeNull();
  });

  it("shows the server's refusal", async () => {
    const { user } = renderWithApp({ hash: '#/upstream', routes: [...sourceRoutes({ limited: true }), ...registry] });
    await user.click(await screen.findByRole('button', { name: 'Check models.dev now' }));
    expect(await screen.findByText('catalog source modelsdev ran less than a minute ago; try again in 54s')).toBeTruthy();
  });

  it('reads the inbox count again after a sync, and not after a refusal', async () => {
    const inboxReads = (calls: ApiRequest[]) => calls.filter((c) => c.method === 'GET' && c.path === '/admin/v1/inbox').length;
    const { user, calls } = renderWithApp({ hash: '#/upstream', routes: [...sourceRoutes(), ...inboxRoutes(), ...registry] });
    const check = await screen.findByRole('button', { name: 'Check LiteLLM now' });
    await waitFor(() => expect(inboxReads(calls)).toBeGreaterThan(0));
    const before = inboxReads(calls);
    await user.click(check);
    expect(await screen.findByText('LiteLLM: no change since the last check.')).toBeTruthy();
    await waitFor(() => expect(inboxReads(calls)).toBe(before + 1));
  });

  it('has no Check now for a source that is running now, and says so', async () => {
    const running: FixtureRoute = {
      method: 'GET', path: '/admin/v1/catalog/sources',
      reply: () => ({ body: { sources: sources().map((s) => (s.name === 'modelsdev' ? { ...s, last_status: 'running' as const } : s)) } }),
    };
    renderWithApp({ hash: '#/upstream', routes: [running, ...sourceRoutes(), ...registry] });
    const catalogs = await screen.findByRole('table', { name: 'Catalog sources' });
    const md = within(catalogs).getByText('models.dev').closest('tr') as HTMLElement;
    expect(within(md).getByText('Checking now')).toBeTruthy();
    // A check that runs draws the kit's running mark, not the empty ring of a source never checked.
    expect(within(md).getByText('Checking now').closest('.up-check')!.getAttribute('data-tone')).toBe('run');
    expect(sourceState({ ...named('modelsdev'), last_status: 'running' }, NOW)).toEqual({ text: 'Checking now', tone: 'run' });
    expect(within(md).queryByRole('button', { name: /^Check/ })).toBeNull();
    expect(within(within(catalogs).getByText('LiteLLM').closest('tr') as HTMLElement).getByRole('button', { name: 'Check LiteLLM now' })).toBeTruthy();
  });

  it("shows a role refusal's message", async () => {
    const forbidden: FixtureRoute = {
      method: 'POST', path: '/admin/v1/catalog/sync',
      reply: () => ({ status: 403, body: { error: { code: 'forbidden', message: 'this needs the change role' } } }),
    };
    const { user } = renderWithApp({ hash: '#/upstream', routes: [forbidden, ...sourceRoutes(), ...registry] });
    await user.click(await screen.findByRole('button', { name: 'Check everything now' }));
    expect((await screen.findByRole('status')).textContent).toBe('this needs the change role');
  });

  it('names the count in each rule row for a phone, whose table head is hidden, and leaves the retirement row out', async () => {
    renderWithApp({ hash: '#/upstream', routes: [...sourceRoutes(), ...registry] });
    const cell = await countCell(`3 seen: 1 waiting${DOT}1 applied automatically${DOT}1 closed by bobr`);
    // The kit's table names the cell on a phone: the column's header, before the value.
    expect(cell.classList.contains('dtbl-named')).toBe(true);
    expect(cell.querySelector('.dtbl-lbl')!.textContent).toBe('Last 30 days');
    const retiring = screen.getByText('A model is retiring, or a vendor no longer lists it').closest('tr') as HTMLElement;
    // Its count says it is not counted, and a phone leaves that cell out (upstream.css, .up-skip).
    expect(within(retiring).getByText('Not counted').className).toBe('faint up-skip');
  });

  it('has no check buttons for a reader, and counts 30 days per rule', async () => {
    renderWithApp({ hash: '#/upstream', routes: [signedInAs('read'), ...sourceRoutes(), ...registry] });
    await screen.findByRole('table', { name: 'Catalog sources' });
    expect(screen.queryByRole('button', { name: /^Check/ })).toBeNull();
    expect(await countCell(`3 seen: 1 waiting${DOT}1 applied automatically${DOT}1 closed by bobr`)).toBeTruthy();
    expect(screen.getByRole('columnheader', { name: 'Last 30 days' })).toBeTruthy();
  });

  it('links each count to the inbox tab that lists its items, filtered to the kind', async () => {
    renderWithApp({ hash: '#/upstream', routes: [...sourceRoutes(), ...registry] });
    const cell = await countCell(`3 seen: 1 waiting${DOT}1 applied automatically${DOT}1 closed by bobr`);
    const kind = RULE_KINDS.find((k) => cell.closest('tr')!.textContent!.startsWith(k.when))!.kind;
    expect(within(cell).getAllByRole('link').map((a) => [a.textContent, a.getAttribute('href'), a.className])).toEqual([
      ['1 waiting', `#/inbox?kind=${kind}`, 'link'],
      ['1 applied automatically', `#/inbox?state=auto_applied&kind=${kind}`, 'link'],
      ['1 closed by bobr', `#/inbox?state=dismissed&kind=${kind}`, 'link'],
    ]);
  });

  it("links a vendor whose list failed to the vendor's page", async () => {
    renderWithApp({ hash: '#/upstream', routes: [...sourceRoutes(), ...registry] });
    const lists = await screen.findByRole('table', { name: 'Vendor lists' });
    const c = within(lists).getByText('fake-c').closest('tr') as HTMLElement;
    expect(within(c).getByRole('link', { name: 'Open the vendor page' }).getAttribute('href')).toBe('#/vendors/fake-c');
    const a = within(lists).getByText('fake-a').closest('tr') as HTMLElement;
    expect(within(a).queryByRole('link', { name: 'Open the vendor page' })).toBeNull();
  });

  it('lays both tables on one grid, so Last check and what a row does line up', async () => {
    renderWithApp({ hash: '#/upstream', routes: [...sourceRoutes(), ...registry] });
    const catalogs = await screen.findByRole('table', { name: 'Catalog sources' });
    const lists = screen.getByRole('table', { name: 'Vendor lists' });
    const widths = (t: HTMLElement) => [...t.querySelectorAll('col')].map((c) => (c as HTMLElement).style.width);
    expect(widths(catalogs)).toEqual(['180px', '', '120px', '240px', '152px']);
    expect(widths(lists)).toEqual(widths(catalogs));
    expect(lists.querySelectorAll('.none')).toHaveLength(0); // a column that does not apply is blank, not a dash
  });
});

describe('turning a source on or off', () => {
  const rowOf = (name: string) =>
    within(screen.getByRole('table', { name: 'Catalog sources' })).getByText(name).closest('tr') as HTMLElement;
  // pick opens the menu named after a source ("models.dev", "the vendors' lists") and presses its one item.
  const pick = async (user: UserEvent, source: string, item: string) => {
    await user.click(await screen.findByRole('button', { name: `More for ${source}` }));
    const menu = screen.getByRole('menu', { name: `More for ${source}` });
    expect(within(menu).getAllByRole('menuitem').map((m) => m.textContent)).toEqual([item]);
    await user.click(within(menu).getByRole('menuitem', { name: item }));
  };

  it('turns models.dev off after asking, with the note, and says so', async () => {
    const { user, calls } = renderWithApp({ hash: '#/upstream', routes: [...sourceRoutes(), ...registry] });
    await pick(user, 'models.dev', 'Turn off');
    const dlg = await screen.findByRole('dialog', { name: 'Turn off models.dev?' });
    expect(within(dlg).getByText(/^bobr stops fetching models\.dev for every project on this server\./)).toBeTruthy();
    await user.type(within(dlg).getByRole('textbox', { name: 'Note (optional)' }), 'prices come from our own file now');
    await user.click(within(dlg).getByRole('button', { name: 'Turn off' }));
    expect(await within(document.querySelector('.toasts') as HTMLElement).findByText('Turned off models.dev.')).toBeTruthy();
    // The card's line is for what a check found: a turned source says nothing there.
    expect(document.querySelector('.up-said')!.textContent).toBe('');
    const put = calls.find((c) => c.method === 'PUT' && c.path === '/admin/v1/catalog/sources/modelsdev')!;
    expect(JSON.parse(put.body!)).toEqual({ enabled: false });
    expect(put.headers['X-Bobr-Reason']).toBe('prices come from our own file now');
    await waitFor(() => {
      // The row's status says it is off, and there is nothing to check.
      expect(rowOf('models.dev').querySelector('.up-check')!.textContent).toBe('Off');
      expect(within(rowOf('models.dev')).queryByRole('button', { name: 'Check models.dev now' })).toBeNull();
    });
    expect(screen.queryByRole('dialog')).toBeNull();
    // Its menu now turns it on again.
    await user.click(within(rowOf('models.dev')).getByRole('button', { name: 'More for models.dev' }));
    expect(screen.getByRole('menuitem').textContent).toBe('Turn on');
  });

  it('says what turning OpenRouter on does, and sends no note when none is given', async () => {
    const { user, calls } = renderWithApp({ hash: '#/upstream', routes: [...sourceRoutes(), ...registry] });
    await pick(user, 'OpenRouter', 'Turn on');
    const dlg = await screen.findByRole('dialog', { name: 'Turn on OpenRouter?' });
    expect(within(dlg).getByText(/Read OpenRouter's terms first/)).toBeTruthy();
    await user.click(within(dlg).getByRole('button', { name: 'Turn on' }));
    expect(await within(document.querySelector('.toasts') as HTMLElement).findByText('Turned on OpenRouter.')).toBeTruthy();
    const put = calls.find((c) => c.method === 'PUT' && c.path === '/admin/v1/catalog/sources/openrouter')!;
    expect(JSON.parse(put.body!)).toEqual({ enabled: true });
    expect(put.headers['X-Bobr-Reason']).toBeUndefined();
  });

  it("has no live switch: a source's menu ends its row after Check now, and its status says it is off", async () => {
    renderWithApp({ hash: '#/upstream', routes: [...sourceRoutes(), ...registry] });
    const catalogs = await screen.findByRole('table', { name: 'Catalog sources' });
    expect(screen.queryByRole('switch')).toBeNull();
    expect(within(catalogs).queryByRole('columnheader', { name: 'Checks' })).toBeNull();
    const buttons = (el: HTMLElement) => within(el).queryAllByRole('button').map((b) => b.getAttribute('aria-label'));
    expect(buttons(rowOf('models.dev'))).toEqual(['Check models.dev now', 'More for models.dev']);
    expect(rowOf('OpenRouter').querySelector('.up-check')!.textContent).toBe('Off');
    expect(buttons(rowOf('OpenRouter'))).toEqual(['More for OpenRouter']);
    // On a phone what a row does stands at the end of its first line.
    expect(rowOf('models.dev').querySelector('.up-acts')!.closest('td')!.classList.contains('dtbl-aside')).toBe(true);
    // The heading of the vendors' lists holds theirs, in the same order.
    const head = screen.getByRole('heading', { name: "Your vendors' lists" }).closest('.up-h') as HTMLElement;
    expect(buttons(head)).toEqual(['Check every vendor now', "More for the vendors' lists"]);
  });

  it("turns the vendors' lists from their heading's menu, and cancel writes nothing", async () => {
    const { user, calls } = renderWithApp({ hash: '#/upstream', routes: [...sourceRoutes(), ...registry] });
    await pick(user, "the vendors' lists", 'Turn off');
    const dlg = await screen.findByRole('dialog', { name: "Turn off the vendors' lists?" });
    await user.click(within(dlg).getByRole('button', { name: 'Cancel' }));
    expect(screen.queryByRole('dialog')).toBeNull();
    expect(calls.some((c) => c.method === 'PUT')).toBe(false);
  });

  it('has no menu for the snapshot, which loads once', async () => {
    renderWithApp({ hash: '#/upstream', routes: [...sourceRoutes(), ...registry] });
    await screen.findByRole('table', { name: 'Catalog sources' });
    expect(within(rowOf('Built-in snapshot')).queryByRole('button')).toBeNull();
    expect(within(rowOf('Built-in snapshot')).getByText('Once')).toBeTruthy();
  });

  it('draws no menu at all for a caller the server says may not change sources', async () => {
    renderWithApp({ hash: '#/upstream', routes: [...sourceRoutes({ editable: false }), ...registry] });
    const catalogs = await screen.findByRole('table', { name: 'Catalog sources' });
    expect(within(catalogs.closest('.card') as HTMLElement).queryByRole('button', { name: /^More for/ })).toBeNull();
    expect(within(rowOf('models.dev')).getByRole('button', { name: 'Check models.dev now' })).toBeTruthy();
  });

  it('refuses a note no header can carry, and writes nothing', async () => {
    const { user, calls } = renderWithApp({ hash: '#/upstream', routes: [...sourceRoutes(), ...registry] });
    await pick(user, 'LiteLLM', 'Turn off');
    const dlg = await screen.findByRole('dialog', { name: 'Turn off LiteLLM?' });
    const note = 'é'.repeat(501); // 1,002 bytes, over the 1,000 a header holds
    await user.click(within(dlg).getByRole('textbox', { name: 'Note (optional)' }));
    await user.paste(note);
    await user.click(within(dlg).getByRole('button', { name: 'Turn off' }));
    expect((await within(dlg).findByRole('alert')).textContent).toBe(headerProblem(note));
    expect(calls.some((c) => c.method === 'PUT')).toBe(false);
    expect(screen.getByRole('dialog', { name: 'Turn off LiteLLM?' })).toBeTruthy();
  });

  it("keeps the dialog open with the server's refusal", async () => {
    const refuse: FixtureRoute = {
      method: 'PUT', path: '/admin/v1/catalog/sources/litellm',
      reply: () => ({ status: 403, body: { error: { code: 'forbidden', message: 'catalog sources are set in the catalog admin project, demo' } } }),
    };
    const { user } = renderWithApp({ hash: '#/upstream', routes: [refuse, ...sourceRoutes(), ...registry] });
    await pick(user, 'LiteLLM', 'Turn off');
    const dlg = await screen.findByRole('dialog', { name: 'Turn off LiteLLM?' });
    await user.click(within(dlg).getByRole('button', { name: 'Turn off' }));
    expect((await within(dlg).findByRole('alert')).textContent).toBe('catalog sources are set in the catalog admin project, demo');
  });
});
