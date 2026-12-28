// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Every operation, in one table, built as a list page is built (screens/traces/TraceList.tsx is the model):
//   Toolbar      the types as the scope switch, the search, Add filter, Group by, then columns and row height. A
//                project with no operation and no group has nothing to search or group, so it draws none.
//   ListBody     the list's skeleton, error, empty and filtered-empty states, its count and its totals.
//   DataTable    the rows: the status mark first, the name, the model and the vendors as the kit's tags, then the
//                numbers, all of the last 24 hours (opsUse.ts). A row heads each group: its name, a link to the group,
//                how many operations it holds, and what the group sets. Group by heads the rows by the first part of
//                their name, by model or by type instead, or not at all. Thinking and Type start hidden: the columns
//                menu shows them. A phone row has one shape: the name, its flags and the cost; then the model and
//                the vendors; then the calls, the p95 and the error rate, every number after its label
//                (operations.css).
// The filter lives in the address as it always has (group, type, model, q), through useListTools, and beside it the
// sort (order), as the trace list writes its own, and what the rows are grouped by (by). A group has no
// page: the list filtered to it is its page, so when the address names one group a line over the list shows what
// the group sets, with Edit group (GroupEditor) and Rename group (RenameDrawer). A person who may edit operations
// ticks rows, one selection for the list; the bar docked under the list holds the actions (OpsBulk.tsx). New operation
// opens OperationEditor; what a create made opens once the list holds it.
import { Fragment, type ReactNode, useEffect, useMemo, useState } from 'react';
import type { ApiObject, GroupSpec, OperationSpec } from '../../api/types';
import { type BulkResult, howMany } from '../../lib/changeSets';
import { count, duration, money, NONE, percent } from '../../lib/format';
import { lookup } from '../../lib/lookup';
import { useSelection } from '../../lib/selection';
import { type LevelSource, levelShown } from '../../lib/thinking';
import { can, useSession } from '../../session/session';
import { href, navigate } from '../../shell/route';
import { SectionHeader } from '../../shell/SectionHeader';
import { type ListAction, useBulk } from '../../ui/BulkBar';
import { Chip } from '../../ui/Chip';
import { useColumns, useDensity } from '../../ui/columns';
import { ColumnsMenu, LayoutMenu } from '../../ui/ColumnsMenu';
import { type Column, DataTable, type RowGroup, type Sort } from '../../ui/DataTable';
import { EntityLink } from '../../ui/EntityLink';
import { type Filter, filterHref, parseTerm, splitTerms, termOf } from '../../ui/filter';
import { FilterBuilder } from '../../ui/FilterBuilder';
import { Button, Segmented } from '../../ui/kit';
import { ListBody, type ListEmpty } from '../../ui/ListBody';
import { type ListField, useListTools } from '../../ui/listTools';
import { MenuChip } from '../../ui/MenuChip';
import { RenameDrawer } from '../../ui/RenameDrawer';
import { RouteTags } from '../../ui/RouteView';
import { SearchField } from '../../ui/SearchField';
import { dismissApplied, SetApplied } from '../../ui/SetApplied';
import { StatusMark } from '../../ui/StatusIcon';
import { Toolbar } from '../../ui/Toolbar';
import { GroupEditor } from './GroupForm';
import { ModelCard } from './ModelPreview';
import { OperationEditor, TYPE_LABEL } from './OperationForm';
import './operations.css';
import { opsActions } from './OpsBulk';
import { runModel } from './opsThinking';
import { FAILING, health, type OpsUse, type OpUse, RANGE, slow, useOpsUse } from './opsUse';
import {
  byName, editRole, effectiveRoute, levelSource, modelsRun, type OpView, opView, type Registry, served, SETTING_KEYS, specOf,
} from './registry';
import { FROM_LABEL, SETTING_LABEL, settingWords } from './Settings';

export const TYPES: OperationSpec['type'][] = ['chat', 'embedding', 'rerank', 'transcription', 'speech', 'image', 'video', 'ocr', 'evaluation', 'external', 'realtime'];

const sorted = (names: Iterable<string>) => [...new Set(names)].filter(Boolean).sort();
const nameOf = (v: OpView) => v.name;
// What the search's plain words look in, and the rows' word for the count. Both are constants: useListTools
// filters again only when the rows or the filter change.
const textOf = (v: OpView) => v.name;
const NOUN = ['operation', 'operations'] as const;
// Where the empty list sends a person for a first call, as the Traces list does.
const QUICKSTART = 'https://github.com/Ken-Technology/bobr/blob/main/docs/quickstart.md';

