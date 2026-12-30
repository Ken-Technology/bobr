// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from 'vitest';
import type { CallRow, ModelThinking } from '../../api/types';
import { parseFilter } from '../../ui/filter';
import { fixtureTransport } from '../../fixtures/transport';
import { CALL_FACETS, errorWords, finishNote, groupCalls, outcomeOf, placeFromUrl, placeKey, placeOfView, placeQuery, queryFromText, RANGES, rangeOf, rangeWords, readText, sortCalls, sortOf, sortParam, span, terms, textFromUrl,
  thinkingLine, traceLink, viewPath, viewSpec } from './calls';
import { opNamed } from '../../fixtures/demo';
import { fixtures } from './fixtures';

const A = '0193a1b2-0000-7000-8000-00000000000a';
const B = '0193a1b2-0000-7000-8000-00000000000b';

function row(over: Partial<CallRow>): CallRow {
  return { attempt: 1, operation: 'support.reply', model: 'large-1', vendor: 'fake-a', status: 'ok', tier: 0, cost_usd: 0.0123, latency_ms: 1530, ...over };
}

const A1 = row({ id: A, call_id: A, status: 'error', error_kind: 'empty_output', cost_usd: 0.004 });
const A2 = row({ id: '0193a1b2-0000-7000-8000-0000000000a2', call_id: A, attempt: 2, tier: 1, vendor: 'fake-b' });
const B1 = row({ id: B, call_id: B, operation: 'support.classify', model: 'small-1' });

describe('groupCalls', () => {
  it('is one group per call, in the order of its first row, with every attempt cost', () => {
    const groups = groupCalls([A2, A1, B1]);
    expect(groups).toHaveLength(2);
    expect(groups[0].latest).toBe(A2);
    expect(groups[0].first).toBe(A1);
    expect(groups[0].cost).toBeCloseTo(0.0163, 10);
    expect(groups[1].latest).toBe(B1);
    expect(groups[1].cost).toBeCloseTo(0.0123, 10);
  });

  it('is empty for no rows', () => {
    expect(groupCalls([])).toEqual([]);
  });

  it('keeps every loaded row of a call, in attempt order', () => {
    const A3 = row({ id: '0193a1b2-0000-7000-8000-0000000000a3', call_id: A, attempt: 3, tier: 2 });
    const groups = groupCalls([A3, A2, B1, A1]);
    expect(groups.map((g) => g.rows)).toEqual([[A1, A2, A3], [B1]]);
    expect(groups[0].latest).toBe(A3);
  });
});

describe('span', () => {
  it('runs from the first attempt\'s start to the end of the last', () => {
    const first = row({ started_at: '2026-11-23T11:58:00Z', latency_ms: 180 });
    const last = row({ started_at: '2026-11-23T11:58:00.220Z', latency_ms: 574 });
    expect(span(first, last)).toBe(794);
    expect(span(last, last)).toBe(574);
  });

  it('is the last attempt\'s latency without start times', () => {
    expect(span(row({}), row({ latency_ms: 574 }))).toBe(574);
  });
});

describe('outcomeOf', () => {
  it('is how the call\'s last attempt ended', () => {
    expect(outcomeOf(row({ status: 'ok' }))).toBe('ok');
    expect(outcomeOf(row({ status: 'error' }))).toBe('failed');
    expect(outcomeOf(row({ status: 'refused' }))).toBe('refused');
  });
});

describe('queryFromText', () => {
  it('sends since and until as their own parameters and every other term as q, as typed', () => {
    expect(queryFromText('vendor:fake-a -status:ok since:2026-11-20')).toEqual({ q: 'vendor:fake-a -status:ok', since: '2026-11-20T00:00:00Z' });
    expect(queryFromText(' cost:>0.01   tenant:"acme  corp" cost:<1 until:2026-11-21T08:00:00Z '))
      .toEqual({ q: 'cost:>0.01 tenant:"acme  corp" cost:<1', until: '2026-11-21T08:00:00Z' });
  });

  it('sends no q for a text with only since, and nothing for no text', () => {
    expect(queryFromText('since:2026-11-20')).toEqual({ since: '2026-11-20T00:00:00Z' });
    expect(queryFromText('  ')).toEqual({});
  });

  it('sends a bare word in q for the server to refuse', () => {
    expect(queryFromText('support.reply')).toEqual({ q: 'support.reply' });
  });

  it('sends a batch job as job_id, and keeps outcome, which the list reads from the rows, out of the request', () => {
    expect(queryFromText('op:support.* job_id:j1 outcome:failed')).toEqual({ q: 'op:support.*', job_id: 'j1' });
  });
});

