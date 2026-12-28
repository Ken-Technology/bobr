// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// RouteChips is a route on the registry's lists, as tags: the kit's RouteTags (ui/RouteView.tsx) with its arrow drawn
// as the kit's arrow icon, which sits on the tags' middle line where the text glyph sat low. It keeps RouteTags'
// classes, so the kit's sheet lays it out, and its rules: a vendor named twice in a tier is drawn once, a tier with
// no vendor is left out, the arrow belongs to the tier after it, and a route with none says "No route".
import { EntityLink } from '../../ui/EntityLink';
import { Icon } from '../../ui/kit';

export function RouteChips({ tiers }: { tiers: { vendors?: { vendor: string }[] }[] | undefined }) {
  const names = (tiers ?? []).map((t) => [...new Set((t.vendors ?? []).map((v) => v.vendor))]).filter((t) => t.length > 0);
  if (!names.length) return <span className="faint">No route</span>;
  return (
    <span className="rv-tags">
      {names.map((t, i) => (
        <span key={i} className="rv-tier">
          {i > 0 && <span className="rv-then rg-then" role="img" aria-label="then"><Icon name="arrow" size={12} /></span>}
          {t.map((v) => <EntityLink key={v} kind="vendor" name={v} variant="tag" />)}
        </span>
      ))}
    </span>
  );
}
