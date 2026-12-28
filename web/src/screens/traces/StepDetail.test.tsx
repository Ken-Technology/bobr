// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from 'vitest';
import { cleanup, screen, waitFor, within } from '@testing-library/react';
import type { FixtureRoute } from '../../fixtures/transport';
import { renderWithApp } from '../../test/render';
import { fixtures as callFixtures } from '../calls/fixtures';
import { AGENT_DETAIL, AGENT_SPANS, AGENT_TRACE, feedbackFixtures, fixtures } from './fixtures';
import type { SpanDetail } from './traces';

const HASH = `#/traces/t/${AGENT_TRACE}`;
const [, S2, S3, , S5] = AGENT_SPANS;
const spanRoute = (spanId: string, detail: SpanDetail): FixtureRoute => ({
  method: 'GET', path: `/admin/v1/traces/${AGENT_TRACE}/spans/${spanId}`, reply: () => ({ body: detail }),
});

// open presses the i-th row of the tree and waits for its step, at the right of the split.
async function open(user: ReturnType<typeof renderWithApp>['user'], i: number, name: string) {
  const list = await screen.findByRole('list', { name: 'Steps' });
  await user.click(within(list).getAllByRole('listitem')[i].querySelector<HTMLButtonElement>('button.tv-main')!);
  const step = await screen.findByRole('region', { name: 'Step' });
  await within(step).findByRole('heading', { name, level: 2 });
  return step;
}
// strip is a step's tabs, pick shows one of its four panels and pane is a panel, shown or not; shown are the panels
// in view.
type Tab = 'input' | 'output' | 'attributes' | 'feedback';
const strip = (step: HTMLElement) => within(step).getByRole('tablist', { name: 'Step sections' });
const tabNamed = (step: HTMLElement, name: string) => within(strip(step)).getByRole('tab', { name: new RegExp(`^${name}`) });
const pick = (user: ReturnType<typeof renderWithApp>['user'], step: HTMLElement, name: string) => user.click(tabNamed(step, name));
const pane = (step: HTMLElement, tab: Tab) => step.querySelector<HTMLElement>(`[role="tabpanel"][data-step="${tab}"]`)!;
const shown = (step: HTMLElement) => within(step).getAllByRole('tabpanel').map((p) => p.getAttribute('data-step'));
const hashQuery = () => new URLSearchParams(location.hash.split('?')[1] ?? '');

