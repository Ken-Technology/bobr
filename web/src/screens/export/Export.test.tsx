// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { afterEach, describe, expect, it, vi } from 'vitest';
import { screen, waitFor, within } from '@testing-library/react';
import type { FixtureReply, FixtureRoute } from '../../fixtures/transport';
import { renderWithApp } from '../../test/render';

const DOCS = [
  { kind: 'settings', name: 'project', spec: {} },
  { kind: 'vendor', name: 'fake-a', spec: { base_url: 'https://fake-a.example.com/v1' } },
  { kind: 'operation', name: 'support.classify', spec: { model: 'small-1' } },
  { kind: 'operation', name: 'support.reply', spec: { model: 'large-1' } },
];
const YAML = 'kind: settings\nname: project\nspec: {}\n';
const DOWN = { status: 500, body: { error: { code: 'internal', message: 'the store is down' } } };

// exportRoute answers the export as JSON or YAML by Accept, as the server does. fail fails both; yaml, when
// set, answers the YAML read in its place.
function exportRoute(docs: unknown[] = DOCS, fail = false, yaml?: () => Promise<FixtureReply>): FixtureRoute {
  return {
    method: 'GET',
    path: '/admin/v1/export',
    reply: (req) => {
      if (fail) return DOWN;
      if ((req.headers['Accept'] ?? '').includes('application/json')) return { body: docs };
      return yaml ? yaml() : { text: YAML };
    },
  };
}

// stubDownload catches what downloadText saves: the names clicked and the blobs made.
function stubDownload(): { names: string[]; blobs: Blob[] } {
  const blobs: Blob[] = [];
  Object.assign(URL, { createObjectURL: vi.fn((b: Blob) => (blobs.push(b), 'blob:x')), revokeObjectURL: vi.fn() });
  const names: string[] = [];
  vi.spyOn(HTMLAnchorElement.prototype, 'click').mockImplementation(function (this: HTMLAnchorElement) {
    names.push(this.download);
  });
  return { names, blobs };
}

describe('Settings > Export', () => {
  const { createObjectURL, revokeObjectURL } = URL;
  afterEach(() => {
    Object.assign(URL, { createObjectURL, revokeObjectURL });
    vi.restoreAllMocks();
  });

  it('counts what the registry holds and is the last Settings tab', async () => {
    renderWithApp({ routes: [exportRoute()], hash: '#/export' });
    const table = await screen.findByRole('table');
    expect(within(table).getByText('Operations')).toBeTruthy();
    const rows = [...document.querySelectorAll('.ex-kinds tr')].map((r) => [...r.children].map((c) => c.textContent));
    expect(rows).toEqual([['Project settings', '1'], ['Vendors', '1'], ['Operations', '2']]);
    expect(screen.getByText(/Every object of this project as one YAML file/)).toBeTruthy();
    expect(screen.getByText('API keys and secret values are never in it, and neither are calls, traces, datasets or eval results.')).toBeTruthy();
    const header = document.querySelector('header.hdr') as HTMLElement;
    const tabs = within(header).getAllByRole('link').map((a) => a.textContent);
    expect(tabs[tabs.length - 1]).toBe('Export');
    expect(within(header).getByRole('link', { name: 'Export' }).getAttribute('aria-current')).toBe('page');
  });

  it('downloads the YAML file', async () => {
    const { names, blobs } = stubDownload();
    const { user, calls } = renderWithApp({ routes: [exportRoute()], hash: '#/export' });
    await user.click(await screen.findByRole('button', { name: 'Download registry' }));
    await waitFor(() => expect(names).toEqual(['demo-registry.yaml']));
    expect(blobs[0].type).toBe('application/yaml');
    expect(await blobs[0].text()).toBe(YAML);
    const yamlRead = calls.find((c) => c.path === '/admin/v1/export' && c.headers['Accept'] === 'application/yaml');
    expect(yamlRead).toBeTruthy();
  });

  it('holds the button while it reads, and says when the read fails', async () => {
    const { names } = stubDownload();
    let answer: (out: FixtureReply) => void = () => {};
    const held = () => new Promise<FixtureReply>((resolve) => (answer = resolve));
    const { user } = renderWithApp({ routes: [exportRoute(DOCS, false, held)], hash: '#/export' });
    await user.click(await screen.findByRole('button', { name: 'Download registry' }));
    const busy = await screen.findByRole('button', { name: 'Downloading...' });
    expect(busy.hasAttribute('disabled')).toBe(true);
    answer(DOWN);
    expect(await screen.findByText('Could not download the registry: the store is down')).toBeTruthy();
    expect(screen.getByRole('button', { name: 'Download registry' }).hasAttribute('disabled')).toBe(false);
    expect(names).toEqual([]);
  });

  it('says when a project has nothing to export', async () => {
    renderWithApp({ routes: [exportRoute([])], hash: '#/export' });
    expect(await screen.findByText('This project has no objects yet.')).toBeTruthy();
    expect(screen.queryByRole('button', { name: 'Download registry' })).toBeNull();
  });

  it('offers a retry when the counts cannot be read', async () => {
    renderWithApp({ routes: [exportRoute(DOCS, true)], hash: '#/export' });
    expect(await screen.findByText('the store is down')).toBeTruthy();
    expect(screen.getByRole('button', { name: 'Try again' })).toBeTruthy();
  });
});
