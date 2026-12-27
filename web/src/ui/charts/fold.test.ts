// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from 'vitest';
import { foldRest } from './fold';
import type { LineSeries } from './Plot';

const s = (key: string, points: (number | null)[], more: Partial<LineSeries> = {}): LineSeries => ({ key, label: key, points, ...more });
const REPLY = s('support.reply', [4, 5, 6]);
const PLAN = s('agents.plan', [1, 0, 2]);
const ZERO = s('search.rerank', [0, 0, 0]);
const NONE = s('catalog.tag', [null, null, null]);
const OTHERS = s('_other', [1, 1, 1], { label: 'Others', tone: 'other', link: '#/calls' });
const labels = (r: { series: LineSeries[] }) => r.series.map((x) => x.label);

describe('foldRest', () => {
  it('names a rest that is one series by how many keys are added up in it', () => {
    const places = ['support.reply', 'search.rerank', 'agents.plan', 'docs.answer'];
    const r = foldRest([REPLY, PLAN, OTHERS], { sums: true, names: ['search.rerank', 'docs.answer'], places });
    expect(labels(r)).toEqual(['support.reply', 'agents.plan', '2 others']);
    expect(r.names).toEqual(['search.rerank', 'docs.answer']);
    expect(r.apart).toBeUndefined();
    // The rest keeps its values and where it leads, and a series the color of its rank, not of its place here.
    expect(r.series[2]).toMatchObject({ key: '_other', points: [1, 1, 1], tone: 'other', link: '#/calls' });
    expect(r.series.map((x) => x.color)).toEqual([0, 2, undefined]);
    expect(labels(foldRest([REPLY, OTHERS], { sums: true, names: ['docs.answer'], places }))).toEqual(['support.reply', '1 other']);
    // How many keys there are is not known: the rest keeps the name it came with.
    expect(labels(foldRest([REPLY, OTHERS], { sums: true, places }))).toEqual(['support.reply', 'Others']);
  });

  it('never adds up a rate or a percentile: past the top each series keeps its own values and name, thin and gray, under one name', () => {
    const r = foldRest([REPLY, ZERO, NONE, PLAN, s('docs.answer', [7, 7, 7]), s('shop.search', [1, 2, 3])], { sums: false, top: 3 });
    // A zero is a reading of its own there, so it is named; a series with no value has nothing to name, and the next
    // one takes its place.
    expect(labels(r)).toEqual(['support.reply', 'search.rerank', 'agents.plan', 'catalog.tag', 'docs.answer', 'shop.search']);
    expect(r.series.map((x) => x.tone)).toEqual([undefined, undefined, undefined, 'other', 'other', 'other']);
    expect(r.series[4].points).toEqual([7, 7, 7]);
    expect(r.series.slice(0, 3).map((x) => x.color)).toEqual([0, 1, 3]);
    expect([r.apart, r.names]).toEqual(['3 others', ['catalog.tag', 'docs.answer', 'shop.search']]);
  });

  it('keeps the selected series, one that says its value and a comparison out of the rest', () => {
    const said = s('said', [0, 0, 0], { value: '0' });
    const before = s('before', [0, 0, 0], { tone: 'compare' });
    expect(foldRest([REPLY, PLAN, ZERO, said, before], { sums: false, top: 1 }, 'search.rerank').names).toEqual(['agents.plan']);
  });

  it('says nothing of a rest where there is none, and no number for one the chart came with', () => {
    expect(foldRest([REPLY, PLAN], { sums: false, top: 4 })).toMatchObject({ names: [] });
    expect(foldRest([REPLY, PLAN], { sums: false, top: 4 }).apart).toBeUndefined();
    expect(foldRest([REPLY, PLAN, OTHERS], { sums: false, top: 1 }).apart).toBe('Others');
    // With no value anywhere the names are all the chart has.
    expect(labels(foldRest([NONE], { sums: false, top: 4 }))).toEqual(['catalog.tag']);
    expect(foldRest([NONE], { sums: false, top: 4 }).apart).toBeUndefined();
  });
});
