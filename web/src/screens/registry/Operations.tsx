// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Every operation, in one card per group, with a filter kept in the hash query. Each card is a table; a person
// who may edit operations ticks rows in any of them, one selection for the page: a card's header box ticks its
// group, Shift+click ticks a run of rows across the cards, and a new filter starts from nothing. The bar above the
// cards holds the actions (OpsBulk.tsx).
// A group is added, edited and deleted in GroupEditor, and New operation opens OperationEditor. A group's card has
// one More menu: Edit group opens GroupEditor, Rename group the RenameDrawer.
import { Fragment, useEffect, useRef, useState } from 'react';
import type { ApiObject, GroupSpec, OperationSpec } from '../../api/types';
import { type BulkResult, howMany } from '../../lib/changeSets';
import { type Selection, useSelection } from '../../lib/selection';
import { type LevelSource, levelShown } from '../../lib/thinking';
import { can, useSession } from '../../session/session';
import { href, navigate } from '../../shell/route';
import { SectionHeader } from '../../shell/SectionHeader';
import { useBulk } from '../../ui/BulkBar';
import { type Column, DataTable } from '../../ui/DataTable';
import { FilterBar } from '../../ui/FilterBar';
import { type Facet, filterHref, type Filters, filtersFrom } from '../../ui/filter';
import { Button, Card, EmptyState, ErrorState, Pill } from '../../ui/kit';
import { type MoreItem, MoreMenu } from '../../ui/MoreMenu';
import { RenameDrawer } from '../../ui/RenameDrawer';
import { RouteNames } from '../../ui/RouteView';
import { SetApplied } from '../../ui/SetApplied';
import { GroupEditor } from './GroupForm';
import { OperationEditor } from './OperationForm';
import { opsActions } from './OpsBulk';
import { runModel } from './opsThinking';
import {
  byName, editRole, effectiveRoute, levelSource, modelsRun, type OpView, opView, type Registry, served, SETTING_KEYS, specOf,
} from './registry';
import { FROM_LABEL, SETTING_LABEL, settingWords } from './Settings';

export const TYPES: OperationSpec['type'][] = ['chat', 'embedding', 'rerank', 'transcription', 'speech', 'image', 'video', 'ocr', 'evaluation', 'external', 'realtime'];

const sorted = (names: Iterable<string>) => [...new Set(names)].filter(Boolean).sort();
const byNameOrder = (a: OpView, b: OpView) => (a.name < b.name ? -1 : a.name > b.name ? 1 : 0);

function matches(v: OpView, f: Filters, q: string): boolean {
  if (f.group && v.spec.group !== f.group) return false;
  if (f.type && v.spec.type !== f.type) return false;
  if (f.model && !modelsRun(v).has(f.model)) return false;
  return !q || v.name.toLowerCase().includes(q.toLowerCase());
}

// GroupBox is the box in a group card's header: it ticks every row the card shows, or clears them when all are
// ticked; some ticked shows it mixed. The card's table draws no header box of its own (registry.css).
function GroupBox({ group, keys, sel }: { group: string; keys: string[]; sel: Selection }) {
  const box = useRef<HTMLInputElement>(null);
  const picked = keys.filter((k) => sel.selected.has(k)).length;
  useEffect(() => {
    if (box.current) box.current.indeterminate = picked > 0 && picked < keys.length;
  });
  const toggle = () => {
    const next = new Set(sel.selected);
    for (const k of keys) {
      if (picked < keys.length) next.add(k);
      else next.delete(k);
    }
    sel.onSelect(next);
  };
  return (
    <input ref={box} type="checkbox" className="rg-gbox" aria-label={`Select all in ${group}`}
      checked={keys.length > 0 && picked === keys.length} onChange={toggle} />
  );
}

// groupSet is what a group sets, in the order the operation page lists settings.
const groupSet = (g: GroupSpec) => SETTING_KEYS.filter((k) => g.settings?.[k] !== undefined).map((k) => [k, g.settings![k]] as const);

// ModelName is a model setting's value on the list: a link to the model's page, or to the family's when it names a
// family, else plain mono.
function ModelName({ r, name }: { r: Pick<Registry, 'models' | 'families'>; name: string }) {
  if (byName(r.models, name)) return <a className="ent mono" href={href('models', name)}>{name}</a>;
  if (byName(r.families, name)) return <a className="ent mono" href={href('families', name)}>{name}</a>;
  return <span className="mono">{name}</span>;
}

