// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from 'vitest';
import { cleanup, fireEvent, screen, waitFor, within } from '@testing-library/react';
import { api, type ApiRequest } from '../../api/client';
import type { ApiObject } from '../../api/types';
import { changeSetFixtures } from '../../fixtures/changeSets';
import type { FixtureRoute } from '../../fixtures/transport';
import { renderWithApp } from '../../test/render';
import { type AlertSpec, type AlertStatus, iso } from './alerts';
import { alertActions, dayAfter, editAlert } from './AlertsBulk';
import { fixtures } from './fixtures';

const SETTINGS: FixtureRoute = {
  method: 'GET', path: '/admin/v1/objects/settings',
  reply: () => ({ body: [{ project: 'demo', kind: 'settings', name: 'project', version: 1, updated_at: '2026-12-01T10:00:00Z', updated_by: 'ana@example.com',
    spec: { observability: { channels: { 'ops-hook': { type: 'webhook' }, 'team-slack': { type: 'slack' }, pager: { type: 'webhook' } } } } }] }),
};

function open(hash = '#/alerts') {
  const seen: ApiRequest[] = [];
  const post = changeSetFixtures.find((r) => r.method === 'POST')!;
  const spy: FixtureRoute = { method: 'POST', path: '/admin/v1/change-sets', reply: (req, m) => { seen.push(req); return post.reply(req, m); } };
  const app = renderWithApp({ hash, routes: [spy, ...changeSetFixtures, SETTINGS, ...fixtures] });
  return { ...app, seen };
}

const tick = async (user: ReturnType<typeof open>['user'], ...names: string[]) => {
  for (const n of names) await user.click(await screen.findByRole('checkbox', { name: `Select ${n}` }));
};
const bar = () => screen.getByRole('group', { name: 'Selected alerts' });
interface Write { kind: string; name: string; patch?: unknown; delete?: boolean; expected_version?: number }
const byName = (writes: Write[]) => [...writes].sort((a, b) => a.name.localeCompare(b.name));
const dayOf = (d: Date) => `${d.getFullYear()}-${String(d.getMonth() + 1).padStart(2, '0')}-${String(d.getDate()).padStart(2, '0')}`;

