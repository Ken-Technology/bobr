// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from 'vitest';
import { screen, waitFor, within } from '@testing-library/react';
import type { FixtureRoute } from '../../fixtures/transport';
import { renderWithApp } from '../../test/render';
import { fixtures as callFixtures } from '../calls/fixtures';
import { AGENT_SPANS, AGENT_TRACE, fixtures } from './fixtures';
import type { SpanDetail } from './traces';

const HASH = `#/traces/t/${AGENT_TRACE}`;
const [, S2, S3, , S5] = AGENT_SPANS;
const spanRoute = (spanId: string, detail: SpanDetail): FixtureRoute => ({
  method: 'GET', path: `/admin/v1/traces/${AGENT_TRACE}/spans/${spanId}`, reply: () => ({ body: detail }),
});

// open presses the i-th row of the tree and waits for its panel.
async function open(user: ReturnType<typeof renderWithApp>['user'], i: number, name: string) {
  const list = await screen.findByRole('list', { name: 'Spans' });
  await user.click(within(list).getAllByRole('listitem')[i].querySelector<HTMLButtonElement>('button.tv-main')!);
  return screen.findByRole('complementary', { name });
}

describe('step detail: a span', () => {
  it('shows the step as chips, four tabs and four sections', async () => {
    const { user } = renderWithApp({ routes: fixtures, hash: HASH });
    const s2 = await open(user, 1, 'chat');
    const meta = s2.querySelector<HTMLElement>('.sd-meta')!;
    // The fixture's spans carry no status of their own (`status: 'unset'`), as most real spans do.
    expect(within(meta).getByText('No status')).toBeTruthy();
    expect(within(meta).getByText(S2.type)).toBeTruthy();
    expect(within(within(s2).getByRole('tablist', { name: 'Step' })).getAllByRole('tab').map((t) => t.textContent)).toEqual(['Input', 'Output', 'Attributes', 'Feedback']);
    for (const name of ['Input', 'Output', 'Attributes', 'Feedback']) expect(within(s2).getByRole('region', { name })).toBeTruthy();
    // The panel has its own title, so the frame draws no header line and no second name.
    expect(within(s2).queryByRole('heading', { name: 'chat', level: 2 })).toBeNull();
  });

  it("draws a model step's messages as cards and switches them to JSON", async () => {
    const { user } = renderWithApp({ routes: fixtures, hash: HASH });
    const s2 = await open(user, 1, 'chat');
    const input = within(s2).getByRole('region', { name: 'Input' });
    const asked = await within(input).findByText('Where is order 1234?');
    expect(asked.closest('article')!.getAttribute('aria-label')).toBe('User message');
    const output = within(s2).getByRole('region', { name: 'Output' });
    expect(within(output).getByText('lookup_order').closest('article')).toBeTruthy();
    await user.click(within(within(input).getByRole('group', { name: 'Input format' })).getByRole('button', { name: 'JSON' }));
    // The whole section, not its first code block: the system turn comes first.
    await waitFor(() => expect(input.textContent).toContain('"content": "Where is order 1234?"'));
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

  it('puts a failed step\'s error before the tabs', async () => {
    const { user } = renderWithApp({ routes: fixtures, hash: HASH });
    const s5 = await open(user, 4, S5.name);
    await within(s5).findAllByText(/refund not allowed for order 1234/);
    const err = s5.querySelector('.tv-err')!;
    expect(err.textContent).toContain('PermissionDenied');
    expect(err.compareDocumentPosition(within(s5).getByRole('tablist', { name: 'Step' })) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
    expect(within(s5.querySelector<HTMLElement>('.sd-meta')!).getByText('Error')).toBeTruthy();
  });

  it('keeps the scores and comments on the page when the detail cannot be read, and says so once', async () => {
    const failing: FixtureRoute = {
      method: 'GET', path: `/admin/v1/traces/${AGENT_TRACE}/spans/${S3.span_id}`,
      reply: () => ({ status: 500, body: { error: { code: 'internal', message: 'internal error' } } }),
    };
    const { user } = renderWithApp({ routes: [failing, ...fixtures], hash: HASH });
    const s3 = await open(user, 2, 'execute_tool lookup_order');
    const retry = await within(s3).findByRole('button', { name: 'Try again' });
    expect(retry.compareDocumentPosition(within(s3).getByRole('tablist', { name: 'Step' })) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
    expect(within(s3).queryByLabelText('Loading')).toBeNull();
    expect(within(within(s3).getByRole('region', { name: 'Feedback' })).getByRole('heading', { name: 'Scores' })).toBeTruthy();
  });
});

describe('step detail: a step that went through bobr', () => {
  it('opens the call in the same frame', async () => {
    const { user } = renderWithApp({ routes: [...fixtures, ...callFixtures], hash: HASH });
    const list = await screen.findByRole('list', { name: 'Spans' });
    await user.click(within(list).getAllByRole('listitem')[5].querySelector<HTMLButtonElement>('button.tv-main')!);
    await waitFor(() => expect(document.querySelector('.cpanel .cp-t')?.textContent).toContain('support.reply'));
    const panel = document.querySelector<HTMLElement>('.cpanel')!;
    expect(within(panel).getByRole('tablist', { name: 'Step' })).toBeTruthy();
    expect(within(within(panel).getByRole('region', { name: 'Attributes' })).getByRole('heading', { name: 'Attempts' })).toBeTruthy();
  });
});
