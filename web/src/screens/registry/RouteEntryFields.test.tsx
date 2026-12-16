// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from 'vitest';
import { type ReactElement, useState } from 'react';
import { cleanup, render, screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { setTransport } from '../../api/client';
import type { ApiObject, ModelSpec, RouteVendor } from '../../api/types';
import { baseFixtures } from '../../fixtures/base';
import { fixtureTransport } from '../../fixtures/transport';
import { entryFieldProblems, RouteEntryFields } from './RouteEntryFields';

const rateLimit = (name: string, at: 'entry' | 'call'): ApiObject => ({
  project: 'demo', kind: 'rate_limit', name, version: 1,
  spec: { mode: 'enforce', rpm: 60, at } as unknown as ApiObject['spec'],
  updated_at: '2026-11-20T10:00:00Z', updated_by: 'ana@example.com',
});

// per-tenant-entry counts tries at an entry; per-tenant counts calls, so no entry can name it.
function serve() {
  setTransport(fixtureTransport([
    { method: 'GET', path: '/admin/v1/objects/rate_limit', reply: () => ({ body: [rateLimit('per-tenant-entry', 'entry'), rateLimit('per-tenant', 'call')] }) },
    ...baseFixtures(),
  ]));
}

function Harness({ start, seen, types, pooled }: { start: RouteVendor; seen: RouteVendor[]; types?: string[]; pooled?: boolean }): ReactElement {
  const [v, setV] = useState(start);
  return <RouteEntryFields entry={v} at="route.0.vendors.0" types={types} pooled={pooled} set={(next) => { seen.push(next); setV(next); }} />;
}

function draw(start: RouteVendor, o: { types?: string[]; pooled?: boolean } = { types: ['chat'] }) {
  serve();
  const seen: RouteVendor[] = [];
  const user = userEvent.setup();
  render(<Harness start={start} seen={seen} {...o} />);
  return { user, last: () => seen.at(-1)! };
}

const spin = (name: string) => screen.getByRole('spinbutton', { name }) as HTMLInputElement;
const select = (name: string) => screen.getByRole('combobox', { name }) as HTMLSelectElement;
const toggle = (name: string) => screen.getByRole('switch', { name }) as HTMLButtonElement;
const A: RouteVendor = { vendor: 'fake-a', vendor_model: 'a-large' };
const RETRYING: RouteVendor = { ...A, on: { timeout: 'retry' } };

describe('route entry fields', () => {
  it('writes the stream waits in milliseconds and removes one that is emptied', async () => {
    const { user, last } = draw(A);
    await user.type(spin('First token wait'), '2.5');
    expect(last()).toEqual({ ...A, first_token_ms: 2500 });
    await user.type(spin('First answer wait'), '8');
    await user.type(spin('Idle wait'), '20');
    expect(last()).toEqual({ ...A, first_token_ms: 2500, first_answer_ms: 8000, idle_ms: 20000 });
    await user.clear(spin('First token wait'));
    expect(last()).toEqual({ ...A, first_answer_ms: 8000, idle_ms: 20000 });
  });

  it('keeps the retry time off until a failure rule retries, then writes it in milliseconds', async () => {
    draw(A);
    expect(spin('Retry time').disabled).toBe(true);
    expect(screen.getByText('Needs a failure rule that says Retry the same vendor.')).toBeTruthy();
    cleanup();
    const { user, last } = draw(RETRYING);
    expect(spin('Retry time').disabled).toBe(false);
    await user.type(spin('Retry time'), '30');
    expect(last()).toEqual({ ...RETRYING, retry_ms: 30000 });
  });

  it('sets the token bounds as whole numbers, and empty removes them', async () => {
    const { user, last } = draw(A);
    await user.type(spin('Max output tokens'), '4096');
    await user.type(spin('Max input tokens'), '120000');
    expect(last()).toEqual({ ...A, max_tokens: 4096, max_input_tokens: 120000 });
    await user.clear(spin('Max output tokens'));
    expect(last()).toEqual({ ...A, max_input_tokens: 120000 });
  });

  it('picks the thinking level, the temperature rule and fast mode, and each one\'s off removes its key', async () => {
    const { user, last } = draw(A);
    await user.selectOptions(select('Thinking level'), 'low');
    expect(last()).toEqual({ ...A, reasoning: 'low' });
    await user.selectOptions(select('Thinking level'), '');
    expect(last()).toEqual(A);
    expect([...select('Temperature').options].map((o) => o.textContent)).toEqual(['As the capabilities say', 'Never send it', 'Always send it']);
    await user.selectOptions(select('Temperature'), 'never');
    expect(last()).toEqual({ ...A, no_temperature: true });
    await user.selectOptions(select('Temperature'), 'always');
    expect(last()).toEqual({ ...A, no_temperature: false });
    await user.selectOptions(select('Temperature'), 'caps');
    expect(last()).toEqual(A);
    await user.click(toggle('Fast mode'));
    expect(last()).toEqual({ ...A, speed: 'fast' });
    await user.click(toggle('Fast mode'));
    expect(last()).toEqual(A);
  });

  it('offers only the rate limits that count tries at an entry, and clears the one picked', async () => {
    const { user, last } = draw(A);
    const picker = screen.getByRole('combobox', { name: 'Rate limit' });
    await waitFor(async () => {
      await user.click(picker);
      expect(within(screen.getByRole('listbox')).getAllByRole('option').map((o) => o.textContent)).toEqual([expect.stringMatching(/^per-tenant-entry/)]);
    });
    await user.click(screen.getByRole('option', { name: /^per-tenant-entry/ }));
    expect(last()).toEqual({ ...A, rate_limit: 'per-tenant-entry' });
    await user.click(screen.getByRole('button', { name: 'Clear' }));
    expect(last()).toEqual(A);
  });

  it('serves an evaluation model through chat with a switch', async () => {
    const { user, last } = draw(A, { types: ['evaluation'] });
    await user.click(toggle('Serve through chat'));
    expect(last()).toEqual({ ...A, via: 'chat' });
    await user.click(toggle('Serve through chat'));
    expect(last()).toEqual(A);
  });

  it("draws only what applies to the model's types, and a stored value that does not, so it can be cleared", () => {
    draw(A, { types: ['embedding'] });
    for (const name of ['First token wait', 'Max output tokens', 'Max input tokens']) expect(screen.queryByRole('spinbutton', { name })).toBeNull();
    for (const name of ['Thinking level', 'Temperature', 'Rate limit']) expect(screen.queryByRole('combobox', { name })).toBeNull();
    for (const name of ['Fast mode', 'Serve through chat']) expect(screen.queryByRole('switch', { name })).toBeNull();
    expect(spin('Retry time')).toBeTruthy();
    cleanup();
    draw({ ...A, max_tokens: 512 }, { types: ['embedding'] });
    expect(spin('Max output tokens').value).toBe('512');
    cleanup();
    draw(A, { types: ['evaluation'] });
    expect(toggle('Serve through chat')).toBeTruthy();
    expect(screen.getByRole('combobox', { name: 'Rate limit' })).toBeTruthy();
    expect(spin('Max input tokens')).toBeTruthy();
    expect(screen.queryByRole('combobox', { name: 'Thinking level' })).toBeNull();
  });

  it('removes the retry time when it is emptied', async () => {
    const { user, last } = draw({ ...RETRYING, retry_ms: 30000 });
    expect(spin('Retry time').value).toBe('30');
    await user.clear(spin('Retry time'));
    expect(last()).toEqual(RETRYING);
  });

  it('offers the chat bridge only to models whose types it can serve, and shows a stored one', () => {
    for (const types of [['chat'], ['evaluation', 'embedding'], ['embedding']]) {
      draw(A, { types });
      expect(screen.queryByRole('switch', { name: 'Serve through chat' })).toBeNull();
      cleanup();
    }
    for (const types of [['ocr'], ['chat', 'evaluation']]) {
      draw(A, { types });
      expect(toggle('Serve through chat').disabled).toBe(false);
      cleanup();
    }
    draw({ ...A, via: 'chat' }, { types: ['chat'] });
    expect(toggle('Serve through chat').getAttribute('aria-checked')).toBe('true');
  });

  it('keeps a field the lane or the tier cannot use on while it holds a value, so it can be cleared', async () => {
    const { user, last } = draw({ ...A, lane: 'batch', max_input_tokens: 9000, rate_limit: 'per-tenant-entry' });
    expect(spin('Max input tokens').disabled).toBe(false);
    expect((screen.getByRole('combobox', { name: 'Rate limit' }) as HTMLInputElement).disabled).toBe(false);
    await user.clear(spin('Max input tokens'));
    expect(last()).toEqual({ ...A, lane: 'batch', rate_limit: 'per-tenant-entry' });
    await user.click(screen.getByRole('button', { name: 'Clear' }));
    expect(last()).toEqual({ ...A, lane: 'batch' });
    cleanup();
    const flex = draw({ ...A, lane: 'flex', speed: 'fast' });
    expect(toggle('Fast mode').disabled).toBe(false);
    expect(screen.getByText('Live lane only: fast mode serves live calls.')).toBeTruthy();
    await flex.user.click(toggle('Fast mode'));
    expect(flex.last()).toEqual({ ...A, lane: 'flex' });
    expect(toggle('Fast mode').disabled).toBe(true);
  });

  it('turns off what a Batch entry or a pool tier cannot use, and says why', () => {
    draw({ ...A, lane: 'batch' });
    expect(spin('Max input tokens').disabled).toBe(true);
    expect((screen.getByRole('combobox', { name: 'Rate limit' }) as HTMLInputElement).disabled).toBe(true);
    expect(toggle('Fast mode').disabled).toBe(true);
    expect(screen.getByText("Live calls only: a Batch entry's batch lines are never counted.")).toBeTruthy();
    cleanup();
    draw(A, { types: ['chat'], pooled: true });
    expect((screen.getByRole('combobox', { name: 'Rate limit' }) as HTMLInputElement).disabled).toBe(true);
    expect(screen.getByText('Not on a pool tier: a pool has its own queue and slot accounting.')).toBeTruthy();
  });
});

describe('entryFieldProblems', () => {
  const at = 'route.0.vendors.0';
  const label = 'Tier 0, vendor 1';
  const check = (v: RouteVendor, o: { types?: string[]; pooled?: boolean; stored?: ModelSpec } = {}) =>
    entryFieldProblems(v, { at, label, types: ['chat'], ...o });
  const msg = (key: string, message: string) => ({ field: `${at}.${key}`, message: `${label}: ${message}` });
  const fields = (ps: unknown[]) => ps.map((p) => (p as { field: string }).field);

  it('passes an entry with every field in bounds', () => {
    expect(check({
      ...A, on: { rate_limit: 'retry' }, timeout_ms: 30000, first_token_ms: 3000, first_answer_ms: 6000, idle_ms: 10000, retry_ms: 20000,
      max_tokens: 4096, max_input_tokens: 120000, reasoning: 'low', no_temperature: true, speed: 'fast', price: { input: 2 },
      rate_limit: 'per-tenant-entry', via: 'chat',
    })).toEqual([]);
  });

  it('keeps the stream waits in order and under an hour', () => {
    expect(check({ ...A, timeout_ms: 5000, first_token_ms: 5000 })).toEqual([
      msg('first_token_ms', 'the first token wait must be shorter than the timeout per attempt: both bound the same wait.'),
    ]);
    expect(check({ ...A, timeout_ms: 5000, first_answer_ms: 6000 })).toEqual([
      msg('first_answer_ms', 'the first answer wait must be shorter than the timeout per attempt: both bound the same wait.'),
    ]);
    expect(check({ ...A, first_token_ms: 6000, first_answer_ms: 6000 })).toEqual([
      msg('first_token_ms', 'the first token wait must be shorter than the first answer wait: the first answer wait would end the wait first.'),
    ]);
    expect(check({ ...A, idle_ms: 3_600_001 })).toEqual([msg('idle_ms', 'the idle wait is at most 3,600 seconds.')]);
  });

  it('refuses a wait or a retry time below 0, as the server does', () => {
    expect(check({ ...RETRYING, first_answer_ms: -1, retry_ms: -1000 })).toEqual([
      msg('first_answer_ms', 'the first answer wait is 0 or more, or empty.'),
      msg('retry_ms', 'the retry time is 0 or more, or empty.'),
    ]);
  });

  it('bounds the retry time, and needs a rule that retries', () => {
    expect(check({ ...A, retry_ms: 20000 })).toEqual([
      msg('retry_ms', 'the retry time needs a failure rule that says Retry the same vendor: it bounds those retries.'),
    ]);
    expect(check({ ...RETRYING, retry_ms: 5000 })).toEqual([
      msg('retry_ms', 'the retry time is more than 5 seconds, or empty: no retry starts with 5 seconds or less of it left.'),
    ]);
    expect(check({ ...RETRYING, retry_ms: 5001 })).toEqual([]);
    expect(check({ ...RETRYING, retry_ms: 240000 })).toEqual([]);
    expect(check({ ...RETRYING, retry_ms: 240001 })).toEqual([
      msg('retry_ms', "the retry time is at most 240 seconds, under a proxy's 300-second timeout."),
    ]);
  });

  it('lets a value stored out of bounds through while the same entry carries it unchanged, as the server does', () => {
    const odd: RouteVendor = { ...RETRYING, retry_ms: 3000, timeout_ms: 5000, first_token_ms: 8000 };
    const stored = { types: ['chat'], route: [{ vendors: [odd] }] } as unknown as ModelSpec;
    expect(check({ ...odd, weight: 2 }, { stored })).toEqual([]);
    expect(check({ ...odd, lane: 'sync' }, { stored })).toEqual([]);
    expect(fields(check({ ...odd, retry_ms: 4000 }, { stored }))).toEqual([`${at}.retry_ms`]);
    expect(fields(check({ ...odd, vendor_model: 'a-large-2' }, { stored }))).toEqual([`${at}.first_token_ms`, `${at}.retry_ms`]);
    expect(fields(check({ ...odd, service_tier: 'priority' }, { stored }))).toEqual([`${at}.first_token_ms`, `${at}.retry_ms`]);
    // A retry time with no rule that retries is refused stored or not.
    expect(fields(check({ ...odd, on: undefined }, { stored: { ...stored, route: [{ vendors: [{ ...odd, on: undefined }] }] } as ModelSpec })))
      .toEqual([`${at}.retry_ms`]);
  });

  it("refuses what the model's types cannot use", () => {
    expect(check({ ...A, max_tokens: 512, reasoning: 'low', speed: 'fast', price: { input: 1 } }, { types: ['embedding'] })).toEqual([
      msg('max_tokens', "max output tokens applies to chat calls only, and this model's types include no chat. Clear it."),
      msg('reasoning', "the thinking level applies to chat calls only, and this model's types include no chat. Clear it."),
      msg('speed', "fast mode applies to chat calls only, and this model's types include no chat. Turn it off."),
    ]);
    expect(check({ ...A, max_input_tokens: 9000, rate_limit: 'per-tenant-entry' }, { types: ['embedding'] })).toEqual([
      msg('max_input_tokens', "max input tokens applies to chat and evaluation calls only, and this model's types include neither. Clear it."),
      msg('rate_limit', "the rate limit applies to chat and evaluation calls only, and this model's types include neither. Clear it."),
    ]);
    expect(check({ ...A, max_input_tokens: 9000, rate_limit: 'per-tenant-entry', max_tokens: 0 }, { types: ['evaluation'] })).toEqual([]);
  });

  it('refuses what the lane or the tier cannot use, and the bounds of the token fields', () => {
    expect(check({ ...A, lane: 'batch', max_input_tokens: 9000, rate_limit: 'per-tenant-entry' })).toEqual([
      msg('max_input_tokens', "max input tokens applies to live calls only: a Batch entry's batch lines are never checked against it. Clear it, or pick another lane."),
      msg('rate_limit', "the rate limit applies to live calls only: a Batch entry's batch lines are never counted. Clear it, or pick another lane."),
    ]);
    expect(check({ ...A, rate_limit: 'per-tenant-entry' }, { pooled: true })).toEqual([
      msg('rate_limit', 'a rate limit does not work on a pool tier: the pool has its own queue and slot accounting. Clear it, or turn the pool off.'),
    ]);
    expect(check({ ...A, speed: 'fast', lane: 'flex', price: { input: 1 } })).toEqual([
      msg('speed', 'fast mode serves live calls only, so it needs the Live lane.'),
    ]);
    expect(check({ ...A, speed: 'fast' })).toEqual([
      msg('speed', "fast mode needs this entry's own price, the vendor's fast-mode rate. Set one, or turn fast mode off."),
    ]);
    expect(check({ ...A, max_tokens: 1_000_001 })).toEqual([msg('max_tokens', 'max output tokens is from 0 (no bound) to 1,000,000.')]);
    expect(check({ ...A, max_input_tokens: 0 })).toEqual([msg('max_input_tokens', 'max input tokens is at least 1, or empty for no limit.')]);
  });
});
