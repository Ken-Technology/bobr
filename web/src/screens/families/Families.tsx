// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The families: each with its state, the catalog family it follows, the model it runs, the follow switch, and
// what comes next, its newest served member or why a newer one waits. The page is built as the Traces list is:
// one toolbar, one list body, the kit's table. Every family arrives in one request, so the browser filters and
// sorts them; the filter and the order are kept in the address. It is a tab of Models.
import { useEffect, useMemo, useRef, useState } from 'react';
import { api, ApiError } from '../../api/client';
import { lookup } from '../../lib/lookup';
import { useApi } from '../../lib/useApi';
import { can, useSession } from '../../session/session';
import { href } from '../../shell/route';
import { SectionHeader } from '../../shell/SectionHeader';
import { Chip } from '../../ui/Chip';
import { useColumns, useDensity } from '../../ui/columns';
import { ColumnsMenu, LayoutMenu } from '../../ui/ColumnsMenu';
import { type Column, DataTable } from '../../ui/DataTable';
import { EntityLink } from '../../ui/EntityLink';
import { FilterBuilder } from '../../ui/FilterBuilder';
import { Button } from '../../ui/kit';
import { ListBody } from '../../ui/ListBody';
import { MoreMenu } from '../../ui/MoreMenu';
import { type ListField, useListTools } from '../../ui/listTools';
import { SearchField } from '../../ui/SearchField';
import { StatusIcon } from '../../ui/StatusIcon';
import { Toolbar } from '../../ui/Toolbar';
import { catalogFamilyHref, editRole, familyPath, familySpec, familyState, followOf } from './families';
import { FamilyEditor } from './FamilyEditor';
import { FOLLOW_WORD, FollowPanel } from './Forms';
import { useOrder } from './order';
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

// OWN is the order the list has with nothing in the address: by name. SORTS are the columns that sort.
const OWN = { key: 'name', dir: 'asc' } as const;
const SORTS = ['name', 'catalog', 'current', 'follow'];
const byText = (get: (r: FamilyRow) => string) => (a: FamilyRow, b: FamilyRow) => get(a).localeCompare(get(b)) || a.o.name.localeCompare(b.o.name);

// KEEP is what stays in the address through a change of the filter: the order.
const KEEP = ['order'];

// nextOf is what comes next for a family: why a newer member waits, else its newest served member. It answers
// nothing (the table's dash) when the status has neither, and an empty span while the status is being read. A
// status that was not read says why in the cell itself, not in a tooltip.
function nextOf(stat: Stat | undefined) {
  if (!stat) return <span />;
  if (stat.error) {
    const why = stat.error instanceof ApiError ? stat.error.message : 'Something went wrong.';
    return <span className="muted">{`Not read: ${why}`}</span>;
  }
  const s = stat.data;
  if (s?.waiting) return `Waiting: ${s.waiting.reason}`;
  return s?.newest_served ? `Newest served: ${s.newest_served}` : null;
}

