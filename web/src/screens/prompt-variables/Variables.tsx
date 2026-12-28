// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// #/prompt-variables: every template variable across the project's prompts, with whether the prompts that use
// it require it, its default, those prompts and its description, from GET /admin/v1/prompt-variables. It is
// built like the trace list: the section header, one toolbar (the All prompts / Variables switch, the search, the
// filters as chips, the columns menu and the row height), then the table in the box it scrolls in, with the
// count at its foot. Label and Tag go to the route, because a row does not say them: the label picks the version
// each prompt is read at, and the tag is a prompt's. So the address is the filter, and the search field writes it
// when it is committed (Enter, or the focus leaving), one request per filter. The plain words are matched on the
// page: a row stays when its variable, a prompt that uses it or a description holds each of them.
// Download CSV saves the rows shown. PromptVariablesCard is the same CSV as a card on Settings > Export.
// A prompt is the outlined tag EntityLink draws for one, but it names the version read and links to it, which
// EntityLink cannot.
// A variable is read, not worked on, so a row opens beside the list, as a trace does: #/prompt-variables/<name>
// is the list with that variable's peek, which says for each prompt whether it requires the variable, its default
// and its description. That is where a default that differs is spelled out: the cell says "Differs" and nothing
// waits on a hover. J and K walk the rows as the table orders them.
import { createContext, useContext, useEffect, useMemo, useRef, useState } from 'react';
import { api } from '../../api/client';
import { downloadText } from '../../lib/download';
import { count, NONE } from '../../lib/format';
import { useApi } from '../../lib/useApi';
import { href, navigate, replaceHash, useRoute } from '../../shell/route';
import { SectionHeader } from '../../shell/SectionHeader';
import { Chip } from '../../ui/Chip';
import { useColumns, useDensity } from '../../ui/columns';
import { ColumnsMenu, LayoutMenu } from '../../ui/ColumnsMenu';
import { type Column, DataTable, type Sort } from '../../ui/DataTable';
import { termOf } from '../../ui/filter';
import { FilterBuilder, type FilterField } from '../../ui/FilterBuilder';
import { Button, Card, CardHeader, EmptyState, Icon } from '../../ui/kit';
import { ListBody } from '../../ui/ListBody';
import { useListFilter } from '../../ui/listFilter';
import { filterRows, fromAddress, readListText, toAddress } from '../../ui/listTools';
import { Peek, PeekLayout } from '../../ui/Peek';
import { SearchField } from '../../ui/SearchField';
import { Toolbar } from '../../ui/Toolbar';
import { KeyValues } from '../../ui/ValueRows';
import { PromptParts } from '../prompts/PromptParts';
import {
  defaultOf, descriptionOf, many, needWords, optionalWords, type PromptVariableList, type PromptVariableUse, promptHref, promptText,
  requiredIn, variablesCsv,
} from './variables';

const ROUTE = '/admin/v1/prompt-variables';

// What the route filters by: one exact value each, under its key in the address.
const FIELDS: FilterField[] = [
  { key: 'label', label: 'Label' },
  { key: 'tag', label: 'Tag' },
];
// The address holds one value per field: a term it cannot hold is refused with this.
const ONE_VALUE = 'Label and Tag each take one value, as in label:production.';

// varText is what the plain words search: the variable, the prompts that use it and their descriptions.
const varText = (v: PromptVariableUse) => [v.name, ...v.prompts.flatMap((p) => [p.prompt, p.description])];

const byName = (a: PromptVariableUse, b: PromptVariableUse) => (a.name < b.name ? -1 : a.name > b.name ? 1 : 0);

// PromptRef is one version of a prompt as a link to it: the prompt's tag, with the version in grey after the name.
function PromptRef({ p }: { p: { prompt: string; version: number } }) {
  return <Chip icon="prompt" outline href={promptHref(p)}>{p.prompt} <span className="mono pv-ver">v{p.version}</span></Chip>;
}

// Room is how many prompts a row's Used by cell names before it counts the rest, and where the count leads: two
// in the list, one beside an open peek, which leaves the cell half the room. A row is then one line whatever uses
// its variable, and the variable's peek lists every prompt.
const Room = createContext<{ shown: number; more: (name: string) => string }>({ shown: 2, more: (name) => href('prompt-variables', name) });

