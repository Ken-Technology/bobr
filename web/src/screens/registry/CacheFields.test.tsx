// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { beforeEach, describe, expect, it, vi } from 'vitest';
import { type ComponentProps, useState } from 'react';
import { act, render, screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { type ApiRequest, setTransport } from '../../api/client';
import type { ApiObject, GroupSpec, Settings } from '../../api/types';
import { baseFixtures } from '../../fixtures/base';
import { type FixtureRoute, fixtureTransport } from '../../fixtures/transport';
import { describeChange } from '../../lib/describeChange';
import { patch } from '../../lib/objects';
import { SessionProvider } from '../../session/session';
import { ObjectEditor } from '../../ui/ObjectEditor';
import { type Inherited, SettingsForm } from './SettingsForm';

const GROUP: ApiObject = {
  project: 'demo', kind: 'group', name: 'support', version: 2, spec: {} as ApiObject['spec'],
  updated_at: '2026-11-20T10:00:00Z', updated_by: 'ana@example.com',
};

// The block the group above sets, as inheritedFor gives it to an operation.
const ABOVE: Inherited = { cache: { value: { response: true, ttl_seconds: 3600, scope: 'project', ignore_fields: ['trace_id'] }, from: 'group support' } };

beforeEach(() => setTransport(fixtureTransport(baseFixtures())));

type Props = ComponentProps<typeof SettingsForm>;

// Harness holds the form's value as a screen would, and records each onChange.
function Harness({ start, seen = [], ...rest }: { start?: Settings; seen?: (Settings | undefined)[] } & Omit<Props, 'value' | 'onChange'>) {
  const [v, setV] = useState<Settings | undefined>(start);
  return (
    <SettingsForm {...rest} value={v} sections={['cache']} onChange={(next) => {
      seen.push(next);
      setV(next);
    }} />
  );
}

// inEditor draws the cache block in a group's editor drawer, so a problem holds Review changes back.
async function inEditor(settings: Settings) {
  const calls: ApiRequest[] = [];
  const echo: FixtureRoute = {
    method: 'PUT', path: /^\/admin\/v1\/objects\/group\/support$/,
    reply: (req) => ({ body: { object: GROUP, change: { id: 0, before: GROUP.spec, after: JSON.parse(req.body!).spec } } }),
  };
  const answer = fixtureTransport([echo, ...baseFixtures()]);
  setTransport((req) => {
    calls.push(req);
    return answer(req);
  });
  const user = userEvent.setup();
  render(
    <SessionProvider>
      <ObjectEditor<GroupSpec> kind="group" noun="group" object={{ ...GROUP, spec: { settings } as unknown as ApiObject['spec'] }} initial={{}}
        onClose={vi.fn()} onSaved={vi.fn()}>
        {(draft, set, ctx) => (
          <SettingsForm value={draft.settings} level="group" sections={['cache']} inherited={{}} admin errorFor={ctx.errorFor}
            stored={ctx.stored?.settings ?? {}} onChange={(s) => set(patch(draft, { settings: s }))} />
        )}
      </ObjectEditor>
    </SessionProvider>,
  );
  await waitFor(() => expect(calls.some((c) => c.path === '/admin/v1/me')).toBe(true));
  await act(async () => {
    await new Promise((r) => setTimeout(r, 0));
  });
  return { user, calls };
}

const where = () => screen.getByRole('combobox', { name: 'Cache settings' }) as HTMLSelectElement;
const sourceOf = (key: string) => document.querySelector(`[data-field="settings.${key}"] .sf-src`)?.textContent;
const errorOf = (key: string) => document.querySelector(`[data-field="settings.${key}"] .field-err`);
const sw = (name: string) => screen.getByRole('switch', { name });
const num = (name: string) => screen.getByRole('spinbutton', { name }) as HTMLInputElement;
const keep = () => screen.getByRole('combobox', { name: 'Keep answers for' }) as HTMLSelectElement;
const howMany = () => screen.getByRole('spinbutton', { name: 'How many' }) as HTMLInputElement;
const unit = () => screen.getByRole('combobox', { name: 'Minutes, hours or days' }) as HTMLSelectElement;
const alert = () => within(document.querySelector('.oe-foot') as HTMLElement).queryByRole('alert')?.textContent;

// said is the review's lines for a change of the group's settings, as describeChange words them, with the
// backticks ChangeLine draws as mono taken out.
const said = (before: Settings, after: Settings) =>
  describeChange('group', { settings: before }, { settings: after }).map((l) => l.replace(/`/g, ''));
const linesNow = () => [...document.querySelectorAll('.oe-lines li')].map((li) => li.textContent);

describe('cache block', () => {
  it('says what the block above sets, and Set here starts from it', async () => {
    const user = userEvent.setup();
    const seen: (Settings | undefined)[] = [];
    render(<Harness start={{ model: 'large-1' }} seen={seen} level="operation" inherited={ABOVE} admin />);
    expect(where().value).toBe('inherit');
    expect(where().selectedOptions[0].textContent)
      .toBe('Inherit (response cache on, kept 1 hour, shared by every tenant, 1 request field ignored, from group support)');
    expect(sourceOf('cache')).toBe('Inherited from group support');
    expect(screen.queryByRole('switch', { name: 'Response cache' })).toBeNull();

    await user.selectOptions(where(), 'set');
    expect(seen.at(-1)).toEqual({ model: 'large-1', cache: { response: true, ttl_seconds: 3600, scope: 'project', ignore_fields: ['trace_id'] } });
    expect(sourceOf('cache')).toBe('Set here, the same as group support');
    expect(sw('Response cache').getAttribute('aria-checked')).toBe('true');
    expect(keep().value).toBe('3600');
    expect(keep().selectedOptions[0].textContent).toBe('1 hour');
    expect((screen.getByRole('combobox', { name: 'Shared by' }) as HTMLSelectElement).value).toBe('project');
    expect(screen.getByRole('button', { name: 'Remove trace_id' })).toBeTruthy();

    // The copy is the form's own: changing it leaves the block above as it was.
    await user.selectOptions(keep(), 'custom');
    await user.selectOptions(unit(), '60');
    expect(seen.at(-1)?.cache?.ttl_seconds).toBe(60);
    expect(sourceOf('cache')).toBe("Set here, instead of group support's");
    expect((ABOVE.cache!.value as { ttl_seconds: number }).ttl_seconds).toBe(3600);
  });

  // The acceptance run: these words assumed the reader knew how bobr stores settings.
  it('says each setting as what happens, with a hint where a word of the trade stays', async () => {
    const user = userEvent.setup();
    render(<Harness start={{}} level="operation" inherited={ABOVE} admin />);
    await user.selectOptions(where(), 'set');
    const text = document.body.textContent!;
    for (const old of ['sets the whole block', 'cache block', 'left out of the key', 'prompt-cache marks', 'over the block']) expect(text).not.toContain(old);
    expect(screen.getByText(/These settings go together: if you set any of them here, none of them comes from the level above\./)).toBeTruthy();
    expect(screen.getByRole('combobox', { name: 'Request fields to ignore' })).toBeTruthy();
    const plan = document.querySelector('[data-field="settings.cache.plan"] .sf-what')!;
    const term = within(plan as HTMLElement).getByText('prompt cache');
    expect(plan.textContent!.replace(term.closest('.term-w')!.textContent!, 'prompt cache'))
      .toBe("Let bobr set up this operation's calls so the vendor reads as much of each prompt as it can from its prompt cache, at a discount.");
    expect(document.getElementById(term.getAttribute('aria-describedby')!)!.textContent)
      .toBe('The vendor keeps the start of recent prompts for a few minutes and bills it at a discount when a new call starts the same way.');
  });

  it('Set here with nothing above starts from an empty block, and Inherit removes it', async () => {
    const user = userEvent.setup();
    const seen: (Settings | undefined)[] = [];
    render(<Harness start={{ model: 'large-1' }} seen={seen} level="group" inherited={{}} admin />);
    expect(where().selectedOptions[0].textContent).toBe('Inherit (not set above, so no response cache)');
    expect(sourceOf('cache')).toBe('Not set: no response cache, prompt-cache plans on auto');
    await user.selectOptions(where(), 'set');
    expect(seen.at(-1)).toEqual({ model: 'large-1', cache: {} });
    await user.click(sw('Response cache'));
    expect(seen.at(-1)).toEqual({ model: 'large-1', cache: { response: true } });
    await user.selectOptions(where(), 'inherit');
    expect(seen.at(-1)).toEqual({ model: 'large-1' });
  });

  it('removes the whole settings once the cache was the only field set', async () => {
    const user = userEvent.setup();
    const seen: (Settings | undefined)[] = [];
    render(<Harness start={{ cache: { response: true } }} seen={seen} level="group" inherited={{}} admin />);
    expect(where().value).toBe('set');
    // The select says Set here; with nothing above, no line under it says it again.
    expect(where().selectedOptions[0].textContent).toBe('Set here');
    expect(sourceOf('cache')).toBeUndefined();
    expect([...document.querySelectorAll('[data-field="settings.cache"] *')].filter((el) => el.children.length === 0 && el.textContent === 'Set here'))
      .toHaveLength(1);
    for (const ref of where().getAttribute('aria-describedby')?.split(' ') ?? []) expect(document.getElementById(ref)).not.toBeNull();
    await user.selectOptions(where(), 'inherit');
    expect(seen.at(-1)).toBeUndefined();
  });

  it('shows record prompt shapes on when unset, and writes false when turned off', async () => {
    const user = userEvent.setup();
    const seen: (Settings | undefined)[] = [];
    render(<Harness start={{ cache: {} }} seen={seen} level="group" inherited={{}} admin />);
    expect(sw('Record prompt shapes').getAttribute('aria-checked')).toBe('true');
    await user.click(sw('Record prompt shapes'));
    expect(seen.at(-1)).toEqual({ cache: { predict: false } });
    expect(sw('Record prompt shapes').getAttribute('aria-checked')).toBe('false');
    await user.click(sw('Record prompt shapes'));
    expect(seen.at(-1)).toEqual({ cache: {} });
  });

  it('writes no default the block did not hold, and keeps one it did', async () => {
    const user = userEvent.setup();
    const seen: (Settings | undefined)[] = [];
    render(<Harness start={{ cache: { response: true, plan: 'auto' } }} seen={seen} level="group" inherited={{}} admin />);
    const scope = screen.getByRole('combobox', { name: 'Shared by' }) as HTMLSelectElement;
    expect(scope.value).toBe('tenant');
    expect([...scope.options].map((o) => o.textContent)).toEqual(['Each tenant apart', 'Every tenant']);
    await user.selectOptions(scope, 'project');
    expect(seen.at(-1)).toEqual({ cache: { response: true, plan: 'auto', scope: 'project' } });
    await user.selectOptions(scope, 'tenant');
    expect(seen.at(-1)).toEqual({ cache: { response: true, plan: 'auto' } });
    const plan = screen.getByRole('combobox', { name: 'Prompt-cache plans' }) as HTMLSelectElement;
    await user.selectOptions(plan, 'off');
    expect(seen.at(-1)).toEqual({ cache: { response: true, plan: 'off' } });
    await user.selectOptions(plan, 'auto');
    expect(seen.at(-1)).toEqual({ cache: { response: true, plan: 'auto' } });
    await user.type(num('Wait to warm the cache'), '500');
    expect(seen.at(-1)).toEqual({ cache: { response: true, plan: 'auto', hold_ms: 500 } });
    await user.click(sw('Share sampled answers'));
    expect(seen.at(-1)).toEqual({ cache: { response: true, plan: 'auto', hold_ms: 500, sampling: true } });
  });

  // The acceptance run: the table offered "7 days", the form asked for seconds. Both offer the same choices now.
  it('offers the choices the Cache table offers, and Custom in minutes, hours or days, and stores seconds', async () => {
    const user = userEvent.setup();
    const seen: (Settings | undefined)[] = [];
    render(<Harness start={{ cache: { response: true } }} seen={seen} level="group" inherited={{}} admin />);
    expect([...keep().options].map((o) => o.textContent)).toEqual(['5 minutes', '1 hour', '1 day', '7 days', '30 days', 'Custom']);
    // Nothing set keeps answers 7 days.
    expect(keep().value).toBe('604800');
    expect(screen.queryByRole('spinbutton', { name: 'How many' })).toBeNull();
    await user.selectOptions(keep(), '86400');
    expect(seen.at(-1)).toEqual({ cache: { response: true, ttl_seconds: 86400 } });

    await user.selectOptions(keep(), 'custom');
    expect(seen.at(-1)).toEqual({ cache: { response: true, ttl_seconds: 86400 } });
    expect([howMany().value, unit().value]).toEqual(['1', '86400']);
    expect([...unit().options].map((o) => o.textContent)).toEqual(['minutes', 'hours', 'days']);
    await user.clear(howMany());
    await user.type(howMany(), '3');
    expect(seen.at(-1)?.cache?.ttl_seconds).toBe(3 * 86400);
    await user.selectOptions(unit(), '3600');
    expect(seen.at(-1)?.cache?.ttl_seconds).toBe(3 * 3600);
    expect(keep().value).toBe('custom');

    // 7 days is the default: a block that did not hold the field does not get it.
    await user.selectOptions(keep(), '604800');
    expect(seen.at(-1)).toEqual({ cache: { response: true } });
    expect(screen.queryByRole('spinbutton', { name: 'How many' })).toBeNull();
  });

  it('opens a stored length that is no choice on Custom, in its largest whole unit', () => {
    const { unmount } = render(<Harness start={{ cache: { ttl_seconds: 7200 } }} level="group" inherited={{}} admin />);
    expect(keep().value).toBe('custom');
    expect([howMany().value, unit().value]).toEqual(['2', '3600']);
    unmount();
    // A stored number of seconds that is no whole minute keeps seconds as its unit.
    render(<Harness start={{ cache: { ttl_seconds: 90 } }} level="group" inherited={{}} admin />);
    expect([howMany().value, unit().value]).toEqual(['90', '1']);
    expect([...unit().options].map((o) => o.textContent)).toEqual(['seconds', 'minutes', 'hours', 'days']);
  });

  it('holds the review while Custom has no number', async () => {
    const { user, calls } = await inEditor({ cache: { response: true, ttl_seconds: 7200 } });
    await user.clear(howMany());
    await user.click(screen.getByRole('button', { name: 'Review changes' }));
    expect(alert()).toBe('Enter how many minutes, hours or days to keep answers for.');
    expect(errorOf('cache.ttl_seconds')?.textContent).toBe('Enter how many minutes, hours or days to keep answers for.');
    expect(howMany().getAttribute('aria-describedby')?.split(' ')).toContain(errorOf('cache.ttl_seconds')!.id);
    expect(document.activeElement).toBe(howMany());
    expect(calls.filter((c) => c.method === 'PUT')).toHaveLength(0);
    await user.type(howMany(), '5');
    await user.click(screen.getByRole('button', { name: 'Review changes' }));
    await screen.findByText(/dry run/);
    expect(linesNow()).toEqual(said({ cache: { response: true, ttl_seconds: 7200 } }, { cache: { response: true, ttl_seconds: 18000 } }));
  });

  it("turns the response cache's own fields off while the response cache is off", async () => {
    const user = userEvent.setup();
    render(<Harness start={{ cache: { plan: 'auto' } }} level="group" inherited={{}} admin />);
    // The fields sit in a disabled fieldset, which turns them off without their own disabled.
    const keepFor = screen.getByRole('combobox', { name: 'Keep answers for' });
    expect(keepFor.matches(':disabled')).toBe(true);
    expect(screen.getByRole('combobox', { name: 'Request fields to ignore' }).matches(':disabled')).toBe(true);
    expect(screen.getByText('Turn on the response cache to set these.')).toBeTruthy();
    // The prompt-cache plan is no field of the response cache: it stays on.
    expect(screen.getByRole('combobox', { name: 'Prompt-cache plans' }).matches(':disabled')).toBe(false);
    await user.click(screen.getByRole('switch', { name: 'Response cache' }));
    expect(keepFor.matches(':disabled')).toBe(false);
    expect(screen.queryByText('Turn on the response cache to set these.')).toBeNull();
  });

  it("keeps the response cache's own fields on while one of them holds the save back, until it is fixed", async () => {
    const { user, calls } = await inEditor({ cache: { response: true } });
    const fieldset = () => document.querySelector('fieldset.cf-resp') as HTMLFieldSetElement;
    await user.type(num('Answers kept per request'), '1');
    await user.click(sw('Response cache'));
    expect(sw('Response cache').getAttribute('aria-checked')).toBe('false');
    // Off, the field that holds the save back stays on, so it can be fixed.
    expect(fieldset().disabled).toBe(false);
    expect(num('Answers kept per request').matches(':disabled')).toBe(false);
    await user.click(screen.getByRole('button', { name: 'Review changes' }));
    expect(errorOf('cache.buckets')?.textContent).toBe('Answers kept per request is 0, which keeps one, or 2 to 20.');
    expect(num('Answers kept per request').matches(':disabled')).toBe(false);
    expect(document.activeElement).toBe(num('Answers kept per request'));
    expect(calls.filter((c) => c.method === 'PUT')).toHaveLength(0);
    // Fixed, the error goes and the fields are off with the response cache again.
    await user.type(num('Answers kept per request'), '3', { initialSelectionStart: 0, initialSelectionEnd: 1 });
    expect(errorOf('cache.buckets')).toBeNull();
    expect(fieldset().disabled).toBe(true);
    expect(num('Answers kept per request').matches(':disabled')).toBe(true);
    expect(screen.getByText('Turn on the response cache to set these.')).toBeTruthy();
  });

  it('turns Keep answers for back on when Review changes finds Custom with no number after the response cache went off', async () => {
    const { user, calls } = await inEditor({ cache: { response: true, ttl_seconds: 7200 } });
    await user.clear(howMany());
    await user.click(sw('Response cache'));
    await user.click(screen.getByRole('button', { name: 'Review changes' }));
    expect(errorOf('cache.ttl_seconds')?.textContent).toBe('Enter how many minutes, hours or days to keep answers for.');
    expect(howMany().matches(':disabled')).toBe(false);
    expect(calls.filter((c) => c.method === 'PUT')).toHaveLength(0);
    await user.type(howMany(), '5');
    expect(errorOf('cache.ttl_seconds')).toBeNull();
    expect(howMany().matches(':disabled')).toBe(true);
  });

  it('draws a stored block with a refused value in a response-cache field on while the response cache is off', async () => {
    await inEditor({ cache: { response: false, buckets: 1 } });
    expect((document.querySelector('fieldset.cf-resp') as HTMLFieldSetElement).disabled).toBe(false);
    expect(num('Answers kept per request').matches(':disabled')).toBe(false);
    expect(screen.getByRole('combobox', { name: 'Request fields to ignore' }).matches(':disabled')).toBe(false);
  });

  it('ignores at most 32 request fields', async () => {
    const user = userEvent.setup();
    const seen: (Settings | undefined)[] = [];
    const fields = Array.from({ length: 31 }, (_, i) => `f${i}`);
    render(<Harness start={{ cache: { response: true, ignore_fields: fields } }} seen={seen} level="group" inherited={{}} admin />);
    const input = screen.getByRole('combobox', { name: 'Request fields to ignore' });
    await user.type(input, 'f31{Enter}');
    expect(seen.at(-1)?.cache?.ignore_fields).toHaveLength(32);
    await user.type(input, 'f32{Enter}');
    expect(seen.at(-1)?.cache?.ignore_fields).toHaveLength(32);
    expect(seen.at(-1)?.cache?.ignore_fields).not.toContain('f32');
  });

  it('refuses one answer kept per request, and holds the review until it is 0 or 2 to 20', async () => {
    const { user, calls } = await inEditor({ cache: { response: true } });
    await user.type(num('Answers kept per request'), '1');
    await user.click(screen.getByRole('button', { name: 'Review changes' }));
    expect(alert()).toBe('Answers kept per request is 0, which keeps one, or 2 to 20.');
    expect(document.activeElement).toBe(num('Answers kept per request'));
    expect(calls.filter((c) => c.method === 'PUT')).toHaveLength(0);
    await user.clear(num('Answers kept per request'));
    await user.type(num('Answers kept per request'), '3');
    await user.click(screen.getByRole('button', { name: 'Review changes' }));
    await screen.findByText(/dry run/);
    expect(linesNow()).toEqual(said({ cache: { response: true } }, { cache: { response: true, buckets: 3 } }));
  });

  it('says every problem at once, each under its field', async () => {
    const { user, calls } = await inEditor({ cache: { response: true } });
    await user.type(num('Answers kept per request'), '1');
    await user.type(num('Wait to warm the cache'), '70000');
    await user.click(screen.getByRole('button', { name: 'Review changes' }));
    expect(alert()).toBe('Answers kept per request is 0, which keeps one, or 2 to 20. 1 more problem to fix.');
    expect(errorOf('cache.buckets')?.textContent).toBe('Answers kept per request is 0, which keeps one, or 2 to 20.');
    expect(errorOf('cache.hold_ms')?.textContent).toBe('Wait to warm the cache is 0 to 60,000 ms.');
    expect(num('Wait to warm the cache').getAttribute('aria-describedby')?.split(' ')).toContain(errorOf('cache.hold_ms')!.id);
    expect(document.activeElement).toBe(num('Answers kept per request'));
    expect(calls.filter((c) => c.method === 'PUT')).toHaveLength(0);
  });

  it('writes no default the stored block did not hold, after a field went to it and back', async () => {
    const { user, calls } = await inEditor({ cache: { response: true } });
    await user.selectOptions(screen.getByRole('combobox', { name: 'Shared by' }), 'project');
    // Each tenant apart is the default: going back to it removes scope, which the stored block never held.
    await user.selectOptions(screen.getByRole('combobox', { name: 'Shared by' }), 'tenant');
    await user.type(num('Answers kept per request'), '3');
    await user.click(screen.getByRole('button', { name: 'Review changes' }));
    await screen.findByText(/dry run/);
    const put = calls.filter((c) => c.method === 'PUT').at(-1)!;
    expect((JSON.parse(put.body!) as { spec: GroupSpec }).spec.settings).toEqual({ cache: { response: true, buckets: 3 } });
  });

  it('holds the review for a field name the key cannot leave out', async () => {
    const { user, calls } = await inEditor({ cache: { response: true } });
    await user.type(screen.getByRole('combobox', { name: 'Request fields to ignore' }), 'trace.id{Enter}');
    await user.click(screen.getByRole('button', { name: 'Review changes' }));
    expect(alert()).toBe('trace.id is not a field name: use 1 to 64 letters, digits, dashes and underscores.');
    expect(calls.filter((c) => c.method === 'PUT')).toHaveLength(0);
  });
});
