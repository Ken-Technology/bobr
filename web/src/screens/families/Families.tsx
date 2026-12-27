// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The families: each with its state, the catalog family it follows, the model it runs, the follow switch, and
// what comes next, its newest served member or why a newer one waits. The page is built as the Traces list is:
// one toolbar, one list body, the kit's table. Every family arrives in one request, so the browser filters them.
import { useEffect, useMemo, useRef, useState } from 'react';
import { api, ApiError } from '../../api/client';
import { lookup } from '../../lib/lookup';
import { useApi } from '../../lib/useApi';
import { can, useSession } from '../../session/session';
import { href, navigate } from '../../shell/route';
import { SectionHeader } from '../../shell/SectionHeader';
import { Chip } from '../../ui/Chip';
import { useColumns, useDensity } from '../../ui/columns';
import { ColumnsMenu, LayoutMenu } from '../../ui/ColumnsMenu';
import { type Column, DataTable } from '../../ui/DataTable';
import { EntityLink } from '../../ui/EntityLink';
import { FilterBuilder } from '../../ui/FilterBuilder';
import { Button, Segmented } from '../../ui/kit';
import { ListBody } from '../../ui/ListBody';
import { type ListField, useListTools } from '../../ui/listTools';
import { SearchField } from '../../ui/SearchField';
import { StatusIcon } from '../../ui/StatusIcon';
import { Toolbar } from '../../ui/Toolbar';
import { CATALOG_TABS, catalogFamilyHref, familyPath, familySpec, familyState, followOf } from './families';
import { FamilyEditor } from './FamilyEditor';
import { FollowPanel, FollowSwitch } from './Forms';
import type { ApiObject, FamilySpec, FamilyStatus, Follow } from './types';

// Stat is one family's status as the list read it: the answer or the error.
interface Stat { data?: FamilyStatus; error?: unknown }
interface FamilyRow { o: ApiObject; spec: FamilySpec; stat?: Stat }

const keyOf = (o: ApiObject) => `${o.name}@${o.version}`;

// FIELDS are what a person filters the families by. A field's key is its word in the search grammar
// (follow:off) and its parameter in the address (#/families?follow=off).
const FIELDS: ListField<FamilyRow>[] = [
  { key: 'follow', label: 'Follow', values: ['latest', 'off'], words: { latest: 'Latest', off: 'Off' }, get: (r) => followOf(r.spec) },
  { key: 'catalog', label: 'Catalog family', ops: ['eq', 'prefix'], get: (r) => r.spec.catalog_family },
  { key: 'model', label: 'Current model', ops: ['eq', 'prefix'], get: (r) => r.spec.current },
  { key: 'locked', label: 'Locked', values: ['yes', 'no'], words: { yes: 'Yes', no: 'No' }, get: (r) => (r.spec.locked ? 'yes' : 'no') },
];

// familyText is what the plain words of the search look in.
const familyText = (r: FamilyRow) => [r.o.name, r.spec.catalog_family, r.spec.current];

const NOUN = ['family', 'families'] as const;

const WHAT = 'A family follows a catalog family, such as acme/swift, and can move its model to each newer release that passes the checks.';

// useStatuses reads each listed family's status once, keyed by its version: after a write the family has a new
// version, so the list reads its status again and leaves the others alone. The status mark and the Next cell
// both draw from it, so a row costs one request.
function useStatuses(objects: ApiObject[] | undefined): Record<string, Stat> {
  const [stats, setStats] = useState<Record<string, Stat>>({});
  const asked = useRef(new Set<string>());
  useEffect(() => {
    for (const o of objects ?? []) {
      const k = keyOf(o);
      if (asked.current.has(k)) continue;
      asked.current.add(k);
      api.get<FamilyStatus>(familyPath(o.name, 'status')).then(
        (data) => setStats((s) => ({ ...s, [k]: { data } })),
        (error: unknown) => setStats((s) => ({ ...s, [k]: { error } })),
      );
    }
  }, [objects]);
  return stats;
}

// nextOf is what comes next for a family: why a newer member waits, else its newest served member. It answers
// nothing (the table's dash) when the status has neither, and an empty span while the status is being read.
function nextOf(stat: Stat | undefined) {
  if (!stat) return <span />;
  if (stat.error) {
    const why = stat.error instanceof ApiError ? stat.error.message : 'Something went wrong.';
    return <span className="muted" title={why}>Not read</span>;
  }
  const s = stat.data;
  if (s?.waiting) return `Waiting: ${s.waiting.reason}`;
  return s?.newest_served ? `Newest served: ${s.newest_served}` : null;
}

