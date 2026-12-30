// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from 'vitest';
import { cleanup, screen, waitFor, within } from '@testing-library/react';
import type { ApiRequest } from '../../api/client';
import type { CallRow, CaptureText, Role4Key } from '../../api/types';
import { type FixtureRoute, fixtureTransport } from '../../fixtures/transport';
import { renderWithApp } from '../../test/render';
import { fixtures as datasetFixtures } from '../datasets/fixtures';
import type { TraceScore } from './Feedback';
import { AGENT_CALL, AGENT_DETAIL, AGENT_SPANS, AGENT_TRACE, feedbackFixtures, fixtures } from './fixtures';
import type { TraceDetail } from './traces';

const HASH = `#/traces/t/${AGENT_TRACE}`;
const [, S2, S3, , S5] = AGENT_SPANS;
const NOW = new Date().toISOString();

// me answers /admin/v1/me with a person, or a key, of role.
const me = (name: string, role: Role4Key, kind: 'user' | 'key' = 'user'): FixtureRoute => ({
  method: 'GET', path: '/admin/v1/me', reply: () => ({ body: { project: 'demo', name, kind, role } }),
});
const detailRoute = (detail: TraceDetail): FixtureRoute => ({
  method: 'GET', path: `/admin/v1/traces/${AGENT_TRACE}`, reply: () => ({ body: detail }),
});
const sent = (calls: ApiRequest[], method: string, path: string | RegExp) =>
  calls.filter((c) => c.method === method && (typeof path === 'string' ? c.path === path : path.test(c.path)));
const bodyOf = (c: ApiRequest) => JSON.parse(c.body!) as unknown;

// OPEN is the agent run as a trace that is not sensitive, which reaches every form: the demo's is
// sensitive, its gateway call being zero-retention.
const OPEN: TraceDetail = { ...AGENT_DETAIL, trace: { ...AGENT_DETAIL.trace, sensitive: false } };

// show renders the trace view of OPEN over fresh scores and comments. key signs in with an API key:
// the base /healthz answers key mode, and the key is stored before the session reads it.
function show(routes: FixtureRoute[] = [], key = false) {
  const out = renderWithApp({ routes: [...routes, detailRoute(OPEN), ...feedbackFixtures(), ...fixtures], hash: HASH, search: key ? '?fixture=key' : undefined });
  if (key) sessionStorage.setItem('bobr-key', 'bobr_test_key');
  return out;
}

// open presses the i-th row of the tree and waits for its step, at the right of the split.
async function open(user: ReturnType<typeof renderWithApp>['user'], i: number) {
  const list = await screen.findByRole('list', { name: 'Steps' });
  await user.click(within(list).getAllByRole('listitem')[i].querySelector<HTMLButtonElement>('button.tv-main')!);
  // The step is named as its row is: a model step carries its model.
  const s = AGENT_SPANS[i];
  const step = await screen.findByRole('region', { name: 'Step' });
  await within(step).findByRole('heading', { name: s.model ? `${s.name} ${s.model}` : s.name, level: 2 });
  // The scores and the comments are the Feedback tab's panel.
  await user.click(within(step).getByRole('tab', { name: /^Feedback/ }));
  return step;
}
const region = (panel: HTMLElement, name: 'Scores' | 'Comments') => within(panel).findByRole('region', { name });
const itemOf = (el: HTMLElement) => el.closest<HTMLElement>('.tv-fb-item')!;

describe('span panel: a trace with no stored root span', () => {
  // A trace still running often has its root exported last: the tree's first root, S1, stands in for it.
  const noRoot = { ...OPEN, trace: { ...OPEN.trace, root_span_id: undefined } };

  it('trace scores and comments show on the first root, and its forms post on the trace', async () => {
    const { user, calls } = show([detailRoute(noRoot), me('ana@example.com', 'admin')]);
    const s1 = await open(user, 0);
    const scores = await region(s1, 'Scores');
    expect(await within(scores).findByText('helpfulness')).toBeTruthy();
    expect(within(scores).getByText(`bobr score add --trace ${AGENT_TRACE} --name <name> --value <value>`)).toBeTruthy();
    const comments = await region(s1, 'Comments');
    await user.type(within(comments).getByRole('textbox', { name: 'New comment' }), 'still running');
    await user.click(within(comments).getByRole('button', { name: 'Comment' }));
    await waitFor(() => expect(sent(calls, 'POST', '/admin/v1/comments')).toHaveLength(1));
    expect(bodyOf(sent(calls, 'POST', '/admin/v1/comments')[0])).toEqual({ trace_id: AGENT_TRACE, text: 'still running' });
    expect(await within(comments).findByText('still running')).toBeTruthy();

    // S5 is not the root: no trace score there.
    const s5 = await region(await open(user, 4), 'Scores');
    await within(s5).findByText('correct');
    expect(within(s5).queryByText('helpfulness')).toBeNull();
  });
});

