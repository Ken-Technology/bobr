// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { afterEach, describe, expect, it, vi } from 'vitest';
import { cleanup, render, screen } from '@testing-library/react';
import { KeyValues, ValueRows } from './ValueRows';

afterEach(cleanup);

// rowsOf is a dl's own rows as [key, value text] pairs.
const rowsOf = (dl: Element) =>
  [...dl.querySelectorAll(':scope > .vr-row')].map((r) => [r.querySelector(':scope > dt')!.textContent, r.querySelector(':scope > dd')!.textContent]);

// noJson says no element of c reads as JSON.
function expectNoJson(c: HTMLElement) {
  for (const el of [c, ...c.querySelectorAll('*')]) {
    expect(el.textContent).not.toContain('{"');
    expect(el.textContent).not.toContain('":');
  }
}

describe('ValueRows', () => {
  it('draws an object as rows of its keys, a nested one under its key and a list numbered', () => {
    const { container } = render(
      <ValueRows value={{ input_tokens: 1200, cache: { read: 3, write: 0 }, tags: ['a', 'b'], ok: true, note: null, rate: 0.25 }} />,
    );
    const top = container.querySelector('.vrows > dl.vr')!;
    expect(rowsOf(top)).toEqual([
      ['input_tokens', '1,200'],
      ['cache', 'read3write0'],
      ['tags', '1a2b'],
      ['ok', 'yes'],
      ['note', 'none'],
      ['rate', '0.25'],
    ]);
    // Keys are mono; a list's numbers are not.
    const keys = [...top.querySelectorAll(':scope > .vr-row > dt')];
    expect(keys.every((k) => k.classList.contains('mono'))).toBe(true);
    const cache = top.querySelectorAll(':scope > .vr-row')[1];
    expect(cache.classList.contains('vr-nest')).toBe(true);
    expect(rowsOf(cache.querySelector('dd > dl.vr')!)).toEqual([['read', '3'], ['write', '0']]);
    const tags = top.querySelectorAll(':scope > .vr-row')[2];
    const list = tags.querySelector('dd > dl.vr-list')!;
    expect(rowsOf(list)).toEqual([['1', 'a'], ['2', 'b']]);
    expect(list.querySelector('dt')!.classList.contains('mono')).toBe(false);
    // A row of a plain value is not nested.
    expect(top.querySelectorAll(':scope > .vr-row')[0].classList.contains('vr-nest')).toBe(false);
    expectNoJson(container);
  });

  it('draws four levels as rows and the fifth as one line of words', () => {
    const { container } = render(<ValueRows value={{ a: { b: { c: { d: { e: 1, f: ['x', { g: true }] } } } } }} />);
    expect(container.querySelectorAll('dl.vr')).toHaveLength(4);
    const deepest = [...container.querySelectorAll('dl.vr')].at(-1)!;
    expect(rowsOf(deepest)).toEqual([['d', 'e: 1; f: (x, (g: yes))']]);
    expect(deepest.querySelector('.vr-row')!.classList.contains('vr-nest')).toBe(false);
    expectNoJson(container);
  });

  it('draws text as text, with its line breaks kept', () => {
    const { container } = render(<ValueRows value={'line one\nline two'} />);
    expect(container.querySelector('dl')).toBeNull();
    const text = container.querySelector('.vr-text')!;
    expect(text.textContent).toBe('line one\nline two');
  });

  it('draws a number, yes or no and none in words', () => {
    for (const [v, want] of [[1200, '1,200'], [false, 'no'], [null, 'none'], [[], 'none'], [{}, 'none']] as const) {
      const { container } = render(<ValueRows value={v} />);
      expect(container.textContent).toBe(want);
      cleanup();
    }
  });

  it('draws a list of objects as numbered rows of rows', () => {
    const { container } = render(<ValueRows value={[{ role: 'user', text: 'hi' }, { role: 'assistant', text: 'hello' }]} />);
    const list = container.querySelector('.vrows > dl.vr-list')!;
    expect(rowsOf(list)).toEqual([['1', 'roleusertexthi'], ['2', 'roleassistanttexthello']]);
    expectNoJson(container);
  });
});