export function FamilyList() {
  const list = useApi<ApiObject[]>('/admin/v1/objects/family');
  const stats = useStatuses(list.data);
  const all = useMemo(() => list.data?.map((o): FamilyRow => ({ o, spec: familySpec(o), stat: lookup(stats, keyOf(o)) })), [list.data, stats]);
  const tools = useListTools({ path: 'families', rows: all, fields: FIELDS, text: familyText, noun: NOUN, keep: KEEP });
  const order = useOrder('families', SORTS, OWN);
  const [density, setDensity] = useDensity('families');
  const [follow, setFollow] = useState<{ object: ApiObject; to: Follow } | null>(null);
  const [creating, setCreating] = useState(false);
  // Creating a family takes the change role (a locked family's admin rule is about changing a stored one).
  const session = useSession();
  const may = can(session, 'change');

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
      key: 'name', header: 'Family', hideable: false, sort: byText((r) => r.o.name),
      cell: (r) => r.o.name,
      after: (r) => r.spec.locked && <Chip size="sm" icon="lock" title="Only an admin changes, moves or reverts it.">Locked</Chip>,
    },
    {
      // A catalog family is the chip the Catalog list draws for it: its icon, the id (lab/line) in the code font,
      // a link to the catalog filtered by it.
      key: 'catalog', header: 'Catalog family', phone: 'hide', sort: byText((r) => r.spec.catalog_family),
      cell: (r) => (r.spec.catalog_family
        ? <Chip outline mono size="sm" icon="book" href={catalogFamilyHref(r.spec.catalog_family)} aria-label={`Catalog family ${r.spec.catalog_family}`}>{r.spec.catalog_family}</Chip>
        : null),
    },
    {
      key: 'current', header: 'Current', phone: 'line', phoneLabel: false, sort: byText((r) => r.spec.current),
      cell: (r) => <EntityLink kind="model" name={r.spec.current} variant="tag" />,
    },
    {
      // Follow is a word in the row: a list row holds no live switch. What changes it is in the row's menu.
      key: 'follow', header: 'Follow', phone: 'line', sort: byText((r) => followOf(r.spec)),
      cell: (r) => <span className="fm-follow">{FOLLOW_WORD[followOf(r.spec)]}</span>,
    },
    { key: 'next', header: 'Next', phone: 'line', phoneLabel: false, cell: (r) => nextOf(r.stat) },
    // One menu a row, at the right, for a person who may change a family: the other way to follow, which opens the
    // dialog the family's page opens. A locked family's row has none for a person who is no admin. An empty
    // header: the columns menu names it Actions, and it cannot be hidden. On a phone it ends the row's first line.
    ...(may ? [{
      key: 'more', header: '', label: 'Actions', hideable: false, width: '56px', align: 'right', phone: 'end',
      cell: (r) => {
        if (!can(session, editRole(r.spec))) return null;
        const to: Follow = followOf(r.spec) === 'latest' ? 'off' : 'latest';
        return (
          <MoreMenu label={`More for family ${r.o.name}`} items={[
            { key: 'follow', label: to === 'latest' ? 'Follow the latest release' : 'Stop following', run: () => setFollow({ object: r.o, to }) },
          ]} />
        );
      },
    } satisfies Column<FamilyRow>] : []),
  ], [session, may]);
  const cols = useColumns('families', columns);

  // The one filled button of the page: in the header, or in the empty state while the project has no family.
  const none = list.data !== undefined && list.data.length === 0;
  const newButton = (size?: 'sm') => may && (
    <Button size={size} variant="primary" icon="plus" onClick={() => setCreating(true)}>New family</Button>
  );

  return (
    <>
      <SectionHeader tab="families" counts={{ families: list.data?.length }} actions={none ? null : newButton('sm')} />
      <Toolbar label="Families" end={<><ColumnsMenu {...cols.menu} /><LayoutMenu density={density} onDensity={setDensity} /></>}>
        <SearchField {...tools.search} placeholder="Search families" help />
        <FilterBuilder {...tools.builder} />
      </Toolbar>
      {/* A project with no family says so whatever filter the address holds: nothing is there to match, and the
          empty state holds New family, which the header then leaves out. */}
      <ListBody label="Families" className="fm-list" density={density} loading={list.loading && !list.data} error={list.error} onRetry={list.reload}
        {...tools.body} filtered={tools.body.filtered && !none}
        empty={{
          icon: 'graph',
          title: 'No families yet',
          body: may ? WHAT : `${WHAT} A person with the change role adds one.`,
          action: newButton() || undefined,
        }}>
        <DataTable label="Families" rows={tools.rows} columns={cols.columns} rowKey={(r) => r.o.name} stickyHeader density={density}
          {...order} rowHref={(r) => href('families', r.o.name)} />
      </ListBody>
      {follow && <FollowPanel object={follow.object} follow={follow.to} onClose={() => setFollow(null)} onDone={list.reload} />}
      {creating && <FamilyEditor onClose={() => setCreating(false)} onSaved={() => list.reload()} />}
    </>
  );
}