describe('span panel: scores', () => {
  it('scores show on their steps', async () => {
    const { user } = show();
    const s1 = await region(await open(user, 0), 'Scores');
    const help = itemOf(await within(s1).findByText('helpfulness')); // a score on the trace shows on the root
    expect(within(help).getByText('0.9')).toBeTruthy();
    expect(within(help).getByText('good')).toBeTruthy();
    expect(within(help).getByText('imported').classList.contains('pill')).toBe(true);
    expect(within(s1).queryByText('correct')).toBeNull();

    const s5 = await region(await open(user, 4), 'Scores');
    const correct = itemOf(await within(s5).findByText('correct'));
    expect(within(correct).getByText('0')).toBeTruthy();
    expect(within(correct).getByText('feedback').classList.contains('pill')).toBe(true);
    expect(within(correct).getByText('It said it could refund.')).toBeTruthy();
    expect(within(s5).queryByText('helpfulness')).toBeNull();

    const s3 = await region(await open(user, 2), 'Scores');
    expect(await within(s3).findByText('No scores on this step.')).toBeTruthy();
    expect(within(s3).queryByText('helpfulness')).toBeNull();
    expect(within(s3).queryByText('correct')).toBeNull();
    cleanup();

    // A score on S2's call and no span shows on S2; a span id wins over a call id.
    const scores: TraceScore[] = [
      { id: 'sc-1', name: 'tone', source: 'judge', state: 'scored', choice: 'friendly', call_id: S2.call_id, created_at: NOW, trace_id: AGENT_TRACE },
      { id: 'sc-2', name: 'grounded', source: 'code', state: 'scored', value: 1, call_id: S2.call_id, span_id: S3.span_id, created_at: NOW, trace_id: AGENT_TRACE },
    ];
    const onCall: FixtureRoute = { method: 'GET', path: `/admin/v1/traces/${AGENT_TRACE}/scores`, reply: () => ({ body: { scores } }) };
    const second = show([onCall]);
    const s2 = await region(await open(second.user, 1), 'Scores');
    const tone = itemOf(await within(s2).findByText('tone'));
    expect(within(tone).getByText('friendly')).toBeTruthy();
    expect(within(tone).getByText('just now')).toBeTruthy();
    expect(within(s2).queryByText('grounded')).toBeNull();
    const s3b = await region(await open(second.user, 2), 'Scores');
    expect(await within(s3b).findByText('grounded')).toBeTruthy();
  });

  it('a score keeps every whole digit and up to four decimals: it is not rounded to four digits', async () => {
    const score = (id: string, name: string, value: number): TraceScore =>
      ({ id, name, source: 'code', state: 'scored', value, created_at: NOW, trace_id: AGENT_TRACE });
    const scores = [
      score('n-1', 'tokens_used', 12345), score('n-2', 'latency_ms', 98765.4), score('n-3', 'recall', 0.82349), score('n-4', 'drift', -0.00001),
      score('n-5', 'margin', 1234.56789), score('n-6', 'huge', 1e21),
    ];
    const route: FixtureRoute = { method: 'GET', path: `/admin/v1/traces/${AGENT_TRACE}/scores`, reply: () => ({ body: { scores } }) };
    const { user } = show([route]);
    const s1 = await region(await open(user, 0), 'Scores');
    const valueOf = async (name: string) => itemOf(await within(s1).findByText(name)).querySelector('.tv-fb-h .mono')!.textContent;
    expect(await valueOf('tokens_used')).toBe('12345');
    expect(await valueOf('latency_ms')).toBe('98765.4');
    expect(await valueOf('recall')).toBe('0.8235');
    expect(await valueOf('drift')).toBe('0'); // what rounds to nothing has no sign
    expect(await valueOf('margin')).toBe('1234.5679');
    expect(await valueOf('huge')).toBe('1000000000000000000000'); // never an exponent
  });

  it('adds a score to a step with a key sign-in', async () => {
    const { user, calls } = show([], true);
    const s5 = await open(user, 4);
    const form = await within(s5).findByRole('form', { name: 'Add a score' });
    const add = within(form).getByRole<HTMLButtonElement>('button', { name: 'Add' });
    expect(add.disabled).toBe(true); // a name and a value or a choice first
    expect(within(form).getByLabelText('Comment')).toBeTruthy();
    await user.type(within(form).getByLabelText('Name'), 'correct');
    await user.type(within(form).getByLabelText('Value'), '1');
    await user.click(add);
    await waitFor(() => expect(sent(calls, 'POST', '/v1/scores')).toHaveLength(1));
    const post = sent(calls, 'POST', '/v1/scores')[0];
    expect(bodyOf(post)).toEqual({ scores: [{ trace_id: AGENT_TRACE, span_id: '00f067aa0ba90204', name: 'correct', value: 1 }] });
    expect(post.headers['Authorization']).toBe('Bearer bobr_test_key');
    const list = await region(s5, 'Scores');
    await waitFor(() => expect(within(list).getAllByText('correct')).toHaveLength(2)); // the list reloads
    expect(within(form).getByLabelText<HTMLInputElement>('Name').value).toBe('');
    expect((await screen.findByRole('status')).textContent).toBe('Added the score.'); // the page says it is done

    // On the root the score is on the trace: no span_id. Choice counts when Value is empty.
    const s1 = await open(user, 0);
    const f1 = await within(s1).findByRole('form', { name: 'Add a score' });
    await user.type(within(f1).getByLabelText('Name'), 'tone');
    await user.type(within(f1).getByLabelText('Choice'), 'friendly');
    await user.type(within(f1).getByLabelText('Comment'), 'kind words');
    await user.click(within(f1).getByRole('button', { name: 'Add' }));
    await waitFor(() => expect(sent(calls, 'POST', '/v1/scores')).toHaveLength(2));
    expect(bodyOf(sent(calls, 'POST', '/v1/scores')[1])).toEqual({ scores: [{ trace_id: AGENT_TRACE, name: 'tone', choice: 'friendly', comment: 'kind words' }] });
    expect(await within(s1).findByText('friendly')).toBeTruthy();
    cleanup();

    // An error answer shows its message and keeps the form.
    const refused: FixtureRoute = {
      method: 'POST', path: '/v1/scores', reply: () => ({ status: 403, body: { error: { code: 'forbidden', message: 'this key cannot score calls' } } }),
    };
    const second = show([refused], true);
    const s3 = await open(second.user, 2);
    const f3 = await within(s3).findByRole('form', { name: 'Add a score' });
    await second.user.type(within(f3).getByLabelText('Name'), 'correct');
    await second.user.type(within(f3).getByLabelText('Value'), '0.5');
    await second.user.click(within(f3).getByRole('button', { name: 'Add' }));
    expect((await within(f3).findByRole('alert')).textContent).toBe('this key cannot score calls');
    expect(within(f3).getByLabelText<HTMLInputElement>('Name').value).toBe('correct');
    expect(within(f3).getByLabelText<HTMLInputElement>('Value').value).toBe('0.5');
    expect(screen.queryByText('Added the score.')).toBeNull(); // nothing was added, so nothing says so
  });

  it('a session sign-in shows the command instead of the score form', async () => {
    const { user, calls } = show([me('ana@example.com', 'admin')]);
    const s5 = await open(user, 4);
    const list = await region(s5, 'Scores');
    await within(list).findByText('correct');
    expect(within(s5).queryByRole('form', { name: 'Add a score' })).toBeNull();
    expect(list.textContent).toContain('Scoring from the app needs an API key sign-in. From a terminal:');
    expect(within(list).getByText(`bobr score add --trace ${AGENT_TRACE} --span 00f067aa0ba90204 --name <name> --value <value>`)).toBeTruthy();
    expect(within(s5).queryByRole('button', { name: /delete score/i })).toBeNull(); // no route deletes a score

    const root = await region(await open(user, 0), 'Scores');
    expect(within(root).getByText(`bobr score add --trace ${AGENT_TRACE} --name <name> --value <value>`)).toBeTruthy();
    expect(sent(calls, 'POST', '/v1/scores')).toHaveLength(0);
  });
});

