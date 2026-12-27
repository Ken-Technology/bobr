// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// A name is in the text face (docs/web.md, "How things look"): an operation, a model, a vendor, a prompt, an agent,
// a group, a tenant and the rest read as words, wherever the kit draws them. The code font is for a raw id (a key's
// id, a trace's, a call's), a version and code. This test walks every specimen of the kit page and fails on a name
// it finds in the code font, so a part that goes back to it, or a new specimen that shows it, is caught here.
import { afterEach, describe, expect, it } from 'vitest';
import { act, render } from '@testing-library/react';
import { setTransport } from '../api/client';
import { baseFixtures } from '../fixtures/base';
import { DEMO_KEYS, DEMO_OPS, TENANTS } from '../fixtures/demo';
import { fixtureTransport } from '../fixtures/transport';
import { kitGroups, KitPage } from '../kit/KitPage';

// NAMES are the demo's names and the ones the specimens write themselves. A vendor's own id for a model
// ("fake-a/large-1", "large-1-b") is an id, not a name, and is not here.
const NAMES = new Set<string>([
  ...DEMO_OPS.flatMap((o) => [o.op, o.group, o.model, ...o.route.map(([vendor]) => vendor)]),
  ...DEMO_KEYS.map((k) => k.name),
  ...TENANTS.map(([t]) => t),
  'support.reply', 'support.answer', 'support.classify', 'large-1', 'large-2', 'small-1', 'mid-1', 'embed-1', 'fake-a', 'fake-b', 'fake-c',
  'support-bot', 'ci-bot', 'support/reply-system', 'support-quality', 'tenant-a', 'monthly-cap', 'quota.caller.support-bot',
]);

// inCodeFont is each element the code font is set on: the class mono, wherever it stands, and a table's mono cell.
const inCodeFont = (root: ParentNode) => [...root.querySelectorAll<HTMLElement>('.mono, code')];

afterEach(() => setTransport(fixtureTransport([])));

describe('names on the kit page', () => {
  it.each(kitGroups.map((g) => g.slug))('draws no name in the code font in the %s specimens', async (slug) => {
    setTransport(fixtureTransport(baseFixtures()));
    let page: ReturnType<typeof render> | undefined;
    await act(async () => {
      page = render(<KitPage slug={slug} />);
    });
    const found = inCodeFont(page!.container)
      .filter((el) => NAMES.has((el.textContent ?? '').trim()))
      .map((el) => `${el.closest('section.kit-sec')?.querySelector('h2')?.textContent ?? '?'}: ${el.textContent!.trim()} in <${el.tagName.toLowerCase()} class="${el.className}">`);
    expect(found, 'Set these names in the text face: only an id, a version or code is in the code font.').toEqual([]);
  });

  it('reads a name in the code font as one, so the walk above can fail', () => {
    const { container } = render(<p>Runs on <span className="mono">large-1</span> at fake-a, as <span className="mono">fake-a/large-1</span>.</p>);
    expect(inCodeFont(container).filter((el) => NAMES.has(el.textContent!.trim())).map((el) => el.textContent)).toEqual(['large-1']);
  });
});
