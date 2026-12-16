// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// What GET /admin/v1/thinking/levels answers for the chat models and families the registry fixtures seed
// (src/screens/registry/fixtures.ts and src/screens/families/fixtures.ts): fake-a and fake-b are OpenAI-compatible,
// fake-c speaks Anthropic's API. Each row is what internal/thinking works out for that registry. Only fixtures mode
// imports this file; the production bundle leaves it out.
import type { components } from '../api/schema';
import type { FixtureRoute } from './transport';

type S = components['schemas'];

// A row is what an entry is sent for one level asked: the level sent, the vendor's word and the request fields.
type Row = [sent: string, word: string, wire: string];

const LADDER = ['none', 'minimal', 'low', 'medium', 'high', 'max'] as const;

const NOTHING: Row = ['', '', ''];
const OPENAI = {
  none: ['none', 'None', 'reasoning_effort: none'],
  low: ['low', 'Low', 'reasoning_effort: low'],
  medium: ['medium', 'Medium', 'reasoning_effort: medium'],
  high: ['high', 'High', 'reasoning_effort: high'],
} satisfies Record<string, Row>;
const ANTHROPIC = {
  low: ['low', 'Low', 'output_config.effort: low, thinking.type: adaptive'],
  high: ['high', 'High', 'output_config.effort: high, thinking.type: adaptive'],
} satisfies Record<string, Row>;

// entry is one route entry, rows the six levels' rows in ladder order.
function entry(vendor: string, vendorModel: string, tier: number, rows: Row[]): S['VendorThinking'] {
  return {
    vendor, vendor_model: vendorModel, tier, lane: 'sync',
    sends: rows.map(([sent, word, wire], i) => ({ level: LADDER[i], sent, word, wire })),
  };
}

const nothing = (vendor: string, vendorModel: string, tier: number) => entry(vendor, vendorModel, tier, Array<Row>(6).fill(NOTHING));

// large-1 has low, medium and high; fake-c's own capabilities have low and high, so medium is sent high there.
const large1: Omit<S['ModelThinking'], 'name'> = {
  model: 'large-1', levels: ['low', 'medium', 'high'],
  vendors: [
    entry('fake-a', 'fake-a/large-1', 0, [OPENAI.low, OPENAI.low, OPENAI.low, OPENAI.medium, OPENAI.high, OPENAI.high]),
    entry('fake-b', 'large-1-b', 0, [OPENAI.low, OPENAI.low, OPENAI.low, OPENAI.medium, OPENAI.high, OPENAI.high]),
    entry('fake-c', 'c-large-1', 1, [ANTHROPIC.low, ANTHROPIC.low, ANTHROPIC.low, ANTHROPIC.high, ANTHROPIC.high, ANTHROPIC.high]),
  ],
};

// small-2 has none and low: none is sent as it is, every other level as low.
const small2Rows = [OPENAI.none, OPENAI.low, OPENAI.low, OPENAI.low, OPENAI.low, OPENAI.low];

// Every chat model and family, sorted by name. embed-1 serves no chat.
const MODELS: S['ModelThinking'][] = [
  { name: 'included-1', model: 'included-1', levels: [], vendors: [nothing('fake-c', 'c-included', 0)] },
  { name: 'large-1', ...large1 },
  { name: 'locked-swift', ...large1 },
  {
    name: 'mid-1', model: 'mid-1', levels: [],
    vendors: [nothing('fake-a', 'fake-a/mid-1', 0), nothing('fake-b', 'mid-1-b', 0), nothing('fake-c', 'c-mid-1', 1)],
  },
  { name: 'small-1', model: 'small-1', levels: [], vendors: [nothing('fake-b', 'small-1-b', 0), nothing('fake-a', 'fake-a/small-1', 1)] },
  {
    name: 'small-2', model: 'small-2', levels: ['none', 'low'],
    vendors: [entry('fake-a', 'fake-a/small-2', 0, small2Rows), entry('fake-b', 'small-2-b', 0, small2Rows)],
  },
  { name: 'swift', ...large1 },
];

// thinkingFixtures answers GET /admin/v1/thinking/levels: every chat model and family, or ?model= alone, or
// not_found for a name that is neither.
export function thinkingFixtures(): FixtureRoute[] {
  return [{
    method: 'GET',
    path: '/admin/v1/thinking/levels',
    reply: (req) => {
      const name = req.query.get('model');
      if (!name) return { body: { models: MODELS } satisfies S['ThinkingLevels'] };
      const one = MODELS.filter((m) => m.name === name);
      if (!one.length) return { status: 404, body: { error: { code: 'not_found', message: `no chat model or family is named ${name}` } } };
      return { body: { models: one } satisfies S['ThinkingLevels'] };
    },
  }];
}
