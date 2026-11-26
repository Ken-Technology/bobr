// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The review queue: what bobr would not decide alone, open items first. An admin accepts an item, an
// editor rejects one; each asks for a reason. Every value of an item comes from outside bobr, so it is
// shown as text and cut.
import { type ReactNode, useState } from 'react';
import { api, ApiError } from '../../api/client';
import { ago } from '../../lib/format';
import { can, useSession } from '../../session/session';
import { Button, Card, EmptyState, ErrorState, Field, Pill, Segmented, Status } from '../../ui/kit';
import { useApi } from '../../lib/useApi';
import { href } from '../../shell/route';
import { headerProblem } from '../registry/registry';
import { cut, detailLines, detailsOf, kindTone, sortItems, type StatusChoice, statusOf, suggestionsOf } from './review';
import type { ReviewItem, ReviewList, ReviewResult } from './types';

const STATUSES: { value: StatusChoice; label: string }[] = [
  { value: 'open', label: 'Open' },
  { value: 'all', label: 'All' },
];

export function StatusControl({ query, go }: { query: URLSearchParams; go(changes: Record<string, string | undefined>): void }) {
  return (
    <Segmented label="Status" value={statusOf(query)} options={STATUSES} onChange={(v) => go({ status: v === 'open' ? undefined : v })} />
  );
}

type Action = 'accept' | 'reject';

function refusal(e: unknown): string {
  return e instanceof ApiError ? e.message : 'Something went wrong.';
}

const Mono = ({ text }: { text: string }) => <span className="mono">{text}</span>;

