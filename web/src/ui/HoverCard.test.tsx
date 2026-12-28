// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { afterEach, describe, expect, it, vi } from 'vitest';
import { act, fireEvent, render, screen, within } from '@testing-library/react';
import { Chip } from './Chip';
import { HoverCard } from './HoverCard';

afterEach(() => {
  vi.useRealTimers();
  vi.restoreAllMocks();
  vi.unstubAllGlobals();
});

const wait = (ms: number) => act(async () => {
  vi.advanceTimersByTime(ms);
});

// A trace's card as a screen writes it: the screen has the facts, the card only draws them.
function Trace({ children }: { children?: React.ReactNode }) {
  return (
    <HoverCard
      title="invoke_agent support-bot" icon="trace" label="Trace invoke_agent support-bot"
      chips={<><Chip icon="clock">3.7 s</Chip><Chip>6 steps</Chip></>}
      note="Recovered: refund_order timed out once and was retried."
      rows={[['Started', 'Dec 27, 00:40'], ['Agent', 'support-bot']]}
      links={[{ label: 'Open trace', href: '#/traces/t/tr_8f3a61c2' }, { label: 'View calls', href: '#/calls?trace=tr_8f3a61c2' }]}
    >
      {children}
    </HoverCard>
  );
}

describe('HoverCard', () => {
  it('opens from its trigger a moment after the pointer arrives, with the title, the facts and the ways on', async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true });
    render(<Trace><a href="#/traces/t/tr_8f3a61c2">tr_8f3a61c2</a></Trace>);
    const a = screen.getByRole('link', { name: 'tr_8f3a61c2' });
    fireEvent.mouseEnter(a);
    await wait(200);
    expect(screen.queryByRole('dialog')).toBeNull();
    await wait(200);
    const card = screen.getByRole('dialog', { name: 'Trace invoke_agent support-bot' });
    expect(card.className).toBe('hc');
    expect(card.querySelector('.hc-h b')!.textContent).toBe('invoke_agent support-bot');
    expect(card.querySelector('.hc-kind svg')).toBeTruthy();
    expect([...card.querySelectorAll('.hc-chips .chip')].map((c) => c.textContent)).toEqual(['3.7 s', '6 steps']);
    expect(card.querySelector('.hc-l')!.textContent).toBe('Recovered: refund_order timed out once and was retried.');
    expect([...card.querySelectorAll('.hc-row')].map((r) => [...r.children].map((c) => c.textContent))).toEqual([['Started', 'Dec 27, 00:40'], ['Agent', 'support-bot']]);
    expect(within(card).getAllByRole('link').map((l) => [l.textContent, l.getAttribute('href')])).toEqual([
      ['Open trace', '#/traces/t/tr_8f3a61c2'], ['View calls', '#/calls?trace=tr_8f3a61c2'],
    ]);
    // The trigger says which card describes it, and stops saying so when the card is gone.
    expect(a.getAttribute('aria-describedby')).toBe(card.id);
    fireEvent.mouseLeave(a);
    await wait(200);
    expect(screen.queryByRole('dialog')).toBeNull();
    expect(a.hasAttribute('aria-describedby')).toBe(false);
  });

  it('stays open while the pointer is on the card, and closes when it leaves the card', async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true });
    render(<Trace><a href="#/x">trace</a></Trace>);
    const a = screen.getByRole('link', { name: 'trace' });
    fireEvent.mouseEnter(a);
    await wait(400);
    const card = screen.getByRole('dialog');
    fireEvent.mouseLeave(a);
    fireEvent.mouseEnter(card);
    await wait(400);
    expect(screen.getByRole('dialog')).toBe(card);
    fireEvent.mouseLeave(card);
    await wait(200);
    expect(screen.queryByRole('dialog')).toBeNull();
  });

  it('opens on keyboard focus, takes the focus with the down arrow, and gives it back on Escape', async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true });
    render(<><Trace><a href="#/x">trace</a></Trace><button type="button">Next</button></>);
    const a = screen.getByRole('link', { name: 'trace' });
    act(() => a.focus());
    await wait(400);
    const card = screen.getByRole('dialog');
    expect(fireEvent.keyDown(a, { key: 'ArrowDown' })).toBe(false);
    const first = within(card).getByRole('link', { name: 'Open trace' });
    expect(document.activeElement).toBe(first);
    fireEvent.keyDown(first, { key: 'Escape' });
    expect(screen.queryByRole('dialog')).toBeNull();
    expect(document.activeElement).toBe(a);
    // The focus coming back does not open it again.
    await wait(1000);
    expect(screen.queryByRole('dialog')).toBeNull();
  });

  it('gives the focus back to the trigger when the pointer closes it with the focus inside', async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true });
    render(<><Trace><a href="#/x">trace</a></Trace><button type="button">Next</button></>);
    const a = screen.getByRole('link', { name: 'trace' });
    const intoCard = async () => {
      act(() => a.focus());
      await wait(400);
      fireEvent.keyDown(a, { key: 'ArrowDown' });
      const card = screen.getByRole('dialog');
      expect(card.contains(document.activeElement)).toBe(true);
      return card;
    };
    // The pointer crosses the card and leaves it.
    const card = await intoCard();
    fireEvent.mouseEnter(card);
    fireEvent.mouseLeave(card);
    await wait(200);
    expect(screen.queryByRole('dialog')).toBeNull();
    expect(document.activeElement).toBe(a);
    // The focus coming back does not open it again.
    await wait(1000);
    expect(screen.queryByRole('dialog')).toBeNull();
    // The pointer crosses the name and leaves it.
    act(() => screen.getByRole('button', { name: 'Next' }).focus());
    await intoCard();
    fireEvent.mouseEnter(a);
    fireEvent.mouseLeave(a);
    await wait(200);
    expect(screen.queryByRole('dialog')).toBeNull();
    expect(document.activeElement).toBe(a);
    // A touch on the name closes it at once, and the focus is on the name too.
    act(() => screen.getByRole('button', { name: 'Next' }).focus());
    await intoCard();
    fireEvent.touchStart(a);
    expect(screen.queryByRole('dialog')).toBeNull();
    expect(document.activeElement).toBe(a);
    await wait(1000);
    expect(screen.queryByRole('dialog')).toBeNull();
  });

  it('closes when the focus leaves for something else, and on Escape from the trigger', async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true });
    render(<><Trace><a href="#/x">trace</a></Trace><button type="button">Next</button></>);
    const a = screen.getByRole('link', { name: 'trace' });
    act(() => a.focus());
    await wait(400);
    expect(screen.getByRole('dialog')).toBeTruthy();
    act(() => screen.getByRole('button', { name: 'Next' }).focus());
    await wait(200);
    expect(screen.queryByRole('dialog')).toBeNull();
    act(() => a.focus());
    await wait(400);
    expect(screen.getByRole('dialog')).toBeTruthy();
    fireEvent.keyDown(document, { key: 'Escape' });
    expect(screen.queryByRole('dialog')).toBeNull();
  });

  it('is the only card open: one opened from another name closes the card the keyboard opened', async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true });
    render(
      <>
        <HoverCard title="support-bot" links={[{ label: 'Open agent', href: '#/agents/support-bot' }]}><a href="#/a">support-bot</a></HoverCard>
        <HoverCard title="large-1"><a href="#/b">large-1</a></HoverCard>
      </>,
    );
    const first = screen.getByRole('link', { name: 'support-bot' });
    const second = screen.getByRole('link', { name: 'large-1' });
    act(() => first.focus());
    await wait(400);
    expect(screen.getAllByRole('dialog').map((d) => d.getAttribute('aria-label'))).toEqual(['support-bot']);
    // The pointer rests on the second name while the focus stays on the first.
    fireEvent.mouseEnter(second);
    await wait(400);
    expect(screen.getAllByRole('dialog').map((d) => d.getAttribute('aria-label'))).toEqual(['large-1']);
    expect(document.activeElement).toBe(first);
    expect(first.hasAttribute('aria-describedby')).toBe(false);
    // With the focus inside the first card, closing it for the second puts the focus back on its name.
    fireEvent.mouseLeave(second);
    await wait(200);
    expect(screen.queryByRole('dialog')).toBeNull();
    act(() => second.focus());
    act(() => first.focus());
    await wait(400);
    fireEvent.keyDown(first, { key: 'ArrowDown' });
    expect(screen.getByRole('dialog', { name: 'support-bot' }).contains(document.activeElement)).toBe(true);
    fireEvent.mouseEnter(second);
    await wait(400);
    expect(screen.getAllByRole('dialog').map((d) => d.getAttribute('aria-label'))).toEqual(['large-1']);
    expect(document.activeElement).toBe(first);
  });

  it('does not open for a focus a mouse press left', async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true });
    const matches = Element.prototype.matches;
    vi.spyOn(Element.prototype, 'matches').mockImplementation(function (this: Element, selector: string) {
      return selector === ':focus-visible' ? false : matches.call(this, selector);
    });
    render(<Trace><a href="#/x">trace</a></Trace>);
    act(() => screen.getByRole('link', { name: 'trace' }).focus());
    await wait(1000);
    expect(screen.queryByRole('dialog')).toBeNull();
  });

  it('never opens on a touch screen: not on the hover a tap leaves, not on focus', async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true });
    vi.stubGlobal('matchMedia', (q: string) => ({ matches: q === '(hover: none)', media: q, addEventListener() {}, removeEventListener() {} }));
    render(<Trace><a href="#/x">trace</a></Trace>);
    const a = screen.getByRole('link', { name: 'trace' });
    fireEvent.mouseEnter(a);
    act(() => a.focus());
    await wait(1000);
    expect(screen.queryByRole('dialog')).toBeNull();
  });

  it('does not open from the mouse events a browser makes up after a touch, on a screen with a mouse too', async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true });
    render(<Trace><a href="#/x">trace</a></Trace>);
    const a = screen.getByRole('link', { name: 'trace' });
    fireEvent.touchStart(a);
    fireEvent.mouseEnter(a);
    await wait(600);
    expect(screen.queryByRole('dialog')).toBeNull();
    // A real pointer later still opens it.
    await wait(1000);
    fireEvent.mouseEnter(a);
    await wait(400);
    expect(screen.getByRole('dialog')).toBeTruthy();
  });

  it('keeps the trigger as it is: its own element, with no box around it', () => {
    const { container } = render(<Trace><a className="ent mono" href="#/x">trace</a></Trace>);
    const at = container.firstElementChild!;
    expect([at.tagName, at.className]).toEqual(['SPAN', 'hc-at']);
    expect(at.firstElementChild!.className).toBe('ent mono');
  });

  it('is the card itself, drawn in place, with no trigger', () => {
    render(<Trace />);
    const card = screen.getByRole('group', { name: 'Trace invoke_agent support-bot' });
    expect(card.className).toBe('hc static');
    expect(within(card).getByRole('link', { name: 'Open trace' })).toBeTruthy();
    expect(screen.queryByRole('dialog')).toBeNull();
  });

  it('names itself by a title that is text, and sets an id in the code font', () => {
    render(<HoverCard title="large-1" mono icon="model" />);
    const card = screen.getByRole('group', { name: 'large-1' });
    expect(card.querySelector('.hc-h b')!.className).toBe('mono');
    // No facts and no links: no empty rows and no empty foot.
    expect(card.querySelector('.hc-rows, .hc-f, .hc-chips, .hc-l')).toBeNull();
  });

  it('wraps a long title to two lines before it is cut, and holds the whole of it in its tooltip', async () => {
    const long = 'support-bot monthly quota for the checkout assistant in the west region';
    render(<><HoverCard title={long} icon="budget" /><HoverCard title={<><b>large-1</b> v3</>} label="Model large-1" /></>);
    const name = screen.getByRole('group', { name: long }).querySelector('.hc-h > b')!;
    expect([name.textContent, name.getAttribute('title')]).toEqual([long, long]);
    // A title that is not text has no words to put in a tooltip: the page that drew it says them.
    expect(screen.getByRole('group', { name: 'Model large-1' }).querySelector('.hc-h > b')!.hasAttribute('title')).toBe(false);
    const fsName: string = 'node:fs';
    const fs = (await import(/* @vite-ignore */ fsName)) as { readFileSync(path: string, encoding: 'utf8'): string };
    const css = fs.readFileSync(`${(import.meta as ImportMeta & { dirname: string }).dirname}/../styles/hovercard.css`, 'utf8');
    // Two lines, then an ellipsis; a long word (an id, a name with no space) breaks rather than leave the card.
    expect(css).toContain('.hc-h > b{min-width:0;font-size:13.5px;font-weight:600;line-height:1.35;color:var(--text);display:-webkit-box;-webkit-box-orient:vertical;-webkit-line-clamp:2;line-clamp:2;overflow:hidden;overflow-wrap:anywhere}');
    expect(css).not.toMatch(/\.hc-h > b\{[^}]*white-space:nowrap/);
    // The tile and what stands at the right keep to the title's first line.
    expect(css).toContain('.hc-h{display:flex;align-items:flex-start;gap:8px;min-width:0}');
  });

  it('draws the mock\'s card: 320px, the kind\'s tile, the foot ruled off with its second link at the right', async () => {
    const fsName: string = 'node:fs';
    const fs = (await import(/* @vite-ignore */ fsName)) as { readFileSync(path: string, encoding: 'utf8'): string };
    const css = fs.readFileSync(`${(import.meta as ImportMeta & { dirname: string }).dirname}/../styles/hovercard.css`, 'utf8');
    expect(css).toMatch(/\.hc\{position:fixed;z-index:60;width:320px;max-width:calc\(100vw - 16px\);padding:12px 14px 10px;background:var\(--raised\);border-radius:12px;box-shadow:var\(--sh-menu\)/);
    expect(css).toContain('.hc-at{display:contents}');
    expect(css).toContain('.hc-kind{display:inline-flex;align-items:center;justify-content:center;width:20px;height:20px;border-radius:6px;background:var(--hover);color:var(--text-2);flex:none}');
    expect(css).toContain('.hc-f{display:flex;align-items:center;gap:16px;height:34px;margin:10px -14px -10px;padding:0 14px;border-top:1px solid var(--line);font-size:12.5px;font-weight:500}');
    expect(css).toContain('.hc-f a + a{margin-left:auto;color:var(--muted)}');
  });
});