describe('readText', () => {
  it('checks the keys the screen reads itself', () => {
    expect(readText('vendor:fake-a since:yesterday').errors).toEqual(['since takes a date (2026-11-20) or a time.']);
    expect(readText('outcome:lost').errors).toEqual(['"lost" is not a outcome. Try: ok, failed, refused.']);
    expect(readText('tier:0 colour:red').errors).toEqual([]); // the server checks the grammar
  });
});

describe('terms', () => {
  it('splits on spaces outside quotes, as the server does', () => {
    expect(terms(' a:1  b:"x y" c:"say \\"hi\\" there" ')).toEqual(['a:1', 'b:"x y"', 'c:"say \\"hi\\" there"']);
  });

  it('splits on tabs too, and on no other white space, as the server does', () => {
    expect(terms('a:1\tb:2')).toEqual(['a:1', 'b:2']);
    expect(terms('a:1\nb:2 c:x\u00a0y')).toEqual(['a:1\nb:2', 'c:x\u00a0y']);
  });
});

describe('textFromUrl', () => {
  it('is q as it is, then since and until', () => {
    const query = new URLSearchParams({ q: 'vendor:fake-a -status:ok', since: '2026-11-24T10:00:00Z', until: '2026-11-24T11:00:00Z' });
    expect(textFromUrl(query)).toBe('vendor:fake-a -status:ok since:2026-11-24T10:00:00Z until:2026-11-24T11:00:00Z');
    expect(textFromUrl(new URLSearchParams())).toBe('');
  });

  it("turns an older link's facets into terms, its tier counted from 0", () => {
    expect(textFromUrl(new URLSearchParams('operation=support.reply&tier=2'))).toBe('operation:support.reply tier:1');
    expect(textFromUrl(new URLSearchParams('group=support&status=error&since=2026-10-01&until=2026-11-01')))
      .toBe('group:support status:error since:2026-10-01 until:2026-11-01');
    expect(textFromUrl(new URLSearchParams('tenant=acme corp&model=a,b'))).toBe('model:"a,b" tenant:"acme corp"');
    expect(textFromUrl(new URLSearchParams('job_id=j1&outcome=failed'))).toBe('outcome:failed job_id:j1');
  });

  it('reads back as the same request', () => {
    const query = new URLSearchParams('operation=support.reply&tier=2&since=2026-11-20');
    expect(queryFromText(textFromUrl(query))).toEqual({ q: 'operation:support.reply tier:1', since: '2026-11-20T00:00:00Z' });
  });
});

describe('traceLink', () => {
  const id = '4bf92f3577b34da6a3ce929d0e0e4736';

  it('fills every {trace_id} of an http or https template', () => {
    expect(traceLink('http://localhost:16686/trace/{trace_id}', id)).toBe(`http://localhost:16686/trace/${id}`);
    expect(traceLink('https://t.example.com/{trace_id}?q={trace_id}', id)).toBe(`https://t.example.com/${id}?q=${id}`);
  });

  it('is no link without a template, without {trace_id}, or for another scheme', () => {
    expect(traceLink(undefined, id)).toBeUndefined();
    expect(traceLink('', id)).toBeUndefined();
    expect(traceLink('https://t.example.com/trace/', id)).toBeUndefined();
    expect(traceLink('javascript:alert(1)/{trace_id}', id)).toBeUndefined();
    expect(traceLink(' https://t.example.com/{trace_id}', id)).toBeUndefined();
  });
});

describe('CALL_FACETS', () => {
  const errors = (text: string) => parseFilter(text, CALL_FACETS).errors;

  it('refuses a since that is neither a date nor a time', () => {
    expect(errors('since:yesterday')).toEqual(['since takes a date (2026-11-20) or a time.']);
    expect(errors('until:2026-13-40')).toEqual(['until takes a date (2026-11-20) or a time.']);
    expect(errors('since:')).toEqual(['since needs a value.']);
  });

  it('takes a date and an RFC 3339 time', () => {
    expect(errors('since:2026-11-20 until:2026-11-21T08:00:00Z')).toEqual([]);
    expect(errors('since:2026-11-20T08:00:00.5+02:00')).toEqual([]);
  });

  it('takes an old link\'s tier from 1 and a known status', () => {
    expect(errors('tier:1 status:refused')).toEqual([]);
    expect(errors('tier:0')).toEqual(['tier in an old link counts from 1; in the filter, tier:0 is the first tier.']);
    expect(errors('tier:1.5')).toHaveLength(1);
    expect(errors('status:lost')).toHaveLength(1);
  });
});