// jsdom lays nothing out, so the column rules are read from the stylesheet.
async function sheet(): Promise<string> {
  const fsName: string = 'node:fs';
  const fs = (await import(/* @vite-ignore */ fsName)) as { readFileSync(path: string, encoding: 'utf8'): string };
  return fs.readFileSync(`${(import.meta as ImportMeta & { dirname: string }).dirname}/../styles/valuerows.css`, 'utf8').replace(/\/\*[\s\S]*?\*\//g, '');
}

describe('ValueRows, deeper when asked', () => {
  it('draws as many levels as rows as maxDepth says', () => {
    const value = { a: { b: { c: { d: { e: 1 } } } } };
    const { container, rerender } = render(<ValueRows value={value} />);
    expect(container.querySelectorAll('dl.vr')).toHaveLength(4);
    rerender(<ValueRows value={value} maxDepth={8} />);
    expect(container.querySelectorAll('dl.vr')).toHaveLength(5);
    expect([...container.querySelectorAll('dt')].at(-1)!.nextElementSibling!.textContent).toBe('1');
  });
});

describe('the key column', () => {
  it('is never wider than 220px, and a long key and a long value both wrap', async () => {
    // A 165-character attribute key took the whole row and pushed its value out of view.
    const css = await sheet();
    expect(css).toContain('.vr{display:grid;grid-template-columns:fit-content(min(220px,40%)) minmax(0,1fr);gap:4px 14px;margin:0}');
    expect(css).toContain('.vr dt{min-width:0;color:var(--muted);overflow-wrap:anywhere}');
    expect(css).toContain('.vr-text{white-space:pre-wrap;overflow-wrap:anywhere}');
    expect(css).not.toContain('max-content)');
  });

  it('takes at most two fifths of its own box, whatever the window: a long key leaves the value most of a narrow card', async () => {
    // The two fifths were a phone's rule, so a 200px box on a wide screen gave a long key all of it.
    const css = await sheet();
    expect(css).toContain('fit-content(min(220px,40%))');
    expect(css).not.toContain('@media');
  });
});

describe('KeyValues', () => {
  it('draws pairs as a ruled table: each key in the code font, its value a node beside it', () => {
    const { container } = render(
      <KeyValues aria-label="Attributes" rows={[['gen_ai.request.model', 'large-1'], ['http.url', <a href="#/calls">the call</a>]]} />,
    );
    const dl = container.querySelector('dl.kv')!;
    expect(dl.getAttribute('aria-label')).toBe('Attributes');
    expect([...dl.children].map((el) => `${el.tagName}:${el.textContent}`)).toEqual(['DT:gen_ai.request.model', 'DD:large-1', 'DT:http.url', 'DD:the call']);
    expect(screen.getByRole('link', { name: 'the call' })).toBeTruthy();
  });

  it('draws two rows with the same key, each with its own value, and warns of no clash', () => {
    const said = vi.spyOn(console, 'error').mockImplementation(() => undefined);
    const { container, rerender } = render(<KeyValues rows={[['tag', 'billing'], ['tag', 'refund'], ['model', 'large-1']]} />);
    const pairs = () => [...container.querySelectorAll('dl.kv > dt')].map((dt) => `${dt.textContent}=${dt.nextElementSibling!.textContent}`);
    expect(pairs()).toEqual(['tag=billing', 'tag=refund', 'model=large-1']);
    // One of the two goes: the row left keeps its own value.
    rerender(<KeyValues rows={[['tag', 'refund'], ['model', 'large-1']]} />);
    expect(pairs()).toEqual(['tag=refund', 'model=large-1']);
    expect(said).not.toHaveBeenCalled();
    said.mockRestore();
  });

  it('sets the keys in the text font when they are labels, and keeps the caller\'s class', () => {
    const { container } = render(<KeyValues plain className="mine" rows={[['Started', '00:40']]} />);
    expect(container.querySelector('dl')!.className).toBe('kv plain mine');
  });

  it('sizes the key column by its own box, not the window: two fifths of it and 220px at most, and both sides wrap', async () => {
    const css = await sheet();
    // The keys had 120px at least, and two fifths only under 768px of window: in a step's 168px box on a wide
    // screen the value was left 48px. A percentage in a grid's columns is of the grid itself, so the same rule
    // gives a phone's card its two fifths, a narrow box on a wide screen the same, and a wide page its 220px.
    expect(css).toContain('.kv{display:grid;grid-template-columns:minmax(0,min(220px,40%)) minmax(0,1fr);margin:0;font-size:13px;line-height:1.5}');
    expect(css).toContain('.kv > *{min-width:0;padding:8px 0;border-bottom:1px solid var(--line);overflow-wrap:anywhere}');
    // No rule of the sheet asks the window, and none keeps a least width for the keys.
    expect(css).not.toContain('@media');
    expect(css).not.toMatch(/\.kv\{[^}]*minmax\(120px/);
  });
});
