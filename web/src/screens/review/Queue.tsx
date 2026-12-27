// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The review queue: what bobr would not decide alone, open items first, each in the sentence the inbox
// uses for it. An admin accepts an item, an editor rejects one or reopens a rejected unmatched id; each
// asks for a reason. Every value of an item comes from outside bobr, so it is shown as text and cut; a name its details
// hold is set in mono, and links to its page when it has one. The whole queue arrives in one request, so the
// browser searches and filters it.
import { Fragment, type ReactNode, useMemo, useState } from 'react';
import { api, ApiError } from '../../api/client';
import { ago } from '../../lib/format';
import { can, useSession } from '../../session/session';
import { FilterBuilder } from '../../ui/FilterBuilder';
import { Button, Field, Pill } from '../../ui/kit';
import { ListBody } from '../../ui/ListBody';
import { type ListField, useListTools } from '../../ui/listTools';
import { NoteField } from '../../ui/NoteField';
import { SEARCH_FORMS, SearchField } from '../../ui/SearchField';
import { StatusMark } from '../../ui/StatusIcon';
import { toast } from '../../ui/Toast';
import { Toolbar } from '../../ui/Toolbar';
import { useApi } from '../../lib/useApi';
import { href } from '../../shell/route';
import { sentenceParts } from '../inbox/Sentence';
import { headerProblem } from '../registry/registry';
import {
  acceptable, acceptLabel, cut, detailsOf, kindTone, kindWords, LINE, namesOfItem, reasonLines, REOPEN_NOTE, reviewHref, routedLine,
  sortItems, sourceOf, statusOf, subjectLabel, suggestionsOf, UNDO,
} from './review';
import type { ReviewItem, ReviewList, ReviewResult } from './types';

type Action = 'accept' | 'reject' | 'reopen';

const LABELS: Record<Exclude<Action, 'accept'>, string> = { reject: 'Reject', reopen: 'Reopen' };

// DONE starts the toast after each decision.
const DONE: Record<Action, string> = { accept: 'Accepted', reject: 'Rejected', reopen: 'Reopened' };

// QUEUE_FIELDS is what a person filters the queue by. KINDS are the kinds the API names (ReviewItem.kind).
const KINDS: ReviewItem['kind'][] = ['unmatched', 'conflict', 'tie', 'hold', 'probe', 'guard'];
export const QUEUE_FIELDS: ListField<ReviewItem>[] = [
  { key: 'kind', label: 'Kind', values: KINDS, words: Object.fromEntries(KINDS.map((k) => [k, kindWords(k)])), get: (i) => i.kind },
];

// itemText is what the plain words of the search look in.
const itemText = (i: ReviewItem) => [i.sentence, i.subject];

const NOUN = ['review item', 'review items'] as const;

// KEEP are the page's own parameters, which are no part of the filter and stay through a change of it.
const KEEP = ['view', 'status', 'within', 'source'];

// HELP is the search's typed forms: a kind is one of six words, so a prefix has no use here.
const HELP = [SEARCH_FORMS.exact, SEARCH_FORMS.not];

function refusal(e: unknown): string {
  return e instanceof ApiError ? e.message : 'Something went wrong.';
}

const Mono = ({ text }: { text: string }) => <span className="mono">{text}</span>;

// Named draws an item's sentence with each name its details hold in mono, a link where it has a page.
function Named({ text, names }: { text: string; names: Map<string, string | undefined> }) {
  return (
    <>
      {sentenceParts(text).map((p, i) => {
        if (!p.token || !names.has(p.text)) return <Fragment key={i}>{p.text}</Fragment>;
        const to = names.get(p.text);
        return to ? <a key={i} className="mono ent" href={to}>{p.text}</a> : <span key={i} className="mono">{p.text}</span>;
      })}
    </>
  );
}

