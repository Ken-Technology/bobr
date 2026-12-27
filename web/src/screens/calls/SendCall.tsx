// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// "Send a call": the way from the call list and the trace list to the quickstart, the sheet that makes a key,
// fills a snippet in and waits for the first call (screens/quickstart). Both lists draw it the same way: in
// their header once they have rows, and as the one action of their empty state before that.
import type { ReactElement } from 'react';
import { Button } from '../../ui/kit';
import type { ListEmpty } from '../../ui/ListBody';
import { QUICKSTART } from '../quickstart/Quickstart';

// The written quickstart, for a person who would rather read first. It leaves the app, so it opens in a new
// tab (EmptyState's newTab, which ListBody hands on with the link).
const DOCS: { label: string; href: string; newTab?: boolean } = {
  label: 'Read the quickstart', href: 'https://github.com/Ken-Technology/bobr/blob/main/docs/quickstart.md', newTab: true,
};

// SendCall is the link, drawn as the page's one filled button. header is the header's form: small, and not
// drawn on a phone, where the header has no room for it.
export function SendCall({ header }: { header?: boolean }): ReactElement {
  return (
    <Button variant="primary" icon="terminal" href={QUICKSTART} size={header ? 'sm' : 'md'} className={header ? 'hide-phone' : undefined}>
      Send a call
    </Button>
  );
}

// FIRST_CALL is what a list with nothing in it yet offers: the link, and the written quickstart quiet beside it.
export const FIRST_CALL: Pick<ListEmpty, 'action' | 'link'> = { action: <SendCall />, link: DOCS };