// groupSet is what a group sets, in the order the operation page lists settings.
const groupSet = (g: GroupSpec) => SETTING_KEYS.filter((k) => g.settings?.[k] !== undefined).map((k) => [k, g.settings![k]] as const);

// GroupSets says what a group sets, in words, its model a link: "Model small-1 · Eval gate Required". The group's row
// in the table and the group's line over the list say it the same way.
function GroupSets({ r, set }: { r: Pick<Registry, 'models' | 'families'>; set: ReturnType<typeof groupSet> }) {
  return (
    <>
      {set.map(([k, value], i) => (
        <Fragment key={k}>
          {i > 0 && ' · '}
          <span className="rg-gm">{SETTING_LABEL[k]} {k === 'model' ? <ModelTag r={r} name={String(value)} text /> : settingWords(k, value)}</span>
        </Fragment>
      ))}
    </>
  );
}

// withGroup is the list's address with the group filter set to g ('' takes it away) and the rest of it kept.
const withGroup = (query: URLSearchParams, g: string) => filterHref('operations', { ...Object.fromEntries(query), group: g });

// FROM_NOTE says where an operation's model comes from when it is not its own, in the tag's card and tooltip. The
// list has no room for the words beside the tag, and a line under it would make the row two lines high.
const FROM_NOTE: Record<string, string> = {
  group: 'The operation takes this model from its group.',
  project: "The operation takes this model from the project's settings.",
  variant: 'The one variant of the operation sets this model.',
};

// ModelTag is a model setting's value on the list: a model as its tag, which opens its page and shows its card on
// hover (ModelCard: the registry's own, whose numbers are of the last 24 hours as the list's are); a family as its
// tag, to the family's page; a name the registry does not hold as plain mono. text draws it as a link in a sentence,
// with no tag round it. from is where an operation takes the model from when it does not set it itself (a Source):
// the card says so, and a family's tooltip.
export function ModelTag({ r, name, text, from }: { r: Pick<Registry, 'models' | 'families'>; name: string; text?: boolean; from?: string }) {
  const variant = text ? undefined : 'tag';
  const note = from === undefined ? undefined : FROM_NOTE[from];
  if (byName(r.models, name)) return <EntityLink kind="model" name={name} variant={variant} card={<ModelCard r={r} name={name} note={note} />} />;
  if (byName(r.families, name)) return <EntityLink kind="family" name={name} variant={variant} title={note ? `Family ${name}. ${note}` : `Family ${name}`} />;
  return <span className="mono">{name}</span>;
}

// The page orders the rows itself (ordered), so a sortable column needs only a header that is a button.
const noSort = () => 0;

// A number of the last 24 hours that an operation with no call has not: the table's dash on a wide screen, and
// nothing in a phone row, whose last line then ends at the calls.
const noNumber = <span className="none hide-phone">{NONE}</span>;
// headed is a header with its range, in words as every list writes it ("Calls, 24 hours"). A phone's sort line has
// no room for the range, and the footer says it. It is one piece: a right-aligned header's button draws its
// pieces in reverse (the arrow first), which would put the range before the name.
const headed = (name: string) => <span>{name}<span className="hide-phone">, {RANGE}</span></span>;