// AcceptNote says what accepting an item does, from its details. A clause whose detail is missing is left out.
function AcceptNote({ item }: { item: ReviewItem }) {
  const d = detailsOf(item);
  const raw = (k: string) => (typeof d[k] === 'string' && d[k] ? (d[k] as string) : undefined);
  const v = (k: string) => {
    const s = raw(k);
    return s === undefined ? undefined : cut(s);
  };
  const [vendor, id, source, current, model, date] = [v('vendor'), v('id'), v('source'), v('current'), v('model'), v('release_date')];
  const offer = v('offer');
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
      // A held price's item (scope price) writes that one price; any other guard item runs its source again.
      note = raw('scope') === 'price' ? (
        <>
          Accepting writes the price {source ? <>source <Mono text={source} /></> : 'the source'} read to offer
          {offer ? <> <Mono text={offer} /></> : ' this item names'}, as one catalog change. Nothing else changes. Models that follow the
          catalog's price take it after the next good catalog run. If the stored price changed since, nothing is written and the item
          stays open.
        </>
      ) : (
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

// Decide is the inline form that accepts or rejects one item, or reopens a rejected unmatched id.
function Decide({ item, action, onDone }: { item: ReviewItem; action: Action; onDone(): void }) {
  const unmatched = action === 'accept' && item.kind === 'unmatched';
  const suggestions = suggestionsOf(item);
  const [pick, setPick] = useState<string | null>(suggestions[0] ?? null); // null is Another identity
  const [typed, setTyped] = useState('');
  const [reason, setReason] = useState('');
  const [behalf, setBehalf] = useState('');
  const [problems, setProblems] = useState<{ identity?: string; reason?: string; behalf?: string }>({});
  const [failure, setFailure] = useState<string>();
  const [busy, setBusy] = useState(false);
  const label = action === 'accept' ? acceptLabel(item) : LABELS[action];

  const submit = async () => {
    const identity = pick ?? typed.trim();
    const found = {
      identity: unmatched && !identity ? 'Pick or type the identity this id is.' : undefined,
      reason: reason.trim() ? headerProblem(reason) : undefined,
      behalf: headerProblem(behalf),
    };
    setProblems(found);
    if (found.identity || found.reason || found.behalf) return;
    setBusy(true);
    setFailure(undefined);
    try {
      // Reopening is the reject route with undo=true: the server answers 409 for any other item.
      const path = `/admin/v1/catalog/review/${item.id}/${action === 'reopen' ? 'reject' : action}`;
      await api.send<ReviewResult>('POST', path, unmatched ? { identity } : undefined, {
        reason: reason.trim() || undefined,
        onBehalfOf: behalf.trim() || undefined,
        query: action === 'reopen' ? { undo: 'true' } : undefined,
      });
      onDone();
    } catch (e) {
      setFailure(refusal(e));
      setBusy(false);
    }
  };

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
      {action === 'reopen' && <p className="muted rv-plain">{REOPEN_NOTE}</p>}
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
            onChange={(e) => {
              setPick(null);
              setTyped(e.target.value);
            }}
          />
          {problems.identity && <div className="field-err">{problems.identity}</div>}
        </fieldset>
      )}
      <div className="rv-fields">
        <NoteField value={reason} onChange={setReason} error={problems.reason} autoFocus={!unmatched} />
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

// Item is one row of the queue, with its form when one is open.
function Item({ item, admin, editor, onDone }: { item: ReviewItem; admin: boolean; editor: boolean; onDone(): void }) {
  const [form, setForm] = useState<Action | null>(null);
  const isOpen = item.status === 'open';
  const reopenable = item.status === 'rejected' && item.kind === 'unmatched';
  const buttons = (isOpen && ((admin && acceptable(item)) || editor)) || (reopenable && editor);
  const routed = routedLine(item);
  const label = subjectLabel(item);
  // about is the item as its row names it under the sentence: "source demo", "family swift", or the bare id.
  const about = [label.lead.toLowerCase(), cut(label.name)].filter(Boolean).join(' ');
  // The kit has no red pill: failing test calls are the screen's own red on a neutral one.
  const tone = kindTone(item.kind);
  return (
    <div className="rv-item">
      <div className="rv-row">
        <Pill tone={tone === 'red' ? 'neutral' : tone} className={tone === 'red' ? 'rv-kind rv-red' : 'rv-kind'}>{kindWords(item.kind)}</Pill>
        <div className="rv-main">
          <div className="rv-subj">
            {/* A sentence holds up to two values from outside bobr, so it may run to twice a line. */}
            <span className="rv-sentence">
              {item.sentence ? <Named text={cut(item.sentence, 2 * LINE)} names={namesOfItem(item)} /> : cut(item.subject, 2 * LINE)}
            </span>
          </div>
          <div className="rv-idline">
            <span className="muted rv-subject" title={item.subject}>
              {label.lead && `${label.lead} `}<span className="mono">{cut(label.name)}</span>{label.tail && `, ${label.tail}`}
            </span>
            {item.project === '' && <span className="muted rv-shared" title="An item about the shared catalog">· shared catalog</span>}
          </div>
          {reasonLines(item).map((l, i) => <div key={i} className="muted rv-line">{l}</div>)}
          {routed && <div className="muted rv-line rv-routed">{routed}</div>}
          {!isOpen && (
            <div className="rv-res">
              <StatusMark value={item.status} of="review" size={14} word />
              {item.resolved_by && <span className="muted">by {cut(item.resolved_by)}</span>}
              {item.resolved_at && <span className="muted">{ago(item.resolved_at)}</span>}
            </div>
          )}
          {!isOpen && item.reason && <div className="rv-why"><span className="muted">Reason: </span>{cut(item.reason)}</div>}
          {reopenable && (
            <p className="muted rv-plain rv-undo">
              {UNDO}
              {!editor && ' A person with the change role can reopen it.'}
            </p>
          )}
        </div>
        <span className="muted rv-when">{ago(item.opened_at)}</span>
        {buttons && (
          <div className="rv-btns">
            {form ? (
              <Button size="xs" variant="ghost" onClick={() => setForm(null)}>Cancel</Button>
            ) : isOpen ? (
              <>
                {admin && acceptable(item) && <Button size="xs" onClick={() => setForm('accept')}>{acceptLabel(item)}</Button>}
                {editor && <Button size="xs" variant="ghost" onClick={() => setForm('reject')}>Reject</Button>}
              </>
            ) : (
              <Button size="xs" onClick={() => setForm('reopen')}>Reopen</Button>
            )}
          </div>
        )}
      </div>
      {form && (isOpen || form === 'reopen') && (
        <Decide
          key={form}
          item={item}
          action={form}
          onDone={() => {
            setForm(null);
            toast(`${DONE[form]} the review item about ${about}.`);
            onDone();
          }}
        />
      )}
    </div>
  );
}

// Queue is the list under the page's toolbar. lead is the two switches the page puts first in it.
export function Queue({ query, lead }: { query: URLSearchParams; lead: ReactNode }) {
  const session = useSession();
  const source = sourceOf(query);
  const list = useApi<ReviewList>('/admin/v1/catalog/review', { status: statusOf(query), ...(source ? { source } : {}) });
  const items = useMemo(() => (list.data ? sortItems(list.data.items ?? []) : undefined), [list.data]);
  const tools = useListTools({ path: 'review', rows: items, fields: QUEUE_FIELDS, text: itemText, noun: NOUN, keep: KEEP });
  const admin = can(session, 'admin');
  const editor = can(session, 'change');
  return (
    <>
      <Toolbar label="Review">
        {lead}
        <SearchField {...tools.search} placeholder="Search review items" help={HELP} />
        <FilterBuilder {...tools.builder} />
      </Toolbar>
      {/* A held source's inbox item opens the queue at that source's guard items. The line comes with the list, as
          it always has, so the page does not shift twice while it loads. */}
      {source && list.data && (
        <p className="muted rv-plain rv-hint rv-lead">
          Showing only the guard items of source <Mono text={source} />. <a className="link" href={reviewHref(query, { source: undefined })}>Show all</a>
        </p>
      )}
      <ListBody label="Review items" loading={list.loading && !list.data} error={list.error} onRetry={list.reload} {...tools.body}
        empty={{
          icon: 'check-circle',
          title: 'Nothing to review',
          body: 'bobr opens an item when it will not decide alone: an id it cannot match, a guard, a hold.',
          action: statusOf(query) === 'all'
            ? <Button href={href('catalog')}>Open the catalog</Button>
            : <Button href={reviewHref(query, { status: 'all' })}>Show all items</Button>,
        }}>
        <div className="rv-list">
          {tools.rows.map((i) => <Item key={i.id} item={i} admin={admin} editor={editor} onDone={list.reload} />)}
        </div>
      </ListBody>
    </>
  );
}
