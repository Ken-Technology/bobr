// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from 'vitest';
import { cleanup, screen, waitFor, within } from '@testing-library/react';
import type { UserEvent } from '@testing-library/user-event';
import type { ApiRequest } from '../../api/client';
import type { components } from '../../api/schema';
import type { ApiObject } from '../../api/types';
import type { FixtureRoute } from '../../fixtures/transport';
import { renderWithApp } from '../../test/render';
import { formFixtures } from './fixtures.form';
import { firstReport } from './fixtures.run';

type S = components['schemas'];
type Spec = S['ExperimentSpec'];
type Reply = { status?: number; body?: unknown } | Promise<{ status?: number; body?: unknown }>;

const NAME = 'hello-b';
const OP = 'demo.hello';
const AT = '2026-12-11T10:00:00Z';
const SLOW = { timeout: 3000 };

const signedInAs = (role: 'read' | 'change' | 'admin', kind: 'user' | 'key' = 'user'): FixtureRoute => ({
  method: 'GET', path: '/admin/v1/me',
  reply: () => ({ body: { project: 'demo', name: kind === 'user' ? 'bo@example.com' : 'deploy-bot', kind, role } }),
});

interface World {
  variants?: string[];
  spec?: Partial<Spec>;
  // start answers the start route in place of the world's own answer; dry says it is a dry run.
  start?(req: ApiRequest, dry: boolean, own: () => Reply): Reply;
  plan?(req: ApiRequest): Reply;
}

// world is one draft, hello-b on demo.hello, whose start route answers as the server does: a dry run says what it
// would write, a start writes it, and from then on the experiment runs its phase 1 at the weights sent.
function world(o: World = {}): FixtureRoute[] {
  const variants = (o.variants ?? ['default', 'b']).map((name, i) => ({ name, weight: i === 0 ? 100 : 0 }));
  const op: ApiObject = {
    project: 'demo', kind: 'operation', name: OP, version: 3, spec: { type: 'chat', variants } as never, updated_at: AT, updated_by: 'ana@example.com',
  };
  const spec: Spec = { operation: OP, control: 'default', primary: { metric: 'cost_per_call' }, mde: 0.05, ...o.spec };
  let started: Record<string, number> | null = null;
  const detail = (): S['ExperimentDetail'] => (started
    ? {
      name: NAME, version: 2, spec: { ...spec, state: 'running', started_at: AT }, events: [],
      phases: [{
        number: 1, start: AT, change_id: 501, weights: started, arms: Object.keys(started).filter((v) => started![v] > 0),
        variants: variants.map((v) => ({ ...v, weight: started![v.name] ?? v.weight })),
      }],
    }
    : { name: NAME, version: 1, spec, phases: [], events: [] });
  const own = (req: ApiRequest, dry: boolean) => {
    const weights = (JSON.parse(req.body ?? '{}') as { weights?: Record<string, number> }).weights ?? {};
    const after = variants.map((v) => ({ ...v, weight: weights[v.name] ?? v.weight }));
    const changes = [
      { id: dry ? 0 : 601, project: 'demo', kind: 'operation', name: OP, version: 4, before: { type: 'chat', variants }, after: { type: 'chat', variants: after } },
      { id: dry ? 0 : 602, project: 'demo', kind: 'experiment', name: NAME, version: 2, before: spec, after: { ...spec, state: 'running', started_at: AT } },
    ];
    if (!dry) started = weights;
    return { body: { objects: [], changes } };
  };
  return [
    { method: 'GET', path: `/admin/v1/experiments/${NAME}`, reply: () => ({ body: detail() }) },
    {
      method: 'GET', path: `/admin/v1/experiments/${NAME}/report`,
      reply: () => (started ? { body: firstReport(detail()) } : { status: 404, body: { error: { code: 'not_found', message: `experiment ${NAME} has not started` } } }),
    },
    {
      method: 'POST', path: `/admin/v1/experiments/${NAME}/start`,
      reply: (req) => {
        const dry = req.query.get('dry_run') === 'true';
        return o.start ? o.start(req, dry, () => own(req, dry)) : own(req, dry);
      },
    },
    { method: 'GET', path: '/admin/v1/objects/operation', reply: () => ({ body: [op] }) },
    {
      method: 'GET', path: `/admin/v1/objects/experiment/${NAME}`,
      reply: () => ({ body: { project: 'demo', kind: 'experiment', name: NAME, version: detail().version, spec: detail().spec } }),
    },
    {
      method: 'GET', path: `/admin/v1/operations/${OP}/plan`,
      reply: (req) => (o.plan ? o.plan(req)
        : { status: 400, body: { error: { code: 'invalid', message: 'not enough data: 0 units since 2026-11-28T10:00:00Z; the planner needs at least 2' } } }),
    },
    ...formFixtures,
  ];
}

