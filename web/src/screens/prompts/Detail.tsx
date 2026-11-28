// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// #/prompts/<name>: one prompt's versions, a diff of any two, its labels and its bindings. The
// hash query holds the tab, the version shown (default the newest) and the diff's from and to.
import { useState, useSyncExternalStore } from 'react';
import { api, ApiError } from '../../api/client';
import { ago, count, duration, money, percent } from '../../lib/format';
import { useApi } from '../../lib/useApi';
import { can, useSession } from '../../session/session';
import { href } from '../../shell/route';
import { findScreen } from '../../shell/screens';
import { Button, Card, CardHeader, EmptyState, ErrorState, Field, Icon, PageHeader, Panel, Pill, Tabs } from '../../ui/kit';
import { DiffTab } from './Diff';
import { Promote } from './Promote';
import { CodeEditor } from './shared/CodeEditor';
import { reasonProblem } from './shared/reason';
import { declaredOrInferred } from './shared/template';
import type {
  LabelRemove, PromptBinding, PromptStats, PromptVersion, PromptVersionEntry, PromptVersions, PromptVersionStats, Summaries,
} from './shared/types';

type Tab = 'versions' | 'diff' | 'labels' | 'bindings';
const TABS: { value: Tab; label: string }[] = [
  { value: 'versions', label: 'Versions' }, { value: 'diff', label: 'Diff' }, { value: 'labels', label: 'Labels' }, { value: 'bindings', label: 'Bindings' },
];

const messageOf = (e: unknown) => (e instanceof ApiError ? e.message : 'Something went wrong.');

const PHONE = '(max-width: 767px)';

// usePhone follows the phone breakpoint, where the header hides its tabs and crumbs: the detail
// shows them under the header instead, as the calls screen reads it.
function usePhone(): boolean {
  return useSyncExternalStore(
    (fn) => {
      const m = window.matchMedia?.(PHONE);
      m?.addEventListener('change', fn);
      return () => m?.removeEventListener('change', fn);
    },
    () => window.matchMedia?.(PHONE).matches ?? false,
  );
}

// detailHref is the link to a prompt's detail with query, leaving out empty values.
export function detailHref(name: string, query: Record<string, string | number | undefined> = {}): string {
  const q = new URLSearchParams();
  for (const [k, v] of Object.entries(query)) if (v !== undefined && v !== '') q.set(k, String(v));
  const s = q.toString();
  return href('prompts', name) + (s ? `?${s}` : '');
}

// LabelPills are a prompt's labels as chips, production first: "production v1".
export function LabelPills({ labels }: { labels: Record<string, number> }) {
  const names = Object.keys(labels).sort((a, b) => (a === 'production' ? -1 : b === 'production' ? 1 : a.localeCompare(b)));
  return names.map((l) => <Pill key={l} tone={l === 'production' ? 'green' : 'outline'} className="mono">{`${l} v${labels[l]}`}</Pill>);
}

// bindingText names what binds a prompt: "support.reply", "support.reply (b)" for a variant.
export function bindingText(b: PromptBinding): string {
  return (b.kind === 'operation' ? b.name : `${b.kind} ${b.name}`) + (b.variant ? ` (${b.variant})` : '');
}

// perCall is f of a version's stats, or "-" when it had no calls.
export const perCall = (s: PromptVersionStats | undefined, f: (s: PromptVersionStats) => string) => (s && s.calls > 0 ? f(s) : '-');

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
              {v.deleted && <Pill tone="amber">deleted</Pill>}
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
          <Button size="sm" disabled={more.busy} onClick={() => void loadMore()}>More</Button>
          {more.error !== undefined && <span className="pr-err">{messageOf(more.error)}</span>}
        </div>
      )}
    </section>
  );
}

