// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from 'vitest';
import { render, screen } from '@testing-library/react';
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
});
