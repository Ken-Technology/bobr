// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// #/prompts/<name>: one prompt's versions, a diff of any two, its labels and what uses it. The
// hash query holds the tab, the version shown (default the newest) and the diff's from and to. A prompt is
// worked on (edited, tried, its labels moved), so a row of the list opens this page and no peek. Its tables are
// the kit's (DataTable), its chat messages the kit's cards, and its two dialogs the kit's sheet (Move a label)
// and confirm dialog (Remove a label).
import { useState } from 'react';
import { api, ApiError } from '../../api/client';
import { howMany } from '../../lib/changeSets';
import { ago, duration, money, NONE, percent } from '../../lib/format';
import { useApi } from '../../lib/useApi';
import { can, useSession } from '../../session/session';
import { href } from '../../shell/route';
import { findScreen } from '../../shell/screens';
import { Chip } from '../../ui/Chip';
import { type Column, DataTable } from '../../ui/DataTable';
import { ConfirmDialog } from '../../ui/form';
import { Button, Card, CardHeader, EmptyState, ErrorState, PageHeader, Pill, Tabs } from '../../ui/kit';
import { MessageCard } from '../../ui/MessageCard';
import { StatusMark } from '../../ui/StatusIcon';
import { toast } from '../../ui/Toast';
import { WhereUsed } from '../../ui/WhereUsed';
import { Bound } from './Bound';
import { DiffTab } from './Diff';
import { Promote } from './Promote';
import { CodeEditor } from './shared/CodeEditor';
import { reasonProblem } from './shared/reason';
import { declaredOrInferred, needWord } from './shared/template';
import type {
  LabelRemove, PromptExample, PromptStats, PromptVariable, PromptVersion, PromptVersionEntry, PromptVersions, PromptVersionStats, Summaries,
} from './shared/types';

type Tab = 'versions' | 'diff' | 'labels' | 'bindings';
const TABS: { value: Tab; label: string }[] = [
  { value: 'versions', label: 'Versions' }, { value: 'diff', label: 'Diff' }, { value: 'labels', label: 'Labels' }, { value: 'bindings', label: 'Used by' },
];

const messageOf = (e: unknown) => (e instanceof ApiError ? e.message : 'Something went wrong.');
const is404 = (e: unknown) => e instanceof ApiError && e.status === 404;

// detailHref is the link to a prompt's detail with query, leaving out empty values.
export function detailHref(name: string, query: Record<string, string | number | undefined> = {}): string {
  const q = new URLSearchParams();
  for (const [k, v] of Object.entries(query)) if (v !== undefined && v !== '') q.set(k, String(v));
  const s = q.toString();
  return href('prompts', name) + (s ? `?${s}` : '');
}

// labelNames are a prompt's labels in the order they are drawn in: production first, then by name.
export const labelNames = (labels: Record<string, number>): string[] =>
  Object.keys(labels).sort((a, b) => (a === 'production' ? -1 : b === 'production' ? 1 : a.localeCompare(b)));

// LabelPills are a prompt's labels as chips, production first: "production v1". A label is a name, not a state:
// production is the filled grey chip and the others are outlined, and none is green, which says running or passing.
export function LabelPills({ labels }: { labels: Record<string, number> }) {
  return labelNames(labels).map((l) => <Pill key={l} tone={l === 'production' ? 'neutral' : 'outline'} className="mono">{`${l} v${labels[l]}`}</Pill>);
}

export { bindingText } from './Bound';

// perCall is f of a version's stats, or the dash every table shows for no value when it had no calls.
export const perCall = (s: PromptVersionStats | undefined, f: (s: PromptVersionStats) => string) => (s && s.calls > 0 ? f(s) : NONE);