const open = (routes: FixtureRoute[], who: FixtureRoute = signedInAs('change')) => renderWithApp({ routes: [who, ...routes], hash: `#/experiments/${NAME}` });

const starts = (calls: ApiRequest[]) => calls.filter((c) => c.method === 'POST' && c.path === `/admin/v1/experiments/${NAME}/start`);
const plans = (calls: ApiRequest[]) => calls.filter((c) => c.method === 'GET' && c.path.endsWith('/plan'));
const header = async () => (await screen.findByRole('heading', { level: 1, name: NAME })).closest('header') as HTMLElement;
const button = (in_: HTMLElement, name: string) => within(in_).getByRole('button', { name }) as HTMLButtonElement;

// openStart clicks Start, the draft's one filled button, and waits for the shares.
async function openStart(user: UserEvent): Promise<HTMLElement> {
  await user.click(await screen.findByRole('button', { name: 'Start' }));
  const dialog = await screen.findByRole('dialog', { name: `Start ${NAME}` });
  await within(dialog).findByRole('spinbutton', { name: 'default share' });
  return dialog;
}

async function setShare(user: UserEvent, dialog: HTMLElement, variant: string, n: number) {
  const f = within(dialog).getByRole('spinbutton', { name: `${variant} share` });
  await user.clear(f);
  await user.type(f, String(n));
}

async function review(user: UserEvent, dialog: HTMLElement) {
  await user.click(button(dialog, 'Review'));
  await within(dialog).findByLabelText('Note (optional)');
}

const textOf = (el: HTMLElement) => el.textContent ?? '';