describe('errorWords', () => {
  it('says each error kind in words', () => {
    expect(errorWords('context_length')).toBe('Too long for this model');
    expect(errorWords('rate_limit')).toBe('Rate limit');
    expect(errorWords('limited')).toBe("Over bobr's limit");
  });

  it('keeps a kind it does not know', () => {
    expect(errorWords('new_kind')).toBe('new_kind');
    expect(errorWords('constructor')).toBe('constructor');
  });
});

describe('finishNote', () => {
  it('notes an answer cut short and none that ended on its own', () => {
    expect(finishNote('length')).toBe('Cut off at the token limit.');
    expect(finishNote('content_filter')).toBe("Stopped by the vendor's content filter.");
    expect(finishNote('stop')).toBeUndefined();
    expect(finishNote(undefined)).toBeUndefined();
  });
});

describe('the demo data', () => {
  // list answers GET /admin/v1/calls from the demo's rows with q: the rows, or the 400's message.
  const answer = fixtureTransport(fixtures);
  async function list(q: string): Promise<CallRow[] | string> {
    const r = await answer({ method: 'GET', path: '/admin/v1/calls', query: new URLSearchParams({ q, limit: '500' }), headers: {} });
    const body = JSON.parse(r.body) as { calls?: CallRow[]; error?: { message: string } };
    return r.status === 200 ? body.calls! : body.error!.message;
  }

  it('refuses a since or an until that is no RFC 3339 time, in the server\'s sentence', async () => {
    const ask = async (query: Record<string, string>) => {
      const r = await answer({ method: 'GET', path: '/admin/v1/calls', query: new URLSearchParams(query), headers: {} });
      return [r.status, (JSON.parse(r.body) as { error?: { message: string } }).error?.message];
    };
    expect(await ask({ since: 'yesterday' })).toEqual([400, 'since must be an RFC 3339 time, like 2026-01-02T15:04:05Z']);
    expect(await ask({ since: '2026-11-20T00:00:00Z', until: '2026-11-22' })).toEqual([400, 'until must be an RFC 3339 time, like 2026-01-02T15:04:05Z']);
    expect(await ask({ since: '2026-11-20T00:00:00Z', until: '2026-11-22T06:30:00.250+02:00' })).toEqual([200, undefined]);
  });

  it('reads q with a parser of its own', async () => {
    const all = await list('');
    expect(Array.isArray(all) && all.length).toBeGreaterThan(40);
    const rows = await list('vendor:fake-a -status:ok');
    expect(Array.isArray(rows) && rows.length).toBeGreaterThan(0);
    expect((rows as CallRow[]).every((r) => r.vendor === 'fake-a' && r.status !== 'ok')).toBe(true);
    const support = await list('op:support.* cost:>0.001');
    expect(Array.isArray(support) && support.length).toBeGreaterThan(0);
    expect((support as CallRow[]).every((r) => r.operation!.startsWith('support.') && r.cost_usd! > 0.001)).toBe(true);
    expect(await list('vendor:fake-a\t-status:ok')).toEqual(rows); // a tab splits too
    expect(await list('operation:"support.reply,search.embed"')).toEqual([]); // a quoted comma is one value
    expect(await list('model:large-1\nvendor:fake-a')).toEqual([]); // a newline does not split: one value that matches nothing
  });

  it("answers the server's 400 for what it cannot read", async () => {
    expect(await list('colour:red')).toMatch(/^unknown key colour; the keys are /);
    expect(await list('support.reply')).toBe('support.reply is not key:value');
    expect(await list('cost:>x')).toBe('cost takes a number');
  });

  it('answers no row for a batch job, which no demo call has', async () => {
    const ask = async (query: Record<string, string>) => {
      const r = await answer({ method: 'GET', path: '/admin/v1/calls', query: new URLSearchParams({ limit: '500', ...query }), headers: {} });
      return [r.status, (JSON.parse(r.body) as { calls: CallRow[] }).calls.length];
    };
    expect(await ask({ job_id: 'j1' })).toEqual([200, 0]);
    expect(await ask({ job_id: 'j1', q: 'vendor:fake-a' })).toEqual([200, 0]);
    expect((await ask({}))[1]).toBeGreaterThan(40);   // the same request without it lists the calls
  });

  it('names the caller of every gateway call, a caller the demo names for its operation, and of no ingested call', async () => {
    // The newest two hours, which the hand-written calls fill: a longer list goes on into the project's history,
    // where a person calls too until her quota stops her.
    const recent = (r: CallRow) => Date.parse(r.started_at!) >= Date.now() - 2 * 3_600_000;
    const all = ((await list('')) as CallRow[]).filter(recent);
    const gateway = all.filter((r) => r.source === 'gateway');
    const ingested = all.filter((r) => r.source !== 'gateway');
    expect(gateway.length).toBeGreaterThan(40);
    expect(ingested.length).toBeGreaterThan(0);
    // Each call is by a caller the demo's table names for its operation: the shop's support calls come from its web
    // checkout, and the other agents' calls run between them.
    expect(gateway.filter((r) => !opNamed(r.operation!).callers.some(([name]) => name === r.caller))).toEqual([]);
    expect(gateway.filter((r) => ['support.reply', 'support.classify'].includes(r.operation!) && r.caller !== 'checkout-web')).toEqual([]);
    expect([...new Set(gateway.map((r) => r.caller))].sort())
      .toEqual(['checkout-web', 'dee@example.com', 'ide-assist', 'ops-agent', 'pr-reviewer', 'shop-search', 'support-bot']);
    // The newest fifteen calls name at least five operations and three callers.
    const newest = [...new Map(gateway.map((r) => [r.call_id, r])).values()].slice(0, 15);
    expect(new Set(newest.map((r) => r.operation)).size).toBeGreaterThanOrEqual(5);
    expect(new Set(newest.map((r) => r.caller)).size).toBeGreaterThanOrEqual(3);
    expect(ingested.filter((r) => r.caller !== undefined)).toEqual([]);
    // The caller is a key of the filter: it lists that key's calls and no other.
    const web = (await list('caller:checkout-web')) as CallRow[];
    expect(web.filter(recent).length).toBe(gateway.filter((r) => r.caller === 'checkout-web').length);
    expect(web.every((r) => r.caller === 'checkout-web')).toBe(true);
  });
});

