// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// #/prompt-variables: every template variable across the project's prompts, with the prompts that use it,
// whether they leave it optional, its default and its description, from GET /admin/v1/prompt-variables. The search
// sends label: and tag: to the route and keeps the rows whose variable, description or prompt holds the free
// text. Download CSV saves the rows shown. PromptVariablesCard is the same CSV as a card on Settings > Export.
// A prompt is named as EntityLink names things, in the color of the text around it, but links to the version
// read, which EntityLink cannot.
import { type ReactNode, useEffect, useRef, useState } from 'react';
import { api } from '../../api/client';
import { downloadText } from '../../lib/download';
import { NONE } from '../../lib/format';
import { useApi } from '../../lib/useApi';
import { href, navigate } from '../../shell/route';
import { SectionHeader } from '../../shell/SectionHeader';
import { type Column, DataTable, type Sort } from '../../ui/DataTable';
import { FilterBar } from '../../ui/FilterBar';
import { type Facet, filterHref, filtersFrom } from '../../ui/filter';
import { Button, Card, CardHeader, EmptyState, ErrorState, Pill } from '../../ui/kit';
import { PromptParts } from '../prompts/PromptParts';
import '../../styles/entity.css';
import {
  defaultOf, descriptionOf, many, optionalWords, type PromptVariableList, type PromptVariableUse, promptHref, requiredIn,
  variablesCsv,
} from './variables';

const ROUTE = '/admin/v1/prompt-variables';

const FACETS: Facet[] = [
  { key: 'label', label: 'label' },
  { key: 'tag', label: 'tag' },
];

const byName = (a: PromptVariableUse, b: PromptVariableUse) => (a.name < b.name ? -1 : a.name > b.name ? 1 : 0);

// PromptRef is one version of a prompt as a link to it: the name in mono, then the version in the text font and grey,
// as a run's page writes a prompt's version.
function PromptRef({ p }: { p: { prompt: string; version: number } }) {
  return <a className="ent" href={promptHref(p)}><span className="mono">{p.prompt}</span> <span className="pv-ver">v{p.version}</span></a>;
}

const COLUMNS: Column<PromptVariableUse>[] = [
  { key: 'name', header: 'Variable', mono: true, sort: byName, cell: (v) => v.name },
  {
    key: 'required', header: 'Optional', phoneAside: true, sort: (a, b) => requiredIn(a) - requiredIn(b),
    // A variable every prompt requires has the faint dash, which a phone card leaves out.
    cell: (v) => {
      const words = optionalWords(v);
      return words ? <Pill tone="neutral">{words}</Pill> : <span className="none pv-req">{NONE}</span>;
    },
  },
  {
    key: 'default',
    header: 'Default',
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
    cell: (v) =>
      v.prompts.map((p, i) => (
        <span key={p.prompt}>
          {i > 0 && ', '}
          <PromptRef p={p} />
        </span>
      )),
  },
  { key: 'description', header: 'Description', cell: (v) => descriptionOf(v) || <span className="none pv-nodesc">{NONE}</span> },
];

// matches says whether v's name, a description or a prompt's name holds text, case aside.
function matches(v: PromptVariableUse, text: string): boolean {
  const t = text.toLowerCase();
  return [v.name, ...v.prompts.flatMap((p) => [p.prompt, p.description ?? ''])].some((s) => s.toLowerCase().includes(t));
}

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

export function PromptVariables({ query }: { query: URLSearchParams }) {
  const filters = filtersFrom(query, FACETS);
  const q = query.get('q') ?? '';
  // The route filters by label and tag; the free text is matched here.
  const list = useApi<PromptVariableList>(ROUTE, { label: filters.label, tag: filters.tag });
  // While a new search loads, the page shows the last answer.
  const kept = useRef<PromptVariableList | undefined>(undefined);
  const data = list.data ?? kept.current;
  useEffect(() => {
    if (list.data) kept.current = list.data;
  }, [list.data]);
  const [sort, setSort] = useState<Sort>({ key: 'name', dir: 'asc' });

  const all = data?.variables ?? [];
  const shown = q ? all.filter((v) => matches(v, q)) : all;
  const searching = Object.keys(filters).length > 0 || q !== '';
  const prompts = new Set(shown.flatMap((v) => v.prompts.map((p) => p.prompt))).size;

  const download = () => {
    const name = filters.label ? `prompt-variables-${filters.label}.csv` : 'prompt-variables.csv';
    downloadText(name, variablesCsv(inOrder(shown, sort)), 'text/csv');
  };

  let body: ReactNode = null;
  if (list.error) body = <ErrorState error={list.error} onRetry={list.reload} />;
  else if (!data) body = null;
  else if (!all.length && !data.errors.length && !searching) {
    body = (
      <EmptyState title="No prompt uses a variable yet.">
        Variables are the <code className="mono">{'{{name}}'}</code> parts of a template.
      </EmptyState>
    );
  } else {
    body = (
      <div className="scroll">
        <div className="content pr-stack">
          <FilterBar
            facets={FACETS}
            value={filters}
            free={q}
            placeholder="Search variables"
            onChange={(f, free) => navigate(filterHref('prompt-variables', { ...f, q: free }))}
          />
          <Refused errors={data.errors} />
          {shown.length === 0 ? (
            searching ? (
              <EmptyState
                title="No variables match this search."
                action={<a className="link" href={href('prompt-variables')}>Clear the search</a>}
              />
            ) : null
          ) : (
            <Card className="pv-card">
              <DataTable
                label="Variables"
                rows={shown}
                columns={COLUMNS}
                rowKey={(v) => v.name}
                sort={sort}
                onSort={setSort}
                footer={`${many(shown.length, 'variable')} across ${many(prompts, 'prompt')}.`}
              />
            </Card>
          )}
        </div>
      </div>
    );
  }

  // The rows of the last answer, shown while a new label or tag loads, are not the ones the file would be named
  // for, so the download waits for the answer to the search shown.
  const action = !list.error && shown.length > 0 && <Button size="sm" disabled={!list.data} onClick={download}>Download CSV</Button>;

  return (
    <>
      <SectionHeader tab="prompts" actions={action} />
      <PromptParts value="variables" />
      {body}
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