// AcceptNote says what accepting an item does, from its details. A clause whose detail is missing is left out.
function AcceptNote({ item }: { item: ReviewItem }) {
  const d = detailsOf(item);
  const raw = (k: string) => (typeof d[k] === 'string' && d[k] ? (d[k] as string) : undefined);
  const v = (k: string) => {
    const s = raw(k);
    return s === undefined ? undefined : cut(s);
  };
  const [vendor, id, source, current, model, date] = [v('vendor'), v('id'), v('source'), v('current'), v('model'), v('release_date')];
  const family = raw('family');
  const fam = family ? <>family <Mono text={cut(family)} /></> : 'the family';
  const page = family && <a className="link" href={href('families', family)}>the family page</a>;
  const closes = 'Accepting closes this item and changes nothing else';
  let note: ReactNode;
  switch (item.kind) {
    case 'unmatched':
      note = (
        <>
          Accepting maps {vendor ? <><Mono text={vendor} />'s id</> : 'the id'}{id && <> <Mono text={id} /></>} to the identity you pick
          {vendor && <>, in vendor <Mono text={vendor} />'s catalog map</>} (one audited change), then closes the item.
        </>
      );
      break;
    case 'guard':
      note = (
        <>
          Accepting runs {source ? <>source <Mono text={source} /></> : 'its source'} again with its guards skipped. Every other open
          guard item of this source is accepted with it. If the run does not finish, the item stays open.
        </>
      );
      break;
    case 'hold':
      note = (
        <>
          {closes}
          {(current || model) && <>: {fam}{current && <> stays on <Mono text={current} /></>}{current && model && ' and'}{model && <> does not move to <Mono text={model} /></>}</>}.
          {' '}bobr checks again after each catalog run and opens a new item while {model ? <Mono text={model} /> : 'the model'} is still held.
          {page && <> To move the family anyway, use Move on {page}.</>}
        </>
      );
      break;
    case 'tie':
      note = (
        <>
          {closes}: {fam}{current && <> stays on <Mono text={current} /> and</>} moves to neither model{date && <> released on <Mono text={date} /></>}.
          {' '}bobr opens a new item after the next catalog run while the tie lasts.
          {page && <> To pick one, use Move on {page}.</>}
        </>
      );
      break;
    case 'conflict': {
      const [kept, keptBy, refused, refusedBy] = [v('kept'), v('kept_by'), v('refused'), v('refused_by')];
      note = (
        <>
          Accepting closes this item and keeps the link bobr kept{kept && <>: <Mono text={kept} />{keptBy && <> (linked by <Mono text={keptBy} />)</>}</>}
          {refused && <>, not <Mono text={refused} />{refusedBy && <> (linked by <Mono text={refusedBy} />)</>}</>}. Nothing else changes. A later
          catalog run that sees the two links disagree again opens a new item.
        </>
      );
      break;
    }
    case 'probe':
      note = (
        <>
          {closes}
          {model && <>: {fam} does not move to <Mono text={model} /> until a probe{vendor && <> on <Mono text={vendor} /></>} passes</>}.
          {' '}bobr probes again the next day (UTC), and the next failed probe opens a new item.
        </>
      );
      break;
    default:
      return null;
  }
  return (
    <p className="muted rv-plain">
      {note}
      {item.project === '' && ' It needs the admin role in the catalog admin project.'}
    </p>
  );
}

// Decide is the inline form that accepts or rejects one item.
function Decide({ item, action, onDone }: { item: ReviewItem; action: Action; onDone(): void }) {
  const unmatched = action === 'accept' && item.kind === 'unmatched';
  const alias = unmatched && detailsOf(item).reason === 'moving alias';
  const suggestions = suggestionsOf(item);
  const [pick, setPick] = useState<string | null>(suggestions[0] ?? null); // null is Another identity
  const [typed, setTyped] = useState('');
  const [reason, setReason] = useState('');
  const [behalf, setBehalf] = useState('');
  const [problems, setProblems] = useState<{ identity?: string; reason?: string; behalf?: string }>({});
  const [failure, setFailure] = useState<string>();
  const [busy, setBusy] = useState(false);
  const label = action === 'accept' ? 'Accept' : 'Reject';

  const submit = async () => {
    const identity = pick ?? typed.trim();
    const found = {
      identity: unmatched && !identity ? 'Pick or type the identity this id is.' : undefined,
      reason: reason.trim() ? headerProblem(reason) : 'Say why.',
      behalf: headerProblem(behalf),
    };
    setProblems(found);
    if (found.identity || found.reason || found.behalf) return;
    setBusy(true);
    setFailure(undefined);
    try {
      await api.send<ReviewResult>('POST', `/admin/v1/catalog/review/${item.id}/${action}`, unmatched ? { identity } : undefined, {
        reason: reason.trim(),
        onBehalfOf: behalf.trim() || undefined,
      });
      onDone();
    } catch (e) {
      setFailure(refusal(e));
      setBusy(false);
    }
  };

  if (alias) {
    // The server refuses to map a moving alias, so its Accept form only says why.
    return (
      <div className="rv-form" role="group" aria-label={`${label} ${cut(item.subject)}`}>
        <p className="muted rv-plain">
          <Mono text={cut(item.subject)} /> is a moving alias: its target changes without notice, so it cannot be mapped. Reject it instead.
        </p>
      </div>
    );
  }

  return (
    <form
      className="rv-form"
      aria-label={`${label} ${cut(item.subject)}`}
      onSubmit={(e) => {
        e.preventDefault();
        void submit();
      }}
    >
      {action === 'accept' && <AcceptNote item={item} />}
      {unmatched && (
        <fieldset className="rv-pick">
          <legend>Identity</legend>
          {suggestions.map((s) => (
            <label key={s} className="check">
              <input type="radio" name={`identity-${item.id}`} checked={pick === s} onChange={() => setPick(s)} />
              <span className="mono">{cut(s)}</span>
            </label>
          ))}
          <label className="check">
            <input type="radio" name={`identity-${item.id}`} checked={pick === null} onChange={() => setPick(null)} />
            Another identity
          </label>
          <input
            className="input mono rv-typed"
            aria-label="Another identity"
            placeholder="lab/model"
            value={typed}
            autoComplete="off"
            spellCheck={false}
            onFocus={() => setPick(null)}
            onChange={(e) => {
              setPick(null);
              setTyped(e.target.value);
            }}
          />
          {problems.identity && <div className="field-err">{problems.identity}</div>}
        </fieldset>
      )}
      <div className="rv-fields">
        <Field label="Reason" error={problems.reason}>
          <input className="input" value={reason} autoComplete="off" autoFocus={!unmatched} onChange={(e) => setReason(e.target.value)} />
        </Field>
        <Field label="On behalf of" hint="Optional: the issue or person this is for" error={problems.behalf}>
          <input className="input" value={behalf} autoComplete="off" onChange={(e) => setBehalf(e.target.value)} />
        </Field>
      </div>
      <div className="rv-acts">
        <Button type="submit" variant="primary" size="sm" disabled={busy}>{label}</Button>
      </div>
      {failure && <p className="rv-err" role="alert">{failure}</p>}
    </form>
  );
}

const STATUS_TONE: Record<string, 'ok' | 'none'> = { accepted: 'ok' };

// Item is one row of the queue, with its form when one is open.
function Item({ item, admin, editor, onDone }: { item: ReviewItem; admin: boolean; editor: boolean; onDone(): void }) {
  const [form, setForm] = useState<Action | null>(null);
  const isOpen = item.status === 'open';
  const buttons = isOpen && (admin || editor);
  return (
    <div className="rv-item">
      <div className="rv-row">
        <Pill tone={kindTone(item.kind)} className="rv-kind">{item.kind}</Pill>
        <div className="rv-main">
          <div className="rv-subj">
            <span className="mono rv-subject">{cut(item.subject)}</span>
            {item.project === '' && <Pill tone="neutral" title="An item about the shared catalog">server</Pill>}
          </div>
          {detailLines(item).map((l, i) => <div key={i} className="muted rv-line">{l}</div>)}
          {!isOpen && (
            <div className="rv-res">
              <Status tone={STATUS_TONE[item.status] ?? 'none'}>{item.status}</Status>
              {item.resolved_by && <span className="muted">by {cut(item.resolved_by)}</span>}
              {item.resolved_at && <span className="muted">{ago(item.resolved_at)}</span>}
            </div>
          )}
          {!isOpen && item.reason && <div className="rv-why"><span className="muted">Reason: </span>{cut(item.reason)}</div>}
          {item.status === 'rejected' && item.kind === 'unmatched' && (
            <p className="muted rv-plain rv-undo">
              A sync does not open this id again. To reopen it: <span className="mono">bobr catalog review reject {item.id} --undo</span>
            </p>
          )}
        </div>
        <span className="muted rv-when">{ago(item.opened_at)}</span>
        {buttons && (
          <div className="rv-btns">
            {form ? (
              <Button size="xs" variant="ghost" onClick={() => setForm(null)}>Cancel</Button>
            ) : (
              <>
                {admin && <Button size="xs" onClick={() => setForm('accept')}>Accept</Button>}
                {editor && <Button size="xs" onClick={() => setForm('reject')}>Reject</Button>}
              </>
            )}
          </div>
        )}
      </div>
      {form && isOpen && (
        <Decide
          key={form}
          item={item}
          action={form}
          onDone={() => {
            setForm(null);
            onDone();
          }}
        />
      )}
    </div>
  );
}

export function Queue({ query }: { query: URLSearchParams }) {
  const session = useSession();
  const list = useApi<ReviewList>('/admin/v1/catalog/review', { status: statusOf(query) });
  if (list.error) return <ErrorState error={list.error} onRetry={list.reload} />;
  if (!list.data) return null;
  const items = sortItems(list.data.items ?? []);
  if (!items.length) {
    return (
      <EmptyState title="Nothing to review.">
        bobr opens an item when it will not decide alone: an id it cannot match, a guard, a hold.
      </EmptyState>
    );
  }
  const admin = can(session, 'admin');
  const editor = can(session, 'change');
  return (
    <Card className="rv-list">
      {items.map((i) => <Item key={i.id} item={i} admin={admin} editor={editor} onDone={list.reload} />)}
    </Card>
  );
}
