// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { describe, expect, it } from 'vitest';
import { ApiError } from '../../api/client';
import { changeText, dayText, fromWord, identityHref, localNoon, notBuilt, priceCell, subjectText } from './catalog';

// The tests run in Node; the app's types leave Node's out, so name the one global they set.
declare const process: { env: Record<string, string | undefined> };

// ZONES are where a browser may be: twelve and fourteen hours east of UTC, where noon UTC is the next day, eleven
// west, and UTC itself.
const ZONES = ['Pacific/Auckland', 'Pacific/Kiritimati', 'Pacific/Pago_Pago', 'UTC'];

// inZone runs check with the browser in zone, then puts the zone back.
function inZone(zone: string, check: () => void): void {
  const tz = process.env.TZ;
  process.env.TZ = zone;
  try {
    check();
  } finally {
    if (tz === undefined) delete process.env.TZ;
    else process.env.TZ = tz;
  }
}

describe('subjectText', () => {
  it('reads a model, an offer and anything else', () => {
    expect(subjectText('model:acme/swift-3')).toEqual({ text: 'acme/swift-3', identity: 'acme/swift-3' });
    expect(subjectText('offer:demo-a/swift-3')).toEqual({ text: 'demo-a/swift-3' });
    expect(subjectText('family:acme/swift')).toEqual({ text: 'family:acme/swift' });
  });
});

describe('changeText', () => {
  it('says a created row was added', () => {
    expect(changeText({ subject: 'model:acme/swift-4', field: '*', before: null, after: { id: 'acme/swift-4' } })).toBe('acme/swift-4 added');
  });

  it('writes a changed field from before to after', () => {
    expect(changeText({ subject: 'model:acme/swift-3', field: 'status', before: 'preview', after: 'ga' })).toBe('acme/swift-3 status: preview to ga');
    expect(changeText({ subject: 'model:acme/swift-3', field: 'family', before: null, after: 'acme/swift' })).toBe('acme/swift-3 family: none to acme/swift');
    // A list or an object reads in words, never as JSON.
    expect(changeText({ subject: 'offer:demo-a/swift-3', field: 'capabilities', before: { tools: false }, after: ['low', 'high'] }))
      .toBe('demo-a/swift-3 capabilities: tools: no to low, high');
  });

  it('writes a field in words and a price in dollars', () => {
    expect(changeText({ subject: 'offer:demo-a/swift-3', field: 'price.input', before: 3, after: 2.4 })).toBe('demo-a/swift-3 input price: $3.00 to $2.40');
    expect(changeText({ subject: 'offer:demo-a/swift-3', field: 'price.cache_read', before: null, after: 0.24 }))
      .toBe('demo-a/swift-3 cache read price: none to $0.24');
    // A price keeps the decimals it was set with.
    expect(changeText({ subject: 'offer:demo/small-1', field: 'price.input', before: 0.1113, after: 0.2 }))
      .toBe('demo/small-1 input price: $0.1113 to $0.20');
    expect(changeText({ subject: 'offer:demo-a/swift-3', field: 'price.source_url', before: 'a', after: 'b' })).toBe('demo-a/swift-3 price source url: a to b');
    expect(changeText({ subject: 'model:acme/swift-3', field: 'context_window', before: 128000, after: 200000 }))
      .toBe('acme/swift-3 context window: 128,000 to 200,000');
  });

  it('cuts a long value to 60 characters', () => {
    const long = 'x'.repeat(100);
    const text = changeText({ subject: 'model:acme/swift-3', field: 'facts.note', before: 'short', after: long });
    const after = text.slice(text.indexOf(' to ') + 4);
    expect(after).toHaveLength(60);
    expect(after).toBe('x'.repeat(57) + '...');
    expect(changeText({ subject: 'model:acme/swift-3', field: 'n', before: 'y'.repeat(60), after: 1 })).toContain('y'.repeat(60) + ' to 1');
  });
});