function VersionList({ name, selected }: { name: string; selected?: number }) {
  const path = `/admin/v1/prompts/${encodeURIComponent(name)}/versions`;
  const first = useApi<PromptVersions>(path);
  const [older, setOlder] = useState<PromptVersionEntry[]>([]);
  const [more, setMore] = useState<{ busy?: boolean; error?: unknown }>({});
  if (first.error) return <ErrorState error={first.error} onRetry={first.reload} />;
  if (!first.data) return null;
  const all = [...first.data.versions, ...older];
  const last = all.at(-1)?.version ?? 1;
  const loadMore = async () => {
    setMore({ busy: true });
    try {
      const page = await api.get<PromptVersions>(path, { before: last });
      setOlder((o) => [...o, ...page.versions]);
      setMore({});
    } catch (error) {
      setMore({ error });
    }
  };
  return (
    <section className="pr-vlist" aria-label="Versions">
      {all.map((v) => {
        const body = (
          <>
            <span className="pr-vh">
              <span className="mono pr-vn">v{v.version}</span>
              <LabelPills labels={Object.fromEntries(v.labels.map((l) => [l, v.version]))} />
              {v.deleted && <StatusMark tone="off" word="Deleted" size={14} />}
              <span className="sp" />
              <span className="muted">{ago(v.created_at)}</span>
            </span>
            <span className="pr-vr">{v.reason}</span>
            <span className="muted pr-va">{v.actor}{v.on_behalf_of && ` for ${v.on_behalf_of}`}</span>
          </>
        );
        return v.deleted ? (
          <div key={v.version} className="pr-ver del">{body}</div>
        ) : (
          <a key={v.version} className={v.version === selected ? 'pr-ver on' : 'pr-ver'} aria-current={v.version === selected ? 'true' : undefined} href={detailHref(name, { version: v.version })}>
            {body}
          </a>
        );
      })}
      {last > 1 && (
        <div className="pr-more">
          <Button size="sm" disabled={more.busy} onClick={() => void loadMore()}>Load more</Button>
          {more.error !== undefined && <span className="pr-err">{messageOf(more.error)}</span>}
        </div>
      )}
    </section>
  );
}

// A version's variables and examples are the kit's table: on a phone each row is its name, then the other cells
// under it with their headers, so nothing is squeezed to a word a line. The variables' columns are the editor's, in
// its order (the name, Required, Default, Description), and the word is the one the editor's switch says
// (needWord): Optional is the quieter of the two.
const VARIABLE_COLUMNS: Column<PromptVariable>[] = [
  { key: 'name', header: 'Variable', mono: true, cell: (x) => x.name },
  {
    key: 'required', header: 'Required', phone: 'end', phoneLabel: false,
    cell: (x) => (x.required === false ? <span className="muted">{needWord(x)}</span> : <span>{needWord(x)}</span>),
  },
  { key: 'default', header: 'Default', phoneLabel: true, cell: (x) => x.default || null },
  { key: 'description', header: 'Description', phoneLabel: true, cell: (x) => x.description ?? null },
];
const EXAMPLE_COLUMNS: Column<PromptExample>[] = [
  { key: 'name', header: 'Example', cell: (x) => x.name },
  {
    key: 'variables', header: 'Variables', phoneLabel: false,
    cell: (x) => {
      const text = Object.entries(x.variables).map(([k, val]) => `${k}: ${val}`).join(', ');
      return text || null;
    },
  },
];
const byName = (x: { name: string }) => x.name;

function VersionView({ v, stats, onPromote }: { v: PromptVersion; stats?: PromptVersionStats; onPromote?: () => void }) {
  const spec = v.spec;
  const vars = declaredOrInferred(spec);
  const examples = spec.examples ?? [];
  return (
    <Card className="pr-view">
      <CardHeader title={<span className="mono">v{v.version}</span>}>
        <LabelPills labels={Object.fromEntries(v.labels.map((l) => [l, v.version]))} />
        {onPromote && <Button size="xs" onClick={onPromote}>Move a label to v{v.version}</Button>}
      </CardHeader>
      <div className="cb pr-stack">
        {spec.description && <p className="pr-plain">{spec.description}</p>}
        {!!spec.tags?.length && <div className="pr-badges">{spec.tags.map((t) => <Pill key={t} tone="neutral">{t}</Pill>)}</div>}
        {spec.type === 'text' ? (
          <CodeEditor key={v.version} label="Template" value={spec.text ?? ''} />
        ) : (
          <div className="pr-msgs" role="group" aria-label="Messages">
            {(spec.messages ?? []).map((m, i) => (m.placeholder !== undefined ? (
              <div key={`${v.version}-${i}`} className="pr-ph">
                <span className="pr-ph-t">Placeholder</span>
                <span className="mono">{m.placeholder}</span>
                {/* Only the placeholder named messages takes the caller's messages: the gateway fills no other. */}
                <span className="muted">{m.placeholder === 'messages' ? "The caller's messages go here" : 'Nothing fills this name at the gateway'}</span>
              </div>
            ) : (
              <MessageCard key={`${v.version}-${i}`} role={m.role ?? 'user'} text={m.content ?? ''} format="code" aria-label={`Message ${i + 1}, ${m.role}`} />
            )))}
          </div>
        )}
      </div>
      {/* The tables run the card's width, as every table in a card does. */}
      {vars.length > 0 && <DataTable label="Variables" rows={vars} columns={VARIABLE_COLUMNS} rowKey={byName} />}
      {examples.length > 0 && <DataTable label="Examples" rows={examples} columns={EXAMPLE_COLUMNS} rowKey={byName} />}
      <p className="muted pr-plain pr-vstats">
        {stats && stats.calls > 0
          ? `Last 7 days: ${howMany(stats.calls, 'call')}, ${howMany(stats.errors, 'error')} (${percent(stats.errors / stats.calls)}), ${money(stats.cost_usd / stats.calls)} per call, p50 ${duration(stats.p50_ms)}`
          : `v${v.version} had no calls in the last 7 days.`}
      </p>
    </Card>
  );
}