const send = (level: string, sent: string, word: string, wire: string) => ({ level, sent, word, wire });
const LARGE: ModelThinking = {
  name: 'large-1', model: 'large-1', levels: ['low', 'medium', 'high'],
  vendors: [
    { vendor: 'fake-a', vendor_model: 'a-large', tier: 0, lane: 'sync', sends: [
      send('none', 'low', 'Low', 'reasoning_effort: low'), send('minimal', 'low', 'Low', 'reasoning_effort: low'),
      send('low', 'low', 'Low', 'reasoning_effort: low'), send('medium', 'medium', 'Medium', 'reasoning_effort: medium'),
      send('high', 'high', 'High', 'reasoning_effort: high'), send('max', 'high', 'High', 'reasoning_effort: high'),
    ] },
    { vendor: 'fake-b', vendor_model: 'b-large', tier: 0, lane: 'sync', sends: [
      send('none', 'low', 'Low', 'output_config.effort: low, thinking.type: adaptive'),
      send('minimal', 'low', 'Low', 'output_config.effort: low, thinking.type: adaptive'),
      send('low', 'low', 'Low', 'output_config.effort: low, thinking.type: adaptive'),
      send('medium', 'medium', 'Medium', 'output_config.effort: medium, thinking.type: adaptive'),
      send('high', 'high', 'High', 'output_config.effort: high, thinking.type: adaptive'),
      send('max', 'max', 'Max', 'output_config.effort: max, thinking.type: adaptive'),
    ] },
  ],
} as ModelThinking;

const at = (over: Partial<CallRow>) => ({ model: 'large-1', vendor: 'fake-a', vendor_model: 'a-large', ...over }) as CallRow;