// The alerts fixtures are module-level, so the tests here share them: the ones that write come last, and
// each reads versions from the list it renders.
describe('alerts bulk', () => {
  it('takes Rename for one alert or many', () => {
    const row = (name: string) => ({ name, version: 1, spec: {} }) as AlertStatus;
    const rename = alertActions().find((a) => a.label === 'Rename')!;
    expect(rename.why!([row('support-errors'), row('shop-latency')])).toBeUndefined();
    expect(rename.why!([row('support-errors')])).toBeUndefined();
  });

  it('holds the review until a field changes, and when add and remove name one channel', async () => {
    const { user } = open();
    await tick(user, 'support-errors', 'nightly-traffic');
    await user.click(within(bar()).getByRole('button', { name: 'Edit settings' }));
    const drawer = screen.getByRole('dialog', { name: 'Edit settings · 2 alerts' });
    expect(within(drawer).getByText('Change at least one field.')).toBeTruthy();
    await waitFor(() => expect(within(within(drawer).getByLabelText('Add a channel')).getByRole('option', { name: 'pager' })).toBeTruthy());
    // Remove offers the channels these alerts send to.
    expect(within(within(drawer).getByLabelText('Remove a channel')).getAllByRole('option').map((o) => o.textContent)).toEqual(['Leave as is', 'ops-hook', 'team-slack']);
    await user.selectOptions(within(drawer).getByLabelText('Add a channel'), 'team-slack');
    await user.selectOptions(within(drawer).getByLabelText('Remove a channel'), 'team-slack');
    expect(within(drawer).getByText('Add and remove name the same channel.')).toBeTruthy();
    expect((within(drawer).getByRole('button', { name: 'Review changes' }) as HTMLButtonElement).disabled).toBe(true);
  });

  it('mutes two alerts until a day, with a reason', async () => {
    const { user, seen } = open();
    await tick(user, 'cost-spike', 'shop-latency');
    await user.click(within(bar()).getByRole('button', { name: 'Edit settings' }));
    const drawer = screen.getByRole('dialog', { name: 'Edit settings · 2 alerts' });
    await user.selectOptions(within(drawer).getByLabelText('Mute'), 'until');
    expect(within(drawer).getByText('Pick the day the mute ends.')).toBeTruthy();
    fireEvent.change(within(drawer).getByLabelText('Until'), { target: { value: dayOf(new Date()) } });
    expect(within(drawer).getByText('Pick a day after today.')).toBeTruthy();
    const day = dayOf(new Date(Date.now() + 10 * 86_400_000));
    fireEvent.change(within(drawer).getByLabelText('Until'), { target: { value: day } });
    expect(within(drawer).getByText('Say why they are muted.')).toBeTruthy();
    await user.type(within(drawer).getByLabelText('Why'), 'planned backfill');
    await user.click(within(drawer).getByRole('button', { name: 'Review changes' }));
    const review = await within(drawer).findByRole('list', { name: 'What changes' });
    const until = iso(new Date(`${day}T00:00:00`).getTime());
    const list = await api.get<{ alerts: AlertStatus[] }>('/admin/v1/alerts');
    const version = (name: string) => list.alerts.find((a) => a.name === name)!.version;
    expect(byName(JSON.parse(seen[0].body!).writes)).toEqual([
      { kind: 'alert', name: 'cost-spike', patch: { muted_until: until, mute_reason: 'planned backfill' }, expected_version: version('cost-spike') },
      { kind: 'alert', name: 'shop-latency', patch: { muted_until: until, mute_reason: 'planned backfill' }, expected_version: version('shop-latency') },
    ]);
    // The review says the day picked in the person's time, as the panel does, not the UTC time stored.
    const picked = `${new Date(`${day}T00:00:00`).toLocaleString('en-US', { month: 'short', day: 'numeric' })}, 00:00`;
    const item = (name: string) => within(review).getByText(name).closest('li')!.textContent!;
    expect(item('shop-latency')).toContain(`Mutes it until ${picked}.`);
    expect(item('cost-spike')).toMatch(new RegExp(`Mutes it until ${picked} \\(was until \\w{3} \\d{1,2}, \\d\\d:\\d\\d\\)\\.`));
    expect(review.textContent).not.toMatch(/\d{4}-\d\d-\d\dT/);
  });

  it('unmutes only the muted alert, and removing its last channel sends null', async () => {
    const { user, seen } = open();
    await tick(user, 'cost-spike', 'shop-latency');
    await user.click(within(bar()).getByRole('button', { name: 'Edit settings' }));
    const drawer = screen.getByRole('dialog', { name: 'Edit settings · 2 alerts' });
    await user.selectOptions(within(drawer).getByLabelText('Mute'), 'off');
    await user.selectOptions(within(drawer).getByLabelText('Remove a channel'), 'team-slack');
    await user.click(within(drawer).getByRole('button', { name: 'Review changes' }));
    await within(drawer).findByRole('list', { name: 'What changes' });
    // null removes the key on the server (RFC 7396): cost-spike is no longer muted and sends to no channel.
    expect(byName(JSON.parse(seen[0].body!).writes).map((w) => [w.name, w.patch])).toEqual([
      ['cost-spike', { notify: null, muted_until: null, mute_reason: '' }],
      ['shop-latency', {}], // not muted and not sending to team-slack: left as is
    ]);
    expect(within(drawer).getByText(/Already as asked, left as is/).textContent).toContain('shop-latency');
    expect(within(drawer).getByText('Unmutes it.')).toBeTruthy();
    expect(within(drawer).getByRole('button', { name: 'Apply 1 change' })).toBeTruthy();
  });

  it('a click on a checkbox only ticks; a click on the row still opens its panel', async () => {
    const { user } = open();
    await tick(user, 'shop-latency');
    expect(window.location.hash).toBe('#/alerts');
    expect(within(bar()).getByText('1 selected')).toBeTruthy();
    expect(screen.queryByRole('complementary', { name: 'shop-latency' })).toBeNull();
    await user.click(screen.getByText('Latency p95 is over 4.0 s in the last 10 minutes'));
    expect(window.location.hash).toBe('#/alerts/shop-latency');
    expect(await screen.findByRole('complementary', { name: 'shop-latency' })).toBeTruthy();
  });

  it('refuses a rename to a name in use, in words', async () => {
    const { user } = open();
    await tick(user, 'shop-latency');
    await user.click(within(bar()).getByRole('button', { name: 'Rename' }));
    const drawer = await screen.findByRole('dialog');
    const box = within(drawer).getAllByRole('textbox')[0];
    await user.clear(box);
    await user.type(box, 'support-errors');
    await user.click(within(drawer).getByRole('button', { name: 'Review changes' }));
    expect((await within(drawer).findByRole('alert')).textContent).toContain('alert support-errors already exists');
  });

  it('says there are no channels only once the settings are read', async () => {
    const answer = (reply: FixtureRoute['reply']) => {
      const { user } = renderWithApp({ hash: '#/alerts', routes: [{ method: 'GET', path: '/admin/v1/objects/settings', reply }, ...changeSetFixtures, ...fixtures] });
      return user;
    };
    const drawerOf = async (user: ReturnType<typeof answer>) => {
      await tick(user, 'shop-latency');
      await user.click(within(bar()).getByRole('button', { name: 'Edit settings' }));
      return screen.getByRole('dialog', { name: 'Edit settings · shop-latency' });
    };

    // Still reading: no hint yet.
    let user = answer(() => new Promise(() => {}));
    let drawer = await drawerOf(user);
    expect(within(drawer).queryByText(/No channels yet/)).toBeNull();
    cleanup();

    // Read, and none.
    user = answer(() => ({ body: [{ project: 'demo', kind: 'settings', name: 'project', version: 1, updated_at: '2026-12-01T10:00:00Z', updated_by: 'ana@example.com', spec: {} }] }));
    drawer = await drawerOf(user);
    expect(await within(drawer).findByText(/No channels yet/)).toBeTruthy();
    cleanup();

    // Not read: says so.
    user = answer(() => ({ status: 500, body: { error: { code: 'internal', message: 'the database is down' } } }));
    drawer = await drawerOf(user);
    expect(await within(drawer).findByText(/Could not read the channels/)).toBeTruthy();
    expect(within(drawer).queryByText(/No channels yet/)).toBeNull();
  });

  it('adds a channel and sets the severity on two alerts, as one change set', async () => {
    const { user, seen } = open();
    await tick(user, 'support-errors', 'shop-latency');
    expect(within(bar()).getByText('2 selected')).toBeTruthy();
    await user.click(within(bar()).getByRole('button', { name: 'Edit settings' }));
    const drawer = screen.getByRole('dialog', { name: 'Edit settings · 2 alerts' });
    await waitFor(() => expect(within(within(drawer).getByLabelText('Add a channel')).getByRole('option', { name: 'team-slack' })).toBeTruthy());
    await user.selectOptions(within(drawer).getByLabelText('Add a channel'), 'team-slack');
    await user.selectOptions(within(drawer).getByLabelText('Severity'), 'critical');
    await user.click(within(drawer).getByRole('button', { name: 'Review changes' }));
    const review = await within(drawer).findByRole('list', { name: 'What changes' });
    expect(within(review).getByText('support-errors')).toBeTruthy();
    const writes = byName(JSON.parse(seen[0].body!).writes);
    expect(writes.map((w) => w.patch)).toEqual([
      { notify: ['ops-hook', 'team-slack'], severity: 'critical' }, // shop-latency was a warning
      { notify: ['ops-hook', 'team-slack'] }, // support-errors is already critical
    ]);
    await user.click(within(drawer).getByRole('button', { name: 'Apply 2 changes' }));
    const done = await screen.findByText(/^Edited 2 alerts\./);
    expect(done.closest('[role="status"]')!.textContent).toContain('One entry in history.');
    const shop = await api.get<ApiObject>('/admin/v1/objects/alert/shop-latency');
    expect((shop.spec as unknown as AlertSpec).severity).toBe('critical');
    expect((shop.spec as unknown as AlertSpec).notify).toEqual(['ops-hook', 'team-slack']);
  });

  it('renames one alert, and the list and its open panel show the new name', async () => {
    const { user } = open('#/alerts/nightly-traffic');
    await screen.findByRole('complementary', { name: 'nightly-traffic' });
    await tick(user, 'nightly-traffic');
    await user.click(within(bar()).getByRole('button', { name: 'Rename' }));
    const drawer = await screen.findByRole('dialog');
    const box = within(drawer).getAllByRole('textbox')[0];
    await user.clear(box);
    await user.type(box, 'nightly-calls');
    await user.click(within(drawer).getByRole('button', { name: 'Review changes' }));
    await user.click(await within(drawer).findByRole('button', { name: 'Apply 1 change' }));
    expect(await screen.findByRole('link', { name: 'nightly-calls' })).toBeTruthy();
    expect(screen.queryByRole('link', { name: 'nightly-traffic' })).toBeNull();
    expect(window.location.hash).toBe('#/alerts/nightly-calls');
    expect(await screen.findByRole('complementary', { name: 'nightly-calls' })).toBeTruthy();
  });

  it('deletes two alerts as one change set', async () => {
    const { user, seen } = open();
    await tick(user, 'old-check', 'cost-spike');
    await user.click(within(bar()).getByRole('button', { name: 'Delete' }));
    const drawer = screen.getByRole('dialog', { name: 'Delete · 2 alerts' });
    await user.click(within(drawer).getByRole('button', { name: 'Review changes' }));
    const apply = await within(drawer).findByRole('button', { name: 'Delete 2 alerts' });
    expect(apply.className).toContain('danger');
    expect(byName(JSON.parse(seen[0].body!).writes).map((w) => [w.name, w.delete])).toEqual([['cost-spike', true], ['old-check', true]]);
    await user.click(apply);
    expect(await screen.findByText(/^Deleted 2 alerts\./)).toBeTruthy();
    await waitFor(() => expect(screen.queryByRole('link', { name: 'old-check' })).toBeNull());
    expect(screen.queryByRole('link', { name: 'cost-spike' })).toBeNull();
  });
});