describe('span panel: a span detail that fails', () => {
  it('still shows the scores and comments', async () => {
    const failed: FixtureRoute = {
      method: 'GET', path: `/admin/v1/traces/${AGENT_TRACE}/spans/${S5.span_id}`,
      reply: () => ({ status: 500, body: { error: { code: 'internal', message: 'the span store did not answer' } } }),
    };
    const { user } = show([failed, me('ana@example.com', 'admin')]);
    const s5 = await open(user, 4);
    expect(await within(s5).findByText('the span store did not answer')).toBeTruthy();
    expect(await within(await region(s5, 'Scores')).findByText('correct')).toBeTruthy();
    expect(await within(await region(s5, 'Comments')).findByText('refund tool lacks permission')).toBeTruthy();
  });
});

describe('feedback fixtures', () => {
  it('give an added score and comment ids no seeded one has', async () => {
    const answer = fixtureTransport(feedbackFixtures());
    const req = (method: string, path: string, body?: unknown, query = '') =>
      answer({ method, path, query: new URLSearchParams(query), headers: {}, body: body === undefined ? undefined : JSON.stringify(body) })
        .then((r) => JSON.parse(r.body) as Record<string, unknown>);
    const seeded = await req('GET', `/admin/v1/traces/${AGENT_TRACE}/scores`);
    const seededComments = await req('GET', '/admin/v1/comments', undefined, `trace=${AGENT_TRACE}`);
    const added = await req('POST', '/v1/scores', { scores: [{ trace_id: AGENT_TRACE, name: 'tone', value: 1 }] });
    const comment = await req('POST', '/admin/v1/comments', { trace_id: AGENT_TRACE, text: 'hi' });
    const ids = (list: unknown) => (list as { id: string }[]).map((x) => x.id);
    expect(ids(seeded.scores)).not.toContain(ids(added.scores)[0]);
    expect(ids(seededComments.comments)).not.toContain(comment.id);
  });
});

