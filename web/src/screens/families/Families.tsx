// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The families: each with the catalog family it follows, the model it runs, the follow switch,
// and what comes next, its newest served member or why a newer one waits.
import { useState } from 'react';
import { ApiError } from '../../api/client';
import { useApi } from '../../lib/useApi';
import { href } from '../../shell/route';
import { SectionHeader, SubTabs } from '../../shell/SectionHeader';
import { Card, EmptyState, ErrorState, Icon, Pill, Status } from '../../ui/kit';
import { CATALOG_TABS, catalogFamilyHref, familyPath, familySpec } from './families';
import { FollowPanel, FollowSwitch } from './Forms';
import type { ApiObject, FamilyStatus, Follow } from './types';

const CREATE = `bobr set family <name> --spec '{"catalog_family": "<lab>/<line>", "current": "<model>", "follow": "latest"}' --reason "..."`;

// Next is what comes next for a family: why a newer member waits, else its newest served member.
function Next({ name }: { name: string }) {
  const status = useApi<FamilyStatus>(familyPath(name, 'status'));
  if (status.error) {
    const why = status.error instanceof ApiError ? status.error.message : 'Something went wrong.';
    return <span className="muted" title={why}>-</span>;
  }
  const s = status.data;
  if (!s) return <span />;
  if (s.waiting) {
    return <Status tone="warn" title={`Waiting for ${s.waiting.model}`}>{`Waiting: ${s.waiting.reason}`}</Status>;
  }
  if (s.newest_served) return <span className="fm-ell">{`Newest served: ${s.newest_served}`}</span>;
  return <span className="muted">-</span>;
}

function Row({ o, onFollow }: { o: ApiObject; onFollow(to: Follow): void }) {
  const spec = familySpec(o);
  return (
    <div className="fm-tr fm-fam">
      <a className="mono fm-name" href={href('families', o.name)}>{o.name}</a>
      <a className="fm-a fm-ell fm-cat" href={catalogFamilyHref(spec.catalog_family)}>{spec.catalog_family}</a>
      <a className="mono fm-a fm-ell" href={href('models', spec.current)}>{spec.current}</a>
      <span className="fm-sw"><FollowSwitch name={o.name} spec={spec} onPick={onFollow} /></span>
      <span className="fm-next"><Next name={o.name} /></span>
      <span className="fm-flags">
        {spec.locked && <Pill><Icon name="lock" size={12} />Locked</Pill>}
      </span>
    </div>
  );
}

export function FamilyList() {
  const list = useApi<ApiObject[]>('/admin/v1/objects/family');
  const [follow, setFollow] = useState<{ object: ApiObject; to: Follow } | null>(null);
  let body = null;
  if (list.error) body = <ErrorState error={list.error} onRetry={list.reload} />;
  else if (list.data && !list.data.length) {
    body = (
      <EmptyState title="No families yet.">
        <p className="fm-plain">A family follows a catalog family. Create one with</p>
        <p className="fm-plain mono fm-cmd">{CREATE}</p>
      </EmptyState>
    );
  } else if (list.data) {
    body = (
      <div className="scroll">
        <div className="content">
          <Card className="fm-list">
            <div className="fm-tr fm-fam th">
              <span>Family</span>
              <span className="fm-cat">Catalog family</span>
              <span>Current</span>
              <span>Follow</span>
              <span className="fm-next">Next</span>
              <span />
            </div>
            {list.data.map((o) => (
              // Keyed by version too: after a write the row reads its status again.
              <Row key={`${o.name}@${o.version}`} o={o} onFollow={(to) => setFollow({ object: o, to })} />
            ))}
          </Card>
        </div>
      </div>
    );
  }
  return (
    <>
      <SectionHeader tab="catalog" />
      <SubTabs label="Catalog" value="families" tabs={CATALOG_TABS} />
      {body}
      {follow && <FollowPanel object={follow.object} follow={follow.to} onClose={() => setFollow(null)} onDone={list.reload} />}
    </>
  );
}