export function FamilyList() {
  const list = useApi<ApiObject[]>('/admin/v1/objects/family');
  const stats = useStatuses(list.data);
  const all = useMemo(() => list.data?.map((o): FamilyRow => ({ o, spec: familySpec(o), stat: lookup(stats, keyOf(o)) })), [list.data, stats]);
  const tools = useListTools({ path: 'families', rows: all, fields: FIELDS, text: familyText, noun: NOUN });
  const [density, setDensity] = useDensity('families');
  const [follow, setFollow] = useState<{ object: ApiObject; to: Follow } | null>(null);
  const [creating, setCreating] = useState(false);
  // Creating a family takes the change role (a locked family's admin rule is about changing a stored one).
  const may = can(useSession(), 'change');

  const columns = useMemo<Column<FamilyRow>[]>(() => [
    {
      key: 'state', header: <span className="sr">Status</span>, label: 'Status', icon: true, hideable: false,
      // The mark states a state only once the status is read: a newer member may wait, whatever the family's own
      // record says. Until then, and when the read failed, it is the empty ring.
      cell: (r) => {
        if (!r.stat?.data) return <StatusIcon tone="none" label={r.stat?.error ? 'Status not read' : 'Reading the status'} />;
        const s = familyState(r.spec, r.stat.data);
        return <StatusIcon tone={s.tone} label={s.label} />;
      },
    },
    {
      // The name is the row's link, in plain text. What only an admin changes says so in a chip after it.
      key: 'name', header: 'Family', hideable: false,
      cell: (r) => r.o.name,
      after: (r) => r.spec.locked && <Chip size="sm" icon="lock" title="Only an admin changes, moves or reverts it.">Locked</Chip>,
    },
    {
      key: 'catalog', header: 'Catalog family', phone: 'hide',
      cell: (r) => <a className="ent" href={catalogFamilyHref(r.spec.catalog_family)}>{r.spec.catalog_family}</a>,
    },
    {
      key: 'current', header: 'Current', phone: 'line', phoneLabel: false,
      cell: (r) => <EntityLink kind="model" name={r.spec.current} variant="tag" />,
    },
    {
      key: 'follow', header: 'Follow', phone: 'end',
      cell: (r) => <FollowSwitch name={r.o.name} spec={r.spec} onPick={(to) => setFollow({ object: r.o, to })} />,
    },
    { key: 'next', header: 'Next', phone: 'line', phoneLabel: false, cell: (r) => nextOf(r.stat) },
  ], []);
  const cols = useColumns('families', columns);

  // The one filled button of the page: in the header, or in the empty state while the project has no family.
  const none = list.data !== undefined && list.data.length === 0;
  const newButton = (size?: 'sm') => may && (
    <Button size={size} variant="primary" icon="plus" onClick={() => setCreating(true)}>New family</Button>
  );

  return (
    <>
      <SectionHeader tab="catalog" actions={none ? null : newButton('sm')} />
      <Toolbar label="Families" end={<><ColumnsMenu {...cols.menu} /><LayoutMenu density={density} onDensity={setDensity} /></>}>
        <Segmented<string> className="pk-hide" label="Catalog" value="families" options={CATALOG_TABS}
          onChange={(v) => navigate(CATALOG_TABS.find((t) => t.value === v)!.href)} />
        <SearchField {...tools.search} placeholder="Search families" help />
        <FilterBuilder {...tools.builder} />
      </Toolbar>
      <ListBody label="Families" density={density} loading={list.loading && !list.data} error={list.error} onRetry={list.reload}
        {...tools.body}
        empty={{
          icon: 'layers',
          title: 'No families yet',
          body: may ? WHAT : `${WHAT} A person with the change role adds one.`,
          action: newButton() || undefined,
        }}>
        <DataTable label="Families" rows={tools.rows} columns={cols.columns} rowKey={(r) => r.o.name} stickyHeader density={density}
          rowHref={(r) => href('families', r.o.name)} />
      </ListBody>
      {follow && <FollowPanel object={follow.object} follow={follow.to} onClose={() => setFollow(null)} onDone={list.reload} />}
      {creating && <FamilyEditor onClose={() => setCreating(false)} onSaved={() => list.reload()} />}
    </>
  );
}
