// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The review queue: what bobr would not decide alone, open items first, each drawn as the inbox draws an item: its
// status mark, the sentence the inbox uses for it with the lines under it, and its buttons at the row's end. The
// row's last line names the records the item is about (a family, a vendor, a model, a catalog model) as their
// chips, the kit's tag of a linked record, so a record reads as one here as on every list. The buttons are a column
// of one width, read from its left: every row's outlined button starts at the same place. An admin
// accepts an item, an editor rejects one or reopens a rejected unmatched id; each asks for a reason in a form under
// the row. A row's two buttons say what each does to that item ("Keep the current price", "Run without guards"), and
// the outlined one is the one that puts nothing at risk: on a guard item, the one that keeps the guard. One form
// is open at a time: it takes the keyboard when it opens, and Escape closes it. Every value of an item comes from
// outside bobr, so it is shown as text and cut; a name its details hold links to its page when it has one, and an id
// is in the code font. The whole queue arrives in one request, so the browser searches and filters it.
import { Fragment, type ReactNode, useEffect, useMemo, useRef, useState } from 'react';
import { api, ApiError } from '../../api/client';
import { ago, count } from '../../lib/format';
import { can, useSession } from '../../session/session';
import { type Column, DataTable } from '../../ui/DataTable';
import { type EntityKind, EntityLink } from '../../ui/EntityLink';
import { FilterBuilder } from '../../ui/FilterBuilder';
import { Icon } from '../../ui/Icon';
import { Button, Field } from '../../ui/kit';
import { ListBody } from '../../ui/ListBody';
import { type ListField, useListTools } from '../../ui/listTools';
import { NoteField } from '../../ui/NoteField';
import { SEARCH_FORMS, SearchField } from '../../ui/SearchField';
import { statusOf as statusRead } from '../../ui/status';
import { StatusIcon } from '../../ui/StatusIcon';
import { toast } from '../../ui/Toast';
import { Toolbar } from '../../ui/Toolbar';
import { useApi } from '../../lib/useApi';
import { useTabCount } from '../../shell/counts';
import { href } from '../../shell/route';
import { dayWords, sentenceParts } from '../inbox/Sentence';
import { headerProblem } from '../registry/registry';
import {
  acceptable, acceptLabel, cut, detailsOf, guarded, kindsOfItem, kindWords, LINE, type NameKind, priceJump, reasonLines, rejectLabel, rejectNote,
  REOPEN_NOTE, reviewHref, routedLine, sortItems, sourceOf, statusOf, subjectLabel, suggestionsOf, UNDO,
} from './review';
import type { ReviewItem, ReviewList, ReviewResult } from './types';

type Action = 'accept' | 'reject' | 'reopen';

// labelOf is the words of an item's button for an action, and of the form it opens: what the action does to it.
const labelOf = (item: ReviewItem, action: Action): string =>
  (action === 'accept' ? acceptLabel(item) : action === 'reject' ? rejectLabel(item) : 'Reopen');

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

const DATE = /^\d{4}-\d{2}-\d{2}$/;
// ENDS are the marks that end a name in a sentence and stay on its line.
const ENDS = /^[:;,.!?)\]]+/;

// Named draws an item's sentence as the inbox draws one: each name its details hold is a link where its kind has a
// page (a vendor, a family, a model, a catalog identity), an id with no page is in the code font, a source's name
// stays a word, and a date the server writes (YYYY-MM-DD) reads "Nov 22, 2026".
//
// An id or a linked name is one piece that goes to the next line whole (rv-whole, review.css): a hyphen is a place a
// line may break, and a phone read "nimbus/cirrus-" over "1". The mark that ends it (the colon after it, a comma, a
// full stop) is in its piece, so a line never starts with that mark; the words after it give the mark up.
function Named({ text, item }: { text: string; item: ReviewItem }) {
  const names = kindsOfItem(item);
  const parts = sentenceParts(text);
  let taken = 0; // how much of this part the piece before it took
  return (
    <>
      {parts.map((p, i) => {
        const said = p.text.slice(taken);
        taken = 0;
        if (p.token && DATE.test(p.text)) return <Fragment key={i}>{dayWords(p.text)}</Fragment>;
        const kind = p.token ? names.get(p.text) : undefined;
        if (kind === undefined || kind === 'word') return <Fragment key={i}>{said}</Fragment>;
        const next = parts[i + 1];
        const end = next && !next.token ? ENDS.exec(next.text)?.[0] ?? '' : '';
        taken = end.length;
        return (
          <span key={i} className="rv-whole">
            {kind === 'id' ? <span className="mono">{p.text}</span> : <EntityLink kind={kind} name={p.text} preview={false} />}{end}
          </span>
        );
      })}
    </>
  );
}