function UsedBy({ v }: { v: PromptVariableUse }) {
  const { shown, more } = useContext(Room);
  const rest = v.prompts.slice(shown).map(promptText);
  return (
    <span className="pr-used">
      {v.prompts.slice(0, shown).map((p) => <PromptRef key={p.prompt} p={p} />)}
      {rest.length > 0 && (
        <Chip href={more(v.name)} title={rest.join(', ')} aria-label={`${rest.length} more: ${rest.join(', ')}. Open ${v.name}`}>+{rest.length}</Chip>
      )}
    </span>
  );
}

// A variable's name keeps the code font: it is an identifier a template writes. The columns start as the prompt's
// page's and the editor's do: the name, Required, Default. On a phone Required or Optional sits at the right of the
// name, on every card, and the other cells follow with their labels.
const COLUMNS: Column<PromptVariableUse>[] = [
  { key: 'name', header: 'Variable', mono: true, sort: byName, cell: (v) => v.name },
  {
    key: 'required', header: 'Required', phone: 'end', phoneLabel: false, keep: true, sort: (a, b) => requiredIn(a) - requiredIn(b),
    // Plain words, Optional the quieter: a variable every prompt requires says Required, as the prompt's page does.
    cell: (v) => (requiredIn(v) === v.prompts.length ? <span>{needWords(v)}</span> : <span className="muted">{needWords(v)}</span>),
  },
  {
    key: 'default',
    header: 'Default',
    phoneLabel: true,
    cell: (v) => {
      const d = defaultOf(v);
      if (d.text !== undefined) return d.text;
      // Each prompt's own default is in the variable's peek, a press on the row away: no tooltip holds it.
      if (d.differs) return 'Differs';
      return null;
    },
  },
  {
    key: 'prompts',
    header: 'Used by',
    phoneLabel: true,
    keep: true, // beside an open peek the list keeps the name, Required or Optional and the prompts
    cell: (v) => <UsedBy v={v} />,
  },
  { key: 'description', header: 'Description', phoneLabel: true, cell: (v) => descriptionOf(v) || <span className="none pv-nodesc">{NONE}</span> },
];

// inOrder is vars as the table orders them by sort, so the CSV has the table's order.
function inOrder(vars: PromptVariableUse[], sort: Sort): PromptVariableUse[] {
  const by = COLUMNS.find((c) => c.key === sort.key)?.sort;
  if (!by) return vars;
  const sign = sort.dir === 'desc' ? -1 : 1;
  return [...vars].sort((a, b) => sign * by(a, b));
}

// Refused lists the prompt versions whose variables do not merge, so that bobr refuses calls to them.
function Refused({ errors }: { errors: PromptVariableList['errors'] }) {
  if (!errors.length) return null;
  return (
    <div className="pv-errs" role="note">
      <p>bobr cannot read the variables of {many(errors.length, 'prompt')}, so calls to {errors.length === 1 ? 'it' : 'them'} are refused:</p>
      <ul>
        {errors.map((e) => (
          <li key={`${e.prompt}@${e.version}`}>
            <PromptRef p={e} />: {e.message}
          </li>
        ))}
      </ul>
    </div>
  );
}

// VariablePeek is one variable beside the list: every prompt that uses it, at the version read, with what that
// prompt says of it. v is undefined for a name the rows shown do not hold (another label, a filter, a typo).
function VariablePeek({ name, v, loaded, position, onPrev, onNext, onClose }: {
  name: string; v?: PromptVariableUse; loaded: boolean; position?: string; onPrev?(): void; onNext?(): void; onClose(): void;
}) {
  const words = v && optionalWords(v);
  return (
    <Peek title={<span className="mono">{name}</span>} position={position} onPrev={onPrev} onNext={onNext} onClose={onClose}
      meta={v && <span>{many(v.prompts.length, 'prompt')}{words ? `, ${words}` : v.prompts.length === 1 ? ', required' : ', required in each'}</span>}>
      {!v ? (loaded && (
        <EmptyState gone className="sm" icon="prompt" title={`No variable named ${name} here`}
          action={<Button size="sm" href={href('prompt-variables')}>All variables</Button>}>
          No prompt in this list uses it. Another label or tag may read versions that do.
        </EmptyState>
      )) : (
        <ul className="pv-uses" aria-label={`Prompts that use ${name}`}>
          {v.prompts.map((p) => (
            <li key={p.prompt}>
              <div><PromptRef p={p} /></div>
              <KeyValues plain rows={[
                ['Required', p.required ? 'Yes' : 'No, optional'],
                ['Default', p.default || <span className="none">{NONE}</span>],
                ['Description', p.description || <span className="none">{NONE}</span>],
              ]} />
            </li>
          ))}
        </ul>
      )}
    </Peek>
  );
}

