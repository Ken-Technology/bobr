// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from 'vitest';
import { cleanup, render, screen, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { useState } from 'react';
import { setTransport } from '../../api/client';
import type { ModelSpec, RouteVendor } from '../../api/types';
import { baseFixtures } from '../../fixtures/base';
import { fixtureTransport } from '../../fixtures/transport';
import { SessionProvider } from '../../session/session';
import { renderWithApp } from '../../test/render';
import { ADAPTERS, fixtures } from './fixtures';
import { routeProblems } from './RouteEditor';
import {
  cacheRulesProblems, defaultCacheRules, entryDialectProblem, entryOverrideProblems, RouteEntryOverrides, type RouteEntryOverridesProps,
} from './RouteEntryOverrides';

const OPENAI = ADAPTERS.find((a) => a.name === 'openai')!;
const ANTHROPIC = ADAPTERS.find((a) => a.name === 'anthropic')!;
const BASE: RouteVendor = { vendor: 'fake-a', vendor_model: 'a-large' };

// draw renders the overrides of one entry, holding the entry as the route editor would; last() is the entry
// as it is now.
function draw(entry: RouteVendor, more: Partial<RouteEntryOverridesProps> = {}) {
  setTransport(fixtureTransport(baseFixtures()));
  const seen: RouteVendor[] = [entry];
  function Harness() {
    const [v, setV] = useState(entry);
    return (
      <RouteEntryOverrides entry={v} at="route.0.vendors.0" label="Tier 0, vendor 1" errorFor={() => undefined} {...more}
        onChange={(next) => {
          seen.push(next);
          setV(next);
        }} />
    );
  }
  const user = userEvent.setup();
  const { container } = render(<SessionProvider><Harness /></SessionProvider>);
  return { user, container, last: () => seen.at(-1)! };
}

const on = (name: string) => screen.getByRole('switch', { name });
const select = (label: string) => screen.getByLabelText(label) as HTMLSelectElement;
const hintOf = (name: string) => document.getElementById(on(name).getAttribute('aria-describedby')!)!.textContent;

// DRAWN says where the route editor draws each key of a route entry. Typecheck fails when the API adds a key,
// so no key can be added without saying where its field is.
const DRAWN: Record<keyof RouteVendor, 'route editor' | 'entry fields' | 'overrides' | 'kept as stored' | 'set by bobr'> = {
  vendor: 'route editor', vendor_model: 'route editor', weight: 'route editor', limits: 'route editor', on: 'route editor',
  service_tier: 'route editor', lane: 'route editor', timeout_ms: 'route editor',
  first_token_ms: 'entry fields', first_answer_ms: 'entry fields', idle_ms: 'entry fields', retry_ms: 'entry fields',
  max_tokens: 'entry fields', max_input_tokens: 'entry fields', reasoning: 'entry fields', no_temperature: 'entry fields',
  speed: 'entry fields', rate_limit: 'entry fields', via: 'entry fields',
  price: 'overrides', capabilities: 'overrides', dialect: 'overrides', privacy: 'overrides', prompt_cache_rules: 'overrides',
  // The route editor names it under the entry and writes it back as stored: it has no field yet.
  body: 'kept as stored',
  credential: 'set by bobr', send: 'set by bobr',
};

describe('route entry overrides', () => {
  it('draws a field for each of its five keys', () => {
    const { container } = draw({
      ...BASE, price: { input: 1 }, capabilities: { tools: true }, dialect: { thinking: 'none' },
      privacy: { zdr: 'account', evidence: 'Demo DPA' }, prompt_cache_rules: { mode: 'auto' },
    }, { adapter: OPENAI, vendor: { adapter: 'openai', base_url: 'https://fake-a.example.com/v1' } });
    const mine = (Object.keys(DRAWN) as (keyof RouteVendor)[]).filter((k) => DRAWN[k] === 'overrides');
    expect(mine).toEqual(['price', 'capabilities', 'dialect', 'privacy', 'prompt_cache_rules']);
    for (const key of mine) expect(container.querySelector(`[data-field^="route.0.vendors.0.${key}"]`), key).toBeTruthy();
    for (const name of ['Own price', 'Own capabilities', 'Own privacy claim', 'Own prompt cache rules']) {
      expect(on(name).getAttribute('aria-checked'), name).toBe('true');
    }
    expect(container.querySelector('[data-code-field] textarea')).toBeNull(); // the claim is not On request: no body field
    expect([...container.querySelectorAll('textarea')]).toEqual([screen.getByLabelText('Evidence')]);
  });

  it("starts an own price and own capabilities as copies of the model's, and drops them when turned off", async () => {
    const modelPrice = { input: 3, output: 15, cache_write: 3.75 };
    const modelCapabilities = { tools: true, streaming: true, max_output_tokens: 32000 };
    const { user, last } = draw(BASE, { modelPrice, modelCapabilities });
    expect(on('Own price').getAttribute('aria-checked')).toBe('false');
    expect(hintOf('Own price')).toBe("Calls at this entry bill the model's price. Turned on, it starts as a copy of it.");
    expect(hintOf('Own capabilities')).toBe("This entry uses the model's capabilities. Turned on, they start as a copy of them.");
    await user.click(on('Own price'));
    expect(last().price).toEqual(modelPrice);
    expect(last().price).not.toBe(modelPrice);
    expect(hintOf('Own price')).toBe("Calls at this entry bill this price, in place of the model's whole price.");
    await user.click(on('Own capabilities'));
    expect(last().capabilities).toEqual(modelCapabilities);
    await user.click(on('Own price'));
    expect(last()).toEqual({ ...BASE, capabilities: modelCapabilities });
    await user.click(on('Own capabilities'));
    expect(last()).toEqual(BASE);
  });

  it('keeps an own price on as {} when every field is emptied, and starts one as {} for a model with none', async () => {
    const { user, last } = draw({ ...BASE, price: { input: 2 } });
    await user.clear(screen.getByRole('spinbutton', { name: 'Input' }));
    expect(last().price).toEqual({});
    expect(on('Own price').getAttribute('aria-checked')).toBe('true');
    cleanup();
    const second = draw(BASE);
    await second.user.click(on('Own price'));
    expect(second.last().price).toEqual({});
  });

  it('keeps own capabilities on as {} when every field is emptied', async () => {
    const { user, last } = draw({ ...BASE, capabilities: { tools: true } });
    await user.click(on('Tools'));
    expect(last().capabilities).toEqual({});
    expect(on('Own capabilities').getAttribute('aria-checked')).toBe('true');
  });

  it("says what a Flex entry's own price is, and what a fast entry needs", () => {
    draw({ ...BASE, lane: 'flex' });
    expect(hintOf('Own price')).toBe("Flex calls at this entry bill the model's price. Set the vendor's Flex rate here: turned on, it starts as a copy of the model's.");
    cleanup();
    draw({ ...BASE, speed: 'fast' });
    expect(hintOf('Own price')).toBe("A fast entry needs its own price, the vendor's fast-mode rate. Turned on, it starts as a copy of the model's.");
    cleanup();
    // A fast entry bills its own price only for an answer that ran fast (BilledAs).
    draw({ ...BASE, speed: 'fast', price: { input: 6 } });
    expect(hintOf('Own price')).toBe("Calls here that ran in fast mode bill this price; the rest bill the model's.");
  });

  it("shows each dialect field as Same as the vendor with the vendor's value, and writes only the fields set here", async () => {
    const { user, last } = draw(BASE, { adapter: OPENAI, vendor: { adapter: 'openai', base_url: 'https://x.example.com/v1', dialect: { thinking: 'reasoning' } } });
    const thinking = select('Thinking field');
    expect(thinking.selectedOptions[0].textContent).toBe('Same as the vendor: Reasoning object');
    expect(select('Fast mode').selectedOptions[0].textContent).toMatch(/^Same as the vendor: /);
    await user.selectOptions(thinking, 'none');
    expect(last().dialect).toEqual({ thinking: 'none' });
    await user.selectOptions(select('Stream usage'), 'always');
    expect(last().dialect).toEqual({ thinking: 'none', stream_usage: 'always' });
    await user.selectOptions(thinking, thinking.options[0].value);
    expect(last().dialect).toEqual({ stream_usage: 'always' });
    await user.selectOptions(select('Stream usage'), select('Stream usage').options[0].value);
    expect(last()).toEqual(BASE);
  });

  it('draws no dialect for an adapter that reads none, and says what to do with one it holds', async () => {
    draw(BASE, { adapter: ANTHROPIC });
    expect(screen.queryByLabelText('Thinking field')).toBeNull();
    cleanup();
    const { user, last } = draw({ ...BASE, dialect: { thinking: 'none' } }, { adapter: ANTHROPIC });
    expect(screen.getByLabelText('Thinking field')).toBeTruthy();
    expect(screen.getByText('Tier 0, vendor 1: the anthropic adapter reads no dialect. Set each dialect field to Same as the vendor.')).toBeTruthy();
    expect(entryDialectProblem(last(), ANTHROPIC, 'route.0.vendors.0', 'Tier 0, vendor 1')!.field).toBe('route.0.vendors.0.dialect');
    // Even {} is refused there; an adapter that reads a dialect, or one not loaded yet, has no problem.
    expect(entryDialectProblem({ ...BASE, dialect: {} }, ANTHROPIC, 'a', 'T')).toBeDefined();
    expect(entryDialectProblem(last(), OPENAI, 'a', 'T')).toBeUndefined();
    expect(entryDialectProblem(last(), undefined, 'a', 'T')).toBeUndefined();
    await user.selectOptions(select('Thinking field'), select('Thinking field').options[0].value);
    expect(last()).toEqual(BASE);
    expect(screen.queryByLabelText('Thinking field')).toBeNull();
  });

  it("starts an own privacy claim from the vendor's, and keeps an empty claim while it is on", async () => {
    const vendor = { adapter: 'openai', base_url: 'https://x.example.com/v1', privacy: { zdr: 'account' as const, evidence: 'Demo DPA' } };
    const { user, last } = draw(BASE, { adapter: OPENAI, vendor });
    expect(hintOf('Own privacy claim')).toBe("Privacy checks at this entry read fake-a's claim. Turned on, it starts as a copy of it.");
    await user.click(on('Own privacy claim'));
    expect(last().privacy).toEqual({ zdr: 'account', evidence: 'Demo DPA' });
    await user.selectOptions(select('Zero data retention'), select('Zero data retention').options[0].value);
    await user.clear(screen.getByLabelText('Evidence'));
    expect(last().privacy).toEqual({});
    expect(on('Own privacy claim').getAttribute('aria-checked')).toBe('true');
    expect(hintOf('Own privacy claim')).toMatch(/Declaring nothing here claims nothing\.$/);
    await user.click(on('Own privacy claim'));
    expect(last().privacy).toBeUndefined();
  });

  it("copies a vendor's On request claim whole, its request body in the one code field", async () => {
    const privacy = { zdr: 'request' as const, request: { headers: { 'X-Zdr': 'on' }, body: { zdr: true } } };
    const { user, last, container } = draw(BASE, { adapter: OPENAI, vendor: { adapter: 'openai', base_url: 'https://x.example.com/v1', privacy } });
    await user.click(on('Own privacy claim'));
    expect(last().privacy).toEqual(privacy);
    expect(container.querySelectorAll('[data-code-field] textarea')).toHaveLength(1);
    expect((screen.getByLabelText('Request body') as HTMLTextAreaElement).value).toBe(JSON.stringify({ zdr: true }, null, 2));
  });

  it('keeps the claim and cache rules switches off until the vendor is known: they start as copies of what it has', () => {
    draw({ ...BASE, vendor: '' });
    expect((on('Own privacy claim') as HTMLButtonElement).disabled).toBe(true);
    expect((on('Own prompt cache rules') as HTMLButtonElement).disabled).toBe(true);
    expect(hintOf('Own prompt cache rules')).toBe("Pick the vendor first: the rules start as its adapter's defaults.");
    expect((on('Own price') as HTMLButtonElement).disabled).toBe(false);
    cleanup();
    // One the entry already holds can always be turned off.
    draw({ ...BASE, vendor: '', privacy: {}, prompt_cache_rules: { mode: 'none' } });
    expect((on('Own privacy claim') as HTMLButtonElement).disabled).toBe(false);
    expect((on('Own prompt cache rules') as HTMLButtonElement).disabled).toBe(false);
  });

  it("says the claim and cache rules wait for the named vendor's settings, not for a pick", () => {
    draw(BASE); // no vendor prop: the vendor list is loading or failed
    expect((on('Own privacy claim') as HTMLButtonElement).disabled).toBe(true);
    expect(hintOf('Own privacy claim')).toBe("The claim starts as a copy of fake-a's, so this waits until its settings are read.");
    expect(hintOf('Own prompt cache rules')).toBe("The rules start as the defaults of fake-a's adapter, so this waits until its settings are read.");
  });

  it('says a vendor the list does not hold does not exist, once the list is read', () => {
    draw({ ...BASE, vendor: 'fake-z' }, { vendorsRead: true });
    expect((on('Own privacy claim') as HTMLButtonElement).disabled).toBe(true);
    expect(hintOf('Own privacy claim')).toBe('There is no vendor fake-z: pick a vendor that exists, and the claim starts as a copy of its own.');
    expect(hintOf('Own prompt cache rules')).toBe("There is no vendor fake-z: pick a vendor that exists, and the rules start as its adapter's defaults.");
  });

  it("starts own prompt cache rules from the adapter's defaults, and shows the fields each mode reads", async () => {
    const { user, last } = draw(BASE, { adapter: ANTHROPIC, vendor: { adapter: 'anthropic', base_url: 'https://x.example.com' } });
    expect(hintOf('Own prompt cache rules')).toBe("Cache prediction at this entry reads the anthropic adapter's default rules. Turned on, they start as a copy of them.");
    await user.click(on('Own prompt cache rules'));
    expect(last().prompt_cache_rules).toEqual(defaultCacheRules('anthropic'));
    expect(screen.getByLabelText('Marks per call')).toBeTruthy();
    expect(screen.queryByLabelText('Block size')).toBeNull();
    await user.selectOptions(select('Cache mode'), 'auto');
    expect(screen.getByLabelText('Block size')).toBeTruthy();
    expect(screen.queryByLabelText('Marks per call')).toBeNull();
    // A field the mode does not read is kept as it was.
    expect(last().prompt_cache_rules).toEqual({ ...defaultCacheRules('anthropic'), mode: 'auto' });
    await user.selectOptions(select('Cache mode'), 'none');
    expect(screen.queryByLabelText('Shortest prefix')).toBeNull();
    await user.click(on('Own prompt cache rules'));
    expect(last()).toEqual(BASE);
  });

  it('keeps a field the mode does not read on screen while a problem names it, as the server checks it in every mode', async () => {
    const rules = { mode: 'none' as const, ttl_seconds: 300, long_ttl_seconds: 60, affinity: 'header:' };
    const errors: Record<string, string> = {
      'route.0.vendors.0.prompt_cache_rules.long_ttl_seconds': 'The longer lifetime is empty or at least the lifetime, 300 seconds.',
      'route.0.vendors.0.prompt_cache_rules.affinity': 'Affinity header: name a header.',
    };
    const { user, last } = draw({ ...BASE, prompt_cache_rules: rules }, { adapter: OPENAI, errorFor: (f) => errors[f] });
    expect(screen.getByRole('spinbutton', { name: 'Longer lifetime' }).getAttribute('aria-invalid')).toBe('true');
    expect(screen.getByLabelText('Affinity header').getAttribute('aria-invalid')).toBe('true');
    // The fields no problem names stay hidden in None.
    expect(screen.queryByLabelText('Lifetime')).toBeNull();
    expect(screen.queryByLabelText('Shortest prefix')).toBeNull();
    await user.clear(screen.getByRole('spinbutton', { name: 'Longer lifetime' }));
    expect(last().prompt_cache_rules).toEqual({ mode: 'none', ttl_seconds: 300, affinity: 'header:' });
  });

  it('writes an emptied number as absent, and the readable point and affinity by their values', async () => {
    const { user, last } = draw({ ...BASE, prompt_cache_rules: defaultCacheRules('anthropic') }, { adapter: ANTHROPIC });
    await user.clear(screen.getByRole('spinbutton', { name: 'Longer lifetime' }));
    expect(last().prompt_cache_rules!.long_ttl_seconds).toBeUndefined();
    await user.selectOptions(select('Readable'), 'end');
    await user.selectOptions(select('Affinity'), 'prompt_cache_key');
    expect(last().prompt_cache_rules).toEqual({
      mode: 'breakpoints', min_tokens: 1024, ttl_seconds: 300, max_breakpoints: 4, lookback_blocks: 20, readable_at: 'end', affinity: 'prompt_cache_key',
    });
  });

  it('writes an affinity header as header:<name>', async () => {
    const { user, last } = draw({ ...BASE, prompt_cache_rules: defaultCacheRules('openai') }, { adapter: OPENAI });
    expect(screen.queryByLabelText('Affinity header')).toBeNull();
    await user.selectOptions(select('Affinity'), 'header');
    await user.type(screen.getByLabelText('Affinity header'), 'X-Session');
    expect(last().prompt_cache_rules!.affinity).toBe('header:X-Session');
    expect(select('Affinity').value).toBe('header');
    // A problem with the header marks the header's own box.
    cleanup();
    const marked = draw({ ...BASE, prompt_cache_rules: { mode: 'auto', affinity: 'header:Host' } }, {
      adapter: OPENAI, errorFor: (f) => (f === 'route.0.vendors.0.prompt_cache_rules.affinity' ? 'Affinity header: Host carries a vendor key.' : undefined),
    });
    expect(screen.getByLabelText('Affinity header').getAttribute('aria-invalid')).toBe('true');
    expect(select('Affinity').getAttribute('aria-invalid')).toBeNull();
    await marked.user.selectOptions(select('Affinity'), 'none');
    expect(marked.last().prompt_cache_rules!.affinity).toBe('none');
    expect(screen.queryByLabelText('Affinity header')).toBeNull();
  });

  it('mirrors the server defaults of each adapter', () => {
    expect(defaultCacheRules('openai')).toEqual({
      mode: 'auto', block_tokens: 128, min_tokens: 1024, ttl_seconds: 300, readable_at: 'end', affinity: 'prompt_cache_key', overflow_rpm: 15,
    });
    expect(defaultCacheRules('anthropic')).toEqual({
      mode: 'breakpoints', min_tokens: 1024, ttl_seconds: 300, long_ttl_seconds: 3600, max_breakpoints: 4, lookback_blocks: 20,
      readable_at: 'first_byte', affinity: 'none',
    });
    expect(defaultCacheRules('mapped')).toEqual({ mode: 'none' });
    // Each call gets its own copy: an edit never reaches the next entry's defaults.
    expect(defaultCacheRules('openai')).not.toBe(defaultCacheRules('openai'));
  });

  it('says each problem the server would refuse, led by the entry', () => {
    const at = 'route.1.vendors.0';
    expect(cacheRulesProblems({ mode: 'auto', ttl_seconds: 300, long_ttl_seconds: 60 }, 'r')).toEqual([
      { field: 'r.long_ttl_seconds', message: 'The longer lifetime is empty or at least the lifetime, 300 seconds.' },
    ]);
    expect(cacheRulesProblems({ mode: 'auto', ttl_seconds: 300, long_ttl_seconds: 300 }, 'r')).toEqual([]);
    expect(cacheRulesProblems({ mode: 'auto', min_tokens: -1 }, 'r')).toEqual([{ field: 'r.min_tokens', message: 'The shortest prefix is 0 or more, or empty.' }]);
    expect(cacheRulesProblems({ mode: 'auto', affinity: 'header:x-bobr-tenant' }, 'r')[0].message).toMatch(/^Affinity header: x-bobr-tenant carries a vendor key/);
    expect(cacheRulesProblems({ mode: 'auto', affinity: 'header:API-KEY' }, 'r')).toHaveLength(1);
    expect(cacheRulesProblems({ mode: 'auto', affinity: 'header:' }, 'r')[0].field).toBe('r.affinity');
    expect(cacheRulesProblems({ mode: 'auto', affinity: 'header:x session' }, 'r')).toHaveLength(1);
    expect(cacheRulesProblems({ mode: 'auto', affinity: `header:${'x'.repeat(65)}` }, 'r')).toHaveLength(1);
    expect(cacheRulesProblems({ mode: 'auto', affinity: 'header:X-Session' }, 'r')).toEqual([]);
    const problems = entryOverrideProblems({ ...BASE, price: { input: -1 }, privacy: { zdr: 'account' } }, at, 'Tier 1, vendor 1');
    expect(problems).toEqual([
      { field: `${at}.price.input`, message: 'Tier 1, vendor 1: A price cannot be below 0.' },
      { field: `${at}.privacy.evidence`, message: expect.stringMatching(/^Tier 1, vendor 1: An Account claim needs evidence/) },
    ]);
    expect(entryOverrideProblems(BASE, at, 'Tier 1, vendor 1')).toEqual([]);
  });

  it('leaves a fast entry without its own price to the Fast mode check, so the route check says it once', () => {
    const fast = { ...BASE, speed: 'fast' as const };
    expect(entryOverrideProblems(fast, 'route.0.vendors.0', 'Tier 0, vendor 1')).toEqual([]);
    const spec = { types: ['chat'], route: [{ vendors: [fast] }] } as unknown as ModelSpec;
    expect(routeProblems(spec)).toEqual([{
      field: 'route.0.vendors.0.speed',
      message: "Tier 0, vendor 1: fast mode needs this entry's own price, the vendor's fast-mode rate. Set one, or turn fast mode off.",
    }]);
    expect(routeProblems({ ...spec, route: [{ vendors: [{ ...fast, price: { input: 6 } }] }] })).toBeUndefined();
  });
});

describe('route entry overrides in the route drawer', () => {
  it("turns off a stored entry's own privacy claim and writes the rest of the entry as stored", async () => {
    const { user, calls } = renderWithApp({ routes: fixtures, hash: '#/models/large-1' });
    await user.click(await screen.findByRole('button', { name: 'Edit route' }));
    const drawer = await screen.findByRole('dialog', { name: 'Route of large-1' });
    const entry = within(drawer).getByRole('group', { name: 'Tier 1, vendor 1' });
    // More starts open on an entry that sets an override.
    const own = await within(entry).findByRole('switch', { name: 'Own privacy claim' });
    expect(own.getAttribute('aria-checked')).toBe('true');
    expect(within(entry).getByRole('switch', { name: 'Own capabilities' }).getAttribute('aria-checked')).toBe('true');
    expect(within(drawer).queryByText(/kept as they are/)).toBeNull();
    await user.click(own);
    await user.click(within(drawer).getByRole('button', { name: 'Review changes' }));
    await within(drawer).findByRole('heading', { name: 'What changes' });
    const put = calls.filter((c) => c.method === 'PUT' && c.path === '/admin/v1/objects/model/large-1').at(-1)!;
    const spec = JSON.parse(put.body!).spec;
    expect(spec.route[1].vendors[0]).toEqual({
      vendor: 'fake-c', vendor_model: 'c-large-1', capabilities: { thinking_levels: ['low', 'high'], tools: true, streaming: true },
    });
    expect(spec.route[0].vendors[0]).toEqual({
      vendor: 'fake-a', vendor_model: 'fake-a/large-1', weight: 3, timeout_ms: 30000, first_token_ms: 3000, first_answer_ms: 6000, idle_ms: 10000,
    });
  });

  it("draws an openai entry's dialect as Same as the vendor, and starts its own price from the model's", async () => {
    const { user, calls } = renderWithApp({ routes: fixtures, hash: '#/models/large-1' });
    await user.click(await screen.findByRole('button', { name: 'Edit route' }));
    const drawer = await screen.findByRole('dialog', { name: 'Route of large-1' });
    const entry = within(drawer).getByRole('group', { name: 'Tier 0, vendor 2' });
    await user.click(within(entry).getByRole('button', { name: 'More' }));
    const thinking = (await within(entry).findByRole('combobox', { name: 'Thinking field' })) as HTMLSelectElement;
    expect(thinking.selectedOptions[0].textContent).toMatch(/^Same as the vendor: /);
    await user.click(within(entry).getByRole('switch', { name: 'Own price' }));
    await user.click(within(drawer).getByRole('button', { name: 'Review changes' }));
    await within(drawer).findByRole('heading', { name: 'What changes' });
    const put = calls.filter((c) => c.method === 'PUT' && c.path === '/admin/v1/objects/model/large-1').at(-1)!;
    expect(JSON.parse(put.body!).spec.route[0].vendors[1]).toEqual({
      vendor: 'fake-b', vendor_model: 'large-1-b', weight: 1, limits: { concurrency: 10, rpm: 600, tpm: 90000 },
      price: { input: 3, output: 15, cache_write: 3.75, cache_write_long: 6 },
    });
  });
});
