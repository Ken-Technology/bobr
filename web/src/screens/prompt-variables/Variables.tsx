// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// #/prompt-variables: every template variable across the project's prompts, with the prompts that use it,
// whether they leave it optional, its default and its description, from GET /admin/v1/prompt-variables. It is
// built like the trace list: the section header, one toolbar (the All prompts / Variables switch, the search, the
// filters as chips, the columns menu and the row height), then the table in the box it scrolls in, with the
// count at its foot. Label and Tag go to the route, because a row does not say them: the label picks the version
// each prompt is read at, and the tag is a prompt's. So the address is the filter, and the search field writes it
// when it is committed (Enter, or the focus leaving), one request per filter. The plain words are matched on the
// page: a row stays when its variable, a prompt that uses it or a description holds each of them.
// Download CSV saves the rows shown. PromptVariablesCard is the same CSV as a card on Settings > Export.
// A prompt is named as EntityLink names things, in the color of the text around it, but links to the version
// read, which EntityLink cannot.
import { useEffect, useRef, useState } from 'react';
import { api } from '../../api/client';
import { downloadText } from '../../lib/download';
import { NONE } from '../../lib/format';
import { useApi } from '../../lib/useApi';
import { href, navigate } from '../../shell/route';
import { SectionHeader } from '../../shell/SectionHeader';
import { useColumns, useDensity } from '../../ui/columns';
import { ColumnsMenu, LayoutMenu } from '../../ui/ColumnsMenu';
import { type Column, DataTable, type Sort } from '../../ui/DataTable';
import { termOf } from '../../ui/filter';
import { FilterBuilder, type FilterField } from '../../ui/FilterBuilder';
import { Button, Card, CardHeader, Pill } from '../../ui/kit';
import { ListBody } from '../../ui/ListBody';
import { useListFilter } from '../../ui/listFilter';
import { filterRows, fromAddress, readListText, toAddress } from '../../ui/listTools';
import { SearchField } from '../../ui/SearchField';
import { Toolbar } from '../../ui/Toolbar';
import { PromptParts } from '../prompts/PromptParts';
import '../../styles/entity.css';
import {
  defaultOf, descriptionOf, many, optionalWords, type PromptVariableList, type PromptVariableUse, promptHref, requiredIn,
  variablesCsv,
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

// PromptRef is one version of a prompt as a link to it: the name as plain text, as every list names a record, then
// the version in grey.
function PromptRef({ p }: { p: { prompt: string; version: number } }) {
  return <a className="ent" href={promptHref(p)}>{p.prompt} <span className="pv-ver">v{p.version}</span></a>;
}

// A variable's name keeps the code font: it is an identifier a template writes. On a phone the Optional pill sits
// at the right of the name, and the other cells follow with their labels.
const COLUMNS: Column<PromptVariableUse>[] = [
  { key: 'name', header: 'Variable', mono: true, sort: byName, cell: (v) => v.name },
  {
    key: 'required', header: 'Optional', phone: 'end', phoneLabel: false, sort: (a, b) => requiredIn(a) - requiredIn(b),
    // A variable every prompt requires has the faint dash, which a phone card leaves out.
    cell: (v) => {
      const words = optionalWords(v);
      return words ? <Pill tone="neutral">{words}</Pill> : <span className="none pv-req">{NONE}</span>;
    },
  },
  {
    key: 'default',
    header: 'Default',
    phoneLabel: true,
    cell: (v) => {
      const d = defaultOf(v);
      if (d.text !== undefined) return <span className="mono">{d.text}</span>;
      if (d.differs) return <span className="pv-differs" title={d.differs}>Differs</span>;
      return null;
    },
  },
  {
    key: 'prompts',
    header: 'Used by',
    phoneLabel: true,
    cell: (v) =>
      v.prompts.map((p, i) => (
        <span key={p.prompt}>
          {i > 0 && ', '}
          <PromptRef p={p} />
        </span>
      )),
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

export function PromptVariables() {
  const address = useListFilter('prompt-variables', FIELDS);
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

  return (
    <>
      <SectionHeader tab="prompts" actions={action} />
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
      {errors.length > 0 && <div className="pv-top"><Refused errors={errors} /></div>}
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
          <DataTable label="Variables" rows={shown} columns={cols.columns} rowKey={(v) => v.name} sort={sort} onSort={setSort}
            stickyHeader density={density} />
        )}
      </ListBody>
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
          {failed && <p className="ex-err" role="alert">Could not download the prompt variables: {failed}</p>}
        </div>
      </div>
    </Card>
  );
}
