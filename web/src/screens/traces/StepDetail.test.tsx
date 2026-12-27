// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from 'vitest';
import { screen, waitFor, within } from '@testing-library/react';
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

describe('step detail: a span', () => {
  it('shows the step as chips, four tabs and four sections', async () => {
    const { user } = renderWithApp({ routes: fixtures, hash: HASH });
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
    // Each tab says how much its section holds: the messages, the facts and attributes, the scores and comments.
    const tabs = within(within(s2).getByRole('navigation', { name: 'Step sections' })).getAllByRole('button');
    await waitFor(() => expect(tabs.map((t) => t.textContent)).toEqual(['Input 2', 'Output 1', 'Attributes 8', 'Feedback 0']));
    for (const name of ['Input', 'Output', 'Attributes', 'Feedback']) expect(within(s2).getByRole('region', { name })).toBeTruthy();
    expect(within(within(s2).getByRole('region', { name: 'Input' })).getByText('2 messages')).toBeTruthy();
    expect(within(within(s2).getByRole('region', { name: 'Output' })).getByText('1 message')).toBeTruthy();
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

  it("draws a model step's messages as cards and switches them to JSON", async () => {
    const { user } = renderWithApp({ routes: fixtures, hash: HASH });
    const s2 = await open(user, 1, 'chat small-1');
    const input = within(s2).getByRole('region', { name: 'Input' });
    const asked = await within(input).findByText('Where is order 1234?');
    expect(asked.closest('article')!.getAttribute('aria-label')).toBe('User message');
    const output = within(s2).getByRole('region', { name: 'Output' });
    expect(within(output).getByText('lookup_order').closest('article')).toBeTruthy();
    await user.click(within(within(input).getByRole('group', { name: 'Input format' })).getByRole('button', { name: 'JSON' }));
    // The JSON side is the request as it was sent: its own keys, lowercase roles, nothing around it.
    await waitFor(() => expect(input.textContent).toContain('"text": "Where is order 1234?"'));
    expect(input.textContent).toContain('"role": "user"');
    expect(input.textContent).toContain('"system": [');
    // Output keeps its own format.
    expect(within(output).getByRole('button', { name: 'Rendered' }).getAttribute('aria-pressed')).toBe('true');
  });

  it("draws a span's own input as rows, with its JSON one press away", async () => {
    const { user } = renderWithApp({ routes: fixtures, hash: HASH });
    const s3 = await open(user, 2, 'execute_tool lookup_order');
    const input = within(s3).getByRole('region', { name: 'Input' });
    const [arg] = await within(input).findAllByText('order_id', { selector: 'dt' });
    expect(arg.nextElementSibling?.textContent).toBe('1234');
    expect(input.querySelector('pre')).toBeNull();
    await user.click(within(input).getByRole('button', { name: 'JSON' }));
    await waitFor(() => expect(input.querySelector('pre.msg-code')!.textContent).toContain('"order_id": "1234"'));
  });

  it('says so in each section when a step kept no text', async () => {
    const { user } = renderWithApp({
      routes: [spanRoute(S3.span_id, { span: S3, text_format: 'none', input: null, output: null, truncated: false, media: [] }), ...fixtures],
      hash: HASH,
    });
    const s3 = await open(user, 2, 'execute_tool lookup_order');
    expect(await within(s3).findByText('No text is stored for this step')).toBeTruthy();
    expect(within(s3).getByText('No input text.')).toBeTruthy();
    expect(within(s3).getByText('No output text.')).toBeTruthy();
    expect(within(s3).queryByRole('group', { name: 'Input format' })).toBeNull();
  });

  it("draws a step's facts and attributes as rows of keys and values", async () => {
    const { user } = renderWithApp({
      routes: [spanRoute(S3.span_id, { span: { ...S3, attributes: { 'gen_ai.tool.name': 'lookup_order', 'acme.attempt': '2' } }, text_format: 'none', input: null, output: null, truncated: false, media: [] }), ...fixtures],
      hash: HASH,
    });
    const s3 = await open(user, 2, 'execute_tool lookup_order');
    const attributes = within(s3).getByRole('region', { name: 'Attributes' });
    await within(attributes).findByText('acme.attempt');
    const [facts, attrs] = [...attributes.querySelectorAll<HTMLElement>('dl.kv')];
    expect(facts.classList.contains('plain')).toBe(true); // labels a person wrote, in the text font
    expect([...facts.querySelectorAll('dt')].map((d) => d.textContent)).toEqual(['Type', 'Status', 'Duration', 'Started', 'Service', 'Tool']);
    expect(within(facts).getByText('Type').nextElementSibling?.textContent).toBe('Tool');
    expect(within(facts).getByText('Status').nextElementSibling?.textContent).toBe('Success');
    // The attributes keep their keys as sent, sorted, in the code font.
    expect(attrs.classList.contains('plain')).toBe(false);
    expect([...attrs.querySelectorAll('dt')].map((d) => d.textContent)).toEqual(['acme.attempt', 'gen_ai.tool.name']);
    await waitFor(() => expect(within(within(s3).getByRole('navigation', { name: 'Step sections' })).getByRole('button', { name: /^Attributes/ }).textContent).toBe('Attributes 8'));
  });

  it("says one status for a step: its Attributes say what its header says", async () => {
    const { user } = renderWithApp({ routes: fixtures, hash: HASH });
    // The root did not fail itself, and a step under it did: it recovered, in its header and among its facts.
    const root = await open(user, 0, 'invoke_agent support-bot');
    const said = within(root.querySelector<HTMLElement>('.sd-meta')!).getByText('Recovered: 1 step under it failed');
    expect(said.getAttribute('data-tone')).toBe('warn');
    const facts = within(root).getByRole('region', { name: 'Attributes' }).querySelector<HTMLElement>('dl.kv')!;
    await within(facts).findByText('Status');
    const status = within(facts).getByText('Status').nextElementSibling as HTMLElement;
    expect(status.textContent).toBe('Recovered: 1 step under it failed');
    expect(status.querySelector('.si-w')!.getAttribute('data-tone')).toBe('warn');
    expect(within(facts).queryByText('Success')).toBeNull();
    // A step that failed says Error in both places.
    const s5 = await open(user, 4, 'execute_tool refund');
    expect(within(s5.querySelector<HTMLElement>('.sd-meta')!).getByText('Error')).toBeTruthy();
    const failed = within(s5).getByRole('region', { name: 'Attributes' }).querySelector<HTMLElement>('dl.kv')!;
    await waitFor(() => expect(within(failed).getByText('Status').nextElementSibling?.textContent).toBe('Error'));
  });

  it('puts a failed step\'s error before the tabs', async () => {
    const { user } = renderWithApp({ routes: fixtures, hash: HASH });
    const s5 = await open(user, 4, S5.name);
    await within(s5).findAllByText(/refund not allowed for order 1234/);
    const err = s5.querySelector('.tv-err')!;
    expect(err.textContent).toContain('PermissionDenied');
    expect(err.compareDocumentPosition(within(s5).getByRole('navigation', { name: 'Step sections' })) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
    const meta = s5.querySelector<HTMLElement>('.sd-meta')!;
    expect(within(meta).getByText('Error').getAttribute('data-tone')).toBe('fail');
    // The mark and its word say it once: the time and the reason are plain chips, as in the step's row.
    expect(within(meta).getByText('100 ms').closest('.chip')).toBeTruthy();
    expect(within(meta).getByText('PermissionDenied').classList.contains('chip')).toBe(true);
    expect(meta.querySelector('.chip.fail')).toBeNull();
  });

  it('keeps the scores and comments on the page when the detail cannot be read, and says so once', async () => {
    const failing: FixtureRoute = {
      method: 'GET', path: `/admin/v1/traces/${AGENT_TRACE}/spans/${S3.span_id}`,
      reply: () => ({ status: 500, body: { error: { code: 'internal', message: 'internal error' } } }),
    };
    const { user } = renderWithApp({ routes: [failing, ...fixtures], hash: HASH });
    const s3 = await open(user, 2, 'execute_tool lookup_order');
    const retry = await within(s3).findByRole('button', { name: 'Try again' });
    expect(retry.compareDocumentPosition(within(s3).getByRole('navigation', { name: 'Step sections' })) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
    expect(within(s3).queryByLabelText('Loading')).toBeNull();
    // The error is said once: the sections do not then claim the step has no text.
    expect(within(s3).getAllByText('internal error')).toHaveLength(1);
    expect(within(s3).queryByText('No input text.')).toBeNull();
    expect(within(s3).queryByText('No output text.')).toBeNull();
    expect(within(within(s3).getByRole('region', { name: 'Input' })).getByText('Not loaded.')).toBeTruthy();
    expect(within(within(s3).getByRole('region', { name: 'Output' })).getByText('Not loaded.')).toBeTruthy();
    // What the tree's row holds is still true, so the facts stay.
    expect(within(within(s3).getByRole('region', { name: 'Attributes' })).getByText('Tool', { selector: 'dt' }).nextElementSibling?.textContent).toBe('lookup_order');
    expect(within(within(s3).getByRole('region', { name: 'Feedback' })).getByRole('heading', { name: 'Scores' })).toBeTruthy();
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
    expect([meta.firstElementChild!.textContent, ...[...meta.querySelectorAll('.chip')].map((c) => c.textContent)]).toEqual(['Success', '150 ms', 'Tool']);
    expect(meta.querySelector('.sd-kinds')).toBeNull();
  });
});

describe('step detail: a step that went through bobr', () => {
  it('opens the call in the same frame', async () => {
    const { user } = renderWithApp({ routes: [...fixtures, ...callFixtures], hash: HASH });
    // The step keeps its row's name; the operation it ran for is one of its tags.
    const panel = await open(user, 5, 'chat large-1');
    await within(panel).findByRole('link', { name: 'support.reply' });
    expect(within(panel).getByRole('link', { name: 'Open call' })).toBeTruthy();
    expect(within(panel).getByRole('navigation', { name: 'Step sections' })).toBeTruthy();
    // The trace's ledger leads the call; the call adds no second list of attempts under Attributes.
    expect(within(panel).getAllByRole('region', { name: 'Attempts' })).toHaveLength(1);
    expect(within(within(panel).getByRole('region', { name: 'Attributes' })).queryByRole('heading', { name: 'Attempts' })).toBeNull();
    // The step keeps the row's measures and says the records it ran for, as linked tags.
    const meta = panel.querySelector<HTMLElement>('.sd-meta')!;
    expect(within(meta).getByText('Success')).toBeTruthy();
    expect(within(meta).getByText('2.2 s')).toBeTruthy();
    expect(within(meta).getByText('fell back').classList.contains('warn')).toBe(true);
    const tags = panel.querySelector<HTMLElement>('.sd-tags')!;
    expect([...tags.querySelectorAll('a')].map((a) => a.textContent)).toEqual(['support-bot', 'support.reply', 'large-1', 'fake-b']);
    // The first line is the status and the measures alone, which go to the next line together when they do not
    // fit beside it. That it went through bobr, and what kind of step it is, follow the linked tags on the line
    // under it, as plain chips of that line.
    expect([...meta.children].map((c) => c.className.split(' ').at(-1))).toEqual(['sd-st', 'chips']);
    expect([...meta.lastElementChild!.children].map((c) => c.textContent)).toEqual(['2.2 s', 'fell back', '4.8k tokens', '$0.03']);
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
    await waitFor(() => expect(within(within(step).getByRole('navigation', { name: 'Step sections' })).getByRole('button', { name: /^Feedback/ }).textContent).toBe('Feedback 1'));
    const feedback = within(step).getByRole('region', { name: 'Feedback' });
    const fold = within(feedback).getByRole('button', { name: 'Feedback' });
    expect(fold.getAttribute('aria-expanded')).toBe('false'); // folded beside the list
    // The count stands beside the title, and Add feedback at the end of the same line.
    const line = fold.closest('.fsec-h')!;
    expect(line.querySelector('.sd-n')!.textContent).toBe('1');
    const add = within(feedback).getByRole('button', { name: 'Add feedback' });
    expect(line.contains(add)).toBe(true);
    await user.click(add);
    expect(fold.getAttribute('aria-expanded')).toBe('true');
    await waitFor(() => expect(document.activeElement).toBe(within(within(feedback).getByRole('form', { name: 'Add a score' })).getByLabelText('Name')));
  });

  it('offers no Add feedback where nothing can be added', async () => {
    // The demo's trace is sensitive and the sign-in is a person's: no score form, and no comment is kept.
    renderWithApp({ routes: [onStep, ...feedbackFixtures(), ...fixtures], hash: PEEK });
    const step = await screen.findByRole('region', { name: 'Step' });
    await waitFor(() => expect(within(within(step).getByRole('navigation', { name: 'Step sections' })).getByRole('button', { name: /^Feedback/ }).textContent).toBe('Feedback 1'));
    expect(within(step).queryByRole('button', { name: 'Add feedback' })).toBeNull();
  });
});
