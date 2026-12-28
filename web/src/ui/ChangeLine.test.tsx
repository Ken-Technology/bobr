// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from 'vitest';
import { render, screen } from '@testing-library/react';
import { describeChange, namesIn } from '../lib/describeChange';
import { ChangeLine } from './ChangeLine';

describe('ChangeLine', () => {
  it('draws each part in backticks as a name in the text face, without the backticks, when its caller tells no names apart', () => {
    // A sentence a screen writes itself ("Deleted the model `large-1`.") puts only names in backticks: a name is in
    // the text face everywhere, so the line needs no map to draw one.
    const { container } = render(<p><ChangeLine text="Moved `fake-b` to the second tier, after `fake-a`." /></p>);
    expect(container.textContent).toBe('Moved fake-b to the second tier, after fake-a.');
    expect([...container.querySelectorAll('.nm')].map((s) => [s.tagName, s.textContent])).toEqual([['SPAN', 'fake-b'], ['SPAN', 'fake-a']]);
    expect(container.querySelector('.mono, code, a')).toBeNull();
  });

  it('keeps the code font for every part its names leave out, also when they hold none', () => {
    // A caller whose sentences mix names with ids, values and fields (describeChange) says which are names; with an
    // empty map none is.
    const { container } = render(<p><ChangeLine text="Now sends max tokens as `max_tokens` at `fake-a`." names={new Map()} /></p>);
    expect([...container.querySelectorAll('.mono')].map((s) => s.textContent)).toEqual(['max_tokens', 'fake-a']);
    expect(container.querySelector('.nm')).toBeNull();
  });

  it('links a name the change names, in the text face, and leaves any other part in mono', () => {
    render(<ChangeLine text="Added `fake-b` to the second tier, as `b-large`, for `large-1`." names={new Map([['fake-b', 'vendor' as const], ['large-1', 'model' as const]])} />);
    const link = screen.getByRole('link', { name: 'fake-b' });
    // A vendor's and a model's name are names: the link is the kit's, with no code font on it.
    expect([link.getAttribute('href'), link.className]).toEqual(['#/vendors/fake-b', 'ent']);
    expect([screen.getByRole('link', { name: 'large-1' }).getAttribute('href'), screen.getByRole('link', { name: 'large-1' }).className]).toEqual(['#/models/large-1', 'ent']);
    // The vendor's own id for the model is an id: the code font, and no link.
    expect([screen.getByText('b-large').tagName, screen.getByText('b-large').className]).toEqual(['SPAN', 'mono']);
  });

  it('draws a name as the name alone, in the text face, when the line is told to link nothing', () => {
    const { container } = render(<p><ChangeLine links={false} text="Calls go to `fake-a`, as `a-large`." names={new Map([['fake-a', 'vendor' as const]])} /></p>);
    expect(container.querySelector('a')).toBeNull();
    expect([...container.querySelectorAll('.nm')].map((n) => n.textContent)).toEqual(['fake-a']);
    expect([...container.querySelectorAll('.mono')].map((n) => n.textContent)).toEqual(['a-large']);
    expect(container.textContent).toBe('Calls go to fake-a, as a-large.');
  });

  it('links name by name when told which: the page\'s own name is the name alone', () => {
    const names = new Map([['small-1', 'model' as const], ['small-1-1214', 'model' as const]]);
    const { container } = render(<p><ChangeLine text="A newer version of `small-1` is out, added as model `small-1-1214`." names={names} links={(n) => n !== 'small-1'} /></p>);
    expect([...container.querySelectorAll('a')].map((a) => [a.textContent, a.getAttribute('href')])).toEqual([['small-1-1214', '#/models/small-1-1214']]);
    expect(container.querySelector('.nm')!.textContent).toBe('small-1');
    expect(container.querySelector('.mono')).toBeNull();
  });

  it("sets a name of every kind a change's specs hold in the text face, the changed object's own too when its kind is said", () => {
    // What an editor's review, the project settings' review and an object's History card hand the line: the names
    // namesIn finds in the two specs, told the kind of the changed object.
    const before = { name: 'nightly', operation: 'support.reply', dataset: 'refunds' };
    const after = { name: 'nightly-refunds', operation: 'support.reply', dataset: 'refunds-2', scorers: [{ name: 'tone', type: 'judge', judge: 'tone-judge' }] };
    const lines = describeChange('suite', before, after);
    const draw = (names: ReturnType<typeof namesIn>) => {
      const { container, unmount } = render(<>{lines.map((l, i) => <p key={i}><ChangeLine text={l} names={names} links={false} /></p>)}</>);
      const faces = [[...container.querySelectorAll('.nm')].map((n) => n.textContent), [...container.querySelectorAll('.mono')].map((n) => n.textContent)];
      unmount();
      return faces;
    };
    const [named, coded] = draw(namesIn(before, after, 'suite'));
    expect(named).toEqual(expect.arrayContaining(['nightly-refunds', 'nightly', 'refunds-2', 'refunds']));
    // A scorer's name is a part of the suite, no object of the project: the code font.
    expect(named).not.toContain('tone');
    expect(coded).not.toEqual(expect.arrayContaining(['nightly-refunds']));
    // Not told the kind, the line cannot know whose name the spec's own name is.
    expect(draw(namesIn(before, after))[1]).toEqual(expect.arrayContaining(['nightly-refunds', 'nightly']));
  });

  it('draws a line with no name as plain text', () => {
    const { container } = render(<p><ChangeLine text="Turned on the response cache." /></p>);
    expect(container.querySelector('.mono')).toBeNull();
    expect(container.textContent).toBe('Turned on the response cache.');
  });

  it('lets a name break only after a dot or a slash, or at a hyphen before a letter, when asked', () => {
    const { container } = render(<p><ChangeLine breaks text="Moved `tenant-a.support.classify` and `embed-2` to `acme/swift-4`." /></p>);
    const names = [...container.querySelectorAll('.nm')];
    expect(names.map((n) => n.innerHTML)).toEqual(['tenant-<wbr>a.<wbr>support.<wbr>classify', 'embed-2', 'acme/<wbr>swift-4']);
    expect(names.map((n) => n.textContent)).toEqual(['tenant-a.support.classify', 'embed-2', 'acme/swift-4']);
  });

  it('breaks a part in the code font the same way', () => {
    const { container } = render(<p><ChangeLine breaks names={new Map()} text="Set the catalog family to `acme/swift`." /></p>);
    expect(container.querySelector('.mono')!.innerHTML).toBe('acme/<wbr>swift');
  });

  it('adds no break to a name without breaks', () => {
    const { container } = render(<p><ChangeLine text="Moved `tenant-a.support.classify`." /></p>);
    expect(container.querySelector('wbr')).toBeNull();
  });

  it('keeps a name and the mark that ends it in one piece, so a line never breaks at its hyphen or starts with its full stop', () => {
    // A hyphen is a place a line may break, and a phone read "large-" over "1" in a notice. The piece (the class
    // nm-whole) goes to the next line as one in running text (styles/kit.css); the words are the same words.
    const { container } = render(<p><ChangeLine text="Calls for `large-1`, then `fake-a/nimbus-2`. Not `small-1` (`fake-b`)" /></p>);
    expect(container.textContent).toBe('Calls for large-1, then fake-a/nimbus-2. Not small-1 (fake-b)');
    const pieces = [...container.querySelectorAll('.nm-whole')];
    expect(pieces.map((w) => [w.tagName, w.textContent, w.firstElementChild!.className, w.children.length])).toEqual([
      ['SPAN', 'large-1,', 'nm', 1], ['SPAN', 'fake-a/nimbus-2.', 'nm', 1], ['SPAN', 'small-1', 'nm', 1], ['SPAN', 'fake-b)', 'nm', 1],
    ]);
    // The name itself is the name alone: its mark is the piece's, after it.
    expect(pieces.map((w) => w.firstElementChild!.textContent)).toEqual(['large-1', 'fake-a/nimbus-2', 'small-1', 'fake-b']);
  });

  it('keeps a linked name whole the same way, and leaves an id, a value or a field as it was', () => {
    const { container } = render(<p><ChangeLine text="Added `fake-b`, as `b-large`, for `large-1`." names={new Map([['fake-b', 'vendor' as const], ['large-1', 'model' as const]])} /></p>);
    expect(container.textContent).toBe('Added fake-b, as b-large, for large-1.');
    expect([...container.querySelectorAll('.nm-whole')].map((w) => [w.textContent, w.firstElementChild!.tagName, w.firstElementChild!.className])).toEqual([
      ['fake-b,', 'A', 'ent'], ['large-1.', 'A', 'ent'],
    ]);
    expect(screen.getByText('b-large').parentElement!.tagName).toBe('P');
  });
});
