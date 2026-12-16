// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it, vi } from 'vitest';
import { cleanup, screen, waitFor } from '@testing-library/react';
import type { ApiRequest } from '../../api/client';
import type { FixtureRoute } from '../../fixtures/transport';
import { renderWithApp } from '../../test/render';
import { ADAPTERS, FAKE_J, fixtures, PRESETS } from './fixtures';

const obj = (name: string, spec: unknown, version = 1) => ({
  project: 'demo', kind: 'vendor', name, version, spec, updated_at: '2026-11-20T10:00:00Z', updated_by: 'ana@example.com',
});

const VENDORS = [obj('fake-a', { adapter: 'openai', base_url: 'https://fake-a.example.com/v1' }), obj('fake-j', FAKE_J, 3)];

const PASSED = {
  vendor: 'fake-j', passed: true,
  samples: [{
    index: 1, type: 'evaluation', passed: true,
    request: { subjects: [{ ref: 'a', text: 'hello' }], checks: [{ name: 'q1', ask: 'Is it a greeting?' }] },
    answer: { verdicts: [{ item: 'a', answers: [{ question: 'q1', kind: 'boolean', boolean: true, probability: 0.8 }] }] },
    usage: { units: 1, unit_kind: 'vendor_unit' },
  }],
};

const PROBLEM = 'mapping.evaluation.response: sample 1: no such key: result';
const FAILED = {
  vendor: 'fake-j', passed: false,
  samples: [{ index: 1, type: 'evaluation', passed: false, request: PASSED.samples[0].request, error: PROBLEM }],
};

interface Log { writes: ApiRequest[]; tests: ApiRequest[] }

// routes answer the vendor list, the presets and adapters, the test route with answer and each vendor write,
// recording the tests and the writes.
function routes(log: Log, answer: unknown = PASSED, put?: FixtureRoute['reply']): FixtureRoute[] {
  return [
    { method: 'GET', path: '/admin/v1/me', reply: () => ({ body: { project: 'demo', name: 'ana@example.com', kind: 'user', role: 'admin' } }) },
    { method: 'GET', path: /^\/admin\/v1\/objects\/([a-z]+)$/, reply: (_req, m) => ({ body: m![1] === 'vendor' ? VENDORS : [] }) },
    { method: 'GET', path: '/admin/v1/presets', reply: () => ({ body: PRESETS }) },
    { method: 'GET', path: '/admin/v1/adapters', reply: () => ({ body: ADAPTERS }) },
    {
      method: 'POST',
      path: '/admin/v1/vendors/fake-j/test',
      reply: (req) => {
        log.tests.push(req);
        return { body: answer };
      },
    },
    {
      method: 'PUT',
      path: /^\/admin\/v1\/objects\/vendor\/([^/]+)$/,
      reply: (req, m) => {
        log.writes.push(req);
        if (put) return put(req, m);
        const body = JSON.parse(req.body!);
        return {
          body: {
            object: obj(m![1], body.spec, 4),
            change: {
              id: req.query.get('dry_run') === 'true' ? 0 : 99, project: 'demo', kind: 'vendor', name: m![1], version: 4, before: FAKE_J, after: body.spec,
              reason: req.headers['X-Bobr-Reason'], actor: 'ana@example.com', actor_kind: 'user', created_at: '2026-11-23T12:00:00Z',
            },
          },
        };
      },
    },
  ];
}

// open renders the Vendors screen and opens fake-j's mapping editor.
async function open(answer?: unknown, put?: FixtureRoute['reply']) {
  const log: Log = { writes: [], tests: [] };
  const app = renderWithApp({ routes: routes(log, answer, put), hash: '#/vendors' });
  await app.user.click(await screen.findByRole('button', { name: 'Mapping of vendor fake-j' }));
  await screen.findByLabelText('Path');
  return { ...app, ...log };
}

const field = (label: string) => screen.getByLabelText(label) as HTMLInputElement | HTMLTextAreaElement;
const pre = (label: string) => screen.getByText(label).parentElement!.querySelector('pre')!.textContent!;
const evaluation = FAKE_J.mapping!.evaluation;