describe('thinkingLine', () => {
  it('says nothing when the attempt asked for no level', () => {
    expect(thinkingLine(at({}), LARGE)).toBeNull();
  });
  it('names one level when it was sent as asked, in the same word', () => {
    expect(thinkingLine(at({ thinking_asked: 'high', thinking_sent: 'high' }), LARGE))
      .toEqual({ text: 'Thinking: high', wire: 'reasoning_effort: high' });
  });
  it('says what was sent when the level was rounded, in the vendor\'s word', () => {
    expect(thinkingLine(at({ thinking_asked: 'max', thinking_sent: 'high' }), LARGE))
      .toEqual({ text: 'Thinking: asked max, sent high', wire: 'reasoning_effort: high' });
  });
  it('gives the vendor\'s word when it differs from bobr\'s', () => {
    const xhigh = { ...LARGE, vendors: [{ ...LARGE.vendors[0], sends: [send('max', 'max', 'Xhigh', 'reasoning_effort: xhigh')] }] } as ModelThinking;
    expect(thinkingLine(at({ thinking_asked: 'max', thinking_sent: 'max' }), xhigh))
      .toEqual({ text: 'Thinking: max, sent as xhigh', wire: 'reasoning_effort: xhigh' });
  });
  it('reads the attempt\'s own vendor', () => {
    expect(thinkingLine(at({ vendor: 'fake-b', vendor_model: 'b-large', thinking_asked: 'minimal', thinking_sent: 'low' }), LARGE))
      .toEqual({ text: 'Thinking: asked minimal, sent low', wire: 'output_config.effort: low, thinking.type: adaptive' });
  });
  it('says nothing was sent to a model with no thinking control', () => {
    expect(thinkingLine(at({ model: 'small-1', thinking_asked: 'high' }), undefined))
      .toEqual({ text: 'Thinking: asked high, nothing sent', wire: '' });
  });
  it('adds the request\'s own level when the registry replaced it', () => {
    expect(thinkingLine(at({ thinking_caller: 'low', thinking_asked: 'high', thinking_sent: 'high' }), LARGE))
      .toEqual({ text: 'Thinking: high (the request asked low)', wire: 'reasoning_effort: high' });
  });
  it('falls back to bobr\'s words when the levels are not known', () => {
    expect(thinkingLine(at({ thinking_asked: 'max', thinking_sent: 'high' }), undefined))
      .toEqual({ text: 'Thinking: asked max, sent high', wire: '' });
  });
  it('falls back to bobr\'s words when the attempt\'s route entry has since left the model', () => {
    expect(thinkingLine(at({ vendor_model: 'a-large-old', thinking_asked: 'max', thinking_sent: 'high' }), LARGE))
      .toEqual({ text: 'Thinking: asked max, sent high', wire: '' });
    expect(thinkingLine(at({ vendor: 'fake-c', thinking_asked: 'high', thinking_sent: 'high' }), LARGE))
      .toEqual({ text: 'Thinking: high', wire: '' });
  });
  it('says nothing was sent when the model\'s levels say its entry is sent nothing', () => {
    const none = { ...LARGE, levels: [], vendors: [{ ...LARGE.vendors[0], sends: [send('high', '', '', '')] }] } as ModelThinking;
    expect(thinkingLine(at({ thinking_asked: 'high' }), none)).toEqual({ text: 'Thinking: asked high, nothing sent', wire: '' });
  });
  it('adds nothing when the request asked the level the attempt ran with', () => {
    expect(thinkingLine(at({ thinking_caller: 'high', thinking_asked: 'high', thinking_sent: 'high' }), LARGE))
      .toEqual({ text: 'Thinking: high', wire: 'reasoning_effort: high' });
  });
  it('names a level it does not know as it is', () => {
    expect(thinkingLine(at({ thinking_asked: 'constructor' as CallRow['thinking_asked'] }), undefined))
      .toEqual({ text: 'Thinking: asked constructor, nothing sent', wire: '' });
  });
});