export function PromptVariables({ open }: { open?: string } = {}) {
  // The filter's own address holds the open variable, so a filter changed beside a peek keeps the peek.
  const address = useListFilter(open ? href('prompt-variables', open).slice(2) : 'prompt-variables', FIELDS);
  const { query } = useRoute();
  const { filters, q } = address;
  // The route filters by label and tag, which a row does not hold; the plain words are matched here.
  const list = useApi<PromptVariableList>(ROUTE, { label: filters.label, tag: filters.tag });
  // While a new label or tag loads, the page shows the last answer.
  const kept = useRef<PromptVariableList | undefined>(undefined);
  const data = list.data ?? kept.current;
  useEffect(() => {
    if (list.data) kept.current = list.data;
  }, [list.data]);
  const [sort, setSort] = useState<Sort>({ key: 'name', dir: 'asc' });
  const [density, setDensity] = useDensity('prompt-variables');
  const cols = useColumns('prompt-variables', COLUMNS);

  // The search field keeps its text until it is committed (Enter, or the focus leaving): the address is the
  // filter, and the route is asked once per filter. It follows the address when that changes under it.
  const [typed, setTyped] = useState(q);
  const [seen, setSeen] = useState(q);
  const [refused, setRefused] = useState<string>();
  if (seen !== q) {
    setSeen(q);
    setTyped(q);
    setRefused(undefined);
  }
  const commit = (text: string) => {
    const read = readListText(text, FIELDS);
    const next = toAddress(read.terms.map(termOf).join(' '), '', FIELDS);
    // The address holds one exact value per field: a term it cannot hold (left out with a minus, two values) is refused.
    if (read.errors.length || next.q) {
      setRefused(read.errors.join(' ') || ONE_VALUE);
      return;
    }
    setRefused(undefined);
    setTyped(read.search);
    address.onChange({ ...filters, ...next.filters }, read.search);
  };

  const all: PromptVariableUse[] = list.error ? [] : data?.variables ?? [];
  const shown = filterRows(all, { terms: [], words: readListText(q, FIELDS).words }, [], varText);
  const prompts = new Set(shown.flatMap((v) => v.prompts.map((p) => p.prompt))).size;
  const across = `across ${many(prompts, 'prompt')}`;
  const errors: PromptVariableList['errors'] = list.error ? [] : data?.errors ?? [];

  const download = () => {
    const name = filters.label ? `prompt-variables-${filters.label}.csv` : 'prompt-variables.csv';
    downloadText(name, variablesCsv(inOrder(shown, sort)), 'text/csv');
  };
  // The rows of the last answer, shown while a new label or tag loads, are not the ones the file would be named
  // for, so the download waits for the answer to the filter shown.
  const action = !list.error && shown.length > 0 && <Button size="sm" disabled={!list.data} onClick={download}>Download CSV</Button>;

  // to is the list's address with the filter it has, and name's peek open on it.
  const to = (name?: string) => {
    const at = query.toString();
    return (name === undefined ? href('prompt-variables') : href('prompt-variables', name)) + (at ? `?${at}` : '');
  };
  // What a row's Used by cell has room for, and where its count leads: the variable's peek, on the filter shown.
  const search = query.toString();
  const narrow = open !== undefined;
  const room = useMemo(() => ({
    shown: narrow ? 1 : 2,
    more: (name: string) => href('prompt-variables', name) + (search ? `?${search}` : ''),
  }), [narrow, search]);
  // Previous and Next walk the rows as the table draws them, in place of the address; a name the table does not
  // list has neither.
  const ordered = inOrder(shown, sort);
  const at = open === undefined ? -1 : ordered.findIndex((v) => v.name === open);
  const step = (i: number) => (at >= 0 && ordered[i] ? () => replaceHash(to(ordered[i].name)) : undefined);

  const toolbar = (
    <Toolbar label="Variables" end={<><ColumnsMenu {...cols.menu} /><LayoutMenu density={density} onDensity={setDensity} /></>}>
      <PromptParts value="variables" />
      <SearchField value={typed} onChange={(t) => { setTyped(t); setRefused(undefined); }} onCommit={commit} error={refused}
        placeholder="Search variables" help />
      <FilterBuilder fields={FIELDS} value={fromAddress(filters, '', FIELDS)}
        onChange={(terms) => {
          const next = toAddress(terms, q, FIELDS);
          address.onChange(next.filters, next.q);
        }} />
    </Toolbar>
  );

  return (
    <>
      <SectionHeader tab="prompts" actions={action} />
      <PeekLayout toolbar={toolbar} peek={open === undefined || list.error ? undefined : (
        <VariablePeek name={open} v={ordered[at]} loaded={list.data !== undefined}
          position={at >= 0 ? `${count(at + 1)} of ${count(ordered.length)}` : undefined}
          onPrev={step(at - 1)} onNext={step(at + 1)} onClose={() => navigate(to())} />
      )}>
        {errors.length > 0 && <div className="pv-top pk-hide"><Refused errors={errors} /></div>}
        {/* With prompts bobr cannot read, the note above is what the page says: "no prompt uses a variable" would be wrong, so no empty state. */}
        <ListBody label="Variables" density={density} loading={!data && !list.error} error={list.error} onRetry={list.reload}
          count={shown.length} total={all.length} noun={[`variable ${across}`, `variables ${across}`]}
          filtered={address.filtering} onClear={() => navigate(address.clear)}
          empty={errors.length ? undefined : {
            icon: 'prompt', title: 'No prompt uses a variable yet',
            body: <>Variables are the <code className="mono">{'{{name}}'}</code> parts of a template.</>,
            action: <Button href={href('prompts')}>All prompts</Button>,
          }}>
          {shown.length > 0 && (
            <Room.Provider value={room}>
              <DataTable label="Variables" rows={shown} columns={cols.columns} rowKey={(v) => v.name} sort={sort} onSort={setSort}
                stickyHeader density={density}
                onRowClick={(v) => navigate(to(v.name))} rowHref={(v) => to(v.name)} activeKey={open} />
            </Room.Provider>
          )}
        </ListBody>
      </PeekLayout>
    </>
  );
}