// The columns of every group's table. The first cell is the name link alone: the table names a row's checkbox
// after it ("Select support.reply"). The flags, an A/B pill and a Sensitive pill, sit beside the name on a phone.
// levels reads the levels of the model an operation runs, for the thinking cell.
function columns(r: Pick<Registry, 'models' | 'families'>, levels: LevelSource['levels']): Column<OpView>[] {
  return [
    { key: 'name', header: 'Operation', cell: (v) => <a className="ent mono rg-name" href={href('operations', v.name)}>{v.name}</a> },
    { key: 'type', header: 'Type', width: '100px', cell: (v) => <span className="muted">{v.spec.type}</span> },
    {
      key: 'model', header: 'Model', width: '170px',
      cell: (v) => {
        const model = v.settings.model;
        if (!model) return <span className="faint">No model</span>;
        return (
          <>
            <ModelName r={r} name={String(model.value)} />
            {model.source !== 'operation' && <span className="muted rg-src">{FROM_LABEL[model.source]}</span>}
          </>
        );
      },
    },
    {
      // The vendors its calls go to, in route order: the live route of the model it runs (a family's current model),
      // narrowed to its own vendor order when it sets one, as the operation's Model card says it.
      key: 'vendors', header: 'Vendors',
      cell: (v) => {
        const model = v.settings.model;
        const spec = model ? served(r, String(model.value)).spec : undefined;
        if (!spec) return '';
        const { tiers, missing } = effectiveRoute(spec, v.settings.vendors?.value as string[] | undefined);
        if (missing) return <span className="rg-warn"><span className="mono">{missing}</span> is not on the route</span>;
        return <RouteNames route={tiers} />;
      },
    },
    {
      // The level in words, and when the model in force does not take it as it is, what calls send: the operation
      // page's sentence in the title. An only variant's own model is the one its calls run.
      key: 'thinking', header: 'Thinking', width: '160px',
      cell: (v) => {
        const t = v.settings.thinking;
        if (!t) return '';
        const m = v.settings.model;
        const model = m?.source === 'variant' && typeof m.value === 'string' ? m.value : runModel(v);
        const shown = levelShown(String(t.value), t.source === 'group' || t.source === 'project', model, model ? levels(model)?.levels : undefined);
        const own = t.source === 'operation';
        return (
          <span className={own ? 'rg-think' : 'muted rg-think'} title={shown.title ?? (own ? undefined : FROM_LABEL[t.source])}>
            {shown.word}{shown.note && <> <span className="muted rg-src">{shown.note}</span></>}
          </span>
        );
      },
    },
    {
      key: 'flags', header: '', width: '110px', align: 'right', phoneAside: true,
      cell: (v) => (
        <span className="rg-flags">
          {(v.spec.variants?.length ?? 0) > 1 && <Pill tone="neutral" title="Runs an A/B test">A/B</Pill>}
          {v.spec.sensitive && <Pill tone="neutral" title="bobr stores no text of this operation's calls">Sensitive</Pill>}
        </span>
      ),
    },
  ];
}

const nameOf = (v: OpView) => v.name;