const ANA = {
  id: '019b7680-c000-7000-8000-000000000001', trace_id: AGENT_TRACE, span_id: S5.span_id, author: 'ana@example.com',
  text: 'refund tool lacks permission', created_at: NOW, can_delete: false,
};
const BOB = { ...ANA, id: '019b7680-c000-7000-8000-0000000000b0', author: 'bob@example.com', text: 'I asked the tool owner' };
const FORBIDDEN = `comment ${ANA.id} was posted by another key; only that key or an admin key can delete it`;

// thread answers S5's two comments, Ana's and Bob's, with can_delete set on the ids in deletable, as the server
// tells the caller; a delete of Ana's answers 403 when refuse is set.
function thread(deletable: string[] = [], refuse = false): FixtureRoute[] {
  let list = [ANA, BOB];
  return [
    { method: 'GET', path: '/admin/v1/comments', reply: () => ({ body: { comments: list.map((c) => ({ ...c, can_delete: deletable.includes(c.id) })) } }) },
    {
      method: 'DELETE', path: /^\/admin\/v1\/comments\/(.+)$/,
      reply: (_req, m) => {
        if (refuse && m![1] === ANA.id) return { status: 403, body: { error: { code: 'forbidden', message: FORBIDDEN } } };
        list = list.filter((c) => c.id !== m![1]);
        return { body: { id: m![1], deleted: true } };
      },
    },
  ];
}