// AcceptNote says what accepting an item does, from its details. A clause whose detail is missing is left out. As in
// the sentence, an id is in the code font and the name of a vendor, a family or a source is a word.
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
  const fam = family ? `family ${cut(family)}` : 'the family';
  const page = family && <a className="link" href={href('families', family)}>the family page</a>;
  const closes = 'Accepting closes this item and changes nothing else';
  let note: ReactNode;
  switch (item.kind) {
    case 'unmatched':
      note = (
        <>
          Accepting maps {vendor ? `${vendor}'s id` : 'the id'}{id && <> <Mono text={id} /></>} to the identity you pick
          {vendor && `, in vendor ${vendor}'s catalog map`} (one audited change), then closes the item.
        </>
      );
      break;
    case 'guard':
      // A held price's item (scope price) writes that one price; any other guard item runs its source again.
      note = raw('scope') === 'price' ? (
        <>
          Accepting writes the price {source ? `source ${source}` : 'the source'} read to offer
          {offer ? <> <Mono text={offer} /></> : ' this item names'}, as one catalog change. Nothing else changes. Models that follow the
          catalog's price take it after the next good catalog run. If the stored price changed since, nothing is written and the item
          stays open.
        </>
      ) : (
        <>
          Accepting runs {source ? `source ${source}` : 'its source'} again with its guards skipped. Every other open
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
          {closes}: {fam}{current && <> stays on <Mono text={current} /> and</>} moves to neither model{date && <> released on {DATE.test(date) ? dayWords(date) : <Mono text={date} />}</>}.
          {' '}bobr opens a new item after the next catalog run while the tie lasts.
          {page && <> To pick one, use Move on {page}.</>}
        </>
      );
      break;
    case 'conflict': {
      const [kept, keptBy, refused, refusedBy] = [v('kept'), v('kept_by'), v('refused'), v('refused_by')];
      note = (
        <>
          Accepting closes this item and keeps the link bobr kept{kept && <>: <Mono text={kept} />{keptBy && ` (linked by ${keptBy})`}</>}
          {refused && <>, not <Mono text={refused} />{refusedBy && ` (linked by ${refusedBy})`}</>}. Nothing else changes. A later
          catalog run that sees the two links disagree again opens a new item.
        </>
      );
      break;
    }
    case 'probe':
      note = (
        <>
          {closes}
          {model && <>: {fam} does not move to <Mono text={model} /> until a probe{vendor && ` on ${vendor}`} passes</>}.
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

// actId is the row button that opens an item's form: the keyboard goes back to it when the form closes.
const actId = (id: number, action: Action) => `rv-act-${id}-${action}`;
const formId = (id: number) => `rv-form-${id}`;

// Decide is the form under a row that accepts or rejects its item, or reopens a rejected unmatched id. It takes the
// keyboard when it opens (the picked identity of an unmatched id, else the note), and Escape closes it.
function Decide({ item, action, onCancel, onDone }: { item: ReviewItem; action: Action; onCancel(): void; onDone(): void }) {
  const unmatched = action === 'accept' && item.kind === 'unmatched';
  const suggestions = suggestionsOf(item);
  const [pick, setPick] = useState<string | null>(suggestions[0] ?? null); // null is Another identity
  const [typed, setTyped] = useState('');
  const [reason, setReason] = useState('');
  const [behalf, setBehalf] = useState('');
  const [problems, setProblems] = useState<{ identity?: string; reason?: string; behalf?: string }>({});
  const [failure, setFailure] = useState<string>();
  const [busy, setBusy] = useState(false);
  const label = labelOf(item, action);
  const form = useRef<HTMLFormElement>(null);

  useEffect(() => {
    const first = !unmatched ? 'input' : suggestions.length ? 'input[type="radio"]:checked' : '.rv-typed';
    form.current?.querySelector<HTMLElement>(first)?.focus();
    // Once, when the form opens: a new action on the row is a new form (its key).
  }, []);

  const submit = async () => {
    if (busy) return;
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
      ref={form}
      id={formId(item.id)}
      className="rv-form"
      aria-label={`${label} ${cut(item.subject)}`}
      onSubmit={(e) => {
        e.preventDefault();
        void submit();
      }}
      onKeyDown={(e) => {
        if (e.key !== 'Escape' || busy) return;
        e.stopPropagation();
        onCancel();
      }}
    >
      {action === 'accept' && <AcceptNote item={item} />}
      {/* Skipping the guard on a price that would move more than ten times: say how far, before the button. */}
      {action === 'accept' && guarded(item) && (
        <p className="note warn rv-guarded">
          <Icon name="warn" size={14} />
          <span>This price would change {count(Math.round(priceJump(item)))}x. Check the source before you {detailsOf(item).scope === 'price' ? 'write it' : 'skip its guards'}.</span>
        </p>
      )}
      {action === 'reject' && <p className="muted rv-plain">{rejectNote(item)}</p>}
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
        <NoteField value={reason} onChange={setReason} error={problems.reason} />
        <Field label="On behalf of" hint="Optional: the issue or person this is for" error={problems.behalf}>
          <input className="input" value={behalf} autoComplete="off" onChange={(e) => setBehalf(e.target.value)} />
        </Field>
      </div>
      {failure && <div className="dlg-err" role="alert">{failure}</div>}
      <div className="rv-ends">
        <Button size="sm" held={busy} onClick={onCancel}>Cancel</Button>
        <Button type="submit" variant="primary" size="sm" held={busy}>{label}</Button>
      </div>
    </form>
  );
}

// markOf is a row's mark, read as the inbox reads an item's: an open item waits for a decision (amber), or is red
// while its test calls fail now; a decided one says how it ended.
function markOf(item: ReviewItem) {
  if (item.status !== 'open') return statusRead(item.status, { of: 'review' });
  return item.kind === 'probe' ? { tone: 'fail' as const, word: 'Failing' } : statusRead('waiting');
}

const reopens = (item: ReviewItem) => item.status === 'rejected' && item.kind === 'unmatched';

// aboutOf is the item as its toast names it: "source demo", "family swift", or the bare id.
function aboutOf(item: ReviewItem): string {
  const label = subjectLabel(item);
  return [label.lead.toLowerCase(), cut(label.name)].filter(Boolean).join(' ');
}

// RECORDS are the kinds of name that are a record with a page: each is drawn as the record's chip.
const RECORDS: NameKind[] = ['family', 'vendor', 'model', 'catalog'];

// What is a row's text: the sentence, the lines the sentence leaves out, how a decided item ended, and a last line
// with its kind, what it is about and when it opened. On that line each record the item's details name is its
// chip, a link to its page: the family the item is about first, in place of the words "Family swift", then the
// others in the details' order. What has no page stays words: a source's name, and an offer or a vendor's id in
// the code font.
function What({ item, editor }: { item: ReviewItem; editor: boolean }) {
  const isOpen = item.status === 'open';
  const routed = routedLine(item);
  const label = subjectLabel(item);
  // A family and a source have a name, written as the sentence writes it; an offer and a vendor's id are ids.
  const named = label.lead === 'Family' || label.lead === 'Source';
  const family = label.lead === 'Family' ? label.name : undefined;
  const records = [...kindsOfItem(item)].filter(([name, kind]) => RECORDS.includes(kind) && !(kind === 'family' && name === family));
  const when = <time dateTime={item.opened_at}>{ago(item.opened_at)}</time>;
  return (
    <div className="rv-what">
      {/* A sentence holds up to two values from outside bobr, so it may run to twice a line. */}
      <div className="rv-sentence">
        {item.sentence ? <Named text={cut(item.sentence, 2 * LINE)} item={item} /> : cut(item.subject, 2 * LINE)}
      </div>
      {reasonLines(item).map((l, i) => <div key={i} className="rv-line">{l}</div>)}
      {routed && <div className="rv-line rv-routed">{routed}</div>}
      {!isOpen && (
        <div className="rv-line rv-res">
          {markOf(item).word}
          {/* An item bobr closed itself already says who: the server's name for that (catalog) is no second "by". */}
          {item.status !== 'closed' && item.resolved_by && ` by ${cut(item.resolved_by)}`}
          {item.resolved_at && <> · <time dateTime={item.resolved_at}>{ago(item.resolved_at)}</time></>}
        </div>
      )}
      {!isOpen && item.reason && (
        <p className="note rv-why"><Icon name="info" size={14} /><span><span className="muted">Reason: </span>{cut(item.reason)}</span></p>
      )}
      {reopens(item) && (
        <div className="rv-line rv-undo">
          {UNDO}
          {!editor && ' A person with the change role can reopen it.'}
        </div>
      )}
      <div className="rv-sub">
        {kindWords(item.kind)}
        {' · '}
        <span className="rv-subject" title={item.subject}>
          {family ? <EntityLink kind="family" name={family} variant="tag" className="sm" /> : (
            <>
              {label.lead && `${label.lead} `}
              {named ? cut(label.name) : <span className="rv-whole"><span className="mono">{cut(label.name)}</span>{label.tail && ','}</span>}
              {label.tail && `${named ? ',' : ''} ${label.tail}`}
            </>
          )}
        </span>
        {records.map(([name, kind]) => <Fragment key={name}>{' '}<EntityLink kind={kind as EntityKind} name={name} variant="tag" className="sm" /></Fragment>)}
        {item.project === '' && <> · <span className="rv-shared">Shared catalog</span></>}
        {' · '}
        <span className="rv-when">{isOpen ? when : <>Opened {when}</>}</span>
      </div>
    </div>
  );
}

// QueueCounts is how many items the Show switch's choices hold, as far as the queue has read them: the open ones
// from either list, every one once All was read.
export interface QueueCounts { open?: number; all?: number }

// Queue is the list under the page's toolbar. lead is the switches the page puts first in it; as a function it
// is given the counts for the Show switch.
export function Queue({ query, lead }: { query: URLSearchParams; lead: ReactNode | ((counts: QueueCounts) => ReactNode) }) {
  const session = useSession();
  const source = sourceOf(query);
  const status = statusOf(query);
  const list = useApi<ReviewList>('/admin/v1/catalog/review', { status, ...(source ? { source } : {}) });
  const items = useMemo(() => (list.data ? sortItems(list.data.items ?? []) : undefined), [list.data]);
  const tools = useListTools({ path: 'review', rows: items, fields: QUEUE_FIELDS, text: itemText, noun: NOUN, keep: KEEP });
  const admin = can(session, 'admin');
  const editor = can(session, 'change');

  // seen keeps the count of the list that is not on screen: All's while Open shows. One source's items are a list
  // of their own, so its counts start again.
  const [seen, setSeen] = useState<QueueCounts & { source?: string }>({});
  useEffect(() => {
    if (!items) return;
    const open = items.filter((i) => i.status === 'open').length;
    setSeen((was) => ({ ...(was.source === source ? was : { source }), open, ...(status === 'all' ? { all: items.length } : {}) }));
  }, [items, status, source]);
  const counts: QueueCounts = seen.source === source ? { open: seen.open, all: seen.all } : {};
  // The Review tab says how many items are open, on every tab of Models: one source's items are not the queue's,
  // so the shell reads the number then, and again after a decision made here.
  useTabCount('review', counts.open, { skip: !!source, changed: items });

  // One form is open at a time: opening another row's, or the row's other action, closes it.
  const [form, setForm] = useState<{ id: number; action: Action } | null>(null);
  const columns = useMemo<Column<ReviewItem>[]>(() => {
    const press = (item: ReviewItem, action: Action, label: string, quiet = false) => {
      const on = form?.id === item.id && form.action === action;
      return (
        <Button id={actId(item.id, action)} size="sm" variant={quiet ? 'ghost' : 'outline'} aria-expanded={on} aria-controls={on ? formId(item.id) : undefined}
          onClick={() => setForm(on ? null : { id: item.id, action })}>
          {label}
        </Button>
      );
    };
    return [
      // The mark's column is as narrow as the mark, so its header is for a screen reader.
      { key: 'status', header: <span className="sr">Status</span>, label: 'Status', icon: true, hideable: false,
        cell: (i) => <StatusIcon {...markOf(i)} /> },
      { key: 'what', header: 'What needs a decision', hideable: false, cell: (i) => <What item={i} editor={editor} /> },
      {
        // Read from its left, in a column of one width (review.css): the outlined button of every row starts at
        // the same place, under the column's header.
        key: 'act', header: 'Action', hideable: false, phone: 'line', phoneLabel: false,
        cell: (i) => {
          const accept = i.status === 'open' && admin && acceptable(i);
          const reject = i.status === 'open' && editor;
          const reopen = reopens(i) && editor;
          if (!accept && !reject && !reopen) return null;
          // Every row has the same two shapes in the same places: an outlined button first, a quiet text button
          // after it. The outlined one is the action that puts nothing at risk. Accepting a guard item skips a
          // guard (it runs the source without them, or writes the price a guard held), so there the outlined button
          // is the one that keeps what is stored and accepting is the quiet one, whatever the price would move by;
          // the form that skips the guard warns before its button. On every other row accepting is the outlined one:
          // it maps an id or keeps what is there.
          const risky = i.kind === 'guard';
          const acceptButton = accept && press(i, 'accept', labelOf(i, 'accept'), risky);
          const rejectButton = reject && press(i, 'reject', labelOf(i, 'reject'), !risky);
          return (
            <div className="rv-acts">
              {risky ? <>{rejectButton}{acceptButton}</> : <>{acceptButton}{rejectButton}</>}
              {reopen && press(i, 'reopen', labelOf(i, 'reopen'))}
            </div>
          );
        },
      },
    ];
  }, [admin, editor, form]);

  // shown is the open form's row, when the item can still take that action.
  const shown = (i: ReviewItem) => form?.id === i.id && (form.action === 'reopen' ? reopens(i) : i.status === 'open');
  const close = () => {
    const was = form;
    setForm(null);
    if (was) document.getElementById(actId(was.id, was.action))?.focus();
  };

  return (
    <>
      <Toolbar label="Review">
        {typeof lead === 'function' ? lead(counts) : lead}
        <SearchField {...tools.search} placeholder="Search review items" help={HELP} />
        <FilterBuilder {...tools.builder} />
      </Toolbar>
      {/* A held source's inbox item opens the queue at that source's guard items. The line comes with the list, as
          it always has, so the page does not shift twice while it loads. */}
      {source && list.data && (
        <p className="muted rv-plain rv-hint rv-lead">
          Showing only the guard items of source {cut(source)}. <a className="link" href={reviewHref(query, { source: undefined })}>Show all</a>
        </p>
      )}
      <ListBody className="rv-list" label="Review items" loading={list.loading && !list.data} error={list.error} onRetry={list.reload} {...tools.body}
        empty={{
          icon: 'check-circle',
          title: 'Nothing to review',
          body: 'bobr opens an item when it will not decide alone: an id it cannot match, a guard, a hold.',
          action: status === 'all'
            ? <Button href={href('catalog')}>Open the catalog</Button>
            : <Button href={reviewHref(query, { status: 'all' })}>Show all items</Button>,
        }}>
        <DataTable label="Review items" rows={tools.rows} columns={columns} rowKey={(i) => String(i.id)} stickyHeader
          rowClass={() => 'rv-item'}
          subRows={(i) => (form && shown(i) ? (
            <Decide
              key={form.action}
              item={i}
              action={form.action}
              onCancel={close}
              onDone={() => {
                toast(`${DONE[form.action]} the review item about ${aboutOf(i)}.`);
                close();
                list.reload();
              }}
            />
          ) : undefined)} />
      </ListBody>
    </>
  );
}
