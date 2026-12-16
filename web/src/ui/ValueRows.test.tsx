// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { afterEach, describe, expect, it } from 'vitest';
import { cleanup, render } from '@testing-library/react';
import { ValueRows } from './ValueRows';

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