describe('span panel: comments', () => {
  it('comments show and a change key adds one', async () => {
    const { user, calls } = show([me('ci', 'change', 'key')], true);
    const s5 = await region(await open(user, 4), 'Comments');
    const ana = itemOf(await within(s5).findByText('refund tool lacks permission'));
    expect(within(ana).getByText('ana@example.com')).toBeTruthy();
    expect(within(ana).getByText('refund tool lacks permission').tagName).toBe('P');

    // 1 to 4,000 characters: the button is disabled outside that.
    const box = within(s5).getByRole<HTMLTextAreaElement>('textbox', { name: 'New comment' });
    const send = within(s5).getByRole<HTMLButtonElement>('button', { name: 'Comment' });
    expect(send.disabled).toBe(true);
    await user.click(box);
    await user.paste('x'.repeat(4001));
    expect(within(s5).getByText('4,001 / 4,000')).toBeTruthy();
    expect(send.disabled).toBe(true);
    await user.type(box, '{Backspace}');
    expect(within(s5).getByText('4,000 / 4,000')).toBeTruthy();
    expect(send.disabled).toBe(false);
    await user.clear(box);
    expect(send.disabled).toBe(true);

    await user.type(box, 'the tool needs the <b>refund</b> scope');
    await user.click(send);
    await waitFor(() => expect(sent(calls, 'POST', '/admin/v1/comments')).toHaveLength(1));
    expect(bodyOf(sent(calls, 'POST', '/admin/v1/comments')[0])).toEqual({
      trace_id: AGENT_TRACE, span_id: '00f067aa0ba90204', text: 'the tool needs the <b>refund</b> scope',
    });
    expect(await within(s5).findByText('the tool needs the <b>refund</b> scope')).toBeTruthy(); // reloaded, as text
    expect(await screen.findByText('Added the comment.')).toBeTruthy();
    expect(s5.querySelector('b.tv-fb-text, .tv-fb-text b')).toBeNull();
    expect(box.value).toBe('');

    // On the root the comment is on the trace: no span_id; S5's comments stay on S5.
    const s1 = await region(await open(user, 0), 'Comments');
    expect(await within(s1).findByText('No comments on this step.')).toBeTruthy();
    expect(within(s1).queryByText('refund tool lacks permission')).toBeNull();
    await user.type(within(s1).getByRole('textbox', { name: 'New comment' }), 'whole run looks fine');
    await user.click(within(s1).getByRole('button', { name: 'Comment' }));
    await waitFor(() => expect(sent(calls, 'POST', '/admin/v1/comments')).toHaveLength(2));
    expect(bodyOf(sent(calls, 'POST', '/admin/v1/comments')[1])).toEqual({ trace_id: AGENT_TRACE, text: 'whole run looks fine' });
    expect(await within(s1).findByText('whole run looks fine')).toBeTruthy();
    cleanup();

    // A read role sees the comments and no form.
    const reader = show([me('reader@example.com', 'read')]);
    const r5 = await region(await open(reader.user, 4), 'Comments');
    expect(await within(r5).findByText('refund tool lacks permission')).toBeTruthy();
    expect(within(r5).queryByRole('textbox')).toBeNull();
    expect(within(r5).queryByRole('button', { name: 'Comment' })).toBeNull();
  });

  it('Delete shows only on a comment the server says the caller may delete', async () => {
    const { user, calls } = show([me('bob@example.com', 'change'), ...thread([BOB.id])]);
    const s5 = await region(await open(user, 4), 'Comments');
    const ana = itemOf(await within(s5).findByText('refund tool lacks permission'));
    const bob = itemOf(within(s5).getByText('I asked the tool owner'));
    expect(within(ana).queryByRole('button', { name: 'Delete comment' })).toBeNull();
    await user.click(within(bob).getByRole('button', { name: 'Delete comment' }));
    expect(within(bob).getByText('Delete this comment?')).toBeTruthy();
    expect(sent(calls, 'DELETE', /^\/admin\/v1\/comments\//)).toHaveLength(0); // it asks first
    expect(screen.queryByText('Deleted the comment.')).toBeNull();
    const del = within(bob).getByRole('button', { name: 'Delete' });
    expect(del.classList.contains('dng')).toBe(true); // the kit's danger button: it takes the comment away for good
    expect(within(bob).getByRole('button', { name: 'Cancel' }).classList.contains('dng')).toBe(false);
    await user.click(del);
    await waitFor(() => expect(within(s5).queryByText('I asked the tool owner')).toBeNull()); // reloaded
    expect(await screen.findByText('Deleted the comment.')).toBeTruthy();
    expect(sent(calls, 'DELETE', /^\/admin\/v1\/comments\//).map((c) => c.path)).toEqual([`/admin/v1/comments/${BOB.id}`]);
    expect(within(s5).getByText('refund tool lacks permission')).toBeTruthy();
    cleanup();

    // A comment an admin imported in Ana's name is not hers to delete: its author is her name, but the server says no.
    const imported = show([me('ana@example.com', 'change'), ...thread([BOB.id])]);
    const i5 = await region(await open(imported.user, 4), 'Comments');
    const anaImported = itemOf(await within(i5).findByText('refund tool lacks permission'));
    expect(within(anaImported).getByText('ana@example.com')).toBeTruthy();
    expect(within(anaImported).queryByRole('button', { name: 'Delete comment' })).toBeNull();
    cleanup();

    // The author with the read role cannot delete either.
    const reader = show([me('ana@example.com', 'read'), ...thread()]);
    const r5 = await region(await open(reader.user, 4), 'Comments');
    await within(r5).findByText('refund tool lacks permission');
    expect(within(r5).queryByRole('button', { name: 'Delete comment' })).toBeNull();
    cleanup();

    // An admin deletes any; a 403 shows its message and keeps the comment.
    const admin = show([me('root@example.com', 'admin'), ...thread([ANA.id, BOB.id], true)]);
    const a5 = await region(await open(admin.user, 4), 'Comments');
    const anaRow = itemOf(await within(a5).findByText('refund tool lacks permission'));
    expect(within(itemOf(within(a5).getByText('I asked the tool owner'))).getByRole('button', { name: 'Delete comment' })).toBeTruthy();
    await admin.user.click(within(anaRow).getByRole('button', { name: 'Delete comment' }));
    await admin.user.click(within(anaRow).getByRole('button', { name: 'Delete' }));
    expect((await within(anaRow).findByRole('alert')).textContent).toBe(FORBIDDEN);
    expect(within(a5).getByText('refund tool lacks permission')).toBeTruthy();
    expect(sent(admin.calls, 'DELETE', /^\/admin\/v1\/comments\//).map((c) => c.path)).toEqual([`/admin/v1/comments/${ANA.id}`]);
  });

  it('after a delete, Delete stays disabled until the reload drops the comment', async () => {
    let release = () => {};
    let held = false;
    const [list, del] = thread([BOB.id]);
    // Once the DELETE answers, the list's next read waits for release.
    const slow: FixtureRoute = {
      ...list,
      reply: (req, m) => (held ? new Promise((done) => { release = () => done(list.reply(req, m)); }) : list.reply(req, m)),
    };
    const deleted: FixtureRoute = { ...del, reply: (req, m) => { held = true; return del.reply(req, m); } };
    const { user, calls } = show([me('bob@example.com', 'change'), slow, deleted]);
    const s5 = await region(await open(user, 4), 'Comments');
    const bob = itemOf(await within(s5).findByText('I asked the tool owner'));
    await user.click(within(bob).getByRole('button', { name: 'Delete comment' }));
    await user.click(within(bob).getByRole('button', { name: 'Delete' }));
    await waitFor(() => expect(sent(calls, 'DELETE', /^\/admin\/v1\/comments\//)).toHaveLength(1));
    await new Promise((r) => setTimeout(r, 0));
    expect(within(bob).getByRole<HTMLButtonElement>('button', { name: 'Delete' }).disabled).toBe(true);
    expect(within(bob).getByRole<HTMLButtonElement>('button', { name: 'Cancel' }).disabled).toBe(true);
    release();
    await waitFor(() => expect(within(s5).queryByText('I asked the tool owner')).toBeNull());
    expect(sent(calls, 'DELETE', /^\/admin\/v1\/comments\//)).toHaveLength(1);
  });

  it('a sensitive trace takes no comment', async () => {
    const spans = AGENT_SPANS.map((s) => (s.span_id === S5.span_id ? { ...s, sensitive: true } : s));
    const detail = { ...AGENT_DETAIL, trace: { ...AGENT_DETAIL.trace, sensitive: true }, spans };
    const { user, calls } = show([detailRoute(detail)], true); // an admin key: every form it may have
    const s5 = await open(user, 4);
    const comments = await region(s5, 'Comments');
    expect(within(comments).getByText('Comments are not kept on a sensitive trace')).toBeTruthy();
    expect(within(comments).queryByRole('textbox')).toBeNull();
    expect(within(comments).queryByRole('button', { name: 'Comment' })).toBeNull();
    const form = await within(s5).findByRole('form', { name: 'Add a score' });
    expect(within(form).getByLabelText('Name')).toBeTruthy();
    expect(within(form).queryByLabelText('Comment')).toBeNull(); // no score comment on a sensitive span

    // The root's score is on the trace, which is sensitive: no comment there either.
    const f1 = await within(await open(user, 0)).findByRole('form', { name: 'Add a score' });
    expect(within(f1).queryByLabelText('Comment')).toBeNull();
    expect(screen.getByText('Comments are not kept on a sensitive trace')).toBeTruthy();
    expect(sent(calls, 'POST', '/admin/v1/comments')).toHaveLength(0);
  });
});

describe('span panel: Add to dataset on a call node', () => {
  const CALL = AGENT_CALL.call_id;
  const NO_TOKENS = { input_tokens: 0, cache_read_tokens: 0, cache_write_tokens: 0, cache_write_long_tokens: 0, reasoning_tokens: 0, output_tokens: 0 };
  const row: CallRow = {
    id: CALL, call_id: CALL, attempt: 1, project: 'demo', started_at: NOW, operation: 'support.reply', group: 'support', type: 'chat',
    model: 'large-1', vendor: 'fake-b', vendor_model: 'large-1-b', status: 'ok', finish_reason: 'stop', tier: 1, usage: NO_TOKENS,
    cost_usd: 0.0094, latency_ms: 480, source: 'gateway', trusted: true, has_capture: true, trace_id: AGENT_TRACE,
  };
  const capture: CaptureText = {
    request: JSON.stringify({ messages: [{ role: 'user', content: [{ type: 'text', text: 'Where is order 1234?' }] }] }),
    response: JSON.stringify({ content: [{ type: 'text', text: 'It shipped yesterday.' }], finish_reason: 'stop' }),
    truncated: false,
  };
  const callRoutes: FixtureRoute[] = [
    { method: 'GET', path: `/admin/v1/calls/${CALL}`, reply: () => ({ body: { call_id: CALL, attempts: [row] } }) },
    { method: 'GET', path: `/admin/v1/calls/${CALL}/capture`, reply: () => ({ body: capture }) },
  ];
  const s6 = async (user: ReturnType<typeof renderWithApp>['user']) => {
    const list = await screen.findByRole('list', { name: 'Steps' });
    await user.click(within(list).getAllByRole('listitem')[5].querySelector<HTMLButtonElement>('button.tv-main')!);
    const step = await screen.findByRole('region', { name: 'Step' });
    await within(step).findByRole('heading', { name: 'chat large-1', level: 2 });
    await user.click(await within(step).findByRole('tab', { name: /^Feedback/ }));
    return step;
  };

  it('the call node has Add to dataset', async () => {
    const { user } = show([me('ci', 'change', 'key'), ...callRoutes, ...datasetFixtures]);
    await s6(user); // S6, merged with its call node: the call's own reader, in the step's place
    await screen.findByRole('button', { name: 'Add to dataset' });
    expect(screen.getAllByRole('button', { name: 'Add to dataset' })).toHaveLength(1); // one control, evals 27's
    await user.click(screen.getByRole('button', { name: 'Add to dataset' }));
    const form = await screen.findByRole('form', { name: 'Add to dataset' });
    const select = await within(form).findByLabelText<HTMLSelectElement>('Dataset');
    await waitFor(() => expect([...select.options].map((o) => o.value)).toContain('support-gold'));
    cleanup();

    // evals 27's gate holds here too: a read role gets no control.
    const reader = show([me('reader@example.com', 'read'), ...callRoutes, ...datasetFixtures]);
    await s6(reader.user);
    expect(await screen.findByText('No scores on this call.')).toBeTruthy();
    expect(screen.queryByRole('button', { name: 'Add to dataset' })).toBeNull();
  });
});
