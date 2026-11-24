// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

import { History } from './History';

// One experiment. Task 14 replaces the body; keep the exported signature and the History import.
export function Page({ name, query }: { name: string; query: URLSearchParams }) {
  void query;
  return (
    <section>
      <h1>{name}</h1>
      <History name={name} />
    </section>
  );
}