// Variables are a version's variables: a table, or on a phone, where four columns squeeze the
// description to a word a line, one block each, its name and default over its description.
function Variables({ spec }: { spec: PromptVersion['spec'] }) {
  const vars = declaredOrInferred(spec);
  if (!usePhone()) {
    return (
      <table className="pr-table" aria-label="Variables">
        <thead><tr><th>Variable</th><th>Required</th><th>Default</th><th>Description</th></tr></thead>
        <tbody>
          {vars.map((x) => (
            <tr key={x.name}><td className="mono">{x.name}</td><td>{x.required === false ? 'No' : 'Yes'}</td><td className="mono">{x.default ?? ''}</td><td>{x.description ?? ''}</td></tr>
          ))}
        </tbody>
      </table>
    );
  }
  if (!vars.length) return null;
  return (
    <div>
      <div className="pr-role">Variables</div>
      <ul className="pr-vblocks" aria-label="Variables">
        {vars.map((x) => (
          <li key={x.name}>
            <span className="pr-vbh">
              <span className="mono pr-vbn">{x.name}</span>
              <span className="muted">{x.required === false ? 'optional' : 'required'}</span>
              {x.default && <span className="muted">default <span className="mono">{x.default}</span></span>}
            </span>
            {x.description && <span className="pr-vbd">{x.description}</span>}
          </li>
        ))}
      </ul>
    </div>
  );
}

function VersionView({ v, stats, onPromote }: { v: PromptVersion; stats?: PromptVersionStats; onPromote?: () => void }) {
  const spec = v.spec;
  const examples = spec.examples ?? [];
  return (
    <Card className="pr-view">
      <CardHeader title={<span className="mono">v{v.version}</span>}>
        <LabelPills labels={Object.fromEntries(v.labels.map((l) => [l, v.version]))} />
        {onPromote && <Button size="xs" onClick={onPromote}>Promote v{v.version}</Button>}
      </CardHeader>
      <div className="cb pr-stack">
        {spec.description && <p className="pr-plain">{spec.description}</p>}
        {!!spec.tags?.length && <div className="pr-badges">{spec.tags.map((t) => <Pill key={t} tone="neutral">{t}</Pill>)}</div>}
        {spec.type === 'text' ? (
          <CodeEditor key={v.version} label="Template" value={spec.text ?? ''} />
        ) : (
          (spec.messages ?? []).map((m, i) => (m.placeholder !== undefined ? (
            <div key={`${v.version}-${i}`} className="pr-ph mono">{`{placeholder: ${m.placeholder}}`}</div>
          ) : (
            <div key={`${v.version}-${i}`}>
              <div className="pr-role">{m.role}</div>
              <CodeEditor label={`Message ${i + 1}, ${m.role}`} value={m.content ?? ''} />
            </div>
          )))
        )}
        <Variables spec={spec} />
        {examples.length > 0 && (
          <table className="pr-table" aria-label="Examples">
            <thead><tr><th>Example</th><th>Variables</th></tr></thead>
            <tbody>
              {examples.map((x) => (
                <tr key={x.name}><td>{x.name}</td><td className="mono">{Object.entries(x.variables).map(([k, val]) => `${k}: ${val}`).join(', ')}</td></tr>
              ))}
            </tbody>
          </table>
        )}
        <p className="muted pr-plain">
          {stats && stats.calls > 0
            ? `Last 7 days: ${count(stats.calls)} calls, ${count(stats.errors)} errors (${percent(stats.errors / stats.calls)}), ${money(stats.cost_usd / stats.calls)} per call, p50 ${duration(stats.p50_ms)}`
            : 'No calls in the last 7 days.'}
        </p>
      </div>
    </Card>
  );
}

function RemoveLabel({ name, label, onClose, onDone }: { name: string; label: string; onClose(): void; onDone(): void }) {
  const [reason, setReason] = useState('');
  const [problem, setProblem] = useState<string>();
  const [busy, setBusy] = useState(false);
  const remove = async () => {
    const p = reasonProblem(reason);
    setProblem(p);
    if (p) return;
    setBusy(true);
    try {
      await api.send<LabelRemove>('DELETE', `/admin/v1/prompts/${encodeURIComponent(name)}/labels/${encodeURIComponent(label)}`, undefined, { reason: reason.trim() });
      onDone();
    } catch (e) {
      setProblem(messageOf(e));
      setBusy(false);
    }
  };
  return (
    <Panel title={`Remove ${label} from ${name}`} onClose={onClose} className="pr-dialog">
      <form className="pr-form" onSubmit={(e) => { e.preventDefault(); void remove(); }}>
        <p className="pr-plain">Calls that ask for {name}@{label} will find no version.</p>
        <Field label="Reason" error={problem}>
          <input className="input" value={reason} autoComplete="off" onChange={(e) => setReason(e.target.value)} />
        </Field>
        <div className="pr-acts">
          <Button variant="primary" type="submit" disabled={busy}>Remove</Button>
          <Button onClick={onClose}>Cancel</Button>
        </div>
      </form>
    </Panel>
  );
}