describe('vendors: the mapping editor', () => {
  it('offers Mapping only on a mapped vendor', async () => {
    renderWithApp({ routes: routes({ writes: [], tests: [] }), hash: '#/vendors' });
    expect(await screen.findByRole('button', { name: 'Mapping of vendor fake-j' })).toBeTruthy();
    expect(screen.queryByRole('button', { name: 'Mapping of vendor fake-a' })).toBeNull();
  });

  it('names a single mapping type in words, and offers a switch only with two or more', async () => {
    await open();
    expect(screen.getByText('Type:').textContent).toBe('Type: evaluation');
    expect(screen.queryByRole('button', { name: 'evaluation' })).toBeNull();
    cleanup();

    const two = { ...FAKE_J, mapping: { ...FAKE_J.mapping, chat: { ...FAKE_J.mapping!.evaluation, path: '/chat' } } };
    const list: FixtureRoute = { method: 'GET', path: /^\/admin\/v1\/objects\/vendor$/, reply: () => ({ body: [obj('fake-j', two, 3)] }) };
    const { user } = renderWithApp({ routes: [list, ...routes({ writes: [], tests: [] })], hash: '#/vendors' });
    await user.click(await screen.findByRole('button', { name: 'Mapping of vendor fake-j' }));
    expect(screen.getByRole('button', { name: 'evaluation' }).getAttribute('aria-pressed')).toBe('true');
    await user.click(screen.getByRole('button', { name: 'chat' }));
    expect(field('Path').value).toBe('/chat');
    expect(screen.queryByText('Type:')).toBeNull();
  });

  it('runs the sample in the test pane', async () => {
    const { user, tests } = await open();
    expect(field('Method').value).toBe('POST');
    expect(field('Path').value).toBe('/score');
    expect(field('Request').value).toBe(evaluation.request);
    expect(field('Response').value).toBe(evaluation.response);
    expect(field('Usage').value).toBe(evaluation.usage);
    expect(field('Error').value).toBe('');
    expect(field('Request').getAttribute('spellcheck')).toBe('false');
    expect(JSON.parse(field('Sample 1 request').value)).toEqual(FAKE_J.samples![0].request);
    expect(field('Sample 1 status').value).toBe('200');

    await user.click(screen.getByRole('button', { name: 'Run samples' }));
    expect(await screen.findByText('Passed')).toBeTruthy();
    expect(tests).toHaveLength(1);
    expect(JSON.parse(tests[0].body!)).toEqual({ type: 'evaluation', spec: FAKE_J });
    expect(tests[0].headers['X-Bobr-Reason']).toBeUndefined();
    const mapped = JSON.parse(pre('Mapped request'));
    expect(mapped.subjects[0].ref).toBe('a');
    expect(pre('Canonical answer')).toContain('"boolean": true');
    expect(screen.queryByText(/The mapping changed since this run/)).toBeNull();
  });

  it("shows a failing sample's problem", async () => {
    const { user } = await open(FAILED);
    await user.click(screen.getByRole('button', { name: 'Run samples' }));
    expect(await screen.findByText('Failed')).toBeTruthy();
    expect(screen.getByText(PROBLEM)).toBeTruthy();
    expect(screen.queryByText('Canonical answer')).toBeNull();
  });

  it('marks results stale after an edit', async () => {
    const { user } = await open();
    await user.click(screen.getByRole('button', { name: 'Run samples' }));
    await screen.findByText('Passed');
    await user.type(field('Usage'), ' ');
    expect(screen.getByText('The mapping changed since this run. Run again.')).toBeTruthy();
  });

  it('a JSON field that does not parse is not sent', async () => {
    const { user, tests, writes } = await open();
    await user.clear(field('Sample 1 request'));
    field('Sample 1 request').focus();
    await user.paste('{oops');
    expect(screen.getByText(/^Not valid JSON/)).toBeTruthy();
    expect(field('Sample 1 request').getAttribute('aria-invalid')).toBe('true');
    await user.click(screen.getByRole('button', { name: 'Run samples' }));
    expect(await screen.findByText(/Sample 1 \(evaluation\) has a field that does not parse/)).toBeTruthy();
    await user.click(screen.getByRole('button', { name: 'Check' }));
    expect(screen.getAllByText(/Sample 1 \(evaluation\) has a field that does not parse/)).toHaveLength(2);
    expect(tests).toHaveLength(0);
    expect(writes).toHaveLength(0);
  });

  it('adds and removes a sample of the type shown', async () => {
    const { user, tests } = await open();
    await user.click(screen.getByRole('button', { name: 'Add sample' }));
    expect(field('Sample 2 request').value).toBe('{}');
    await user.click(screen.getByRole('button', { name: 'Run samples' }));
    await waitFor(() => expect(tests).toHaveLength(1));
    expect(JSON.parse(tests[0].body!).spec.samples).toEqual([...FAKE_J.samples!, { type: 'evaluation', request: {}, status: 200, response: {} }]);
    await user.click(screen.getByRole('button', { name: 'Remove sample 1' }));
    expect(screen.queryByLabelText('Sample 2 request')).toBeNull();
    expect(field('Sample 1 request').value).toBe('{}');
  });

  it('saving a mapping edit takes an optional note and writes once', async () => {
    const { user, writes, calls } = await open();
    await user.clear(field('Path'));
    await user.type(field('Path'), '/score2');
    // An empty note blocks nothing: the check goes out with no note header.
    await user.click(screen.getByRole('button', { name: 'Check' }));
    expect(await screen.findByText('Save makes this change')).toBeTruthy();
    expect(screen.queryByText(/Say why/)).toBeNull();
    expect(writes).toHaveLength(1);
    expect(writes[0].query.get('dry_run')).toBe('true');
    expect(writes[0].headers['X-Bobr-Reason']).toBeUndefined();

    // A note given after the check makes it stale, so Save waits for the next one.
    await user.type(screen.getByLabelText('Note (optional)'), 'the judge moved');
    await user.type(screen.getByLabelText('On behalf of'), 'TICKET-12');
    expect(screen.getByRole('button', { name: 'Save' }).hasAttribute('disabled')).toBe(true);
    await user.click(screen.getByRole('button', { name: 'Check' }));
    await waitFor(() => expect(writes).toHaveLength(2));
    expect(await screen.findByText('Save makes this change')).toBeTruthy();
    // The samples did not change: their keys are in another order than the stored ones, which is no change.
    expect(screen.getAllByRole('listitem').map((li) => li.textContent)).toEqual(['mapping.evaluation.path: /score to /score2']);
    expect(writes[1].query.get('dry_run')).toBe('true');
    expect(writes[1].headers['X-Bobr-Reason']).toBe('the judge moved');
    expect(writes[1].headers['X-Bobr-On-Behalf-Of']).toBe('TICKET-12');

    const lists = calls.filter((c) => c.method === 'GET' && c.path === '/admin/v1/objects/vendor').length;
    await user.click(screen.getByRole('button', { name: 'Save' }));
    await waitFor(() => expect(writes).toHaveLength(3));
    expect(writes[2].query.get('dry_run')).toBeNull();
    expect(writes[2].headers['X-Bobr-Reason']).toBe('the judge moved');
    expect(writes[2].headers['X-Bobr-On-Behalf-Of']).toBe('TICKET-12');
    const body = JSON.parse(writes[2].body!);
    expect(body.expected_version).toBe(3);
    expect(body.spec).toEqual({ ...FAKE_J, mapping: { evaluation: { ...evaluation, path: '/score2' } } });
    await waitFor(() => expect(screen.queryByLabelText('Path')).toBeNull());
    await waitFor(() => expect(calls.filter((c) => c.method === 'GET' && c.path === '/admin/v1/objects/vendor').length).toBe(lists + 1));
  });

  it('keeps a refuse expression when it saves the mapping unchanged', async () => {
    const image = { method: 'POST', path: '/v1/inference/{model_path}', request: '{"prompt": req.prompt}', response: '{"images": []}', usage: '{"units": 1.0}', refuse: '"x"' };
    const spec = { ...FAKE_J, mapping: { image }, samples: [{ type: 'image', status: 200, request: { prompt: 'a' }, response: {} }] };
    const list: FixtureRoute = { method: 'GET', path: /^\/admin\/v1\/objects\/vendor$/, reply: () => ({ body: [obj('fake-j', spec, 3)] }) };
    const log: Log = { writes: [], tests: [] };
    const { user } = renderWithApp({ routes: [list, ...routes(log)], hash: '#/vendors' });
    await user.click(await screen.findByRole('button', { name: 'Mapping of vendor fake-j' }));
    expect(field('Refuse').value).toBe('"x"');

    await user.type(screen.getByLabelText('Note (optional)'), 'no change');
    await user.click(screen.getByRole('button', { name: 'Check' }));
    await waitFor(() => expect(screen.getByRole('button', { name: 'Save' }).hasAttribute('disabled')).toBe(false));
    await user.click(screen.getByRole('button', { name: 'Save' }));
    await waitFor(() => expect(log.writes).toHaveLength(2));
    expect(log.writes[1].query.get('dry_run')).toBeNull();
    const written = JSON.parse(log.writes[1].body!).spec;
    expect(written.mapping.image.refuse).toBe('"x"');
    expect(written).toEqual(spec);
  });

  it("a refused mapping shows the server's message", async () => {
    const message = 'mapping.evaluation.response: sample 1: no such key: result';
    const { user } = await open(PASSED, () => ({ status: 400, body: { error: { code: 'invalid', message } } }));
    await user.click(screen.getByRole('button', { name: 'Check' }));
    expect((await screen.findByRole('alert')).textContent).toBe(message);
    expect(screen.getByLabelText('Path')).toBeTruthy();
    expect(screen.getByRole('button', { name: 'Save' }).hasAttribute('disabled')).toBe(true);

    // Once the person changes the mapping, the message about the old one goes.
    await user.type(field('Response'), ' ');
    expect(screen.queryByRole('alert')).toBeNull();
    await user.type(field('Response'), '{Backspace}');
    expect(screen.getByRole('alert').textContent).toBe(message);
  });

  it("a refused save shows the server's message and keeps the editor open", async () => {
    const message = 'vendor fake-j: mapping.evaluation.path must start with /';
    const { user, writes } = await open(PASSED, (req, m) => (req.query.get('dry_run') === 'true'
      ? { body: { object: obj(m![1], JSON.parse(req.body!).spec, 4), change: { id: 0, project: 'demo', kind: 'vendor', name: m![1], version: 4, before: FAKE_J, after: JSON.parse(req.body!).spec, reason: 'x', actor: 'ana@example.com', actor_kind: 'user', created_at: '2026-11-23T12:00:00Z' } } }
      : { status: 400, body: { error: { code: 'invalid', message } } }));
    await user.type(field('Path'), '2');
    await user.type(screen.getByLabelText('Note (optional)'), 'the judge moved');
    await user.click(screen.getByRole('button', { name: 'Check' }));
    expect(await screen.findByText('mapping.evaluation.path: /score to /score2')).toBeTruthy();
    await user.click(screen.getByRole('button', { name: 'Save' }));
    expect((await screen.findByRole('alert')).textContent).toBe(message);
    expect(writes).toHaveLength(2);
    expect(writes[1].query.get('dry_run')).toBeNull();
    expect(screen.getByLabelText('Path')).toBeTruthy();
  });

  it('offers the methods and sends the one picked', async () => {
    const { user, tests } = await open();
    const method = field('Method') as unknown as HTMLSelectElement;
    expect([...method.options].map((o) => o.value)).toEqual(['POST', 'PUT', 'GET']);
    await user.selectOptions(method, 'PUT');
    await user.click(screen.getByRole('button', { name: 'Run samples' }));
    await waitFor(() => expect(tests).toHaveLength(1));
    expect(JSON.parse(tests[0].body!).spec.mapping.evaluation.method).toBe('PUT');
  });

  it('a keystroke outside the samples does not parse them again', async () => {
    const { user } = await open();
    const parse = vi.spyOn(JSON, 'parse');
    try {
      await user.type(screen.getByLabelText('Note (optional)'), 'the judge moved');
      expect(parse).not.toHaveBeenCalled();
    } finally {
      parse.mockRestore();
    }
  });

  it('tells the person to reopen the editor on a conflict', async () => {
    const { user } = await open(PASSED, () => ({ status: 409, body: { error: { code: 'conflict', message: 'vendor fake-j is at version 4' } } }));
    await user.click(screen.getByRole('button', { name: 'Check' }));
    expect(await screen.findByText('This object changed since you opened it. Close the editor and open it again to see the new version.')).toBeTruthy();
  });

  it("runs fake-j's sample on the demo fixtures", async () => {
    const { user } = renderWithApp({ routes: fixtures, hash: '#/vendors' });
    await user.click(await screen.findByRole('button', { name: 'Mapping of vendor fake-j' }));
    await user.click(await screen.findByRole('button', { name: 'Run samples' }));
    expect(await screen.findByText('Passed')).toBeTruthy();
    expect(JSON.parse(pre('Mapped request')).subjects[0].ref).toBe('a');
    expect(JSON.parse(pre('Canonical answer')).verdicts[0].answers[0].boolean).toBe(true);
    await user.click(screen.getByRole('button', { name: 'Close' }));
    await user.click(screen.getByRole('button', { name: 'Add from preset' }));
    expect((await screen.findAllByRole('option')).length).toBeGreaterThanOrEqual(20);
  });
});
