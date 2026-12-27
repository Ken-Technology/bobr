// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { afterEach, beforeEach, describe, expect, it } from 'vitest';
import { render, screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { count } from '../lib/format';
import { type Column, DataTable } from './DataTable';
import { FilterBuilder } from './FilterBuilder';
import { ListBody } from './ListBody';
import { countText, filterRows, fromAddress, type ListField, type ListSearchIn, readListText, SEARCH_IN, toAddress, useListTools } from './listTools';
import { SearchField } from './SearchField';
import { Toolbar } from './Toolbar';
import { kit } from './toolbar.kit';

interface Op { name: string; group: string; type: string; models: string[]; calls?: number; usd: number; live: boolean }

// Twelve operations of an invented project: four groups, two types, some with a fallback model, one never called.
const OPS: Op[] = [
  { name: 'support.reply', group: 'support', type: 'chat', models: ['large-1', 'small-1'], calls: 1204, usd: 1142.33, live: true },
  { name: 'support.classify', group: 'support', type: 'chat', models: ['small-1'], calls: 648, usd: 236.53, live: true },
  { name: 'support.summarize', group: 'support', type: 'chat', models: ['small-2'], calls: 91, usd: 12.4, live: true },
  { name: 'support.embed', group: 'support', type: 'embedding', models: ['embed-1'], calls: 5020, usd: 3.1, live: true },
  { name: 'search.rerank', group: 'search', type: 'chat', models: ['small-2'], calls: 310, usd: 41.2, live: true },
  { name: 'search.embed', group: 'search', type: 'embedding', models: ['embed-1'], calls: 8800, usd: 5.5, live: true },
  { name: 'search.answer', group: 'search', type: 'chat', models: ['large-1'], calls: 77, usd: 96.0, live: false },
  { name: 'agents.review', group: 'agents', type: 'chat', models: ['large-1'], calls: 24, usd: 172.75, live: true },
  { name: 'agents.plan', group: 'agents', type: 'chat', models: ['large-2', 'large-1'], calls: 12, usd: 88.01, live: true },
  { name: 'docs.answer', group: 'docs', type: 'chat', models: ['small-1'], calls: 100, usd: 9.99, live: true },
  { name: 'docs.embed', group: 'docs', type: 'embedding', models: ['embed-1'], calls: 0, usd: 0, live: false },
  { name: 'tools:lookup', group: '', type: 'chat', models: [], usd: 0, live: false },
];

const FIELDS: ListField<Op>[] = [
  { key: 'group', label: 'Group', values: ['support', 'search', 'agents', 'docs'], many: true, negatable: true, get: (o) => o.group },
  { key: 'type', label: 'Type', values: ['chat', 'embedding'], words: { chat: 'Chat', embedding: 'Embedding' }, get: (o) => o.type },
  { key: 'model', label: 'Model', ops: ['eq', 'prefix'], negatable: true, many: true, get: (o) => o.models },
  { key: 'calls', label: 'Calls', number: true, format: (v) => count(Number(v)), get: (o) => o.calls },
  { key: 'spend', label: 'Spend', number: true, get: (o) => o.usd },
  { key: 'live', label: 'Live', values: ['true', 'false'], get: (o) => o.live },
  { key: 'name', label: 'Name', ops: ['eq', 'prefix'], check: (v) => (v.length > 40 ? 'A name has 40 characters at most.' : undefined), get: (o) => o.name },
];

const TEXT = (o: Op) => [o.name, ...o.models];
const names = (text: string) => filterRows(OPS, readListText(text, FIELDS), FIELDS, TEXT).map((o) => o.name);

describe('readListText', () => {
  it('reads each term a field takes, a word of a value as the value, and leaves the plain words to the search', () => {
    const r = readListText('group:support -type:embedding model:large-*,small-* calls:>=100 "reply bot" classify', FIELDS);
    expect(r.terms).toEqual([
      { key: 'group', op: 'eq', values: ['support'] },
      { key: 'type', op: 'eq', values: ['embedding'], negate: true },
      { key: 'model', op: 'prefix', values: ['large-', 'small-'] },
      { key: 'calls', op: 'gte', values: ['100'] },
    ]);
    expect(r.words).toEqual(['reply bot', 'classify']);
    expect(r.search).toBe('"reply bot" classify');
    expect(r.errors).toEqual([]);
    // A value's word, as the column writes it, is the value, whatever its case.
    expect(readListText('type:Embedding type:CHAT', FIELDS).terms.map((t) => t.values[0])).toEqual(['embedding', 'chat']);
  });

  it('takes a word before a colon that is no field of the list as text, so a name with a colon is found', () => {
    const r = readListText('tools:lookup ft:acme:7', FIELDS);
    expect(r.terms).toEqual([]);
    expect(r.words).toEqual(['tools:lookup', 'ft:acme:7']);
    expect(r.errors).toEqual([]);
  });

  it('says why a field refuses a term, and keeps the term in the search text for the person to mend', () => {
    const why = (text: string) => readListText(text, FIELDS).errors;
    expect(why('group:')).toEqual(['Group needs a value.']);
    expect(why('group:nope')).toEqual(['Group takes support, search, agents or docs.']);
    expect(why('type:audio')).toEqual(['Type takes Chat or Embedding.']);
    expect(why('calls:many')).toEqual(['Calls takes a number.']);
    expect(why('calls:>many')).toEqual(['Calls takes a number.']);
    expect(why('calls:1*')).toEqual(['Calls takes a number.']);
    expect(why('group:>3')).toEqual(['Group is not a number, so it takes no < or >.']);
    expect(why(`name:${'x'.repeat(41)}`)).toEqual(['A name has 40 characters at most.']);
    expect(why('model:"large')).toEqual(['model:"large is not a filter this list can read.']);
    const r = readListText('group:nope reply', FIELDS);
    expect(r.terms).toEqual([]);
    expect(r.search).toBe('group:nope reply');
    // A refused term filters nothing: it is neither a filter nor a word to look for.
    expect(r.words).toEqual(['reply']);
  });

  it('read from an address, a value the field does not list is still a term: it filters, and matches no row', () => {
    // a row with that value left since the link was made (a bulk delete), or the link is an old one
    const r = readListText('group:gone -type:audio reply', FIELDS, 'address');
    expect(r.errors).toEqual([]);
    expect(r.terms).toEqual([{ key: 'group', op: 'eq', values: ['gone'] }, { key: 'type', op: 'eq', values: ['audio'], negate: true }]);
    expect(r.search).toBe('reply');
    expect(filterRows(OPS, readListText('group:gone', FIELDS, 'address'), FIELDS, TEXT)).toEqual([]);
    expect(filterRows(OPS, readListText('group:gone,docs', FIELDS, 'address'), FIELDS, TEXT).map((o) => o.name)).toEqual(['docs.answer', 'docs.embed']);
    // what no field can read at all is refused there too
    expect(readListText('calls:>many group:>3', FIELDS, 'address').errors).toEqual(['Calls takes a number.', 'Group is not a number, so it takes no < or >.']);
  });
});

describe('filterRows', () => {
  it('key:value keeps the rows with that value, and key:a,b the rows with either', () => {
    expect(names('group:agents')).toEqual(['agents.review', 'agents.plan']);
    expect(names('group:agents,docs')).toEqual(['agents.review', 'agents.plan', 'docs.answer', 'docs.embed']);
    // A row with several values (an operation's models) has the value when one of them is it.
    expect(names('model:large-2')).toEqual(['agents.plan']);
    // A true or false of the row is the word.
    expect(names('live:false')).toEqual(['search.answer', 'docs.embed', 'tools:lookup']);
  });

  it('-key:value leaves those rows out, a row with no value included in what stays', () => {
    expect(names('-group:support,search')).toEqual(['agents.review', 'agents.plan', 'docs.answer', 'docs.embed', 'tools:lookup']);
    expect(names('-model:large-1 group:agents,search')).toEqual(['search.rerank', 'search.embed']);
  });

  it('key:val* keeps the values that start with val, and -key:val* leaves them out', () => {
    expect(names('name:search.*')).toEqual(['search.rerank', 'search.embed', 'search.answer']);
    expect(names('model:large-* group:support')).toEqual(['support.reply']);
    expect(names('-model:small-*,embed-* -group:agents')).toEqual(['search.answer', 'tools:lookup']);
    // As the server reads it: the case counts.
    expect(names('name:Search.*')).toEqual([]);
  });

  it('compares a number with >, >=, < and <=, and with no sign for the number itself', () => {
    expect(names('calls:>5020')).toEqual(['search.embed']);
    expect(names('calls:>=5020')).toEqual(['support.embed', 'search.embed']);
    expect(names('calls:<24')).toEqual(['agents.plan', 'docs.embed']);
    expect(names('calls:<=24')).toEqual(['agents.review', 'agents.plan', 'docs.embed']);
    expect(names('calls:100')).toEqual(['docs.answer']);
    expect(names('calls:100.0')).toEqual(['docs.answer']);
    expect(names('spend:>100 spend:<200')).toEqual(['agents.review']);
    // A row with no number is on neither side of a comparison, and is what a comparison left out keeps.
    expect(names('calls:>=0')).not.toContain('tools:lookup');
    expect(names('-calls:>=1')).toEqual(['docs.embed', 'tools:lookup']);
  });

  it('key:"" keeps the rows with no value', () => {
    expect(names('group:""')).toEqual(['tools:lookup']);
    expect(names('calls:""')).toEqual(['tools:lookup']);
    expect(names('-model:""')).toHaveLength(11);
  });

  it('looks for every plain word in the text of a row, case aside, a quoted phrase whole', () => {
    expect(names('REPLY')).toEqual(['support.reply']);
    expect(names('support small')).toEqual(['support.reply', 'support.classify', 'support.summarize']);
    expect(names('"support.re"')).toEqual(['support.reply']);
    expect(names('tools:lookup')).toEqual(['tools:lookup']);
    expect(names('embed type:embedding group:docs')).toEqual(['docs.embed']);
    expect(names('')).toHaveLength(12);
    expect(names('nothing-like-it')).toEqual([]);
  });
});

describe('the address of a filter', () => {
  it('keeps one exact value per field under its key, as these lists always wrote it, and the rest under q', () => {
    expect(toAddress('group:support type:chat', 'reply', FIELDS)).toEqual({ filters: { group: 'support', type: 'chat' }, q: 'reply' });
    // What one value per key cannot hold stays a term, in q, before the search text.
    expect(toAddress('-group:support model:large-* calls:>=100 group:agents,docs', 'reply bot', FIELDS))
      .toEqual({ filters: {}, q: '-group:support model:large-* calls:>=100 group:agents,docs reply bot' });
    // A second value of a key that already has one, and the empty value, stay terms too.
    expect(toAddress('spend:5 spend:6 group:""', '', FIELDS)).toEqual({ filters: { spend: '5' }, q: 'spend:6 group:""' });
    expect(toAddress('', '', FIELDS)).toEqual({ filters: {}, q: '' });
  });

  it('reads an address back as the one text, the fields in their order first', () => {
    expect(fromAddress({ type: 'chat', group: 'support' }, 'calls:>=100 reply', FIELDS)).toBe('group:support type:chat calls:>=100 reply');
    expect(fromAddress({ name: 'two words' }, '', FIELDS)).toBe('name:"two words"');
    expect(fromAddress({}, '', FIELDS)).toBe('');
    // There and back: the same terms, the search text last.
    const a = toAddress('name:"a b" -group:docs calls:<5', 'x', FIELDS);
    expect(a).toEqual({ filters: { name: 'a b' }, q: '-group:docs calls:<5 x' });
    expect(fromAddress(a.filters, a.q, FIELDS)).toBe('name:"a b" -group:docs calls:<5 x');
  });
});

describe('countText', () => {
  it('counts the rows shown of the rows there are, in the list\'s own word', () => {
    expect(countText(12, 40, ['operation', 'operations'])).toBe('12 of 40 operations');
    expect(countText(40, 40, ['operation', 'operations'])).toBe('40 operations');
    expect(countText(1, 1, ['operation', 'operations'])).toBe('1 operation');
    expect(countText(0, 1, ['operation', 'operations'])).toBe('0 of 1 operation');
    expect(countText(1200, 3400, 'rows')).toBe('1,200 of 3,400 rows');
    expect(countText(0, 0, ['operation', 'operations'])).toBe('0 operations');
  });

  it('reads a noun given as one word as the word for many, and says one of it as ListBody does', () => {
    // "1 operations": the one word was passed for one and for many.
    expect(countText(1, 1, 'operations')).toBe('1 operation');
    expect(countText(0, 1, 'batch jobs')).toBe('0 of 1 batch job');
    expect(countText(2, 2, 'operations')).toBe('2 operations');
    expect(countText(1, 1, 'calls in the last 24 hours')).toBe('1 call in the last 24 hours');
    // a pair is said as given
    expect(countText(1, 1, ['entry', 'entries'])).toBe('1 entry');
  });
});

const COLS: Column<Op>[] = [
  { key: 'name', header: 'Name', cell: (o) => o.name },
  { key: 'group', header: 'Group', cell: (o) => o.group },
];

// Page is a list page's body as the hook is meant to be used: the toolbar, the list in its body, and what the
// hook says beside them.
function Page({ loading, keep, searchIn }: { loading?: boolean; keep?: string[]; searchIn?: ListSearchIn<Op>[] }) {
  const tools = useListTools({ path: 'operations', rows: loading ? undefined : OPS, fields: FIELDS, text: TEXT, noun: ['operation', 'operations'], keep, searchIn });
  return (
    <>
      <Toolbar label="Operations">
        <SearchField {...tools.search} placeholder="Search operations" />
        <FilterBuilder {...tools.builder} />
      </Toolbar>
      <p data-testid="counts">{tools.counts}</p>
      <p data-testid="scope">{tools.scope}</p>
      <p data-testid="filtered">{String(tools.filtered)}</p>
      <ListBody label="Operations" {...tools.body}>
        <DataTable label="Operations" rows={tools.rows} columns={COLS} rowKey={(o) => o.name} />
      </ListBody>
    </>
  );
}

const box = () => screen.getByRole('textbox', { name: 'Search operations' }) as HTMLInputElement;
const chips = () => [...document.querySelectorAll('.fchip')].map((c) => c.textContent);
const shown = () => within(screen.getByRole('table', { name: 'Operations' })).getAllByRole('rowheader').map((r) => r.textContent);
const counts = () => screen.getByTestId('counts').textContent;
const hash = () => window.location.hash;

describe('useListTools', () => {
  beforeEach(() => {
    window.location.hash = '#/operations';
  });
  afterEach(() => {
    window.location.hash = '';
  });

  it('opens on the address a list has always had: the facets as chips, the text in the field, the rows filtered and counted', async () => {
    window.location.hash = '#/operations?group=support&q=reply';
    render(<Page />);
    await waitFor(() => expect(box().value).toBe('reply'));
    expect(chips()).toEqual(['Group is support']);
    expect(shown()).toEqual(['support.reply']);
    expect(counts()).toBe('1 of 12 operations');
    expect(screen.getByTestId('filtered').textContent).toBe('true');
    expect(screen.getByTestId('scope').textContent).toBe('group:support reply');
    // The list's body counts with the same numbers and words.
    expect(document.querySelector('.lbody-foot [role="status"]')!.textContent).toBe('1 of 12 operations');
  });

  it('with no filter shows every row and says so', async () => {
    render(<Page />);
    await waitFor(() => expect(shown()).toHaveLength(12));
    expect(counts()).toBe('12 operations');
    expect(screen.getByTestId('filtered').textContent).toBe('false');
    expect(screen.getByTestId('scope').textContent).toBe('');
    expect(chips()).toEqual([]);
  });

  it('reads terms kept in q, also the ones one value per key cannot hold', async () => {
    window.location.hash = `#/operations?q=${encodeURIComponent('-group:support calls:>=100 embed')}`;
    render(<Page />);
    await waitFor(() => expect(box().value).toBe('embed'));
    expect(chips()).toEqual(['Group is not support', 'Calls ≥ 100']);
    expect(shown()).toEqual(['search.embed']);
  });

  it('replaces the address while a person types, and a commit adds one step to the history', async () => {
    render(<Page />);
    await waitFor(() => expect(shown()).toHaveLength(12));
    const user = userEvent.setup();
    const before = window.history.length;
    await user.type(box(), 'rerank');
    // Every keystroke narrows the rows at once, in the entry the list was on.
    expect(hash()).toBe('#/operations?q=rerank');
    expect(window.history.length).toBe(before);
    expect(shown()).toEqual(['search.rerank']);
    expect(counts()).toBe('1 of 12 operations');
    await user.keyboard('{Enter}');
    await waitFor(() => expect(window.history.length).toBe(before + 1));
    expect(hash()).toBe('#/operations?q=rerank');
    expect(box().value).toBe('rerank');
    // Back is the list as it was before the search, and the field follows the address.
    window.history.back();
    await waitFor(() => expect(hash()).toBe('#/operations'));
    await waitFor(() => expect(box().value).toBe(''));
    expect(shown()).toHaveLength(12);
    window.history.forward();
    await waitFor(() => expect(box().value).toBe('rerank'));
    expect(shown()).toEqual(['search.rerank']);
  });

  it('commits what was typed when the focus leaves the field, and Enter on an unchanged field adds no step', async () => {
    render(<Page />);
    await waitFor(() => expect(shown()).toHaveLength(12));
    const user = userEvent.setup();
    const before = window.history.length;
    await user.type(box(), 'docs');
    await user.tab();
    await waitFor(() => expect(window.history.length).toBe(before + 1));
    expect(hash()).toBe('#/operations?q=docs');
    await user.click(box());
    await user.keyboard('{Enter}');
    await new Promise((r) => setTimeout(r, 20));
    expect(window.history.length).toBe(before + 1);
  });

  it('Enter in an unchanged field adds no step and leaves the address as it is, whatever the order of its parameters', async () => {
    // the order two chips were added in, or a link written by hand: not the order the hook writes
    window.location.hash = '#/operations?q=embed&type=embedding&group=docs';
    render(<Page />);
    await waitFor(() => expect(shown()).toEqual(['docs.embed']));
    const user = userEvent.setup();
    const before = window.history.length;
    await user.click(box());
    await user.keyboard('{Enter}');
    await new Promise((r) => setTimeout(r, 20));
    expect(window.history.length).toBe(before);
    expect(hash()).toBe('#/operations?q=embed&type=embedding&group=docs');
    // typed and taken back, the text is the address's own again: still no step
    await user.type(box(), 'x{Backspace}{Enter}');
    await new Promise((r) => setTimeout(r, 20));
    expect(window.history.length).toBe(before);
    expect(hash()).toBe('#/operations?q=embed&type=embedding&group=docs');
    expect(shown()).toEqual(['docs.embed']);
    // a change is a step, and Back shows the list as it was
    await user.type(box(), ' docs{Enter}');
    await waitFor(() => expect(window.history.length).toBe(before + 1));
    expect(hash()).toBe('#/operations?group=docs&type=embedding&q=embed+docs');
  });

  it('holds a typed key:value until Enter, then makes it a chip and leaves the plain words in the field', async () => {
    render(<Page />);
    await waitFor(() => expect(shown()).toHaveLength(12));
    const user = userEvent.setup();
    await user.type(box(), 'embed type:emb');
    // The word narrows at once; the term is not read while it is being typed.
    expect(hash()).toBe('#/operations?q=embed');
    expect(shown()).toEqual(['support.embed', 'search.embed', 'docs.embed']);
    expect(box().value).toBe('embed type:emb');
    await user.type(box(), 'edding -group:docs{Enter}');
    await waitFor(() => expect(hash()).toBe(`#/operations?type=embedding&q=${encodeURIComponent('-group:docs embed').replace(/%20/g, '+')}`));
    await waitFor(() => expect(box().value).toBe('embed'));
    expect(chips()).toEqual(['Type is Embedding', 'Group is not docs']);
    expect(shown()).toEqual(['support.embed', 'search.embed']);
    expect(counts()).toBe('2 of 12 operations');
  });

  it('a typed term replaces the one the filter has for that key and sign', async () => {
    window.location.hash = '#/operations?group=support';
    render(<Page />);
    await waitFor(() => expect(chips()).toEqual(['Group is support']));
    const user = userEvent.setup();
    await user.type(box(), 'group:docs{Enter}');
    await waitFor(() => expect(hash()).toBe('#/operations?group=docs'));
    expect(chips()).toEqual(['Group is docs']);
    expect(box().value).toBe('');
  });

  it('says on Enter why a term is refused and changes nothing, and typing on takes the message away', async () => {
    render(<Page />);
    await waitFor(() => expect(shown()).toHaveLength(12));
    const user = userEvent.setup();
    await user.type(box(), 'group:nope');
    expect(screen.queryByRole('alert')).toBeNull();
    expect(hash()).toBe('#/operations');
    await user.keyboard('{Enter}');
    expect((await screen.findByRole('alert')).textContent).toBe('Group takes support, search, agents or docs.');
    expect(hash()).toBe('#/operations');
    expect(shown()).toHaveLength(12);
    expect(box().value).toBe('group:nope');
    await user.type(box(), '{Backspace}');
    expect(screen.queryByRole('alert')).toBeNull();
  });

  it('shows a refused term of the address in the field with the reason, and filters nothing by it', async () => {
    window.location.hash = `#/operations?q=${encodeURIComponent('calls:>many')}`;
    render(<Page />);
    expect((await screen.findByRole('alert')).textContent).toBe('Calls takes a number.');
    expect(box().value).toBe('calls:>many');
    expect(shown()).toHaveLength(12);
    expect(chips()).toEqual([]);
  });

  it('filters by a value of the address its field no longer lists: no row, the chip, and no ticks on another list', async () => {
    window.location.hash = '#/operations?group=gone';
    render(<Page />);
    expect(await screen.findByText('No operations match')).toBeTruthy();
    expect(screen.queryByRole('table', { name: 'Operations' })).toBeNull();
    expect(screen.queryByRole('alert')).toBeNull();
    expect(box().value).toBe('');
    expect(chips()).toEqual(['Group is gone']);
    expect(counts()).toBe('0 of 12 operations');
    expect(screen.getByTestId('scope').textContent).toBe('group:gone');
    expect(screen.getByTestId('filtered').textContent).toBe('true');
    // typed and committed in the field, the same value is still refused
    const user = userEvent.setup();
    await user.click(screen.getByRole('button', { name: 'Clear filters' }));
    await waitFor(() => expect(shown()).toHaveLength(12));
    await user.type(box(), 'group:gone{Enter}');
    expect((await screen.findByRole('alert')).textContent).toBe('Group takes support, search, agents or docs.');
    expect(shown()).toHaveLength(12);
  });

  it('writes a filter built with Add filter into the address, the comparison as a term in q', async () => {
    window.location.hash = '#/operations?q=embed';
    render(<Page />);
    await waitFor(() => expect(box().value).toBe('embed'));
    const user = userEvent.setup();
    const before = window.history.length;
    await user.click(screen.getByRole('button', { name: 'Add filter' }));
    const panel = within(screen.getByRole('dialog', { name: 'Add filter' }));
    await user.selectOptions(panel.getByRole('combobox', { name: 'Field' }), 'calls');
    await user.selectOptions(panel.getByRole('combobox', { name: 'Operator' }), 'gt');
    await user.type(panel.getByRole('textbox', { name: 'Value' }), '5000');
    await user.click(panel.getByRole('button', { name: 'Add' }));
    await waitFor(() => expect(hash()).toBe(`#/operations?q=${encodeURIComponent('calls:>5000 embed').replace(/%20/g, '+')}`));
    expect(window.history.length).toBe(before + 1);
    expect(chips()).toEqual(['Calls > 5,000']);
    expect(shown()).toEqual(['support.embed', 'search.embed']);
    // An exact value goes under its own key, as a link from another page writes it.
    await user.click(screen.getByRole('button', { name: 'Add filter' }));
    const again = within(screen.getByRole('dialog', { name: 'Add filter' }));
    await user.selectOptions(again.getByRole('combobox', { name: 'Field' }), 'group');
    await user.selectOptions(again.getByRole('combobox', { name: 'Value' }), 'search');
    await user.click(again.getByRole('button', { name: 'Add' }));
    await waitFor(() => expect(hash()).toBe(`#/operations?group=search&q=${encodeURIComponent('calls:>5000 embed').replace(/%20/g, '+')}`));
    expect(shown()).toEqual(['search.embed']);
  });

  it('removes a chip from the address, and Clear all leaves the search text', async () => {
    window.location.hash = `#/operations?group=support&type=chat&q=${encodeURIComponent('calls:>=100 reply')}`;
    render(<Page />);
    await waitFor(() => expect(chips()).toEqual(['Group is support', 'Type is Chat', 'Calls ≥ 100']));
    const user = userEvent.setup();
    await user.click(screen.getByRole('button', { name: 'Remove filter: Type is Chat' }));
    await waitFor(() => expect(hash()).toBe(`#/operations?group=support&q=${encodeURIComponent('calls:>=100 reply').replace(/%20/g, '+')}`));
    await user.click(screen.getByRole('button', { name: 'Clear all' }));
    await waitFor(() => expect(hash()).toBe('#/operations?q=reply'));
    expect(chips()).toEqual([]);
    expect(box().value).toBe('reply');
  });

  it('gives the list\'s body the filtered-empty state, and Clear filters empties the address and the field', async () => {
    window.location.hash = '#/operations?group=docs&q=rerank';
    render(<Page />);
    expect(await screen.findByText('No operations match')).toBeTruthy();
    expect(screen.getByText('Nothing matches these filters.')).toBeTruthy();
    expect(counts()).toBe('0 of 12 operations');
    const user = userEvent.setup();
    const before = window.history.length;
    await user.click(screen.getByRole('button', { name: 'Clear filters' }));
    await waitFor(() => expect(hash()).toBe('#/operations'));
    expect(window.history.length).toBe(before + 1);
    await waitFor(() => expect(shown()).toHaveLength(12));
    expect(box().value).toBe('');
    expect(chips()).toEqual([]);
  });

  it('keeps the address parameters a list names through every change of the filter', async () => {
    window.location.hash = '#/operations?sort=calls&peek=x&group=docs';
    render(<Page keep={['sort']} />);
    await waitFor(() => expect(chips()).toEqual(['Group is docs']));
    const user = userEvent.setup();
    await user.type(box(), 'embed');
    expect(hash()).toBe('#/operations?sort=calls&group=docs&q=embed');
    await user.keyboard('{Enter}');
    await user.click(screen.getByRole('button', { name: 'Remove filter: Group is docs' }));
    await waitFor(() => expect(hash()).toBe('#/operations?sort=calls&q=embed'));
  });

  describe('with a picker of what the search looks in', () => {
    // A constant, as a list's fields are: the name first, then the other things a row is looked up by.
    const IN: ListSearchIn<Op>[] = [
      { value: 'name', label: 'Name', text: (o) => o.name },
      { value: 'model', label: 'Model', text: (o) => o.models },
      { value: 'group', label: 'Group', text: (o) => o.group },
    ];
    const picker = () => screen.getByRole('combobox', { name: 'Search in' }) as HTMLSelectElement;

    it('draws no picker for a list that names no fields to search in', async () => {
      render(<Page />);
      await waitFor(() => expect(shown()).toHaveLength(12));
      expect(screen.queryByRole('combobox', { name: 'Search in' })).toBeNull();
    });

    it('offers the fields a list passes, the first one picked, and searches only the one picked', async () => {
      render(<Page searchIn={IN} />);
      await waitFor(() => expect(shown()).toHaveLength(12));
      expect(picker().value).toBe('name');
      expect([...picker().options].map((o) => o.textContent)).toEqual(['Name', 'Model', 'Group']);
      const user = userEvent.setup();
      // "small" is in no name: only a model holds it.
      await user.type(box(), 'small');
      expect(hash()).toBe('#/operations?q=small');
      expect(screen.getByText('No operations match')).toBeTruthy();
      await user.selectOptions(picker(), 'model');
      await waitFor(() => expect(shown()).toEqual(['support.reply', 'support.classify', 'support.summarize', 'search.rerank', 'docs.answer']));
      // The pick is in the address, so a link and a reload keep it; the text stays in the field.
      expect(hash()).toBe(`#/operations?${SEARCH_IN}=model&q=small`);
      expect(picker().value).toBe('model');
      expect(box().value).toBe('small');
      expect(counts()).toBe('5 of 12 operations');
      // The first field is the address with no pick.
      await user.selectOptions(picker(), 'name');
      await waitFor(() => expect(hash()).toBe('#/operations?q=small'));
      expect(picker().value).toBe('name');
    });

    it('opens on the pick an address holds, and takes one it does not know as the first field', async () => {
      window.location.hash = '#/operations?in=group&q=agents';
      const view = render(<Page searchIn={IN} />);
      await waitFor(() => expect(shown()).toEqual(['agents.review', 'agents.plan']));
      expect(picker().value).toBe('group');
      view.unmount();
      window.location.hash = '#/operations?in=nope&q=rerank';
      render(<Page searchIn={IN} />);
      await waitFor(() => expect(shown()).toEqual(['search.rerank']));
      expect(picker().value).toBe('name');
    });

    it('keeps the pick through every change of the filter, and through Clear filters', async () => {
      window.location.hash = '#/operations?in=model&group=support';
      render(<Page searchIn={IN} />);
      await waitFor(() => expect(chips()).toEqual(['Group is support']));
      const user = userEvent.setup();
      await user.type(box(), 'embed');
      expect(hash()).toBe('#/operations?in=model&group=support&q=embed');
      expect(shown()).toEqual(['support.embed']);
      await user.keyboard('{Enter}');
      await user.click(screen.getByRole('button', { name: 'Remove filter: Group is support' }));
      await waitFor(() => expect(hash()).toBe('#/operations?in=model&q=embed'));
      await user.clear(box());
      await user.type(box(), 'no-such-model{Enter}');
      await user.click(await screen.findByRole('button', { name: 'Clear filters' }));
      await waitFor(() => expect(hash()).toBe('#/operations?in=model'));
      expect(picker().value).toBe('model');
      expect(shown()).toHaveLength(12);
    });

    it('makes a pick with text typed one step of the history, and a pick with none no step', async () => {
      render(<Page searchIn={IN} />);
      await waitFor(() => expect(shown()).toHaveLength(12));
      const user = userEvent.setup();
      const before = window.history.length;
      // Nothing typed: the rows do not change, and Back has nothing to go back to.
      await user.selectOptions(picker(), 'group');
      await waitFor(() => expect(hash()).toBe('#/operations?in=group'));
      expect(window.history.length).toBe(before);
      await user.type(box(), 'docs{Enter}');
      await waitFor(() => expect(window.history.length).toBe(before + 1));
      expect(shown()).toEqual(['docs.answer', 'docs.embed']);
      // Back from the search is the list with the pick still made: the pick was settled, not half typed.
      window.history.back();
      await waitFor(() => expect(hash()).toBe('#/operations?in=group'));
      window.history.forward();
      await waitFor(() => expect(hash()).toBe('#/operations?in=group&q=docs'));
      await waitFor(() => expect(box().value).toBe('docs'));
      await user.selectOptions(picker(), 'name');
      await waitFor(() => expect(window.history.length).toBe(before + 2));
      expect(hash()).toBe('#/operations?q=docs');
      window.history.back();
      await waitFor(() => expect(hash()).toBe('#/operations?in=group&q=docs'));
      await waitFor(() => expect(picker().value).toBe('group'));
    });

    it('starts the ticks over when the pick changes what the rows are', async () => {
      window.location.hash = '#/operations?q=embed';
      render(<Page searchIn={IN} />);
      await waitFor(() => expect(screen.getByTestId('scope').textContent).toBe('embed'));
      await userEvent.selectOptions(picker(), 'model');
      await waitFor(() => expect(screen.getByTestId('scope').textContent).toBe('in:model embed'));
    });
  });

  it('counts nothing while the rows load, and is not filtered by an address with no filter', () => {
    render(<Page loading />);
    expect(counts()).toBe('0 operations');
    expect(screen.getByTestId('filtered').textContent).toBe('false');
  });
});

describe('the kit page\'s list filtered in the browser', () => {
  const draw = () => render(<>{kit.find((k) => k.title === 'Toolbar over a list the browser filters')!.render()}</>);
  afterEach(() => {
    window.location.hash = '';
  });

  it('draws twelve rows under the toolbar and counts them', async () => {
    window.location.hash = '#/kit/toolbar';
    draw();
    const table = await screen.findByRole('table', { name: 'Operations' });
    expect(within(table).getAllByRole('rowheader')).toHaveLength(12);
    expect(document.querySelector('.lbody-foot [role="status"]')!.textContent).toBe('12 operations');
    expect(screen.getByRole('toolbar', { name: 'Operations' })).toBeTruthy();
    expect(screen.getByRole('button', { name: 'Search help' })).toBeTruthy();
  });

  it("gives the search help the keys of the list's fields, in the fields' order", async () => {
    window.location.hash = '#/kit/toolbar';
    draw();
    await screen.findByRole('table', { name: 'Operations' });
    await userEvent.setup().click(screen.getByRole('button', { name: 'Search help' }));
    expect(screen.getByRole('dialog', { name: 'Search help' }).querySelector('.srch-keys')!.textContent).toBe('Keys: status group model calls spend');
  });

  it('filters in the page from its own address, with the chips and the count', async () => {
    window.location.hash = `#/kit/toolbar?status=failing&q=${encodeURIComponent('calls:>=20')}`;
    draw();
    const table = await screen.findByRole('table', { name: 'Operations' });
    await waitFor(() => expect(within(table).getAllByRole('rowheader').length).toBeLessThan(12));
    expect([...document.querySelectorAll('.fchip')].map((c) => c.textContent)).toEqual(['Status is Failing', 'Calls ≥ 20']);
    const left = within(table).getAllByRole('rowheader').length;
    expect(document.querySelector('.lbody-foot [role="status"]')!.textContent).toBe(`${left} of 12 operations`);
    // Typing narrows the list in the page and stays on the kit page's own address.
    const user = userEvent.setup();
    await user.type(screen.getByRole('textbox', { name: 'Search operations' }), 'agents');
    expect(window.location.hash.startsWith('#/kit/toolbar?status=failing&q=')).toBe(true);
    expect(within(table).getAllByRole('rowheader').map((r) => r.textContent)).toEqual(['agents.review']);
  });

  it('shows the filtered-empty state of the list body, and clears from it', async () => {
    window.location.hash = '#/kit/toolbar?q=nothing-like-it';
    draw();
    expect(await screen.findByText('No operations match')).toBeTruthy();
    const user = userEvent.setup();
    await user.click(screen.getByRole('button', { name: 'Clear filters' }));
    await waitFor(() => expect(window.location.hash).toBe('#/kit/toolbar'));
    expect(within(await screen.findByRole('table', { name: 'Operations' })).getAllByRole('rowheader')).toHaveLength(12);
  });
});
