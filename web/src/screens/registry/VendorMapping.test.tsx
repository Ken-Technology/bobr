// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it, vi } from 'vitest';
import { render, screen, waitFor, within } from '@testing-library/react';
import type { UserEvent } from '@testing-library/user-event';
import { type ApiRequest, setTransport } from '../../api/client';
import { baseFixtures } from '../../fixtures/base';
import { type FixtureRoute, fixtureTransport } from '../../fixtures/transport';
import { asReview, describeChange } from '../../lib/describeChange';
import { SessionProvider } from '../../session/session';
import { expectFormFirst } from '../../test/formFirst';
import { renderWithApp } from '../../test/render';
import { ADAPTERS, FAKE_J, fixtures, PRESETS } from './fixtures';
import { MappingEditor } from './VendorMapping';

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
function routes(log: Log, answer: unknown = PASSED, put?: FixtureRoute['reply'], vendors = VENDORS): FixtureRoute[] {
  return [
    { method: 'GET', path: '/admin/v1/me', reply: () => ({ body: { project: 'demo', name: 'ana@example.com', kind: 'user', role: 'admin' } }) },
    { method: 'GET', path: /^\/admin\/v1\/objects\/([a-z]+)$/, reply: (_req, m) => ({ body: m![1] === 'vendor' ? vendors : [] }) },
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
              actor: 'ana@example.com', actor_kind: 'user', created_at: '2026-11-23T12:00:00Z',
            },
          },
        };
      },
    },
  ];
}

const button = (in_: HTMLElement, name: string | RegExp) => within(in_).getByRole('button', { name }) as HTMLButtonElement;
const footerOf = (drawer: HTMLElement) => drawer.querySelector('.oe-foot') as HTMLElement;
const linesOf = (drawer: HTMLElement) => [...drawer.querySelectorAll('.oe-lines li')].map((l) => l.textContent);
const said = (before: unknown, after: unknown) => asReview(describeChange('vendor', before, after)).map((l) => l.replaceAll('`', ''));
const field = (in_: HTMLElement, label: string) => within(in_).getByLabelText(label) as HTMLInputElement | HTMLTextAreaElement;
const pre = (in_: HTMLElement, label: string) => within(in_).getByText(label).parentElement!.querySelector('pre')!.textContent!;
const evaluation = FAKE_J.mapping!.evaluation;

// open renders the Vendors screen and opens fake-j's Mapping drawer.
async function open(answer?: unknown, put?: FixtureRoute['reply'], vendors = VENDORS) {
  const log: Log = { writes: [], tests: [] };
  const app = renderWithApp({ routes: routes(log, answer, put, vendors), hash: '#/vendors' });
  await app.user.click(await screen.findByRole('button', { name: 'More for vendor fake-j' }));
  await app.user.click(await screen.findByRole('menuitem', { name: 'Mapping' }));
  const drawer = await screen.findByRole('dialog', { name: 'Mapping of fake-j' });
  // The vendor's name in the title is a name: the text face.
  expect(within(drawer).getByText('Mapping of fake-j').querySelector('.mono, code')).toBeNull();
  const types = await within(drawer).findByRole('region', { name: 'Call types' });
  const pane = () => within(drawer).getByRole('region', { name: 'Test' });
  const group = (name: string) => within(types).getByRole('group', { name });
  return { ...app, ...log, drawer, types, pane, group };
}

async function review(user: UserEvent, drawer: HTMLElement) {
  await user.click(button(drawer, 'Review changes'));
  await within(drawer).findByRole('heading', { name: 'What changes' });
}