export function OperationList({ r, query }: { r: Registry; query: URLSearchParams }) {
  const session = useSession();
  const canGroup = can(session, editRole('group'));
  const canEdit = can(session, editRole('operation'));
  // group is the group the drawer edits: a stored one, a new one an operation already names, or a new one.
  const [group, setGroup] = useState<{ object?: ApiObject; name?: string } | null>(null);
  // creating: the new operation's drawer is open.
  const [creating, setCreating] = useState(false);
  // renaming is the group the rename drawer renames; done is what the last rename did, for the line above the cards.
  const [renaming, setRenaming] = useState<string | null>(null);
  const [done, setDone] = useState<{ message: string; result: BulkResult; from: string; to: string }>();
  const views = r.operations.map((o) => opView(r, o));
  const cols = columns(r, levelSource(r).levels);
  const groups = sorted([...r.groups.map((g) => g.name), ...views.map((v) => v.spec.group)]);
  const facets: Facet[] = [
    { key: 'group', label: 'group', values: groups },
    { key: 'type', label: 'type', values: TYPES },
    { key: 'model', label: 'model', values: sorted([...r.models.map((m) => m.name), ...views.flatMap((v) => [...modelsRun(v)])]) },
  ];
  const filters = filtersFrom(query, facets);
  const q = query.get('q') ?? '';
  const filtering = Object.keys(filters).length > 0 || q !== '';
  const shown = views.filter((v) => matches(v, filters, q)).sort(byNameOrder);
  const cards = groups
    .map((g) => ({ name: g, object: byName(r.groups, g), ops: shown.filter((v) => v.spec.group === g) }))
    .filter((c) => c.ops.length > 0 || !filtering);
  const order = cards.flatMap((c) => c.ops.map(nameOf)); // every card's rows, as drawn, for Shift+click
  // One selection for every card, scoped by the filter: a new filter starts from nothing, and a row the filter
  // hides or a reload drops leaves it.
  const sel = useSelection(JSON.stringify([filters, q]), shown.map(nameOf));
  const bulk = useBulk({
    noun: 'operations', actions: opsActions(r), picked: shown.filter((v) => sel.selected.has(v.name)),
    onClear: sel.clear, reload: r.reload,
  });
  // follow reads the registry again after group from became to, by a rename or its undo. A filter on from would
  // show nothing, so it follows the group to to, keeping the rest of the filter.
  const follow = (from: string, to: string) => {
    r.reload();
    if (filters.group === from) navigate(filterHref('operations', { ...filters, group: to, q }));
  };

  let body;
  if (r.error) body = <ErrorState error={r.error} onRetry={r.reload} />;
  else if (r.loading) body = null;
  else if (!views.length && !groups.length) {
    body = <EmptyState title="No operations yet.">The gateway registers an operation on its first call.</EmptyState>;
  } else {
    body = (
      <div className="scroll">
        <div className="content rg-stack">
          {canEdit && bulk.banner}
          {done && (
            <SetApplied message={done.message} result={done.result} onClose={() => setDone(undefined)}
              onUndone={() => follow(done.to, done.from)} />
          )}
          <FilterBar
            facets={facets}
            value={filters}
            free={q}
            placeholder="Filter operations"
            onChange={(f, free) => navigate(filterHref('operations', { ...f, q: free }))}
          />
          {canEdit && bulk.bar}
          {cards.length === 0 ? (
            <EmptyState title="No operations match." action={<a className="link" href={href('operations')}>Clear the filter</a>} />
          ) : (
            cards.map((c) => {
              const set = groupSet(specOf<GroupSpec>(c.object));
              // ticked: every row of the card is ticked, so its header rows take the rows' tint (registry.css).
              const ticked = canEdit && c.ops.length > 0 && c.ops.every((v) => sel.selected.has(v.name));
              const items: MoreItem[] = canGroup ? [
                { key: 'edit', label: 'Edit group', run: () => setGroup(c.object ? { object: c.object } : { name: c.name }) },
                ...(c.object ? [{ key: 'rename', label: 'Rename group', run: () => setRenaming(c.name) }] : []),
              ] : [];
              return (
                <Card key={c.name} className={ticked ? 'rg-list rg-ops rg-ticked' : 'rg-list rg-ops'}>
                  <div className="card-h rg-gh">
                    {canEdit && c.ops.length > 0 && <GroupBox group={c.name} keys={c.ops.map(nameOf)} sel={sel} />}
                    <h2><span className="mono">{c.name}</span></h2>
                    {c.ops.length > 0 && <span className="muted rg-gcount">{howMany(c.ops.length, 'operation')}</span>}
                    {set.length > 0 && (
                      <span className="muted rg-gset">
                        {set.map(([k, value], i) => (
                          <Fragment key={k}>
                            {i > 0 && ' · '}
                            <span className="rg-gm">{SETTING_LABEL[k]} {settingWords(k, value)}</span>
                          </Fragment>
                        ))}
                      </span>
                    )}
                    {!c.object && <span className="faint rg-hint">No group object</span>}
                    <span className="sp" />
                    <MoreMenu label={`More for group ${c.name}`} items={items} />
                  </div>
                  {c.ops.length ? (
                    <DataTable rows={c.ops} columns={cols} rowKey={nameOf} label={`Operations in ${c.name}`}
                      selected={canEdit ? sel.selected : undefined} onSelect={canEdit ? sel.onSelect : undefined}
                      range={canEdit ? { keys: order, anchor: sel.anchor } : undefined} />
                  ) : (
                    <p className="rg-note">No operations in this group yet.</p>
                  )}
                </Card>
              );
            })
          )}
        </div>
      </div>
    );
  }
  return (
    <>
      <SectionHeader
        tab="operations"
        actions={(canGroup || canEdit) && (
          <>
            {canGroup && <Button size="sm" onClick={() => setGroup({})}>New group</Button>}
            {canEdit && <Button size="sm" onClick={() => setCreating(true)}>New operation</Button>}
          </>
        )}
      />
      {body}
      {bulk.drawer}
      {creating && <OperationEditor r={r} onClose={() => setCreating(false)} onSaved={() => r.reload()} />}
      {group && (
        <GroupEditor r={r} {...group} onClose={() => setGroup(null)} onSaved={() => r.reload()} onDeleted={() => r.reload()} />
      )}
      {renaming && (
        <RenameDrawer target={{ kind: 'group', name: renaming }} onClose={() => setRenaming(null)}
          onRenamed={(to, res) => {
            const from = renaming;
            setRenaming(null);
            setDone({ message: `Renamed group \`${from}\` to \`${to}\`.`, result: res, from, to });
            follow(from, to);
          }} />
      )}
    </>
  );
}