// The table's columns. The name is text alone: the table makes it the row's link (rowHref) and names a row's
// checkbox after it ("Select support.reply"). phone says where a cell goes in a phone row and phoneLabel whether
// its header shows before it there. levels reads the levels of the model an operation runs, for the thinking cell;
// use is each operation's numbers.
function columns(r: Pick<Registry, 'models' | 'families'>, levels: LevelSource['levels'], use: OpsUse): Column<OpView>[] {
  return [
    {
      // As narrow as its icon, so its header is for a screen reader and the columns menu.
      key: 'status', header: <span className="sr">Status</span>, label: 'Status', icon: true, hideable: false,
      cell: (v) => <StatusMark {...health(use.of(v.name), use.unread)} />,
    },
    { key: 'name', header: 'Name', sort: noSort, hideable: false, cell: (v) => v.name },
    {
      // No header: the columns menu names it Flags. The span is drawn with no flag too, so the cell is not a dash.
      // On a phone they follow the name on its line (operations.css).
      key: 'flags', header: '', label: 'Flags', phone: 'line', phoneLabel: false,
      cell: (v) => (
        <span className="rg-flags">
          {(v.spec.variants?.length ?? 0) > 1 && <Chip size="sm" title="Runs an A/B test">A/B</Chip>}
          {v.spec.sensitive && <Chip size="sm" title="bobr stores no text of this operation's calls">Sensitive</Chip>}
        </span>
      ),
    },
    {
      key: 'model', header: 'Model', phone: 'line', phoneLabel: false,
      cell: (v) => {
        const model = v.settings.model;
        if (!model) return <span className="faint">No model</span>;
        return (
          // The tag alone, so every row is one line high and the columns fit a 1280px window: where a model that is
          // not the operation's own comes from is in the tag's card, and after the tag for a screen reader.
          <span className="rg-model">
            <ModelTag r={r} name={String(model.value)} from={model.source === 'operation' ? undefined : model.source} />
            {model.source !== 'operation' && <span className="sr">{FROM_LABEL[model.source]}</span>}
          </span>
        );
      },
    },
    {
      // The vendors its calls go to, in route order: the live route of the model it runs (a family's current model),
      // narrowed to its own vendor order when it sets one, as the operation's Model card says it. A route stays on
      // one line on a wide screen (registry.css), so a row is one line high; a phone row wraps it. It is the widest
      // column and the one the operation's page says whole, so a window under 1280px, where the list would else
      // scroll sideways beside the sidebar, leaves it out (the kit's Column.from) and keeps every number.
      key: 'vendors', header: 'Vendors', nowrap: true, from: 1280, phone: 'line', phoneLabel: false,
      cell: (v) => {
        const model = v.settings.model;
        const spec = model ? served(r, String(model.value)).spec : undefined;
        if (!spec) return '';
        const { tiers, missing } = effectiveRoute(spec, v.settings.vendors?.value as string[] | undefined);
        if (missing) return <span className="rg-warn"><EntityLink kind="vendor" name={missing} preview={false} /> is not on the route</span>;
        return <RouteTags tiers={tiers} />;
      },
    },
    {
      // The level in words, and when the model in force does not take it as it is, what calls send: the operation
      // page's sentence in the title. An only variant's own model is the one its calls run. Hidden until a person
      // ticks it in the columns menu, as Type is: the list starts on what the calls did.
      key: 'thinking', header: 'Thinking', phone: 'hide', hidden: true,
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
    // The type in the words the operation's page and form say it in.
    { key: 'type', header: 'Type', phone: 'hide', hidden: true, cell: (v) => <span className="muted">{TYPE_LABEL[v.spec.type] ?? v.spec.type}</span> },
    // The numbers are at the right. A count, a rate and a total of money are plain, in digits of one width; the p95
    // is a time, so it is the measure chip with the clock, amber when it is the row's state (slow: the status mark
    // says it too). The first press on a number's header puts the highest first. The first and the last header name
    // the range; the p95 and the error rate between them are of the same calls. A phone row's last line holds the
    // three in this order, each after its label, and the cost ends its first line after its own (operations.css).
    {
      key: 'calls', header: headed('Calls'), label: `Calls, ${RANGE}`, align: 'right', nowrap: true, sort: noSort, sortFirst: 'desc', phone: 'line', phoneLabel: false,
      cell: (v) => {
        const n = use.of(v.name).calls;
        return n === undefined ? null : <span className="rg-n" data-label={`Calls, ${RANGE}`}>{count(n)}</span>;
      },
    },
    {
      key: 'p95', header: 'p95', align: 'right', nowrap: true, sort: noSort, sortFirst: 'desc', phone: 'line', phoneLabel: false,
      cell: (v) => {
        const u = use.of(v.name);
        if (u.p95 === undefined) return noNumber;
        // rg-lab: a phone row says the column's name before the chip, as it does before the two numbers beside it.
        return (
          <span className="rg-lab" data-label="p95">
            <Chip icon="clock" className="rg-p95" tone={slow(u) ? 'warn' : 'neutral'} title={slow(u) ? 'Slow: a p95 of 5 s or more' : undefined}>{duration(u.p95)}</Chip>
          </span>
        );
      },
    },
    {
      key: 'errors', header: 'Error rate', align: 'right', nowrap: true, phone: 'line', phoneLabel: false,
      cell: (v) => {
        const rate = use.of(v.name).errorRate;
        if (rate === undefined) return noNumber;
        // Red says failing, in the number itself: the status mark's words say why, so no tooltip holds it alone.
        return <span className={rate >= FAILING ? 'rg-n dtbl-bad' : 'rg-n'} data-label="Errors">{percent(rate)}</span>;
      },
    },
    {
      key: 'cost', header: headed('Cost'), label: `Cost, ${RANGE}`, align: 'right', nowrap: true, sort: noSort, sortFirst: 'desc', phone: 'end', phoneLabel: false,
      cell: (v) => {
        const usd = use.of(v.name).cost;
        // A plain number, never a chip: a total of money. A phone row says "Cost" before it, at the end of its
        // first line.
        return usd === undefined ? null : <span className="rg-lab" data-label="Cost">{money(usd)}</span>;
      },
    },
  ];
}

// What a sortable column orders by.
const SORT_VALUE: Record<string, (v: OpView, u: OpUse) => string | number | undefined> = {
  name: (v) => v.name, calls: (_v, u) => u.calls, p95: (_v, u) => u.p95, cost: (_v, u) => u.cost,
};

// The sort lives in the address, as the trace list's does, so Back, a reload and a shared link keep it: order names
// the column, with a minus before it for highest first ("-calls"). By name, A first, is how the list opens: it
// writes no order, and an order the list does not know reads as it.
const BY_NAME: Sort = { key: 'name', dir: 'asc' };
function sortOf(order: string | null): Sort {
  if (!order) return BY_NAME;
  const desc = order.startsWith('-');
  const key = desc ? order.slice(1) : order;
  return Object.hasOwn(SORT_VALUE, key) ? { key, dir: desc ? 'desc' : 'asc' } : BY_NAME;
}
const orderOf = (s: Sort) => (s.key === BY_NAME.key && s.dir === BY_NAME.dir ? '' : `${s.dir === 'desc' ? '-' : ''}${s.key}`);
// The address parameters the filter leaves alone when it changes.
const KEEP = ['order', 'by'];

// What the rows are grouped by, the words Group by shows. By group is how the list opens and writes nothing in the
// address; a value the list does not know reads as it.
type By = 'group' | 'prefix' | 'model' | 'type' | 'none';
const BY: { value: By; label: string }[] = [
  { value: 'group', label: 'Group' }, { value: 'prefix', label: 'Prefix' }, { value: 'model', label: 'Model' },
  { value: 'type', label: 'Type' }, { value: 'none', label: 'None' },
];
const byOf = (by: string | null): By => BY.find((b) => b.value === by)?.value ?? 'group';
// keyBy is the row's part in each grouping: '' is none (a name with no dot, an operation with no model). A prefix is
// the name's first part, up to its first dot.
const keyBy: Record<By, (v: OpView) => string> = {
  group: (v) => v.spec.group,
  prefix: (v) => (v.name.includes('.') ? v.name.slice(0, v.name.indexOf('.')) : ''),
  model: (v) => String(v.settings.model?.value ?? ''),
  type: (v) => v.spec.type,
  none: () => '',
};
const NO_KEY: Partial<Record<By, string>> = { prefix: 'No prefix', model: 'No model' };

// typeWord is a type in the switch, without what its label explains in brackets: "Speech (text to speech)" is Speech.
const typeWord = (t: OperationSpec['type']) => (TYPE_LABEL[t] ?? t).replace(/ \(.*\)$/, '');

// isType is the one term the Types switch shows: "type is chat". Another term of the type is a chip of the filter, as
// every term the switch cannot show is, and so is a type no operation has: the switch has no option for it.
const isType = (f: Filter) => f.key === 'type' && f.op === 'eq' && !f.negate && f.values.length === 1;
const compare = (a: string | number, b: string | number) => (a < b ? -1 : a > b ? 1 : 0);

// ordered is the rows as the table draws them: the groups by name (by is what groups them), and inside a group by the
// sorted column, a row with no value last and equal rows by name. A sort never mixes two groups, so each has one row
// over it, and the rows with nothing to group by come last.
function ordered(rows: OpView[], sort: Sort, use: OpsUse, by: (v: OpView) => string): OpView[] {
  const valueOf = lookup(SORT_VALUE, sort.key) ?? SORT_VALUE.name;
  const sign = sort.dir === 'desc' ? -1 : 1;
  return [...rows].sort((a, b) => {
    const [g, h] = [by(a), by(b)];
    if (g !== h) return g === '' ? 1 : h === '' ? -1 : compare(g, h);
    const x = valueOf(a, use.of(a.name));
    const y = valueOf(b, use.of(b.name));
    if (x === undefined || y === undefined) return x === y ? compare(a.name, b.name) : x === undefined ? 1 : -1;
    return sign * compare(x, y) || compare(a.name, b.name);
  });
}

// The footer is plain sentences, as the design writes it: "8 operations in 5 groups", then the rows' calls and cost
// of the last 24 hours, then, only when there are any, the calls that came under other names.
// inGroups is the count's own words when the list shows every operation of the project under its groups: the list
// body's count then reads "8 operations in 5 groups". A list a filter narrowed counts its rows of the whole ("3 of 4
// operations"), which those words would be read into, so totals says its groups instead (withGroups).
function inGroups(rows: OpView[]): [one: string, many: string] {
  const groups = howMany(new Set(rows.map((v) => v.spec.group)).size, 'group');
  return [`${NOUN[0]} in ${groups}`, `${NOUN[1]} in ${groups}`];
}

// totals is the footer's part after the count: how many groups the shown rows are in (withGroups: a narrowed list
// whose rows its groups head), then their calls and their cost of the last 24 hours, each a sentence. A sum some
// row's number is not known for is left out, so the footer never says less than there was.
// every says the rows are every operation of the project. The 24 hours can then hold more than the rows add up to:
// calls under a name the project has no operation for (ingested from an app's own spans, or made before an operation
// was deleted). A model's card counts those too, so a short last sentence says how many: the footer's numbers and a
// card's then agree.
function totals(rows: OpView[], use: OpsUse, withGroups: boolean, every = false): ReactNode {
  const uses = rows.map((v) => use.of(v.name));
  const sum = (of: (u: OpUse) => number | undefined) => uses.reduce<number | undefined>((n, u) => {
    const x = of(u);
    return n === undefined || x === undefined ? undefined : n + x;
  }, 0);
  const calls = sum((u) => u.calls);
  const cost = sum((u) => u.cost);
  const used = [calls !== undefined && howMany(calls, 'call'), cost !== undefined && money(cost)].filter(Boolean).join(' and ');
  const rest = every && use.whole && calls !== undefined && use.whole.calls > calls ? use.whole.calls - calls : 0;
  return [
    withGroups && `${howMany(new Set(rows.map((v) => v.spec.group)).size, 'group')}.`,
    used && `${used} in the last ${RANGE}.`,
    rest > 0 && `${count(rest)} more ${rest === 1 ? 'call' : 'calls'} came under other names.`,
  ].filter(Boolean).join(' ');
}

// GroupRows is the way to one group, under the choices of Group by: every group with how many operations it holds,
// also one with none. Picking one shows the list filtered to it, with the group's line over it.
function GroupRows({ groups, onPick }: { groups: { name: string; ops: number }[]; onPick(name: string): void }) {
  return (
    <>
      <div className="pop-lbl" role="presentation">Show one group</div>
      {groups.map((g) => (
        <button key={g.name} type="button" role="menuitem" className="menu-row" aria-label={`${g.name}, ${howMany(g.ops, 'operation')}`}
          onClick={() => onPick(g.name)}>
          <span className="pop-t">{g.name}</span>
          <span className="rg-gn">{count(g.ops)}</span>
        </button>
      ))}
    </>
  );
}

// GroupLine is the one group the list shows, over the list: its name, what it sets, and its two tools for a person
// who may edit groups. A group only operations name has no object: Edit group then makes one, and there is nothing
// to rename.
function GroupLine({ r, name, object, canGroup, onEdit, onRename }: {
  r: Registry; name: string; object?: ApiObject; canGroup: boolean; onEdit(): void; onRename(): void;
}) {
  const set = groupSet(specOf<GroupSpec>(object));
  return (
    <div className="rg-gline" role="group" aria-label={`Group ${name}`}>
      <h2>{name}</h2>
      {set.length > 0 && <span className="muted rg-gset"><GroupSets r={r} set={set} /></span>}
      {!object && <span className="faint rg-hint">No group object</span>}
      {canGroup && (
        <span className="rg-gacts">
          <Button size="sm" onClick={onEdit}>Edit group</Button>
          {object && <Button size="sm" onClick={onRename}>Rename group</Button>}
        </span>
      )}
    </div>
  );
}

// thenShows is a list action whose drawer, once applied, first calls show: the list shows the column the action
// changed, then hears the answer as it would have. useBulk keeps the action it was given at the click, so the
// drawer drawn here is one component for as long as it is open.
function thenShows<T>(a: ListAction<T>, show: () => void): ListAction<T> {
  const Drawer = a.Drawer;
  return {
    ...a,
    Drawer: (p) => (
      <Drawer {...p} onApplied={(res, message) => {
        show();
        p.onApplied(res, message);
      }} />
    ),
  };
}

export function OperationList({ r, query }: { r: Registry; query: URLSearchParams }) {
  const session = useSession();
  const canGroup = can(session, editRole('group'));
  const canEdit = can(session, editRole('operation'));
  // editing is the group the editor holds: a stored one, a new one an operation already names, or a new one.
  const [editing, setEditing] = useState<{ object?: ApiObject; name?: string } | null>(null);
  // creating: the new operation's editor is open, in group when the list shows one.
  const [creating, setCreating] = useState<{ group?: string } | null>(null);
  // made is what a create just made. It opens once the list holds it, so nothing says it does not exist: a new
  // operation's page, a new group's line. A failed reload opens it too: the page offers Try again.
  const [made, setMade] = useState<{ kind: 'operation' | 'group'; name: string }>();
  const arrived = made !== undefined && (r.error !== undefined || byName(made.kind === 'operation' ? r.operations : r.groups, made.name) !== undefined);
  useEffect(() => {
    if (!arrived || !made) return;
    setMade(undefined);
    navigate(made.kind === 'operation' ? href('operations', made.name) : filterHref('operations', { group: made.name }));
  }, [arrived, made]);
  // renaming is the group the rename drawer renames; done is what the last rename did, for its toast.
  const [renaming, setRenaming] = useState<string | null>(null);
  const [done, setDone] = useState<{ message: string; result: BulkResult; from: string; to: string }>();
  const sort = sortOf(query.get('order'));
  const [density, setDensity] = useDensity('operations');

  const views = r.operations.map((o) => opView(r, o));
  const groupNames = sorted([...r.groups.map((g) => g.name), ...views.map((v) => v.spec.group)]);
  const modelNames = sorted([...r.models.map((m) => m.name), ...views.flatMap((v) => [...modelsRun(v)])]);
  // The fields change only when a group or a model comes or goes, so the filter is not read again on every draw.
  // After a rename the address names the new group before the registry read again holds it (and the old one after
  // an undo): the filter takes both names while the rename's toast is up, so neither is refused as no group.
  const groupsKey = (done ? sorted([...groupNames, done.from, done.to]) : groupNames).join('\n');
  const modelsKey = modelNames.join('\n');
  const fields = useMemo<ListField<OpView>[]>(() => [
    { key: 'group', label: 'Group', values: groupsKey ? groupsKey.split('\n') : [], get: (v) => v.spec.group },
    // The Types switch writes the type, so the builder does not offer it (typed): it only names the chip of a term the
    // switch cannot show.
    { key: 'type', label: 'Type', values: TYPES, words: TYPE_LABEL, typed: true, negatable: true, get: (v) => v.spec.type },
    { key: 'model', label: 'Model', values: modelsKey ? modelsKey.split('\n') : [], get: (v) => [...modelsRun(v)] },
  ], [groupsKey, modelsKey]);
  const tools = useListTools({ path: 'operations', rows: r.loading ? undefined : views, fields, text: textOf, noun: NOUN, keep: KEEP });
  const use = useOpsUse(r.operations);
  const by = byOf(query.get('by'));
  const rows = ordered(tools.rows, sort, use, keyBy[by]);
  // The scope switch: every type the project's operations have, in the order the form lists them. It reads the type off
  // the filter's terms and writes it back first; picking one takes any other term of the type away.
  const types = TYPES.filter((t) => views.some((v) => v.spec.type === t));
  const terms = splitTerms(tools.builder.value);
  const type = terms.map((t) => parseTerm(t)).find((f) => f !== undefined && isType(f))?.values[0] ?? '';
  const setType = (t: string) => tools.builder.onChange(
    [t ? termOf({ key: 'type', op: 'eq', values: [t] }) : '', ...terms.filter((term) => parseTerm(term)?.key !== 'type')].filter(Boolean).join(' '),
  );

  // shown is the one group the list shows: the group of the address, when the registry or an operation names it.
  const asked = query.get('group') ?? undefined;
  const shown = asked !== undefined && groupNames.includes(asked) ? asked : undefined;
  const shownObject = byName(r.groups, shown);
  const inGroup = (g: string) => views.filter((v) => v.spec.group === g).length;
  // A group that holds no operation is an empty list of its own, not a filter that matches nothing.
  const emptyGroup = shown !== undefined && inGroup(shown) === 0;
  // none: the project has no operation, and the empty state says so whatever filter the address holds. bare: it has no
  // group either. There is nothing to search, filter or group, so no toolbar is drawn.
  const none = !r.loading && r.error === undefined && views.length === 0;
  const bare = none && groupNames.length === 0;
  // A group's row: its name, which opens the list on that group alone (where its Edit group and Rename group are)
  // with the rest of the filter kept, how many of its operations the list shows, and what the group sets, as the
  // group's line says it. Grouped by something else the row names that: a model as its tag, a type or a prefix as
  // text. The count has its noun, so the kit's bare number is not used.
  const bandOf = (g: string): RowGroup => {
    const set = by === 'group' ? groupSet(specOf<GroupSpec>(byName(r.groups, g))) : [];
    const label = (
      <span className="rg-band">
        {by === 'group' ? <a className="ent rg-band-n" href={withGroup(query, g)}>{g}</a>
          : <span className="rg-band-n">{by === 'model' && g ? <ModelTag r={r} name={g} /> : by === 'type' ? TYPE_LABEL[g as OperationSpec['type']] ?? g : g || NO_KEY[by]}</span>}
        <span className="rg-band-c">{howMany(rows.filter((v) => keyBy[by](v) === g).length, 'operation')}</span>
        {set.length > 0 && <span className="rg-band-set"><GroupSets r={r} set={set} /></span>}
      </span>
    );
    // A row with nothing to group by has a group of its own: the kit draws none for ''.
    return { key: g || '(none)', label };
  };
  const bands = new Map((by === 'group' ? groupNames : sorted(rows.map(keyBy[by])).concat(rows.some((v) => !keyBy[by](v)) ? [''] : [])).map((g) => [g, bandOf(g)] as const));
  // The line over the list names the one group it shows, so its rows need no group row; and None draws none.
  const banded = by !== 'none' && !(by === 'group' && shown !== undefined);
  // The footer counts groups only while the rows are headed by them (or by nothing), so no two counts of "groups"
  // disagree, and not when the list shows one group: its line names it. everyOp: no filter narrowed the list.
  const countsGroups = shown === undefined && (by === 'group' || by === 'none');
  const everyOp = rows.length === r.operations.length;

  // One selection for the list, scoped by the filter: a new filter starts from nothing, and a row the filter
  // hides or a reload drops leaves it.
  const sel = useSelection(tools.scope, rows.map(nameOf));
  const cols = useColumns('operations', columns(r, levelSource(r).levels, use));
  // Set thinking changes a column that starts hidden: once it is applied the column is shown, as if ticked in the
  // columns menu, so the result is on the page. A column already shown is left alone.
  const showThinking = () => {
    if (cols.menu.hidden.has('thinking')) cols.menu.onToggle('thinking');
  };
  const bulk = useBulk({
    noun: 'operations', actions: opsActions(r).map((a) => (a.key === 'thinking' ? thenShows(a, showThinking) : a)),
    picked: rows.filter((v) => sel.selected.has(v.name)), onClear: sel.clear, reload: r.reload, dock: 'foot',
  });
  // useBulk takes its own last answer away as the next action's drawer opens. The rename's toast is this page's
  // own: a bulk drawer that opens, or the next rename, takes it away the same way.
  const drawerOpen = bulk.drawer !== null;
  useEffect(() => {
    if (drawerOpen && done) dismissApplied(done.result);
  }, [drawerOpen, done]);
  // follow reads the registry again after group from became to, by a rename or its undo. The list shows from, so
  // its address follows the group to to, keeping the rest of the filter.
  const follow = (from: string, to: string) => {
    r.reload();
    if (asked === from) navigate(withGroup(query, to));
  };

  const empty: ListEmpty = emptyGroup ? {
    icon: 'layers', title: 'No operations in this group yet',
    body: canEdit ? 'An operation added here takes what the group sets.' : 'A person with the change role adds one with New operation.',
    // Named after its group. Filled: the header's New operation would open the same form on the same group, so an
    // empty group draws it here alone, as the Traces list keeps its one button in its empty state.
    action: canEdit ? <Button variant="primary" icon="plus" aria-label={`New operation in ${shown}`} onClick={() => setCreating({ group: shown })}>New operation</Button> : undefined,
  } : {
    icon: 'ops', title: 'No operations yet',
    body: canEdit
      ? 'The gateway registers an operation on its first call. Add one yourself to set its model first.'
      : 'The gateway registers an operation on its first call, or a person with the change role adds one.',
    action: canEdit ? <Button variant="primary" icon="plus" onClick={() => setCreating({})}>New operation</Button> : undefined,
    link: { label: 'Read the quickstart', href: QUICKSTART, newTab: true },
  };

  return (
    <>
      <SectionHeader
        tab="operations"
        counts={{ operations: r.loading || r.error !== undefined ? undefined : views.length }}
        actions={(canGroup || canEdit) && (
          <>
            {canGroup && <Button size="sm" onClick={() => setEditing({})}>New group</Button>}
            {/* An empty list holds the button itself, so the header does not offer it a second time. */}
            {canEdit && !emptyGroup && !none && <Button size="sm" variant="primary" icon="plus" onClick={() => setCreating({ group: shown })}>New operation</Button>}
          </>
        )}
      />
      {!bare && (
        <Toolbar label="Operations" filters={types.some((t) => t === type) ? 1 : 0} onClear={tools.clear} end={<><ColumnsMenu {...cols.menu} /><LayoutMenu density={density} onDensity={setDensity} /></>}>
          {types.length > 0 && (
            <Segmented label="Types" value={type} onChange={setType}
              options={[
                { value: '', label: 'All', count: views.length },
                ...types.map((t) => ({ value: t as string, label: typeWord(t), title: TYPE_LABEL[t], count: views.filter((v) => v.spec.type === t).length })),
              ]} />
          )}
          <SearchField {...tools.search} placeholder="Search operations" help />
          <FilterBuilder {...tools.builder} inSearch={(f) => isType(f) && types.some((t) => t === f.values[0])} />
          <MenuChip<By> label="Group by" icon="layers" value={by} options={BY}
            onChange={(b) => navigate(filterHref('operations', { ...Object.fromEntries(query), by: b === 'group' ? '' : b }))}
            below={groupNames.length > 0 && ((close: () => void) => (
              <GroupRows groups={groupNames.map((g) => ({ name: g, ops: inGroup(g) }))}
                onPick={(g) => {
                  close();
                  navigate(withGroup(query, g));
                }} />
            ))} />
        </Toolbar>
      )}
      {shown !== undefined && (
        <GroupLine r={r} name={shown} object={shownObject} canGroup={canGroup}
          onEdit={() => setEditing(shownObject ? { object: shownObject } : { name: shown })}
          onRename={() => {
            if (done) dismissApplied(done.result);
            setRenaming(shown);
          }} />
      )}
      <ListBody label="Operations" density={density} loading={r.loading} error={r.error} onRetry={r.reload}
        {...tools.body} noun={everyOp && countsGroups ? inGroups(rows) : tools.body.noun} filtered={tools.filtered && !emptyGroup && !none} empty={empty}
        footer={totals(rows, use, countsGroups && !everyOp, everyOp)}>
        <DataTable label="Operations" rows={rows} columns={cols.columns} rowKey={nameOf} stickyHeader density={density}
          // Each grouping keeps its own folds. A group with no operation has its row while no filter hides rows.
          groupBy={banded ? (v) => bands.get(keyBy[by](v)) ?? '' : undefined} groupFold={by === 'group' ? 'operations' : `operations-${by}`}
          groups={banded && by === 'group' && !tools.filtered ? [...bands.values()] : undefined}
          serverSort sort={sort} onSort={(s) => navigate(filterHref('operations', { ...Object.fromEntries(query), order: orderOf(s) }))}
          rowHref={(v) => href('operations', v.name)}
          selected={canEdit ? sel.selected : undefined} onSelect={canEdit ? sel.onSelect : undefined} />
      </ListBody>
      {/* The bar of the ticked rows is docked under the list (dock "foot"): a toast that waits is lifted over it. */}
      {canEdit && bulk.bar}
      {canEdit && bulk.banner}
      {done && (
        <SetApplied message={done.message} result={done.result} onClose={() => setDone(undefined)}
          onUndone={() => follow(done.to, done.from)} />
      )}
      {bulk.drawer}
      {creating && (
        <OperationEditor r={r} group={creating.group} onClose={() => setCreating(null)}
          onSaved={(saved) => {
            r.reload();
            setMade({ kind: 'operation', name: saved.name });
          }} />
      )}
      {editing && (
        <GroupEditor r={r} {...editing} onClose={() => setEditing(null)}
          onSaved={(saved) => {
            r.reload();
            // A group made from nothing is shown; one made for a name the list already shows is on screen.
            if (!editing.object && !editing.name) setMade({ kind: 'group', name: saved.name });
          }}
          onDeleted={() => {
            r.reload();
            // The list showed the group that is gone: it goes back to every group, the rest of the filter kept.
            if (asked !== undefined && asked === editing.object?.name) navigate(withGroup(query, ''));
          }} />
      )}
      {renaming && (
        <RenameDrawer target={{ kind: 'group', name: renaming }} onClose={() => setRenaming(null)}
          onRenamed={(to, res) => {
            const from = renaming;
            setRenaming(null);
            setDone({ message: `Renamed the group \`${from}\` to \`${to}\`.`, result: res, from, to });
            follow(from, to);
          }} />
      )}
    </>
  );
}