describe('start a draft', () => {
  it('a draft offers Start to the change role and not to a reader', async () => {
    open(world(), signedInAs('change', 'key'));
    const h = await header();
    // One Start: the empty state's, filled. The header keeps Edit alone.
    const box = (await screen.findByText('Not started yet')).closest('.empty') as HTMLElement;
    expect(button(box, 'Start').className).toContain('pri');
    expect(within(h).getAllByRole('button').map((b) => b.textContent)).toEqual(['Edit']);
    expect(screen.getAllByRole('button', { name: 'Start' })).toHaveLength(1);
    expect(document.body.textContent).toContain(`Start sends ${OP}'s live calls to its variants at the shares you pick. Until then nothing changes for users.`);
    expect(document.body.textContent).not.toMatch(/bobr ab start|terminal/);
    cleanup();

    open(world(), signedInAs('read', 'key'));
    expect(await screen.findByText('Not started yet')).toBeTruthy();
    expect(screen.queryByRole('button', { name: 'Start' })).toBeNull();
    expect(document.body.textContent).toContain(
      `Starting it sends ${OP}'s live calls to its variants at the shares picked then. Until then nothing changes for users. A person with the change role starts it here.`,
    );
    expect(document.body.textContent).not.toMatch(/bobr ab start|you pick/);
  });

  it('Start opens the panel at an even split', async () => {
    const { user } = open(world());
    await user.click(await screen.findByRole('button', { name: 'Start' }));
    const dialog = await screen.findByRole('dialog', { name: `Start ${NAME}` });
    expect(textOf(dialog)).toContain(`Starting sends ${OP}'s live calls to its variants at these shares. Each unit keeps its variant for the whole test.`);
    // It starts from an even split.
    expect((await within(dialog).findByRole('spinbutton', { name: 'default share' }) as HTMLInputElement).value).toBe('50');
    expect((within(dialog).getByRole('spinbutton', { name: 'b share' }) as HTMLInputElement).value).toBe('50');
  });

  it('is a sheet: Cancel and Review in its bar, then Back and Start', async () => {
    const { user } = open(world());
    const dialog = await openStart(user);
    expect(dialog.classList.contains('sht')).toBe(true);
    // The shares are a section of the sheet, and what starting does is its hint.
    expect(within(dialog).getByRole('heading', { level: 3, name: 'Traffic shares' })).toBeTruthy();
    const bar = dialog.querySelector('.ph-acts') as HTMLElement;
    expect(within(bar).getAllByRole('button').map((b) => b.textContent)).toEqual(['Cancel', 'Review']);
    await user.click(within(bar).getByRole('button', { name: 'Review' }));
    await waitFor(() => expect(within(bar).getAllByRole('button').map((b) => b.textContent)).toEqual(['Back', 'Start']));
    // Nothing started, so nothing is said yet.
    expect(screen.queryByText(/^Started the experiment/)).toBeNull();
  });

  it("Review sends every variant's weight with dry_run and no note", async () => {
    let release!: () => void;
    const held = new Promise<void>((r) => {
      release = r;
    });
    const { calls, user } = open(world({
      variants: ['default', 'b', 'c'],
      start: async (_req, dry, own) => {
        if (dry) await held;
        return own();
      },
    }));
    const dialog = await openStart(user);
    await setShare(user, dialog, 'default', 50);
    await setShare(user, dialog, 'b', 50);
    await setShare(user, dialog, 'c', 0);
    await user.click(button(dialog, 'Review'));
    await waitFor(() => expect(starts(calls)).toHaveLength(1));
    // While bobr checks, Review waits for it.
    expect(button(dialog, 'Review').getAttribute('aria-disabled')).toBe('true');
    expect(document.activeElement).toBe(button(dialog, 'Review'));
    await user.click(button(dialog, 'Review'));
    expect(starts(calls)).toHaveLength(1);
    release();
    await within(dialog).findByLabelText('Note (optional)');
    const [sent] = starts(calls);
    expect(JSON.parse(sent.body!)).toEqual({ weights: { default: 50, b: 50, c: 0 } });
    expect(sent.query.get('dry_run')).toBe('true');
    expect(sent.headers['X-Bobr-Reason']).toBeUndefined();
  });

  it("a 409 from the dry run comes back to the shares with the server's message", async () => {
    const message = `running: experiment hello-a already runs on operation ${OP}`;
    const { calls, user } = open(world({ start: () => ({ status: 409, body: { error: { code: 'conflict', message } } }) }));
    const dialog = await openStart(user);
    await user.click(button(dialog, 'Review'));
    expect((await within(dialog).findByRole('alert')).textContent).toBe(message);
    expect(starts(calls)).toHaveLength(1);
    // Still on the shares, with Review.
    expect(within(dialog).getByRole('spinbutton', { name: 'b share' })).toBeTruthy();
    expect(button(dialog, 'Review')).toBeTruthy();
    expect(within(dialog).queryByLabelText('Note (optional)')).toBeNull();
    // A change to the shares clears it.
    await setShare(user, dialog, 'b', 40);
    expect(within(dialog).queryByRole('alert')).toBeNull();
  });

  it("a required eval gate's refusal lists the failed checks", async () => {
    const checks = [{ name: 'eval_gate demo.hello/b', ok: false, message: 'no passing eval of b' }, { name: 'eval_gate demo.hello/default', ok: true }];
    const { user } = open(world({
      start: () => ({ status: 409, body: { error: { code: 'check_failed', message: 'eval gate: b has no passing eval', checks } } }),
    }));
    const dialog = await openStart(user);
    await user.click(button(dialog, 'Review'));
    const alert = await within(dialog).findByRole('alert');
    expect(alert.textContent).toContain('eval gate: b has no passing eval');
    expect(alert.textContent).toContain('eval_gate demo.hello/b: no passing eval of b');
    expect(alert.textContent).not.toContain('demo.hello/default');
    // A refusal stays in the sheet and says no toast.
    expect(screen.queryByText(/^Started the experiment/)).toBeNull();
  });

  it('the control at 0% is a problem before any request', async () => {
    const { calls, user } = open(world());
    const dialog = await openStart(user);
    await setShare(user, dialog, 'default', 0);
    await setShare(user, dialog, 'b', 100);
    await user.click(button(dialog, 'Review'));
    expect((await within(dialog).findByRole('alert')).textContent).toBe('The control needs traffic: every other variant is measured against it.');

    await setShare(user, dialog, 'default', 100);
    await setShare(user, dialog, 'b', 0);
    await user.click(button(dialog, 'Review'));
    expect((await within(dialog).findByRole('alert')).textContent).toBe('Give at least one variant other than default some traffic.');

    await setShare(user, dialog, 'b', 10);
    await user.click(button(dialog, 'Review'));
    expect((await within(dialog).findByRole('alert')).textContent).toBe('Make the shares add up to 100%.');
    expect(starts(calls)).toEqual([]);
  });

  it('the review says the split in words', async () => {
    const { user } = open(world({ variants: ['default', 'b', 'c'], spec: { guardrails: [{ metric: 'error_rate', max_worse: 0.01 }] } }));
    const dialog = await openStart(user);
    await setShare(user, dialog, 'default', 50);
    await setShare(user, dialog, 'b', 50);
    await setShare(user, dialog, 'c', 0);
    await review(user, dialog);
    const lines = [...dialog.querySelectorAll('.exs-words p')].map((p) => p.textContent);
    expect(lines).toEqual([
      `From now, of ${OP}'s units, 50% get default and 50% get b, and none get c.`,
      'Phase 1 starts. It decides on cost per call: lower is better.',
      "If a guardrail breaks, bobr sets that variant's share to 0 and stops the test.",
    ]);
    const objects = [...dialog.querySelectorAll('.exs-changes > li')];
    expect(objects.map((li) => li.querySelector('.exs-obj')!.textContent)).toEqual([`operation ${OP}`, `experiment ${NAME}`]);
    expect([...objects[0].querySelectorAll('li')].map((li) => li.textContent)).toEqual(['Weight of default: 100 to 50', 'Weight of b: 0 to 50']);
    const exp = [...objects[1].querySelectorAll('li')].map((li) => li.textContent);
    expect(exp[0]).toBe('State: draft to running');
    expect(exp[1]).toMatch(/^Started: set to \w+ \d+, \d\d:\d\d$/);
    expect(exp).toHaveLength(2);
    expect(within(dialog).getByLabelText('Note (optional)')).toBe(document.activeElement);
    // Back finds the shares as they were, with the focus on Review, not on the page.
    await user.click(button(dialog, 'Back'));
    expect((within(dialog).getByRole('spinbutton', { name: 'c share' }) as HTMLInputElement).value).toBe('0');
    expect(document.activeElement).toBe(button(dialog, 'Review'));
  });

  it('the review says when nothing stops it by itself', async () => {
    const { user } = open(world({ spec: { unit: 'tenant', auto_stop: false, guardrails: [{ metric: 'error_rate', max_worse: 0.01 }] } }));
    const dialog = await openStart(user);
    expect(textOf(dialog)).toContain('Each tenant keeps its variant for the whole test.');
    await review(user, dialog);
    const lines = [...dialog.querySelectorAll('.exs-words p')].map((p) => p.textContent);
    expect(lines[0]).toBe(`From now, of ${OP}'s tenants, 50% get default and 50% get b.`);
    expect(lines[2]).toBe('If a guardrail breaks, the report says so, and the test goes on: stopping by itself is off.');
  });

  it('Start sends the same weights without dry_run, a 0 share too, and reloads the page', async () => {
    // The server keeps the old weight of a variant a start leaves out: c's 0 must be sent, or c keeps its traffic.
    const { calls, user } = open(world({ variants: ['default', 'b', 'c'] }));
    const dialog = await openStart(user);
    await setShare(user, dialog, 'default', 50);
    await setShare(user, dialog, 'b', 50);
    await setShare(user, dialog, 'c', 0);
    await review(user, dialog);
    await user.type(within(dialog).getByLabelText('Note (optional)'), 'first canary');
    await user.click(button(dialog, 'Start'));
    await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull());
    const [dry, real] = starts(calls);
    expect(real.query.has('dry_run')).toBe(false);
    expect(real.body).toBe(dry.body);
    expect(JSON.parse(real.body!)).toEqual({ weights: { default: 50, b: 50, c: 0 } });
    expect(real.headers['X-Bobr-Reason']).toBe('first canary');
    // The page reads it again: it runs its phase 1, and Start is gone.
    expect(await screen.findByText((_, el) => !!el?.matches('.hdr-facts .chip') && /^Phase 1 /.test(el.textContent ?? ''))).toBeTruthy();
    expect(screen.queryByText('Not started yet')).toBeNull();
    expect(within(await header()).getAllByRole('button').map((b) => b.textContent)).toEqual(['Edit', 'Ramp', 'Stop', 'Conclude']);
    expect(await screen.findByText(`Started the experiment ${NAME}.`)).toBeTruthy();
  });

  it('warnings show before the panel closes', async () => {
    const warnings = [{ name: 'eval_gate demo.hello/b', ok: false, advisory: true, message: 'b has no passing eval on suite demo-suite' }];
    const { user } = open(world({
      start: (_req, dry, own) => (dry ? own() : Promise.resolve(own()).then((r) => ({ ...r, body: { ...(r.body as object), warnings } }))),
    }));
    const dialog = await openStart(user);
    await review(user, dialog);
    await user.type(within(dialog).getByLabelText('Note (optional)'), 'canary');
    await user.click(button(dialog, 'Start'));
    expect(await within(dialog).findByText('Warning: b has no passing eval on suite demo-suite')).toBeTruthy();
    expect(screen.getByRole('dialog', { name: `Start ${NAME}` })).toBe(dialog);
    // The start was applied: the toast says so while the warnings stay until Done.
    expect(screen.getByText(`Started the experiment ${NAME}.`)).toBeTruthy();
    // Start is gone: Done is the sheet's one button, and has the focus.
    expect((dialog.querySelector('.ph-acts') as HTMLElement).textContent).toBe('Done');
    expect(document.activeElement).toBe(button(dialog, 'Done'));
    await user.click(button(dialog, 'Done'));
    await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull());
    expect(await screen.findByText((_, el) => !!el?.matches('.hdr-facts .chip') && /^Phase 1 /.test(el.textContent ?? ''))).toBeTruthy();
  });

  it('a change key must say who it acts for', async () => {
    const { calls, user } = open(world(), signedInAs('change', 'key'));
    const dialog = await openStart(user);
    await review(user, dialog);
    expect(starts(calls)[0].headers['X-Bobr-On-Behalf-Of']).toBe('Checked from the app');
    await user.type(within(dialog).getByLabelText('Note (optional)'), 'canary');
    await user.click(button(dialog, 'Start'));
    expect(textOf(dialog)).toContain('Name the person or issue this change is for: a change key has to.');
    expect(starts(calls)).toHaveLength(1);
    await user.type(within(dialog).getByLabelText('On behalf of'), 'OPS-142');
    await user.click(button(dialog, 'Start'));
    await waitFor(() => expect(starts(calls)).toHaveLength(2));
    expect(starts(calls)[1].headers['X-Bobr-On-Behalf-Of']).toBe('OPS-142');
  });

  it('the plan line uses twice the smallest share', async () => {
    const plan = (req: ApiRequest) => ({
      body: {
        operation: OP, metric: 'cost_per_call', mde: 0.05, alpha: 0.05, power: 0.8, share: Number(req.query.get('share')),
        since: '2026-11-27T10:00:00Z', units: 8400, baseline: 0.004, unit_variance: 0.00002, units_per_day: 600,
        units_per_arm: { fixed: 3100, sequential: 4200 }, days: 9, days_fixed: 7,
      } satisfies S['Plan'],
    });
    const { calls, user } = open(world({ plan }));
    const dialog = await openStart(user);
    expect(await within(dialog).findByText('At these shares: about 4,200 units per variant, about 9 days.', undefined, SLOW)).toBeTruthy();
    expect(plans(calls).at(-1)!.query.get('share')).toBe('1');
    await setShare(user, dialog, 'default', 90);
    await setShare(user, dialog, 'b', 10);
    await waitFor(() => expect(plans(calls).at(-1)!.query.get('share')).toBe('0.2'), SLOW);
    expect(plans(calls).at(-1)!.query.get('metric')).toBe('cost_per_call');
    expect(plans(calls).at(-1)!.query.get('mde')).toBe('0.05');
    cleanup();

    // Read once at a set size, the plan says the fixed numbers.
    const fixed = open(world({ plan, spec: { mode: 'fixed', planned_units: 3000 } }));
    const d2 = await openStart(fixed.user);
    expect(await within(d2).findByText('At these shares: about 3,100 units per variant, about 7 days.', undefined, SLOW)).toBeTruthy();
  });

  it('with no mde the plan is for a 5% change and points to Edit, which opens the form', async () => {
    const plan = () => ({
      body: {
        operation: OP, metric: 'cost_per_call', mde: 0.05, alpha: 0.05, power: 0.8, share: 1,
        since: '2026-11-27T10:00:00Z', units: 8400, baseline: 0.004, unit_variance: 0.00002, units_per_day: 600,
        units_per_arm: { fixed: 3100, sequential: 4200 }, days: 9, days_fixed: 7,
      } satisfies S['Plan'],
    });
    const { user, calls } = open(world({ plan, spec: { mde: undefined } }));
    const dialog = await openStart(user);
    const line = await within(dialog).findByText(/^To see a 5% change at these shares: about 4,200 units per variant, about 9 days\./, undefined, SLOW);
    expect(line.textContent).toContain('The experiment sets no smallest change worth seeing.');
    expect(plans(calls).at(-1)!.query.get('mde')).toBe('0.05');
    await setShare(user, dialog, 'default', 70);
    await setShare(user, dialog, 'b', 30);
    await user.click(button(dialog, 'Edit'));
    const form = await screen.findByRole('dialog', { name: `experiment ${NAME}` });
    await within(form).findByRole('radiogroup', { name: 'Control' });
    // Closing the form brings the Start panel back with the shares kept, and the focus in it.
    await user.click(within(form).getByRole('button', { name: 'Cancel' }));
    const back = await screen.findByRole('dialog', { name: `Start ${NAME}` });
    expect((within(back).getByRole('spinbutton', { name: 'b share' }) as HTMLInputElement).value).toBe('30');
    expect(back.contains(document.activeElement)).toBe(true);
    // Closing Start gives the focus back to the Start that opened it.
    await user.keyboard('{Escape}');
    await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull());
    expect(document.activeElement).toBe(screen.getByRole('button', { name: 'Start' }));
  });

  it('an outcome primary or a failed plan shows no plan line', async () => {
    const { calls, user } = open(world({ spec: { primary: { metric: 'outcome:reply' } } }));
    const dialog = await openStart(user);
    await new Promise((r) => setTimeout(r, 700));
    expect(plans(calls)).toEqual([]);
    expect(dialog.querySelector('.exs-plan')).toBeNull();
    cleanup();

    const failed = open(world({ plan: () => ({ status: 503, body: { error: { code: 'unavailable', message: 'the plan query ran past its 60-second limit; try again later' } } }) }));
    const d2 = await openStart(failed.user);
    await waitFor(() => expect(plans(failed.calls).length).toBeGreaterThan(0), SLOW);
    await new Promise((r) => setTimeout(r, 50));
    expect(d2.querySelector('.exs-plan')).toBeNull();
  });

  it('too few calls to plan is a quiet line with the date in words', async () => {
    const { user } = open(world());
    const dialog = await openStart(user);
    const line = await within(dialog).findByText(/^No calls since /, {}, SLOW);
    expect(line.textContent).toBe(`No calls since Nov 28 to plan from. The plan shows once ${OP} has calls.`);
    expect(line.className).toBe('exs-plan quiet');
  });
});
