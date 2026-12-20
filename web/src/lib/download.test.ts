// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { afterEach, describe, expect, it, vi } from 'vitest';
import { csvText, downloadText } from './download';

describe('csvText', () => {
  it('quotes what needs it and ends every line with CRLF', () => {
    expect(csvText([['variable', 'default'], ['tone', 'plain'], ['note', 'a, "b"\nc']])).toBe(
      'variable,default\r\ntone,plain\r\nnote,"a, ""b""\nc"\r\n',
    );
    expect(csvText([])).toBe('');
  });

  it('quotes a field with a carriage return, and writes an empty field as nothing', () => {
    expect(csvText([['a\rb', ''], ['', 'x']])).toBe('"a\rb",\r\n,x\r\n');
  });
});

describe('downloadText', () => {
  const { createObjectURL, revokeObjectURL } = URL;
  afterEach(() => {
    Object.assign(URL, { createObjectURL, revokeObjectURL });
    vi.restoreAllMocks();
    vi.useRealTimers();
  });

  it('saves the text under the name', async () => {
    const blobs: Blob[] = [];
    Object.assign(URL, { createObjectURL: vi.fn((b: Blob) => (blobs.push(b), 'blob:x')), revokeObjectURL: vi.fn() });
    const names: string[] = [];
    vi.spyOn(HTMLAnchorElement.prototype, 'click').mockImplementation(function (this: HTMLAnchorElement) {
      names.push(this.download);
    });
    downloadText('a.yaml', 'kind: vendor\n', 'application/yaml');
    expect(names).toEqual(['a.yaml']);
    expect(blobs[0].type).toBe('application/yaml');
    expect(await blobs[0].text()).toBe('kind: vendor\n');
    expect(document.querySelector('a[download]')).toBeNull(); // the link is gone again
  });

  it('lets the blob go once the click is done', () => {
    vi.useFakeTimers();
    const revoke = vi.fn();
    Object.assign(URL, { createObjectURL: vi.fn(() => 'blob:x'), revokeObjectURL: revoke });
    vi.spyOn(HTMLAnchorElement.prototype, 'click').mockImplementation(() => {});
    downloadText('a.csv', 'a,b\r\n', 'text/csv');
    expect(revoke).not.toHaveBeenCalled();
    vi.runAllTimers();
    expect(revoke).toHaveBeenCalledWith('blob:x');
  });
});