// PromptVariablesCard is Settings > Export's card for the variables: it reads every variable, with no filter,
// and saves them as the CSV the Variables page writes.
export function PromptVariablesCard() {
  const [busy, setBusy] = useState(false);
  const [failed, setFailed] = useState<string>();

  const download = () => {
    setBusy(true);
    setFailed(undefined);
    api.get<PromptVariableList>(ROUTE)
      .then(
        (list) => downloadText('prompt-variables.csv', variablesCsv(list.variables), 'text/csv'),
        (e: unknown) => setFailed(e instanceof Error ? e.message : String(e)),
      )
      .finally(() => setBusy(false));
  };

  return (
    <Card>
      <CardHeader title="Prompt variables" />
      <div className="ex-body">
        <p className="ex-lead">Every template variable across prompts, one line per variable and prompt, as CSV.</p>
        <div className="ex-act">
          <Button disabled={busy} onClick={download}>{busy ? 'Downloading...' : 'Download prompt variables'}</Button>
          {/* The kit's failing note, as the registry's card beside it says a failed download. */}
          {failed && <p className="note fail ex-failed" role="alert"><Icon name="x-circle" size={14} /><span><b>Could not download the prompt variables:</b> {failed}</span></p>}
        </div>
      </div>
    </Card>
  );
}
