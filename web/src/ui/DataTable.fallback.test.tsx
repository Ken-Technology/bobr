// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The warning a table with no empty state of its own gives its developer names the component that drew it.
// React knows that component for the first 10,000 elements it makes in a window of time and for none after, so
// this is read in a file of its own, which makes few: beside the table's other tests it passed or failed by
// how many elements the tests before it had made.
import { expect, it, vi } from 'vitest';
import { render } from '@testing-library/react';
import { type Column, DataTable } from './DataTable';

interface Quota { name: string }

const COLUMNS: Column<Quota>[] = [{ key: 'name', header: 'Tenant', cell: (r) => r.name }];

it('names the component that drew a table with no rows and no empty state of its own', () => {
  const warn = vi.spyOn(console, 'warn').mockImplementation(() => undefined);
  function QuotaList() {
    return <DataTable rows={[]} columns={COLUMNS} rowKey={(r) => r.name} label="Tenant quotas" />;
  }
  render(<QuotaList />);
  expect(warn).toHaveBeenCalledTimes(1);
  expect(String(warn.mock.calls[0][0])).toBe('DataTable "Tenant quotas" has no rows and no empty state of its own, so it drew the kit\'s fallback. '
    + 'Pass empty, or draw it in a ListBody with empty. Drawn by QuotaList.');
  warn.mockRestore();
});
