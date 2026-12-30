// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from 'vitest';
import { render, screen } from '@testing-library/react';
import { entityHref } from '../../ui/EntityLink';
import { inboxItems } from './fixtures';
import { dayWords, namesOf, Sentence, sentenceText } from './Sentence';
import type { InboxItem } from './types';

const items = () => inboxItems(new Date());
const byId = (id: string) => items().find((i) => i.id === id)!;
const VERSION = 'new_version:fake-b/small-1-1214:small-1';
const draw = (item: InboxItem, text = item.title) => render(<div className="ib-title"><Sentence text={text} item={item} /></div>).container;

describe('inbox sentence', () => {
  it('draws a name as a plain link where its kind has a page, and only an id in the code font', () => {
    const version = byId(VERSION);
    const el = draw(version);
    expect(el.textContent).toBe(version.title);
    const vendor = screen.getByRole('link', { name: 'fake-b' });
    expect([vendor.getAttribute('href'), vendor.className]).toEqual([entityHref('vendor', 'fake-b'), 'ent']);
    const model = screen.getByRole('link', { name: 'small-1' });
    expect([model.getAttribute('href'), model.className]).toEqual([entityHref('model', 'small-1'), 'ent']);
    const id = screen.getByText('small-1-1214');
    expect([id.tagName, id.className]).toEqual(['SPAN', 'mono']); // a vendor's id has no page
    expect([...el.querySelectorAll('.mono')].map((e) => e.textContent)).toEqual(['small-1-1214']);
  });

  it("writes a model's name in the text face, also one spelled as its vendor's id: only the id of a model the project does not have is in the code font", () => {
    // bobr added embed-2 itself, so the project has a model of that name: the sentence links it as a name.
    const added = byId('new_model:fake-b/embed-2');
    const el = draw(added);
    const model = screen.getByRole('link', { name: 'embed-2' });
    expect([model.getAttribute('href'), model.className]).toEqual([entityHref('model', 'embed-2'), 'ent']);
    expect(el.querySelector('.mono')).toBeNull();
    // The same sentence before the model is added names what the vendor lists: its id, in the code font.
    const { new_model: _none, ...listed } = added;
    const open = draw(listed);
    expect([...open.querySelectorAll('.mono')].map((e) => [e.tagName, e.textContent])).toEqual([['SPAN', 'embed-2']]);
    expect(open.querySelector('a[href="' + entityHref('model', 'embed-2') + '"]')).toBeNull();
  });

  it('leaves a name whose kind has no page as plain words', () => {
    const el = draw({ ...byId(VERSION), title: 'The family swift moved.', subject: { kind: 'family', name: 'swift' }, touches: [] });
    expect(el.textContent).toBe('The family swift moved.');
    expect(el.querySelector('a, .mono')).toBeNull();
  });

  it('takes a name as a whole: a vendor id that holds the vendor name is one name', () => {
    const added = byId('new_model:fake-a/nimbus-2');
    const el = draw(added);
    expect([...el.querySelectorAll('a')].map((a) => a.textContent)).toEqual(['fake-a']);
    expect(screen.getByText('fake-a/nimbus-2').className).toBe('mono');
  });

  it('links the successor a retiring item names, and leaves a name the item does not carry as words', () => {
    const retiring = items().find((i) => i.kind === 'retiring')!;
    draw(retiring);
    expect(screen.getByRole('link', { name: 'mid-1' })).toBeTruthy();
    expect(screen.getByRole('link', { name: 'large-1' }).getAttribute('href')).toBe(entityHref('model', 'large-1'));
    draw({ ...retiring, new_model: undefined });
    expect(screen.getAllByRole('link', { name: 'large-1' })).toHaveLength(1); // the second drawing leaves it as words
  });

  it("links an eval gate's candidate model, which its id names", () => {
    const gate = items().find((i) => i.kind === 'eval_gate' && i.id.includes(':model:'))!;
    const name = gate.id.slice(gate.id.lastIndexOf(':model:') + ':model:'.length);
    draw(gate);
    expect(screen.getByRole('link', { name }).getAttribute('href')).toBe(entityHref('model', name));
  });

  it('says a wrong split in words on an eval gate row, as the server does', () => {
    const gates = items().filter((i) => i.kind === 'eval_gate').map((i) => i.title);
    expect(gates.some((t) => t.includes(': it ran on the dev split, and the gate reads the holdout split.'))).toBe(true);
    expect(gates.filter((t) => t.includes('the run is on split'))).toEqual([]);
  });

  it('never takes a word of the project settings for a name', () => {
    expect(namesOf({ ...byId(VERSION), touches: [{ kind: 'settings', name: 'project' }] }).has('project')).toBe(false);
  });

  it('writes a date as month, day and year, and leaves every other word as it is', () => {
    expect(dayWords('2027-01-16')).toBe('Jan 16, 2027');
    expect(sentenceText('mid-1 retires on 2027-01-16, in 31 days.')).toBe('mid-1 retires on Jan 16, 2027, in 31 days.');
    const key = "fake-c has refused bobr's key since 14:02 UTC (HTTP 401, 12 calls).";
    expect(sentenceText(key)).toBe(key);
    const retiring = items().find((i) => i.kind === 'retiring')!;
    expect(draw(retiring).textContent).toBe(sentenceText(retiring.title));
    expect(draw(retiring).textContent).not.toMatch(/\d{4}-\d{2}-\d{2}/);
  });

  it('keeps a name and the mark that ends it in one piece, so a phone never breaks "small-1" at its hyphen', () => {
    // The piece (the kit's class nm-whole) goes to the next line as one; a line never starts with the mark either.
    const version = byId(VERSION);
    const el = draw(version, 'fake-b lists small-1-1214, a newer small-1. Move to it (small-1)');
    expect(el.textContent).toBe('fake-b lists small-1-1214, a newer small-1. Move to it (small-1)');
    expect([...el.querySelectorAll('.nm-whole')].map((w) => [w.tagName, w.textContent, w.firstElementChild!.className])).toEqual([
      ['SPAN', 'fake-b', 'ent'], ['SPAN', 'small-1-1214,', 'mono'], ['SPAN', 'small-1.', 'ent'], ['SPAN', 'small-1)', 'ent'],
    ]);
    // A date and a plain word are no names: they stay words of the sentence.
    const dated = draw(version, 'small-1 retires on 2027-01-16.');
    expect([...dated.querySelectorAll('.nm-whole')].map((w) => w.textContent)).toEqual(['small-1']);
  });
});
