// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Which "not there" drops a page from Recently viewed: the one of the page's own object, which stands in place of
// the page's body, and not the one of a part inside a page that is there (a trace's step that is gone).
import { describe, expect, it } from 'vitest';
import { act, cleanup, render, screen, waitFor } from '@testing-library/react';
import { api } from '../api/client';
import { changeSetFixtures } from '../fixtures/changeSets';
import { renameFixtures } from '../fixtures/renames';
import { secretFixtures } from '../fixtures/secrets';
import { thinkingFixtures } from '../fixtures/thinking';
import type { FixtureRoute } from '../fixtures/transport';
import { renderSettled } from '../test/render';
import { goneOf } from './gone';
import { recent } from './recent';

// The demo's routes, as fixtures mode installs them: each page here is the real one over the demo's project.
const modules = import.meta.glob<{ fixtures?: FixtureRoute[] }>('../screens/*/fixtures.ts', { eager: true });
const demo = (): FixtureRoute[] => [
  ...changeSetFixtures, ...renameFixtures, ...Object.values(modules).flatMap((m) => m.fixtures ?? []), ...thinkingFixtures(), ...secretFixtures(),
];
const kept = async () => recent('demo', (await api.get<{ name: string }>('/admin/v1/me')).name).map((r) => r.href);
const settle = () => act(async () => {
  await new Promise((r) => setTimeout(r, 50));
});
const SLOW = 90_000;

describe('a state that says something is not there', () => {
  const view = (body: string): HTMLElement => {
    render(<section className="view" dangerouslySetInnerHTML={{ __html: body }} />);
    return document.querySelector('.view')!;
  };
  const STATE = '<div class="empty" data-gone=""><h2>No operation named support.reply</h2></div>';

  it("is the page's own in place of the page's body: under its header, its tabs and the wrappers of its column", () => {
    for (const body of [
      `<header class="hdr"><h1>support.reply</h1></header>${STATE}`,
      `<div class="rg"><header class="hdr"><h1>support.reply</h1></header><div class="scroll"><div class="content">${STATE}</div></div></div>`,
      `<header class="hdr"><h1>Monitoring</h1></header><div class="bar"><div class="tabs" role="navigation"><a href="#/dashboards">Overview</a></div></div><div class="body">${STATE}</div>`,
      // It is the page's own as well when the page draws more under it.
      `<header class="hdr"><h1>support.reply</h1></header>${STATE}<p>Deleted 2 days ago.</p>`,
    ]) {
      expect(goneOf(view(body)), body).toBeTruthy();
      cleanup();
    }
  });

  it("is the page's own in the peek that shows the object beside its list", () => {
    const v = view(`<header class="hdr"><h1>Calls</h1></header><div class="peek-layout"><div class="peek-side"><table><tbody><tr><td>support.reply</td></tr></tbody></table></div>`
      + `<aside class="panel peek"><div class="ph"><h2>Call</h2></div><div class="pbody">${STATE}</div></aside></div>`);
    expect(goneOf(v)).toBeTruthy();
  });

  it("is a part's when something of the page stands before it", () => {
    for (const body of [
      // A trace's step: the steps are listed, and the picked one is not stored.
      `<header class="hdr"><h1>invoke_agent support-bot</h1></header><div class="steps"><button>plan</button></div><section aria-label="Step"><div class="tags"><span>chat</span></div>${STATE}</section>`,
      // A block of a page under its own heading.
      `<header class="hdr"><h1>support-bot</h1></header><section><div class="blk-h"><h2>Recent traces</h2></div><div class="card">${STATE}</div></section>`,
      // A card with a header of its own: that header is the card's, not the page's.
      `<header class="hdr"><h1>support-bot</h1></header><section class="card"><header><h2>Quota</h2></header>${STATE}</section>`,
      // A peek whose object is there, with a part of it that is not.
      `<div class="peek-layout"><div class="peek-side"></div><aside class="panel peek"><div class="ph"><h2>Call</h2></div><div class="pbody"><p>support.reply</p>${STATE}</div></aside></div>`,
    ]) {
      expect(goneOf(view(body)), body).toBeNull();
      cleanup();
    }
  });

  it('is none where no state is marked', () => {
    expect(goneOf(view('<header class="hdr"><h1>support.reply</h1></header><div class="empty"><h2>No calls yet</h2></div>'))).toBeNull();
  });
});

describe('Recently viewed, on the real pages', () => {
  const noStep: FixtureRoute = {
    method: 'GET', path: /^\/admin\/v1\/traces\/[0-9a-f]{32}\/spans\/[0-9a-f]{16}$/,
    reply: () => ({ status: 404, body: { error: { code: 'not_found', message: 'This step is not stored.' } } }),
  };
  const firstTrace = async () => {
    await renderSettled({ routes: demo(), hash: '#/home' });
    const list = await api.get<{ traces: { trace_id: string }[] }>('/admin/v1/traces', { limit: 1 });
    cleanup();
    return list.traces[0].trace_id;
  };

  it('keeps a trace whose step is gone, and drops a trace that is gone itself', async () => {
    const id = await firstTrace();
    await renderSettled({ routes: [noStep, ...demo()], hash: `#/traces/t/${id}` });
    // The step's own read answered 404. Its state says so inside the trace's page and carries no mark: the read
    // was not of the page's object.
    expect((await screen.findByText('This step is not stored.')).closest('.empty')!.hasAttribute('data-gone')).toBe(false);
    await settle();
    expect(await kept()).toEqual([`#/traces/t/${id}`]);
    cleanup();

    const none = '0000000000000000000000000000dead';
    await renderSettled({ routes: demo(), hash: `#/traces/t/${none}` });
    await screen.findByText('This trace is not stored');
    await waitFor(async () => expect(await kept()).toEqual([]));
  }, SLOW);

  it("keeps an agent whose tiles' read answers 404: the first card under the header is not the page's object", async () => {
    const noQuery: FixtureRoute = {
      method: 'POST', path: '/admin/v1/query', reply: () => ({ status: 404, body: { error: { code: 'not_found', message: 'No such query here.' } } }),
    };
    await renderSettled({ routes: [noQuery, ...demo()], hash: '#/agents/support-bot' });
    // The tiles are the first thing the page draws under its header, and their read found nothing.
    const said = await screen.findAllByText('No such query here.');
    expect(said[0].closest('.card')).toBeTruthy();
    expect(document.querySelector('.view [data-gone]')).toBeNull();
    await settle();
    expect(await kept()).toEqual(['#/agents/support-bot']);
  }, SLOW);

  // Every page that marks its missing object today, at an address the demo has no object for.
  it.each([
    '#/traces/t/0000000000000000000000000000dead', '#/operations/nope', '#/models/nope', '#/vendors/nope', '#/budget/nope', '#/agents/nope', '#/datasets/nope',
    '#/judges/nope', '#/traces/sessions/nope', '#/traces/users/nope', '#/families/nope', '#/prompts/nope', '#/calls/nope', '#/batch/nope', '#/dashboards/nope',
    '#/catalog/nope', '#/experiments/nope', '#/labels/nope', '#/alerts/nope',
  ])("reads the missing object of %s as the page's own", async (hash) => {
    await renderSettled({ routes: demo(), hash });
    await waitFor(() => expect(document.querySelector('.view .empty[data-gone]')).toBeTruthy());
    expect(goneOf(document.querySelector('.view')!)).toBeTruthy();
    await settle();
    expect(await kept()).toEqual([]);
  }, SLOW);
});