function Bindings({ bindings }: { bindings: PromptBinding[] }) {
  if (!bindings.length) return <EmptyState title="Nothing binds this prompt." />;
  return (
    <Card>
      <table className="pr-table" aria-label="Bindings">
        <thead><tr><th>Bound by</th><th>Variant</th><th>Binds</th></tr></thead>
        <tbody>
          {bindings.map((b, i) => (
            <tr key={i}>
              <td>{b.kind === 'operation' ? <a className="link mono" href={href('operations', b.name)}>{b.name}</a> : <span className="mono">{`${b.kind} ${b.name}`}</span>}</td>
              <td className="mono">{b.variant ?? <span className="faint">-</span>}</td>
              {/* A binding with no label and no version means production. */}
              <td className="mono">{b.version ? `v${b.version}` : (b.label ?? 'production')}</td>
            </tr>
          ))}
        </tbody>
      </table>
    </Card>
  );
}

export function Detail({ name, query }: { name: string; query: URLSearchParams }) {
  const session = useSession();
  const phone = usePhone();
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
  const actions = (
    <>
      {findScreen('prompt-edit') && <a className="btn out sm" href={href('prompt-edit', name)}>Edit</a>}
      {findScreen('playground') && version !== undefined && (
        <a className="btn out sm" href={`#/playground?${new URLSearchParams({ prompt: name, version: String(version) })}`}>Try</a>
      )}
    </>
  );
  const tabs = <Tabs className={phone ? 'pr-ptabs' : undefined} value={tab} tabs={TABS.map((t) => ({ ...t, href: detailHref(name, { tab: t.value === 'versions' ? undefined : t.value, version: asked }) }))} />;
  // On a phone the header has no room for the crumb, the tabs and the label chips: they sit under it.
  const header = (
    <>
      <PageHeader
        icon="prompt"
        crumbs={[{ label: 'Prompts', href: href('prompts') }]}
        title={(
          <span className="pr-title">
            <span className="mono pr-ell">{name}</span>
            {summary && <Pill tone="neutral">{summary.type}</Pill>}
            {summary && !phone && <LabelPills labels={labels} />}
          </span>
        )}
        tabs={phone ? undefined : tabs}
        actions={actions}
      />
      {phone && (
        <nav className="pr-pnav" aria-label={name}>
          <div className="pr-pnav-top">
            <a className="pr-back" href={href('prompts')}><Icon name="chevr" size={14} />Prompts</a>
            <span className="sp" />
            {summary && <span className="pr-badges"><LabelPills labels={labels} /></span>}
          </div>
          {tabs}
        </nav>
      )}
    </>
  );
  // A prompt that does not exist: the route says so.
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
          {canChange && <Button size="xs" onClick={() => setPromote({ version: version ?? newest })}>Move a label</Button>}
        </CardHeader>
        {summaries.error !== undefined && <ErrorState error={summaries.error} onRetry={summaries.reload} />}
        {names.length === 0 && summary && <p className="pr-note">No labels yet. Calls that ask for this prompt by label find no version.</p>}
        {names.map((l) => (
          <div key={l} className="pr-tr pr-label">
            <span className="mono">{l}</span>
            <a className="mono link" href={detailHref(name, { version: labels[l] })}>v{labels[l]}</a>
            <span className="pr-acts">
              {canChange && <Button size="xs" aria-label={`Promote ${l}`} onClick={() => setPromote({ version: version ?? newest, label: l })}>Promote</Button>}
              {canChange && <Button size="xs" aria-label={`Remove ${l}`} onClick={() => setRemoving(l)}>Remove</Button>}
            </span>
          </div>
        ))}
      </Card>
    );
  } else {
    body = summaries.error ? <ErrorState error={summaries.error} onRetry={summaries.reload} /> : summary ? <Bindings bindings={summary.bindings} /> : null;
  }

  return (
    <>
      {header}
      <div className="scroll">
        <div className="content pr-wide">{body}</div>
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