const SPEC: AlertSpec = { measure: 'errors', window: '5m', condition: { op: '>', value: 3 }, notify: ['ops-hook'] };
const NOW = new Date('2026-12-15T12:00:00Z');

describe('editAlert', () => {
  it('adds and removes a channel, and drops notify when none is left', () => {
    expect(editAlert(SPEC, { add: 'pager' }, NOW).notify).toEqual(['ops-hook', 'pager']);
    expect(editAlert(SPEC, { add: 'ops-hook' }, NOW)).toEqual(SPEC);
    expect(editAlert(SPEC, { remove: 'ops-hook' }, NOW).notify).toBeUndefined();
    expect(editAlert(SPEC, { remove: 'ops-hook', add: 'pager' }, NOW).notify).toEqual(['pager']);
  });

  it('sets the severity only when it changes; absent means warning', () => {
    expect(editAlert(SPEC, { severity: 'warning' }, NOW)).toEqual(SPEC);
    expect(editAlert(SPEC, { severity: 'critical' }, NOW).severity).toBe('critical');
  });

  it('mutes, and unmutes only a muted alert', () => {
    expect(editAlert(SPEC, { mute: { until: '2026-12-20T00:00:00Z', reason: 'backfill' } }, NOW)).toEqual({ ...SPEC, muted_until: '2026-12-20T00:00:00Z', mute_reason: 'backfill' });
    expect(editAlert(SPEC, { mute: 'off' }, NOW)).toEqual(SPEC);
    const muted = { ...SPEC, muted_until: '2026-12-20T00:00:00Z', mute_reason: 'backfill' };
    expect(editAlert(muted, { mute: 'off' }, NOW)).toEqual({ ...SPEC, muted_until: null, mute_reason: '' });
  });

  it('turns an alert on or off only when it is not so already', () => {
    expect(editAlert(SPEC, { on: true }, NOW)).toEqual(SPEC);
    expect(editAlert(SPEC, { on: false }, NOW).disabled).toBe(true);
    expect(editAlert({ ...SPEC, disabled: true }, { on: true }, NOW).disabled).toBe(false);
  });
});

describe('dayAfter', () => {
  it('is the next day on the calendar, also on a day the clocks change', () => {
    // The tests run on Node, which reads TZ again when it is set.
    const env = (globalThis as unknown as { process: { env: Record<string, string | undefined> } }).process.env;
    const tz = env.TZ;
    env.TZ = 'Europe/Berlin';
    try {
      expect(dayAfter(new Date('2026-12-15T12:00:00Z'))).toBe('2026-12-16');
      // 00:30 on 25 October 2026 in Berlin: the clocks go back at 03:00, so that day has 25 hours.
      expect(dayAfter(new Date('2026-10-24T22:30:00Z'))).toBe('2026-10-26');
      // 23:30 on 28 March 2026, the night the clocks go forward: 29 March has 23 hours.
      expect(dayAfter(new Date('2026-03-28T22:30:00Z'))).toBe('2026-03-29');
    } finally {
      if (tz === undefined) delete env.TZ;
      else env.TZ = tz;
    }
  });
});