// RemoveLabel asks before a label goes: the kit's confirm dialog, with the note the change is kept with. A refusal
// (a binding still uses the label) stays in the dialog, in the server's words.
function RemoveLabel({ name, label, onClose, onDone }: { name: string; label: string; onClose(): void; onDone(): void }) {
  const [problem, setProblem] = useState<string>();
  const [busy, setBusy] = useState(false);
  const remove = async (note: string) => {
    const p = reasonProblem(note);
    setProblem(p);
    if (p) return;
    setBusy(true);
    try {
      await api.send<LabelRemove>('DELETE', `/admin/v1/prompts/${encodeURIComponent(name)}/labels/${encodeURIComponent(label)}`, undefined, { reason: note || undefined });
      onDone();
      toast(`Removed the label ${label} from ${name}.`);
    } catch (e) {
      setProblem(messageOf(e));
      setBusy(false);
    }
  };
  return (
    <ConfirmDialog title={`Remove ${label} from ${name}?`} confirmLabel="Remove label" danger note busy={busy} error={problem}
      onConfirm={(note) => void remove(note)} onClose={() => !busy && onClose()}>
      <p>Calls that ask for {name}@{label} will find no version.</p>
    </ConfirmDialog>
  );
}

export function Detail({ name, query }: { name: string; query: URLSearchParams }) {
  const session = useSession();
  const canChange = can(session, 'change');
  const path = `/admin/v1/prompts/${encodeURIComponent(name)}`;
  const tab: Tab = TABS.find((t) => t.value === query.get('tab'))?.value ?? 'versions';
  const asked = Number(query.get('version')) || undefined;
  const summaries = useApi<Summaries>('/admin/v1/prompts', { prefix: name });
  const shown = useApi<PromptVersion>(path, asked ? { version: asked } : undefined);
  const stats = useApi<PromptStats>(`${path}/stats`);
  const [promote, setPromote] = useState<{ version: number; label?: string } | null>(null);
  const [removing, setRemoving] = useState<string | null>(null);
  const [round, setRound] = useState(0); // a new round loads the versions list again
  const reload = () => {
    summaries.reload();
    shown.reload();
    setRound((r) => r + 1);
  };

  const summary = summaries.data?.prompts.find((p) => p.name === name);
  const labels = summary?.labels ?? {};
  const version = shown.data?.version;
  const newest = summary?.newest_version ?? shown.data?.newest_version ?? 1;
  const statsOf = (n?: number) => stats.data?.versions.find((s) => s.version === n);
  // Edit is the page's one filled button: last, and with no icon.
  const actions = (
    <>
      {findScreen('playground') && version !== undefined && (
        <Button size="sm" href={`#/playground?${new URLSearchParams({ prompt: name, version: String(version) })}`}>Try in the playground</Button>
      )}
      {findScreen('prompt-edit') && <Button variant="primary" size="sm" href={href('prompt-edit', name)}>Edit</Button>}
    </>
  );
  const tabs = <Tabs value={tab} tabs={TABS.map((t) => ({ ...t, href: detailHref(name, { tab: t.value === 'versions' ? undefined : t.value, version: asked }) }))} />;
  // The title is the name alone, with the version shown as a chip after it. The line of facts under it is what the
  // prompt is: its type (the tinted chip of a fact, what it is in grey before its value, as on an operation's page),
  // its labels, and what uses it, each a link to its page; the Used by tab has the whole list.
  const header = (
    <PageHeader
      icon="prompt"
      crumbs={[{ label: 'Prompts', href: href('prompts') }]}
      label={name}
      title={name}
      status={version !== undefined && <Chip mono outline><span className="sr">The version shown: </span>v{version}</Chip>}
      tabs={tabs}
      actions={actions}
      facts={summary && (
        <>
          <Chip><span className="faint">Type</span>{summary.type === 'chat' ? ' Chat' : ' Text'}</Chip>
          <LabelPills labels={labels} />
          <span className="pr-hused">
            {summary.bindings.length ? <>Used by <Bound name={name} bindings={summary.bindings} shown={4} /></> : 'Not used yet'}
          </span>
        </>
      )}
    />
  );
  // A prompt that does not exist has no tabs and nothing to edit: the page says so, as a missing run does, with the
  // way back and, for a person who may write one, the way to start it.
  if (is404(shown.error) && !asked) {
    return (
      <>
        <PageHeader icon="prompt" crumbs={[{ label: 'Prompts', href: href('prompts') }]} title={name} />
        <EmptyState gone icon="prompt" title={`No prompt named ${name}`} action={<Button href={href('prompts')}>All prompts</Button>}
          link={canChange && findScreen('prompt-edit') ? { label: 'Start it as a new prompt', href: href('prompt-edit', name) } : undefined}>
          It may have been renamed or deleted.
        </EmptyState>
      </>
    );
  }
  if (shown.error && !asked) return <>{header}<ErrorState error={shown.error} onRetry={shown.reload} /></>;

  let body;
  if (tab === 'versions') {
    body = (
      <div className="pr-split">
        <Card className="pr-versions">
          <CardHeader title="Versions" />
          <VersionList key={round} name={name} selected={version} />
        </Card>
        {shown.error ? (
          <ErrorState error={shown.error} onRetry={shown.reload} />
        ) : shown.data ? (
          <VersionView v={shown.data} stats={statsOf(version)} onPromote={canChange ? () => setPromote({ version: shown.data!.version }) : undefined} />
        ) : null}
      </div>
    );
  } else if (tab === 'diff') {
    // The pickers need the newest version, which the first answer gives.
    body = shown.data || summary ? <DiffTab name={name} newest={newest} query={query} stats={stats.data} /> : null;
  } else if (tab === 'labels') {
    const names = Object.keys(labels).sort();
    body = (
      <Card>
        <CardHeader title="Labels">
          {canChange && names.length > 0 && <Button size="xs" onClick={() => setPromote({ version: version ?? newest })}>Move a label</Button>}
        </CardHeader>
        {summaries.error !== undefined && <ErrorState error={summaries.error} onRetry={summaries.reload} />}
        {names.length === 0 && summary && (
          <EmptyState className="sm" icon="label" title="No labels yet"
            action={canChange ? <Button size="sm" onClick={() => setPromote({ version: version ?? newest })}>Move a label</Button> : undefined}>
            Calls that ask for this prompt by label find no version.
          </EmptyState>
        )}
        {names.length > 0 && (
          <DataTable label="Labels" rows={names} rowKey={(l) => l} columns={[
            { key: 'label', header: 'Label', mono: true, cell: (l) => l },
            {
              key: 'version', header: 'Version', phoneLabel: true,
              cell: (l) => <a className="ent mono" href={detailHref(name, { version: labels[l] })}>v{labels[l]}</a>,
            },
            ...(canChange ? [{
              key: 'actions', header: '', align: 'right' as const, phone: 'end' as const,
              cell: (l: string) => (
                <span className="pr-acts">
                  <Button size="xs" aria-label={`Move ${l}`} onClick={() => setPromote({ version: version ?? newest, label: l })}>Move</Button>
                  <Button size="xs" aria-label={`Remove ${l}`} onClick={() => setRemoving(l)}>Remove</Button>
                </span>
              ),
            }] : []),
          ]} />
        )}
      </Card>
    );
  } else {
    body = summaries.error ? <ErrorState error={summaries.error} onRetry={summaries.reload} /> : summary ? <WhereUsed kind="prompt" name={name} /> : null;
  }

  return (
    <>
      {header}
      <div className="scroll">
        <div className="content">{body}</div>
      </div>
      {promote && (
        <Promote
          name={name}
          version={promote.version}
          label={promote.label}
          labels={Object.keys(labels).sort()}
          newest={newest}
          onClose={() => setPromote(null)}
          onMoved={() => {
            setPromote(null);
            reload();
          }}
        />
      )}
      {removing && (
        <RemoveLabel
          name={name}
          label={removing}
          onClose={() => setRemoving(null)}
          onDone={() => {
            setRemoving(null);
            reload();
          }}
        />
      )}
    </>
  );
}