describe('vendors: the Mapping drawer', () => {
  it('offers Mapping only on a mapped vendor', async () => {
    const { user } = renderWithApp({ routes: routes({ writes: [], tests: [] }), hash: '#/vendors' });
    await user.click(await screen.findByRole('button', { name: 'More for vendor fake-j' }));
    expect(screen.getByRole('menuitem', { name: 'Mapping' })).toBeTruthy();
    await user.keyboard('{Escape}');
    await user.click(screen.getByRole('button', { name: 'More for vendor fake-a' }));
    expect(screen.queryByRole('menuitem', { name: 'Mapping' })).toBeNull();
  });

  it('draws each call type and its samples as fields, with only the two bodies as code fields', async () => {
    const { drawer, group } = await open();
    const ev = group('Evaluation');
    expect((within(ev).getByLabelText('Method') as HTMLSelectElement).value).toBe('POST');
    expect(field(ev, 'Path').value).toBe('/score');
    expect(field(ev, 'Request expression').value).toBe(evaluation.request);
    expect(field(ev, 'Response expression').value).toBe(evaluation.response);
    expect(field(ev, 'Usage expression').value).toBe(evaluation.usage);
    expect(field(ev, 'Error expression').value).toBe('');
    expect(field(ev, 'Refuse expression').value).toBe('');
    expect(field(ev, 'Request expression').getAttribute('spellcheck')).toBe('false');
    expect(JSON.parse(field(ev, 'Sample 1 request').value)).toEqual(FAKE_J.samples![0].request);
    expect(JSON.parse(field(ev, 'Sample 1 response').value)).toEqual(FAKE_J.samples![0].response);
    expect(field(ev, 'Sample 1 status').value).toBe('200');
    expect(drawer.querySelectorAll('[data-code-field]')).toHaveLength(2);
    expect(field(ev, 'Sample 1 request').closest('[data-code-field]')).toBeTruthy();
    expectFormFirst(drawer);
    expect(within(drawer).queryByText(/Edit as JSON/)).toBeNull();
  });

  it('runs every sample in the test pane against the form, unsaved', async () => {
    const { user, pane, tests } = await open();
    await user.click(button(pane(), 'Run samples'));
    expect((await within(pane()).findByText('Passed')).getAttribute('data-tone')).toBe('ok');
    expect(tests).toHaveLength(1);
    expect(JSON.parse(tests[0].body!)).toEqual({ spec: FAKE_J });
    expect(tests[0].headers['X-Bobr-Reason']).toBeUndefined();
    expect(JSON.parse(pre(pane(), 'Request to the vendor')).subjects[0].ref).toBe('a');
    expect(pre(pane(), "bobr's answer")).toContain('"boolean": true');
    // The usage the mapping read is rows of its keys and values, as a call's usage is; only the two bodies stay JSON.
    const usage = within(pane()).getByText('Usage').parentElement!;
    expect(usage.querySelector('pre')).toBeNull();
    expect(within(usage).getByText('units', { selector: 'dt' }).nextElementSibling!.textContent).toBe('1');
    expect(within(usage).getByText('unit_kind', { selector: 'dt' }).nextElementSibling!.textContent).toBe('vendor_unit');
    expect(usage.textContent).not.toMatch(/[{}]|":/);
    expect(within(pane()).queryByText(/The mapping changed since this run/)).toBeNull();
  });

  it("shows a failing sample's problem", async () => {
    const { user, pane } = await open(FAILED);
    await user.click(button(pane(), 'Run samples'));
    // A failed sample is red, in the kit's status mark: amber is for a warning.
    const failed = await within(pane()).findByText('Failed');
    expect([failed.classList.contains('si-w'), failed.getAttribute('data-tone'), failed.classList.contains('pill')]).toEqual([true, 'fail', false]);
    expect(within(pane()).getByText(PROBLEM).classList.contains('field-err')).toBe(true);
    expect(within(pane()).queryByText("bobr's answer")).toBeNull();
  });

  it('marks the results stale after an edit', async () => {
    const { user, pane, group } = await open();
    await user.click(button(pane(), 'Run samples'));
    await within(pane()).findByText('Passed');
    await user.type(field(group('Evaluation'), 'Usage expression'), ' ');
    expect(within(pane()).getByText('The mapping changed since this run. Run again.')).toBeTruthy();
  });

  it('holds the review and the test run while a sample body is not JSON, and says which sample', async () => {
    const { user, drawer, pane, group, tests, writes } = await open();
    const request = field(group('Evaluation'), 'Sample 1 request');
    await user.clear(request);
    await user.click(request);
    await user.paste('{oops');
    expect(within(drawer).getByText(/^This is not valid JSON/)).toBeTruthy();
    expect(request.getAttribute('aria-invalid')).toBe('true');
    await user.click(button(pane(), 'Run samples'));
    expect((await within(pane()).findByRole('alert')).textContent).toMatch(/^Sample 1 request: This is not valid JSON.* Fix it, then run again\.$/);
    await user.click(button(drawer, 'Review changes'));
    expect(footerOf(drawer).textContent).toContain('Sample 1 request: This is not valid JSON');
    expect(tests).toHaveLength(0);
    expect(writes).toHaveLength(0);

    // An empty body is no body: the server refuses a sample without one.
    await user.clear(request);
    await user.click(button(drawer, 'Review changes'));
    expect(footerOf(drawer).textContent).toContain('Sample 1 request: Write the body as JSON, like {} for an empty one.');
    expect(writes).toHaveLength(0);

    // Fixed, the body goes into the spec as the object it says.
    await user.click(request);
    await user.paste('{"items": [], "questions": []}');
    await review(user, drawer);
    expect(JSON.parse(writes[0].body!).spec.samples[0].request).toEqual({ items: [], questions: [] });
  });

  it('adds a sample to a call type and removes one, keeping each body with its sample', async () => {
    const { user, pane, group, tests } = await open();
    const ev = group('Evaluation');
    await user.click(button(ev, 'Add a sample to Evaluation'));
    expect(field(ev, 'Sample 2 request').value).toBe('{}');
    await waitFor(() => expect(document.activeElement).toBe(field(ev, 'Sample 2 status')));
    await user.click(button(pane(), 'Run samples'));
    await waitFor(() => expect(tests).toHaveLength(1));
    expect(JSON.parse(tests[0].body!).spec.samples).toEqual([...FAKE_J.samples!, { type: 'evaluation', request: {}, response: {} }]);
    await user.click(button(ev, 'Remove sample 1'));
    expect(within(ev).queryByLabelText('Sample 2 request')).toBeNull();
    expect(field(ev, 'Sample 1 request').value).toBe('{}');
  });

  it('saves a mapping edit with no note, and says it in sentences', async () => {
    const { user, drawer, group, writes, calls } = await open();
    const path = field(group('Evaluation'), 'Path');
    await user.clear(path);
    await user.type(path, '/score2');
    await review(user, drawer);
    const after = { ...FAKE_J, mapping: { evaluation: { ...evaluation, path: '/score2' } } };
    expect(linesOf(drawer)).toEqual(said(FAKE_J, after));
    expect(writes).toHaveLength(1);
    expect(writes[0].query.get('dry_run')).toBe('true');

    const lists = calls.filter((c) => c.method === 'GET' && c.path === '/admin/v1/objects/vendor').length;
    await user.click(button(drawer, 'Save vendor'));
    await waitFor(() => expect(writes).toHaveLength(2));
    expect(writes[1].query.get('dry_run')).toBeNull();
    expect(writes[1].headers['X-Bobr-Reason']).toBeUndefined();
    const body = JSON.parse(writes[1].body!);
    expect(body.expected_version).toBe(3);
    expect(body.spec).toEqual(after);
    // In the review the drawer is named Review changes: it is the element itself that must go.
    await waitFor(() => expect(drawer.isConnected).toBe(false));
    await waitFor(() => expect(calls.filter((c) => c.method === 'GET' && c.path === '/admin/v1/objects/vendor').length).toBe(lists + 1));
  });

  it('keeps a refuse expression and a method left absent, and asks for a usage expression with a refuse one', async () => {
    const image = { path: '/v1/inference/{model_path}', request: '{"prompt": req.prompt}', response: '{"images": []}', usage: '{"units": 1.0}', refuse: '"x"' };
    const spec = { ...FAKE_J, mapping: { image }, samples: [{ type: 'image', status: 200, request: { prompt: 'a' }, response: {} }] };
    const { user, drawer, group, writes } = await open(PASSED, undefined, [obj('fake-j', spec, 3)]);
    const img = group('Image');
    expect(field(img, 'Refuse expression').value).toBe('"x"');
    expect((within(img).getByLabelText('Method') as HTMLSelectElement).value).toBe('POST');

    await user.clear(field(img, 'Usage expression'));
    await user.click(button(drawer, 'Review changes'));
    expect(footerOf(drawer).textContent).toContain('Image: a refuse expression needs a usage expression');
    expect(writes).toHaveLength(0);

    await user.type(field(img, 'Usage expression'), '{{"units": 2.0}');
    await review(user, drawer);
    const written = JSON.parse(writes[0].body!).spec;
    expect(written).toEqual({ ...spec, mapping: { image: { ...image, usage: '{"units": 2.0}' } } });
    expect(written.mapping.image.method).toBeUndefined();
  });

  it("a refused save shows the server's message and keeps the drawer open", async () => {
    const message = 'vendor fake-j: mapping.evaluation.path must start with /';
    const { user, drawer, group, writes } = await open(PASSED, (req, m) => (req.query.get('dry_run') === 'true'
      ? { body: { object: obj(m![1], JSON.parse(req.body!).spec, 4), change: { id: 0, project: 'demo', kind: 'vendor', name: m![1], version: 4, before: FAKE_J, after: JSON.parse(req.body!).spec, actor: 'ana@example.com', actor_kind: 'user', created_at: '2026-11-23T12:00:00Z' } } }
      : { status: 400, body: { error: { code: 'invalid', message } } }));
    await user.type(field(group('Evaluation'), 'Path'), '2');
    await review(user, drawer);
    await user.click(button(drawer, 'Save vendor'));
    await waitFor(() => expect(footerOf(drawer).textContent).toContain(message));
    expect(writes).toHaveLength(2);
    expect(drawer.isConnected).toBe(true);
  });

  it('offers the methods and sends the one picked', async () => {
    const { user, pane, group, tests } = await open();
    const method = within(group('Evaluation')).getByLabelText('Method') as HTMLSelectElement;
    expect([...method.options].map((o) => o.value)).toEqual(['POST', 'PUT', 'GET']);
    await user.selectOptions(method, 'PUT');
    await user.click(button(pane(), 'Run samples'));
    await waitFor(() => expect(tests).toHaveLength(1));
    expect(JSON.parse(tests[0].body!).spec.mapping.evaluation.method).toBe('PUT');
  });

  it('a keystroke outside the samples does not parse them again', async () => {
    const { user, group } = await open();
    const parse = vi.spyOn(JSON, 'parse');
    try {
      await user.type(field(group('Evaluation'), 'Path'), '2');
      expect(parse.mock.calls.filter(([text]) => String(text).includes('Is it a greeting?'))).toHaveLength(0);
    } finally {
      parse.mockRestore();
    }
  });

  it('adds a call type the vendor does not map yet, and removes one with its samples', async () => {
    const { user, drawer, types, group, writes } = await open();
    const pick = within(types).getByLabelText('Call type to add') as HTMLSelectElement;
    expect([...pick.options].map((o) => o.value)).toEqual(['chat', 'embedding', 'rerank', 'transcription', 'ocr', 'image']);
    await user.selectOptions(pick, 'chat');
    await user.click(button(types, 'Add a call type'));
    const chat = group('Chat');
    await waitFor(() => expect(document.activeElement).toBe(within(chat).getByLabelText('Method')));
    await user.type(field(chat, 'Path'), '/chat');
    await user.type(field(chat, 'Request expression'), 'req');
    await user.type(field(chat, 'Response expression'), 'resp.body');
    await user.click(button(chat, 'Add a sample to Chat'));
    await user.click(button(group('Evaluation'), 'Remove call type Evaluation'));
    expect(within(types).queryByRole('group', { name: 'Evaluation' })).toBeNull();
    expect(field(chat, 'Sample 1 request').value).toBe('{}');
    await review(user, drawer);
    expect(JSON.parse(writes[0].body!).spec).toEqual({
      ...FAKE_J, mapping: { chat: { path: '/chat', request: 'req', response: 'resp.body' } }, samples: [{ type: 'chat', request: {}, response: {} }],
    });
  });

  it('drops an optional expression emptied, and keeps the keys the form does not draw', async () => {
    const spec = {
      ...FAKE_J,
      mapping: { evaluation: { ...evaluation, error: '"rate_limit"', later_key: 'kept' } },
      samples: [{ ...FAKE_J.samples![0], later_key: 1 }],
      later_field: { kept: true },
    };
    const { user, drawer, group, writes } = await open(PASSED, undefined, [obj('fake-j', spec, 3)]);
    const ev = group('Evaluation');
    await user.clear(field(ev, 'Error expression'));
    await user.clear(field(ev, 'Sample 1 status'));
    await user.type(field(ev, 'Sample 1 status'), '201');
    await review(user, drawer);
    const written = JSON.parse(writes[0].body!).spec;
    const { error: _error, ...kept } = spec.mapping.evaluation;
    expect(written).toEqual({ ...spec, mapping: { evaluation: kept }, samples: [{ ...spec.samples[0], status: 201 }] });
    expect('error' in written.mapping.evaluation).toBe(false);
  });

  it('a keystroke in the vendor form does not parse the sample bodies again', async () => {
    const { user } = renderWithApp({ routes: routes({ writes: [], tests: [] }), hash: '#/vendors' });
    await user.click(await screen.findByRole('button', { name: 'More for vendor fake-j' }));
    await user.click(await screen.findByRole('menuitem', { name: 'Edit' }));
    const drawer = await screen.findByRole('dialog', { name: 'vendor fake-j' });
    await within(drawer).findByRole('region', { name: 'Call types' });
    // The test pane is the Mapping drawer's only.
    expect(within(drawer).queryByRole('region', { name: 'Test' })).toBeNull();
    const parse = vi.spyOn(JSON, 'parse');
    try {
      await user.type(within(drawer).getByLabelText('Key header'), 'X');
      expect(parse.mock.calls.filter(([text]) => String(text).includes('Is it a greeting?'))).toHaveLength(0);
    } finally {
      parse.mockRestore();
    }
  });

  it('draws no call types for a vendor that is not mapped, and writes none', async () => {
    const writes: ApiRequest[] = [];
    const { user } = renderWithApp({ routes: routes({ writes, tests: [] }), hash: '#/vendors' });
    await user.click(await screen.findByRole('button', { name: 'More for vendor fake-a' }));
    await user.click(await screen.findByRole('menuitem', { name: 'Edit' }));
    const drawer = await screen.findByRole('dialog', { name: 'vendor fake-a' });
    await within(drawer).findByLabelText('Adapter');
    expect(within(drawer).queryByRole('region', { name: 'Call types' })).toBeNull();
    await user.type(within(drawer).getByLabelText('Key header'), 'X-Key');
    await review(user, drawer);
    expect(JSON.parse(writes[0].body!).spec).toEqual({ adapter: 'openai', base_url: 'https://fake-a.example.com/v1', key_header: 'X-Key' });
  });

  it('with no object, opens New vendor with the mapped adapter picked and the name fixed', async () => {
    setTransport(fixtureTransport([...routes({ writes: [], tests: [] }), ...baseFixtures()]));
    render(<SessionProvider><MappingEditor name="judge-b" onClose={() => {}} onSaved={() => {}} /></SessionProvider>);
    const drawer = await screen.findByRole('dialog', { name: 'New vendor judge-b' });
    expect(((await within(drawer).findByLabelText('Adapter')) as HTMLSelectElement).value).toBe('mapped');
    expect(within(drawer).getByRole('region', { name: 'Call types' })).toBeTruthy();
    expect(within(drawer).queryByRole('region', { name: 'Test' })).toBeNull();
  });

  it("runs fake-j's sample on the demo fixtures", async () => {
    const { user } = renderWithApp({ routes: fixtures, hash: '#/vendors' });
    await user.click(await screen.findByRole('button', { name: 'More for vendor fake-j' }));
    await user.click(await screen.findByRole('menuitem', { name: 'Mapping' }));
    const drawer = await screen.findByRole('dialog', { name: 'Mapping of fake-j' });
    const pane = await within(drawer).findByRole('region', { name: 'Test' });
    await user.click(button(pane, 'Run samples'));
    expect(await within(pane).findByText('Passed')).toBeTruthy();
    expect(JSON.parse(pre(pane, 'Request to the vendor')).subjects[0].ref).toBe('a');
    expect(JSON.parse(pre(pane, "bobr's answer")).verdicts[0].answers[0].boolean).toBe(true);
    await user.keyboard('{Escape}');
    await waitFor(() => expect(screen.queryByRole('dialog', { name: 'Mapping of fake-j' })).toBeNull());
    // The presets are the cards of the New vendor sheet: one button each under "Start from a preset".
    await user.click(screen.getByRole('button', { name: 'New vendor' }));
    expect(within(await screen.findByRole('group', { name: 'Start from a preset' })).getAllByRole('button').length).toBeGreaterThanOrEqual(20);
  });
});