describe('step detail: a span', () => {
  it('shows the step as chips and four tabs, each the title of its panel', async () => {
    const { user } = renderWithApp({ routes: [...fixtures, ...callFixtures], hash: HASH });
    const s2 = await open(user, 1, 'chat small-1');
    const meta = s2.querySelector<HTMLElement>('.sd-meta')!;
    // The fixture's spans carry no status of their own (`status: 'unset'`), as most real spans do: a step
    // that ended reads Success, in the header and among its facts, and its kind is said in words.
    expect(within(meta).getByText('Success').getAttribute('data-tone')).toBe('ok');
    expect(within(meta).getByText('800 ms')).toBeTruthy(); // the row's own time
    // What kind of step it is sits with the tags, so the measures keep the first line to themselves.
    expect(within(meta).queryByText('Model call')).toBeNull();
    const kind = within(s2.querySelector<HTMLElement>('.sd-tags')!).getByText('Model call');
    // It is a chip of the tags' own line, which wraps: none is cut at the edge of a narrow column.
    expect([kind.classList.contains('chip'), kind.parentElement!.className]).toEqual([true, 'sd-tags']);
    // The header's icon says the same in its tooltip.
    expect(s2.querySelector('.sd-h .sd-kind')!.getAttribute('title')).toBe('Model call');
    await within(s2).findByText('Where is order 1234?');
    expect(s2.textContent).not.toContain('No status');
    expect(s2.textContent).not.toContain('unset');
    // Each tab says how much its panel holds: the messages, the facts and attributes; nothing for no score.
    const tabs = within(strip(s2)).getAllByRole('tab');
    await waitFor(() => expect(tabs.map((t) => t.textContent)).toEqual(['Input 2', 'Output 1', 'Attributes 9', 'Feedback']));
    // A model step names its vendor: the one its ledger row holds, as the registry's vendor tag, after its model.
    const records = s2.querySelector<HTMLElement>('.sd-tags')!;
    await waitFor(() => expect([...records.querySelectorAll('a')].map((a) => a.textContent)).toEqual(['support-bot', 'support-bot.chat', 'small-1', 'fake-a']));
    expect(within(records).getByRole('link', { name: 'fake-a' }).getAttribute('href')).toBe('#/vendors/fake-a');
    expect(within(records).getByRole('link', { name: 'fake-a' }).className).toBe('chip ol');
    expect(shown(s2)).toEqual(['input']);
    expect(within(pane(s2, 'input')).getByText('2 messages')).toBeTruthy();
    expect(within(pane(s2, 'output')).getByText('1 message')).toBeTruthy();
    // The records it ran for are linked tags under the measures.
    const tags = s2.querySelector<HTMLElement>('.sd-tags')!;
    expect(within(tags).getByRole('link', { name: 'support-bot' }).getAttribute('href')).toBe('#/traces?q=agent%3Asupport-bot&range=all');   // All time: a step names no range
    expect(within(tags).getByRole('link', { name: 'support-bot.chat' }).getAttribute('href')).toBe('#/operations/support-bot.chat');
    expect(within(tags).getByRole('link', { name: 'small-1' }).getAttribute('href')).toBe('#/models/small-1');
    expect([...tags.querySelectorAll('a')].every((a) => a.classList.contains('chip') && a.classList.contains('ol'))).toBe(true);
    // The frame draws the step's header: its name as its row writes it, once, and its id to copy.
    expect(within(s2).getAllByRole('heading', { level: 2 }).map((h) => h.textContent)).toEqual(['chat small-1']);
    expect(within(s2).getByRole('button', { name: `Copy the span id ${S2.span_id}` })).toBeTruthy();
  });

  it('switches what it shows by its tabs: one panel at a time, with no section of the same name under them', async () => {
    const { user } = renderWithApp({ routes: fixtures, hash: HASH });
    const s2 = await open(user, 1, 'chat small-1');
    await within(s2).findByText('Where is order 1234?');
    for (const name of ['Output', 'Attributes', 'Feedback', 'Input']) {
      await pick(user, s2, name);
      const tab = name.toLowerCase() as Tab;
      expect(shown(s2)).toEqual([tab]);
      expect(tabNamed(s2, name).getAttribute('aria-selected')).toBe('true');
      expect(tabNamed(s2, name).getAttribute('aria-controls')).toBe(pane(s2, tab).id);
      // The tab is the panel's title: no heading and no fold repeats it.
      expect(within(s2).queryByRole('heading', { name })).toBeNull();
      expect(within(s2).queryByRole('region', { name })).toBeNull();
      // The address keeps the picked tab, so a reload and a copied link show it.
      expect(hashQuery().get('tab')).toBe(tab === 'input' ? null : tab);
    }
    expect(within(s2).queryByRole('navigation', { name: 'Step sections' })).toBeNull();
    // The arrow keys move the tabs, as any tab strip.
    await user.keyboard('{ArrowRight}');
    expect(shown(s2)).toEqual(['output']);
  });

  it('keeps the picked tab while J and K move through the traces', async () => {
    const { user } = renderWithApp({ routes: fixtures, hash: `#/traces?peek=${AGENT_TRACE}&span=${S2.span_id}` });
    const step = await screen.findByRole('region', { name: 'Step' });
    await within(step).findByText('Where is order 1234?');
    await pick(user, step, 'Attributes');
    expect(shown(step)).toEqual(['attributes']);
    (document.activeElement as HTMLElement).blur();
    await user.keyboard('j');
    await waitFor(() => expect(hashQuery().get('peek')).not.toBe(AGENT_TRACE));
    // The step belongs to the trace that was left; the tab is the reader's, and the next trace opens on it.
    expect(hashQuery().get('span')).toBeNull();
    expect(hashQuery().get('tab')).toBe('attributes');
    await waitFor(() => expect(shown(screen.getByRole('region', { name: 'Step' }))).toEqual(['attributes']));
    await user.keyboard('k');
    await waitFor(() => expect(hashQuery().get('peek')).toBe(AGENT_TRACE));
    await waitFor(() => expect(shown(screen.getByRole('region', { name: 'Step' }))).toEqual(['attributes']));
  });

  it("draws a model step's messages as cards and switches them to JSON", async () => {
    const { user } = renderWithApp({ routes: fixtures, hash: HASH });
    const s2 = await open(user, 1, 'chat small-1');
    const input = pane(s2, 'input');
    const asked = await within(input).findByText('Where is order 1234?');
    expect(asked.closest('article')!.getAttribute('aria-label')).toBe('User message');
    const output = pane(s2, 'output');
    expect(within(output).getByText('lookup_order').closest('article')).toBeTruthy();
    await user.click(within(within(input).getByRole('group', { name: 'Input format' })).getByRole('button', { name: 'JSON' }));
    // The JSON side is the request as it was sent: its own keys, lowercase roles, nothing around it.
    await waitFor(() => expect(input.textContent).toContain('"text": "Where is order 1234?"'));
    expect(input.textContent).toContain('"role": "user"');
    expect(input.textContent).toContain('"system": [');
    // Output keeps its own format, and Input the one that was picked: a panel out of view stays as it was left.
    await pick(user, s2, 'Output');
    expect(within(output).getByRole('button', { name: 'Rendered' }).getAttribute('aria-pressed')).toBe('true');
    await pick(user, s2, 'Input');
    expect(within(input).getByRole('button', { name: 'JSON' }).getAttribute('aria-pressed')).toBe('true');
  });

  it("draws a span's own input as rows, with its JSON one press away", async () => {
    const { user } = renderWithApp({ routes: fixtures, hash: HASH });
    const s3 = await open(user, 2, 'execute_tool lookup_order');
    const input = pane(s3, 'input');
    const [arg] = await within(input).findAllByText('order_id', { selector: 'dt' });
    expect(arg.nextElementSibling?.textContent).toBe('1234');
    expect(input.querySelector('pre')).toBeNull();
    await user.click(within(input).getByRole('button', { name: 'JSON' }));
    await waitFor(() => expect(input.querySelector('pre.msg-code')!.textContent).toContain('"order_id": "1234"'));
  });

  it('says that a step kept no text once, in the text\'s place under its tab', async () => {
    const { user } = renderWithApp({
      routes: [spanRoute(S3.span_id, { span: S3, text_format: 'none', input: null, output: null, truncated: false, media: [] }), ...fixtures],
      hash: HASH,
    });
    const s3 = await open(user, 2, 'execute_tool lookup_order');
    expect(await within(pane(s3, 'input')).findByText('No text is stored for this step')).toBeTruthy();
    // Nothing over the tabs says it a second time, and no line under it says there is no text.
    expect(within(s3).getAllByText('No text is stored for this step').map((n) => n.closest('[role="tabpanel"]')?.getAttribute('data-step'))).toEqual(['input', 'output']);
    expect(within(s3).queryByText('No input text.')).toBeNull();
    expect(within(s3).queryByText('No output text.')).toBeNull();
    expect(within(s3).queryByRole('group', { name: 'Input format' })).toBeNull();
  });

  it("draws a step's facts and attributes as rows of keys and values", async () => {
    const { user } = renderWithApp({
      routes: [spanRoute(S3.span_id, { span: { ...S3, attributes: { 'gen_ai.tool.name': 'lookup_order', 'acme.attempt': '2' } }, text_format: 'none', input: null, output: null, truncated: false, media: [] }), ...fixtures],
      hash: HASH,
    });
    const s3 = await open(user, 2, 'execute_tool lookup_order');
    const attributes = pane(s3, 'attributes');
    await within(attributes).findByText('acme.attempt');
    const [facts, attrs] = [...attributes.querySelectorAll<HTMLElement>('dl.kv')];
    expect(facts.classList.contains('plain')).toBe(true); // labels a person wrote, in the text font
    expect([...facts.querySelectorAll('dt')].map((d) => d.textContent)).toEqual(['Type', 'Status', 'Duration', 'Started', 'Service', 'Tool']);
    expect(within(facts).getByText('Type').nextElementSibling?.textContent).toBe('Tool');
    expect(within(facts).getByText('Status').nextElementSibling?.textContent).toBe('Success');
    // The attributes keep their keys as sent, sorted, in the code font.
    expect(attrs.classList.contains('plain')).toBe(false);
    expect([...attrs.querySelectorAll('dt')].map((d) => d.textContent)).toEqual(['acme.attempt', 'gen_ai.tool.name']);
    await waitFor(() => expect(tabNamed(s3, 'Attributes').textContent).toBe('Attributes 8'));
  });

  it("says one status for a step: its Attributes say what its header says", async () => {
    const { user } = renderWithApp({ routes: fixtures, hash: HASH });
    // The root did not fail itself, and a step under it did: it recovered, in its header and among its facts.
    const root = await open(user, 0, 'invoke_agent support-bot');
    const said = within(root.querySelector<HTMLElement>('.sd-meta')!).getByText('Recovered: 1 step under it failed');
    expect(said.getAttribute('data-tone')).toBe('warn');
    const facts = pane(root, 'attributes').querySelector<HTMLElement>('dl.kv')!;
    await within(facts).findByText('Status');
    const status = within(facts).getByText('Status').nextElementSibling as HTMLElement;
    expect(status.textContent).toBe('Recovered: 1 step under it failed');
    expect(status.querySelector('.si-w')!.getAttribute('data-tone')).toBe('warn');
    expect(within(facts).queryByText('Success')).toBeNull();
    // A step that failed says Error in both places.
    const s5 = await open(user, 4, 'execute_tool refund');
    expect(within(s5.querySelector<HTMLElement>('.sd-meta')!).getByText('Error')).toBeTruthy();
    const failed = pane(s5, 'attributes').querySelector<HTMLElement>('dl.kv')!;
    await waitFor(() => expect(within(failed).getByText('Status').nextElementSibling?.textContent).toBe('Error'));
  });

  it('puts a failed step\'s error before the tabs', async () => {
    const { user } = renderWithApp({ routes: fixtures, hash: HASH });
    const s5 = await open(user, 4, S5.name);
    await within(s5).findAllByText(/refund not allowed for order 1234/);
    const err = s5.querySelector('.tv-err')!;
    expect(err.textContent).toContain('PermissionDenied');
    expect(err.compareDocumentPosition(strip(s5)) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
    const meta = s5.querySelector<HTMLElement>('.sd-meta')!;
    expect(within(meta).getByText('Error').getAttribute('data-tone')).toBe('fail');
    // Why it failed is a red chip, as in the step's row and the trace list; its time is a plain one.
    expect(within(meta).getByText('100 ms').closest('.chip')!.classList.contains('fail')).toBe(false);
    expect(within(meta).getByText('PermissionDenied').className).toContain('chip fail');
    expect(meta.querySelectorAll('.chip.fail')).toHaveLength(1);
  });

  it('a failed step with an error kind and no message says the kind once, in its red chip: no box that only repeats it', async () => {
    // The span failed with a kind and wrote no message: no exception event, no status message.
    const bare: SpanDetail = { span: { ...S5 }, text_format: 'span', input: { 'gen_ai.tool.call.arguments': { order_id: '1234' } }, output: {}, truncated: false, media: [] };
    const { user } = renderWithApp({ routes: [spanRoute(S5.span_id, bare), ...fixtures], hash: HASH });
    const s5 = await open(user, 4, S5.name);
    await waitFor(() => expect(pane(s5, 'input').textContent).toContain('1234'));
    const meta = s5.querySelector<HTMLElement>('.sd-meta')!;
    expect(within(meta).getByText('PermissionDenied').className).toContain('chip fail');
    expect(s5.querySelector('.tv-err')).toBeNull();
    // Above the tabs the kind stands once; the Attributes panel keeps it among the step's facts.
    expect(within(s5).getAllByText('PermissionDenied').filter((e) => !e.closest('[role="tabpanel"]'))).toHaveLength(1);
  });

  it('keeps the scores and comments on the page when the detail cannot be read, and says so once', async () => {
    const failing: FixtureRoute = {
      method: 'GET', path: `/admin/v1/traces/${AGENT_TRACE}/spans/${S3.span_id}`,
      reply: () => ({ status: 500, body: { error: { code: 'internal', message: 'internal error' } } }),
    };
    const { user } = renderWithApp({ routes: [failing, ...fixtures], hash: HASH });
    const s3 = await open(user, 2, 'execute_tool lookup_order');
    const retry = await within(s3).findByRole('button', { name: 'Try again' });
    expect(retry.compareDocumentPosition(strip(s3)) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
    expect(within(s3).queryByLabelText('Loading')).toBeNull();
    // The error is said once: the sections do not then claim the step has no text.
    expect(within(s3).getAllByText('internal error')).toHaveLength(1);
    expect(within(s3).queryByText('No input text.')).toBeNull();
    expect(within(s3).queryByText('No output text.')).toBeNull();
    expect(within(pane(s3, 'input')).getByText('Not loaded.')).toBeTruthy();
    expect(within(pane(s3, 'output')).getByText('Not loaded.')).toBeTruthy();
    // What the tree's row holds is still true, so the facts stay.
    expect(within(pane(s3, 'attributes')).getByText('Tool', { selector: 'dt' }).nextElementSibling?.textContent).toBe('lookup_order');
    await pick(user, s3, 'Feedback');
    expect(within(pane(s3, 'feedback')).getByRole('heading', { name: 'Scores' })).toBeTruthy();
  });
});

describe('step detail: the vendor of a step the app made itself', () => {
  const S2_CALL = S2.call_id!;
  const linked = (step: HTMLElement) => [...step.querySelector<HTMLElement>('.sd-tags')!.querySelectorAll('a')].map((a) => a.textContent);
  // The registry's vendors: two share an adapter, one is named by what its spans carry.
  const vendors: FixtureRoute = {
    method: 'GET', path: '/admin/v1/objects/vendor',
    reply: () => ({
      body: [
        { name: 'fake-a', spec: { adapter: 'fake' } }, { name: 'fake-b', spec: { adapter: 'fake' } },
        { name: 'cloud-east', spec: { adapter: 'other', otel_provider: 'cloud.fake' } },
      ].map((v) => ({ project: 'demo', kind: 'vendor', version: 1, ...v })),
    }),
  };
  // traceWith is the trace with its first model step changed.
  const traceWith = (over: Record<string, unknown>, root: Record<string, unknown> = {}): FixtureRoute => {
    const [first, , ...rest] = AGENT_SPANS;
    return {
      method: 'GET', path: `/admin/v1/traces/${AGENT_TRACE}`,
      reply: () => ({ body: { ...AGENT_DETAIL, spans: [{ ...first, ...root }, { ...S2, ...over }, ...rest] } }),
    };
  };

  it("is its ledger row's vendor when the span has a call, whatever the span names", async () => {
    // Two vendors share the adapter the span names; the server chose between them by the model's route, and the
    // ledger row holds its answer. The tag says that one, as the Calls list does.
    const row: FixtureRoute = {
      method: 'GET', path: `/admin/v1/calls/${S2_CALL}`,
      reply: () => ({ body: { call_id: S2_CALL, attempts: [{ id: S2_CALL, call_id: S2_CALL, attempt: 1, operation: 'support-bot.chat', model: 'small-1', vendor: 'fake-b', status: 'ok', cost_usd: 0.0012 }] } }),
    };
    const { user } = renderWithApp({ routes: [row, vendors, traceWith({ attributes: { 'gen_ai.system': 'fake' } }), ...fixtures], hash: HASH });
    const s2 = await open(user, 1, 'chat small-1');
    await waitFor(() => expect(linked(s2)).toEqual(['support-bot', 'support-bot.chat', 'small-1', 'fake-b']));
    expect(within(s2).getByRole('link', { name: 'fake-b' }).getAttribute('href')).toBe('#/vendors/fake-b');
  });

  it('names no vendor while the ledger row cannot be read', async () => {
    const gone: FixtureRoute = { method: 'GET', path: `/admin/v1/calls/${S2_CALL}`, reply: () => ({ status: 404, body: { error: { code: 'not_found', message: 'no such call' } } }) };
    const { user, calls } = renderWithApp({ routes: [gone, vendors, ...fixtures], hash: HASH });
    const s2 = await open(user, 1, 'chat small-1');
    await waitFor(() => expect(calls.some((c) => c.path === `/admin/v1/calls/${S2_CALL}`)).toBe(true));
    await within(s2).findByText('Where is order 1234?');
    expect(linked(s2)).toEqual(['support-bot', 'support-bot.chat', 'small-1']); // the span's own "fake-a" is not a guess to show
  });

  it('without a call it is the one registry vendor the span names, and none when the registry has two or none', async () => {
    const noCall = { call_id: undefined };
    // One vendor's spans carry that name.
    const one = renderWithApp({ routes: [vendors, traceWith({ ...noCall, attributes: { 'gen_ai.provider.name': 'cloud.fake' } }), ...fixtures], hash: HASH });
    const s2 = await open(one.user, 1, 'chat small-1');
    await waitFor(() => expect(linked(s2)).toEqual(['support-bot', 'support-bot.chat', 'small-1', 'cloud-east']));
    expect(one.calls.some((c) => c.path.startsWith('/admin/v1/calls/'))).toBe(false);
    cleanup();
    // Two vendors share the adapter: the span does not say which, so no tag guesses.
    const two = renderWithApp({ routes: [vendors, traceWith({ ...noCall, attributes: { 'gen_ai.system': 'fake' } }), ...fixtures], hash: HASH });
    const shared = await open(two.user, 1, 'chat small-1');
    await within(shared).findByText('Where is order 1234?');
    await waitFor(() => expect(two.calls.some((c) => c.path === '/admin/v1/objects/vendor')).toBe(true));
    expect(linked(shared)).toEqual(['support-bot', 'support-bot.chat', 'small-1']);
    cleanup();
    // A name the registry does not have is no vendor of it.
    const none = renderWithApp({ routes: [vendors, traceWith({ ...noCall, attributes: { 'gen_ai.system': 'nobody' } }), ...fixtures], hash: HASH });
    const unknown = await open(none.user, 1, 'chat small-1');
    await within(unknown).findByText('Where is order 1234?');
    await waitFor(() => expect(none.calls.some((c) => c.path === '/admin/v1/objects/vendor')).toBe(true));
    expect(linked(unknown)).toEqual(['support-bot', 'support-bot.chat', 'small-1']);
  });

  it('a step that is no model call names no vendor, though its span carries a provider', async () => {
    const { user } = renderWithApp({
      routes: [vendors, traceWith({}, { attributes: { 'gen_ai.operation.name': 'invoke_agent', 'gen_ai.agent.name': 'support-bot', 'gen_ai.provider.name': 'fake-a' } }), ...fixtures, ...callFixtures],
      hash: HASH,
    });
    const root = await open(user, 0, 'invoke_agent support-bot');
    await within(root).findByRole('tablist', { name: 'Step sections' });
    await waitFor(() => expect(root.querySelector('[aria-busy="true"]')).toBeNull());
    expect(within(root).queryByRole('link', { name: 'fake-a' })).toBeNull();
  });
});

describe('step detail: a step that ran for no record', () => {
  it('says its kind after its measures, and draws no tags line for it alone', async () => {
    // The trace names no agent, and a tool step names no operation and no model: nothing to link.
    const [root, ...rest] = AGENT_SPANS;
    const bare: FixtureRoute = {
      method: 'GET', path: `/admin/v1/traces/${AGENT_TRACE}`,
      reply: () => ({ body: { ...AGENT_DETAIL, spans: [{ ...root, agent: undefined }, ...rest] } }),
    };
    const { user } = renderWithApp({ routes: [bare, ...fixtures], hash: HASH });
    const s3 = await open(user, 2, 'execute_tool lookup_order');
    expect(s3.querySelector('.sd-tags')).toBeNull();
    const meta = s3.querySelector<HTMLElement>('.sd-meta')!;
    expect([meta.firstElementChild!.textContent, ...[...meta.querySelectorAll('.chip')].map((c) => c.textContent)]).toEqual(['Success', '150\u00a0ms', 'Tool']);
  });
});

describe('step detail: a step that went through bobr', () => {
  it('opens the call in the same frame', async () => {
    const { user } = renderWithApp({ routes: [...fixtures, ...callFixtures], hash: HASH });
    // The step keeps its row's name; the operation it ran for is one of its tags.
    const panel = await open(user, 5, 'chat large-1');
    await within(panel).findByRole('link', { name: 'support.reply' });
    expect(within(panel).getByRole('link', { name: 'Open call' })).toBeTruthy();
    // The call's own reader draws it with the same tabs: one panel at a time.
    expect(strip(panel)).toBeTruthy();
    expect(shown(panel)).toEqual(['input']);
    // The trace's ledger leads the call; the call adds no second list of attempts under Attributes.
    expect(within(panel).getAllByRole('region', { name: 'Attempts' })).toHaveLength(1);
    await pick(user, panel, 'Attributes');
    expect(shown(panel)).toEqual(['attributes']);
    expect(within(pane(panel, 'attributes')).queryByRole('heading', { name: 'Attempts' })).toBeNull();
    // The step keeps the row's measures and says the records it ran for, as linked tags.
    const meta = panel.querySelector<HTMLElement>('.sd-meta')!;
    expect(within(meta).getByText('Success')).toBeTruthy();
    expect(within(meta).getByText('2.2 s')).toBeTruthy();
    expect(within(meta).getByText('fell back').classList.contains('warn')).toBe(true);
    // "fell back" says from which vendor to which: in its tooltip, and as the two vendors' tags in the tags' line,
    // the one tried first, an arrow, the one that answered.
    expect(within(meta).getByText('fell back').getAttribute('title')).toBe('Fell back from fake-a to fake-b');
    const tags = panel.querySelector<HTMLElement>('.sd-tags')!;
    expect([...tags.querySelectorAll('a')].map((a) => a.textContent)).toEqual(['support-bot', 'support.reply', 'large-1', 'fake-a', 'fake-b']);
    const fell = within(tags).getByRole('group', { name: 'Fell back from fake-a to fake-b' });
    expect([...fell.children].map((c) => c.tagName.toLowerCase())).toEqual(['a', 'svg', 'a']);
    expect([...fell.querySelectorAll('a')].map((a) => [a.textContent, a.getAttribute('href'), a.className])).toEqual([
      ['fake-a', '#/vendors/fake-a', 'chip ol'], ['fake-b', '#/vendors/fake-b', 'chip ol'],
    ]);
    // The first line is the status and the measures alone, which go to the next line together when they do not
    // fit beside it. That it went through bobr, and what kind of step it is, follow the linked tags on the line
    // under it, as plain chips of that line.
    expect([...meta.children].map((c) => c.className.split(' ').at(-1))).toEqual(['sd-st', 'chips']);
    expect([...meta.lastElementChild!.children].map((c) => c.textContent)).toEqual(['2.2\u00a0s', 'fell back', '4.8k tokens', '$0.0258']);
    expect([...tags.children].slice(-2).map((c) => [c.textContent, c.className])).toEqual([['through bobr', 'chip'], ['Model call', 'chip']]);
    expect(panel.querySelector('.sd-h .sd-kind')!.getAttribute('title')).toBe('Model call, through bobr');
    expect(within(tags).getByRole('link', { name: 'fake-b' }).getAttribute('href')).toBe('#/vendors/fake-b');
  });
});

describe('step detail: feedback', () => {
  const scores = [{ id: 'sc-1', name: 'tone', source: 'judge', state: 'scored', choice: 'friendly', span_id: S3.span_id, created_at: new Date().toISOString(), trace_id: AGENT_TRACE }];
  const onStep: FixtureRoute = { method: 'GET', path: `/admin/v1/traces/${AGENT_TRACE}/scores`, reply: () => ({ body: { scores } }) };
  const PEEK = `#/traces?peek=${AGENT_TRACE}&span=${S3.span_id}`;

  it("counts the step's scores and comments in its tab, and Add feedback goes to the form", async () => {
    const { user } = renderWithApp({ routes: [onStep, ...feedbackFixtures(), ...fixtures], hash: PEEK, search: '?fixture=key' });
    sessionStorage.setItem('bobr-key', 'bobr_test_key');
    const step = await screen.findByRole('region', { name: 'Step' });
    await waitFor(() => expect(tabNamed(step, 'Feedback').textContent).toBe('Feedback 1'));
    // The tab holds the count; its panel is out of view until it is picked, and has Add feedback on a line over it.
    expect(shown(step)).toEqual(['input']);
    await pick(user, step, 'Feedback');
    const feedback = pane(step, 'feedback');
    const add = within(feedback).getByRole('button', { name: 'Add feedback' });
    expect(add.closest('.sd-panel-h')).toBe(feedback.firstElementChild);
    await user.click(add);
    expect(shown(step)).toEqual(['feedback']);
    await waitFor(() => expect(document.activeElement).toBe(within(within(feedback).getByRole('form', { name: 'Add a score' })).getByLabelText('Name')));
  });

  it('offers no Add feedback where nothing can be added', async () => {
    // The demo's trace is sensitive and the sign-in is a person's: no score form, and no comment is kept.
    const { user } = renderWithApp({ routes: [onStep, ...feedbackFixtures(), ...fixtures], hash: PEEK });
    const step = await screen.findByRole('region', { name: 'Step' });
    await waitFor(() => expect(tabNamed(step, 'Feedback').textContent).toBe('Feedback 1'));
    await user.click(tabNamed(step, 'Feedback'));
    expect(within(step).queryByRole('button', { name: 'Add feedback' })).toBeNull();
  });
});