describe('the list address', () => {
  const NOW = new Date('2026-11-23T12:00:00Z');
  const url = (s: string) => new URLSearchParams(s);

  it('offers the last hour, 24 hours, 7 days, 30 days and all time, as the trace list does, and starts on 24 hours', () => {
    expect(RANGES.map((r) => [r.value, r.label])).toEqual([
      ['1h', 'Last hour'], ['24h', 'Last 24 hours'], ['7d', 'Last 7 days'], ['30d', 'Last 30 days'], ['all', 'All time'],
    ]);
    expect(rangeOf({ q: '' }).value).toBe('24h');
    expect(rangeOf({ q: '', range: 'all' }).label).toBe('All time');
  });

  it('reads the range, the sort and the open view beside the view', () => {
    expect(placeFromUrl(url('q=vendor%3Afake-a&range=7d&view=slow'))).toEqual({ q: 'vendor:fake-a', range: '7d', sort: undefined, view: 'slow' });
    // The last 24 hours is the default and is written as nothing; a range it does not know is the default too.
    expect(placeFromUrl(url('range=24h')).range).toBeUndefined();
    expect(placeFromUrl(url('range=90m')).range).toBeUndefined();
    expect(placeFromUrl(url('range=all')).range).toBe('all');
    expect(placeFromUrl(url('operation=support.reply&tier=2'))).toEqual({ q: 'operation:support.reply tier:1', range: undefined, sort: undefined, view: undefined });
    // Newest first is the default and is written as nothing; a sort it does not know is the default too.
    expect(placeFromUrl(url('sort=-cost')).sort).toBe('-cost');
    expect(placeFromUrl(url('sort=-started')).sort).toBeUndefined();
    expect(placeFromUrl(url('sort=tokens')).sort).toBeUndefined();
  });

  it('asks for the range from now: 24 hours with none named, and no start in all time', () => {
    expect(placeQuery({ q: '' }, NOW)).toEqual({ since: '2026-11-22T12:00:00Z' });
    expect(placeQuery({ q: '', range: 'all' }, NOW)).toEqual({});
    expect(placeQuery({ q: 'vendor:fake-a', range: '7d' }, NOW)).toEqual({ q: 'vendor:fake-a', since: '2026-11-16T12:00:00Z' });
    expect(placeQuery({ q: '', range: '1h', job_id: 'j1' }, NOW)).toEqual({ since: '2026-11-23T11:00:00Z', job_id: 'j1' });
    // Dates win over a range, and the sort is the page's own: the API orders a page by time only.
    expect(placeQuery({ q: '', range: '7d', since: '2026-11-20' }, NOW)).toEqual({ since: '2026-11-20T00:00:00Z' });
    expect(placeQuery({ q: '', range: '7d', until: '2026-11-21', sort: '-cost' }, NOW)).toEqual({ until: '2026-11-21T00:00:00Z' });
  });

  it('keeps the filter, the range or dates and a sort that is not the default in a saved view, and nothing else', () => {
    expect(viewSpec({ q: '' })).toEqual({ measures: ['calls'], window: '24h' });
    expect(viewSpec({ q: '', range: 'all' })).toEqual({ measures: ['calls'] });
    expect(viewSpec({ q: 'status:error', range: '7d', outcome: 'failed', job_id: 'j1' })).toEqual({ measures: ['calls'], where: 'status:error', window: '7d' });
    expect(viewSpec({ q: '', range: '7d', since: '2026-11-20', until: '2026-11-21T10:00:00Z' }))
      .toEqual({ measures: ['calls'], since: '2026-11-20T00:00:00Z', until: '2026-11-21T10:00:00Z' });
    expect(viewSpec({ q: '', sort: '-cost' })).toEqual({ measures: ['calls'], window: '24h', order: '-cost' });
  });

  it('opens a saved view at its filter, its range or dates and its sort', () => {
    expect(placeOfView({ name: 'slow', query: { measures: ['calls'], where: 'latency:>5000', window: '7d' } }))
      .toEqual({ q: 'latency:>5000', since: undefined, until: undefined, range: '7d', sort: undefined, view: 'slow' });
    expect(placeOfView({ name: 'day', query: { measures: ['calls'], since: '2026-11-20T00:00:00Z' } }))
      .toEqual({ q: '', since: '2026-11-20T00:00:00Z', until: undefined, range: undefined, sort: undefined, view: 'day' });
    // A view saved before the list had a default range named none: it still lists every call.
    expect(placeOfView({ name: 'errors', query: { measures: ['calls'], where: 'status:error' } }).range).toBe('all');
    expect(placeOfView({ name: 'today', query: { measures: ['calls'], window: '24h' } }).range).toBeUndefined();
    // A window that is not one of the ranges opens the default one.
    expect(placeOfView({ name: 'odd', query: { measures: ['calls'], window: '90m' } }).range).toBeUndefined();
    expect(placeOfView({ name: 'dear', query: { measures: ['calls'], window: '7d', order: '-cost' } }).sort).toBe('-cost');
  });

  it('says whether two places are the same view', () => {
    expect(placeKey({ q: '' })).toBe(placeKey({ q: '', outcome: 'failed', job_id: 'j1' }));   // neither is part of a view
    expect(placeKey({ q: 'status:error' })).not.toBe(placeKey({ q: '' }));
    expect(placeKey({ q: '', range: '7d' })).not.toBe(placeKey({ q: '' }));
    expect(placeKey({ q: '', range: 'all' })).not.toBe(placeKey({ q: '' }));
    expect(placeKey({ q: '', sort: '-cost' })).not.toBe(placeKey({ q: '' }));
    // A date in the address and its midnight in a stored view are the same day.
    expect(placeKey({ q: '', since: '2026-11-20' })).toBe(placeKey(placeOfView({ name: 'day', query: { measures: ['calls'], since: '2026-11-20T00:00:00Z' } })));
  });

  it('reads a sort as the table shows it and writes a header press back', () => {
    expect(sortOf(undefined)).toEqual({ key: 'started', dir: 'desc' });
    expect(sortOf('started')).toEqual({ key: 'started', dir: 'asc' });
    expect(sortOf('-cost')).toEqual({ key: 'cost', dir: 'desc' });
    expect(sortOf('duration')).toEqual({ key: 'duration', dir: 'asc' });
    expect(sortParam({ key: 'started', dir: 'desc' })).toBeUndefined();
    expect(sortParam({ key: 'started', dir: 'asc' })).toBe('started');
    expect(sortParam({ key: 'cost', dir: 'desc' })).toBe('-cost');
    expect(sortParam({ key: 'duration', dir: 'asc' })).toBe('duration');
    expect(sortParam({ key: 'tokens', dir: 'desc' })).toBeUndefined();
  });

  it('orders the loaded calls by start, duration or cost', () => {
    const call = (id: string, started_at: string, latency_ms: number, cost_usd: number): CallRow => ({ id, call_id: id, started_at, latency_ms, cost_usd } as CallRow);
    const groups = groupCalls([call('a', '2026-11-23T11:00:00Z', 900, 0.02), call('b', '2026-11-23T10:00:00Z', 300, 0.05), call('c', '2026-11-23T09:00:00Z', 4000, 0.01)]);
    const ids = (sort?: string) => sortCalls(groups, sort).map((g) => g.latest.call_id).join('');
    expect(ids()).toBe('abc');             // newest first, as the API answers
    expect(ids('started')).toBe('cba');
    expect(ids('-cost')).toBe('bac');
    expect(ids('cost')).toBe('cab');
    expect(ids('-duration')).toBe('cab');
    expect(ids('duration')).toBe('bac');
    expect(groups.map((g) => g.latest.call_id).join('')).toBe('abc');   // the loaded list is left as it came
  });

  it('says the range in the footer sentence', () => {
    expect(rangeWords({ q: '' })).toBe('in the last 24 hours');
    expect(rangeWords({ q: '', range: '1h' })).toBe('in the last hour');
    expect(rangeWords({ q: '', range: '30d' })).toBe('in the last 30 days');
    expect(rangeWords({ q: '', range: 'all' })).toBe('');
    const now = new Date('2026-11-23T12:00:00Z');
    expect(rangeWords({ q: '', since: '2026-11-20', until: '2026-11-22' }, now)).toBe('from Nov 20 to 21');
    expect(rangeWords({ q: '', since: '2026-11-20T00:00:00Z' }, now)).toBe('since Nov 20');
    expect(rangeWords({ q: '', until: '2026-11-21T08:00:00Z' }, now)).toBe('until Nov 21, 08:00');
    expect(rangeWords({ q: '', since: '2026-11-20', until: '2026-11-21' }, now)).toBe('on Nov 20');
  });

  it('names a view in the API, a shared one with ?shared=true', () => {
    expect(viewPath('slow calls', false)).toBe('/admin/v1/views/slow%20calls');
    expect(viewPath('slow', true)).toBe('/admin/v1/views/slow?shared=true');
  });
});
