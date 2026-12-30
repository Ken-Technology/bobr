// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { act, render } from '@testing-library/react';
import { afterEach, beforeAll, beforeEach, describe, expect, it, vi } from 'vitest';
import { Bound } from './Bound';
import type { PromptBinding } from './shared/types';

const binding = (name: string, more: Partial<PromptBinding> = {}): PromptBinding => ({ kind: 'operation', name, label: 'production', ...more }) as PromptBinding;
const FOUR = [binding('support.reply'), binding('support.classify', { variant: 'b' }), binding('support', { kind: 'group' }), binding('billing.note')];

// The stylesheet as written: vitest hands a test no CSS, so it is read from the disk.
let sheet = '';
beforeAll(async () => {
  const fsName: string = 'node:fs';
  const fs = (await import(/* @vite-ignore */ fsName)) as { readFileSync(path: string, encoding: 'utf8'): string };
  sheet = fs.readFileSync(`${(import.meta as ImportMeta & { dirname: string }).dirname}/prompts.css`, 'utf8');
});

// jsdom lays nothing out, so the test does: a tag is 8px a character and 20px of box, tags stand 4px apart, and the
// row is as wide as room says. resize tells the row's observer its width changed, as the browser does.
let room = 0;
let observers: (() => void)[] = [];
const widthOf = (el: Element) => (el.textContent ?? '').length * 8 + 20;
const resize = (to: number) => act(() => {
  room = to;
  observers.forEach((seen) => seen());
});

beforeEach(() => {
  room = 0;
  observers = [];
  vi.stubGlobal('ResizeObserver', class {
    constructor(private seen: () => void) {}
    observe() {
      observers.push(this.seen);
    }
    disconnect() {
      observers = observers.filter((s) => s !== this.seen);
    }
  });
  const proto = HTMLElement.prototype;
  vi.spyOn(proto, 'clientWidth', 'get').mockImplementation(function (this: HTMLElement) {
    return this.classList.contains('pr-used') ? room : 0;
  });
  vi.spyOn(proto, 'offsetWidth', 'get').mockImplementation(function (this: HTMLElement) {
    return widthOf(this);
  });
  vi.spyOn(proto, 'offsetLeft', 'get').mockImplementation(function (this: HTMLElement) {
    let left = 0;
    for (let el = this.previousElementSibling; el; el = el.previousElementSibling) left += widthOf(el) + 4;
    return left;
  });
});
afterEach(() => {
  vi.restoreAllMocks();
  vi.unstubAllGlobals();
});

describe("what binds a prompt, in a list's cell", () => {
  const drawn = (box: HTMLElement) => [...box.querySelector('.pr-used')!.children].map((c) => c.textContent);

  it('draws on one line as many of its first tags as the cell has room for, and counts the rest', async () => {
    // "support.reply" is 124px, "support.classify (b)" 180px, "+2" 36px: 348px with the gaps between them.
    room = 348;
    const { container } = render(<div className="pr"><Bound name="team/shared" bindings={FOUR} fit /></div>);
    expect(drawn(container)).toEqual(['support.reply', 'support.classify (b)', '+2']);
    // A pixel short of the second tag: the first one and a count that takes the second in.
    await resize(347);
    expect(drawn(container)).toEqual(['support.reply', '+3']);
    const more = container.querySelector('.pr-used')!.lastElementChild!;
    expect([more.getAttribute('title'), more.getAttribute('href')]).toEqual(['support.classify (b), group support, billing.note', '#/prompts/team%2Fshared?tab=bindings']);
    expect(more.getAttribute('aria-label')).toBe('3 more: support.classify (b), group support, billing.note. Open Used by');
    // With no room for even that, one tag stays and its words are cut: the row never wraps and is never empty.
    await resize(60);
    expect(drawn(container)).toEqual(['support.reply', '+3']);
    expect(container.querySelector('.pr-used')!.className).toBe('pr-used pr-one');
    expect(container.querySelector('.pr-used > a > .pr-cut')!.textContent).toBe('support.reply');
    // Room again, and the second tag is back.
    await resize(400);
    expect(drawn(container)).toEqual(['support.reply', 'support.classify (b)', '+2']);
    expect(container.querySelector('.pr-used')!.className).toBe('pr-used');
  });

  it('draws every tag where all fit, and no count when there is nothing to count', async () => {
    room = 500;
    const { container } = render(<div className="pr"><Bound name="support/triage" bindings={FOUR.slice(0, 2)} fit /></div>);
    expect(drawn(container)).toEqual(['support.reply', 'support.classify (b)']);
    // Short of both, the second goes into a count of its own.
    await resize(200);
    expect(drawn(container)).toEqual(['support.reply', '+1']);
    // A lone tag is drawn whatever the room: there is nothing to count it into.
    const one = render(<div className="pr"><Bound name="billing/note" bindings={FOUR.slice(3)} fit /></div>).container;
    await resize(10);
    expect(drawn(one)).toEqual(['billing.note']);
    expect(one.querySelector('.pr-used')!.className).toBe('pr-used');
  });

  it("asks the table for the width the wrapping tags did, through a sizer nothing reads: the row itself is out of the cell's measure", () => {
    room = 348;
    const { container } = render(<div className="pr"><Bound name="team/shared" bindings={FOUR} fit /></div>);
    const sizer = container.querySelector('.pr-fit > .pr-fit-size')!;
    // The first two tags and the count as they were, whatever the row draws now: the stylesheet writes the words.
    expect([...sizer.children].map((c) => [c.className, c.getAttribute('data-w'), c.hasAttribute('data-ic')])).toEqual([
      ['chip ol', 'support.reply', true], ['chip ol', 'support.classify (b)', true], ['chip ol', '+2', false],
    ]);
    expect([sizer.getAttribute('aria-hidden'), sizer.textContent, sizer.querySelector('a, button, [tabindex]')]).toEqual(['true', '', null]);
    const rule = (selector: string) => sheet.split('\n').find((l) => l.startsWith(`${selector}{`))?.slice(selector.length) ?? '';
    // It wraps, so the least it asks for is its widest tag, is one line high and is not seen.
    expect(rule('.pr .pr-fit-size')).toBe('{display:flex;flex-wrap:wrap;gap:4px;height:22px;overflow:hidden;visibility:hidden}');
    expect(rule('.pr .pr-fit-size > [data-w]::after')).toBe('{content:attr(data-w)}');
    // The one tag left beside the count gives way, so its words can be cut.
    expect(rule('.pr .pr-fit > .pr-one > :first-child')).toBe('{flex:0 1 auto;min-width:0}');
    // The row lies over it and never wraps.
    expect(rule('.pr .pr-fit > .pr-used')).toBe('{position:absolute;inset:0;display:flex;flex-wrap:nowrap}');
  });

  it('is as it was where it is not asked to fit: the header of the prompt\'s page names four and wraps', () => {
    room = 10;
    const { container } = render(<div className="pr"><Bound name="team/shared" bindings={FOUR} shown={4} /></div>);
    expect(container.querySelector('.pr-fit, .pr-fit-size, .pr-cut')).toBeNull();
    expect([...container.querySelector('.pr > .pr-used')!.children].map((c) => c.textContent)).toEqual(['support.reply', 'support.classify (b)', 'support', 'billing.note']);
  });
});
