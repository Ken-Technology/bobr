// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Files the app saves for a person: the registry's YAML, a CSV of a table.

// downloadText saves text as a file named name: a link to a blob of it, clicked once and removed. The
// blob is let go once the click is done.
export function downloadText(name: string, text: string, type: string): void {
  const url = URL.createObjectURL(new Blob([text], { type }));
  const a = document.createElement('a');
  a.href = url;
  a.download = name;
  document.body.append(a);
  a.click();
  a.remove();
  setTimeout(() => URL.revokeObjectURL(url), 0);
}

// csvField quotes a field that holds a comma, a double quote, CR or LF, doubling its quotes (RFC 4180).
const csvField = (s: string) => (/[",\r\n]/.test(s) ? `"${s.replace(/"/g, '""')}"` : s);

// csvText is rows as CSV, each line ended by CRLF, the last one too. Values are written as they are.
export function csvText(rows: string[][]): string {
  return rows.map((r) => r.map(csvField).join(',') + '\r\n').join('');
}
