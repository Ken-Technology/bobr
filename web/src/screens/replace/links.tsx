// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The ways into the Replace page from other screens: the model page's button and its Where used card's link
// (ReplaceButton), and Models' "Replace with..." for the ticked rows (replaceAction).
import { type ReactElement, useEffect } from 'react';
import type { ApiObject } from '../../api/types';
import { navigate } from '../../shell/route';
import type { ActionProps, ListAction } from '../../ui/BulkBar';
import { Icon } from '../../ui/kit';
import { replaceHref } from './replace';

// ReplaceButton links to the Replace page with from as the models to replace.
export function ReplaceButton({ from, primary = false }: { from: string[]; primary?: boolean }): ReactElement {
  return (
    <a className={`btn ${primary ? 'pri' : 'out'} sm`} href={replaceHref({ from })}>
      <Icon name="fallback" size={14} />Replace everywhere
    </a>
  );
}

// GoReplace is the "drawer" of Replace with...: Replace is a page, so the action goes there with the ticked models
// and closes at once, so the list's bar lets go of its open action.
function GoReplace({ picked, onClose }: ActionProps<ApiObject>): null {
  useEffect(() => {
    navigate(replaceHref({ from: picked.map((o) => o.name) }));
    onClose();
  }, []); // once, on the rows ticked at the click
  return null;
}

export const replaceAction: ListAction<ApiObject> = { key: 'replace', label: 'Replace with...', icon: 'fallback', Drawer: GoReplace };
