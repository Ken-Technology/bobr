// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// What Search and Cmd+K offer. Pages are the sections and the tabs the person sees.
import { useMemo } from 'react';
import { type Session, useSession } from '../session/session';
import { CommandPalette, type PaletteGroup, type PaletteItem } from '../ui/CommandPalette';
import { href, navigate } from './route';
import { ALL_SECTIONS, visibleTabs } from './sections';

export type { PaletteGroup, PaletteItem } from '../ui/CommandPalette';

// pageItems is one line per section, opening its first tab, then one per tab under its own name with the
// section beside it. A tab named as its section is the section's line.
export function pageItems(s: Session): PaletteItem[] {
  return ALL_SECTIONS.flatMap((x) => {
    const tabs = visibleTabs(x, s);
    if (!tabs.length) return [];
    return [
      { key: `section:${x.key}`, label: x.label, href: href(tabs[0].path), icon: x.icon },
      ...tabs.filter((t) => t.label !== x.label).map((t) => ({ key: `tab:${t.path}`, label: t.label, href: href(t.path), hint: x.label, icon: x.icon })),
    ];
  });
}

// ShellPalette is the palette with the shell's groups. A pick closes it and opens the item's page.
export function ShellPalette({ open, onClose }: { open: boolean; onClose(): void }) {
  const s = useSession();
  const groups: PaletteGroup[] = useMemo(() => [{ key: 'pages', label: 'Pages', items: pageItems(s) }], [s]);
  return (
    <CommandPalette
      open={open}
      onClose={onClose}
      groups={groups}
      placeholder="Search pages"
      onPick={(item) => {
        onClose();
        navigate(item.href);
      }}
    />
  );
}