describe('priceCell', () => {
  it('is the price, or "-" with none', () => {
    expect(priceCell(2.4)).toBe('$2.40');
    expect(priceCell(0.24)).toBe('$0.24');
    // A price keeps the decimals it was set with, as the models list writes it; money would round it to the cent.
    expect(priceCell(0.1113)).toBe('$0.1113');
    expect(priceCell(0)).toBe('-');
    expect(priceCell(undefined)).toBe('-');
  });
});

describe('dayText', () => {
  const now = new Date('2026-12-27T10:00:00Z');
  it('writes a stored day as the app writes a date, with the year when it is not this one', () => {
    expect(dayText('2026-11-20', now)).toBe('Nov 20');
    expect(dayText('2026-01-01', now)).toBe('Jan 1');
    expect(dayText('2025-12-01', now)).toBe('Dec 1, 2025');
    expect(dayText('2027-01-27', now)).toBe('Jan 27, 2027');
  });

  it('writes a month alone with its year, and leaves anything else as stored', () => {
    expect(dayText('2026-06', now)).toBe('Jun 2026');
    expect(dayText('2025-12', now)).toBe('Dec 2025');
    expect(dayText('2026', now)).toBe('2026');
    expect(dayText('soon', now)).toBe('soon');
  });

  it.each(ZONES)('writes the stored day, and its year, wherever the browser is: %s', (zone) => {
    inZone(zone, () => {
      // The zone is the real one: noon UTC of Nov 20 is Nov 21 twelve hours east.
      expect(new Date('2026-11-20T12:00:00Z').getDate()).toBe(zone.startsWith('Pacific/') && zone !== 'Pacific/Pago_Pago' ? 21 : 20);
      expect(dayText('2026-11-20', now)).toBe('Nov 20');
      // The last and the first day of a year stay in their year.
      expect(dayText('2025-12-31', now)).toBe('Dec 31, 2025');
      expect(dayText('2026-12-31', now)).toBe('Dec 31');
      expect(dayText('2027-01-01', now)).toBe('Jan 1, 2027');
      expect(dayText('2026-01-01', now)).toBe('Jan 1');
      expect(dayText('2025-12', now)).toBe('Dec 2025');
    });
  });
});

describe('localNoon', () => {
  it.each(ZONES)('is a time on the stored day wherever the browser is: %s', (zone) => {
    inZone(zone, () => {
      for (const day of ['2026-11-20', '2025-12-31', '2027-01-01', '2028-02-29']) {
        const at = new Date(localNoon(day));
        expect([at.getFullYear(), at.getMonth() + 1, at.getDate()]).toEqual(day.split('-').map(Number));
      }
    });
  });
});

describe('identityHref', () => {
  it('links an identity, split at the first slash only', () => {
    expect(identityHref('acme/swift-3')).toBe('#/catalog/acme/swift-3');
    expect(identityHref('acme/team/swift')).toBe('#/catalog/acme/team%2Fswift');
  });
});

describe('notBuilt', () => {
  it('is a 404 for a route the server does not have yet', () => {
    expect(notBuilt(new ApiError(404, 'not_found', 'GET /admin/v1/catalog/diff is not built yet'))).toBe(true);
    expect(notBuilt(new ApiError(404, 'not_found', 'catalog model acme/nope does not exist'))).toBe(false);
    expect(notBuilt(new ApiError(500, 'internal', 'GET /admin/v1/catalog/diff is not built yet'))).toBe(false);
    expect(notBuilt(new Error('is not built yet'))).toBe(false);
  });
});

describe('fromWord', () => {
  it('says who wrote or linked a row in words, anything else as given', () => {
    expect(['file', 'modelsdev', 'seed', 'litellm', 'openrouter', 'person', 'vendor', 'other'].map(fromWord)).toEqual(
      ['A catalog file', 'models.dev', 'Built-in snapshot', 'LiteLLM', 'OpenRouter', 'A person', "The vendor's list", 'other']);
  });
});
