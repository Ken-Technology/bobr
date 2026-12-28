// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// Feedback is a step's scores and comments. Both lists are the trace's, so a trace that is open reads each once
// (FeedbackLists) and every step it shows picks its own out of them: moving from step to step, or to another
// view and back, asks the server nothing. A panel drawn outside one reads the two lists itself.
//
// A score shows on its span, on the span of its call when it has no span, and on the root span when
// it has neither (a score on the trace). Scores are added through POST /v1/scores, a gateway route
// that takes an API key only: the sign-in cookie never authenticates it, so a cookie sign-in gets
// the CLI command instead of the form. DELETE /v1/scores, also key-only, withdraws one; this panel does not.
// Adding a score, adding a comment and deleting one each end with a toast; Delete is the kit's danger button.
//
// A comment shows on its span, or on the root span when it has none. The key that posted it, or an
// admin, deletes one: each comment's can_delete says whether the server lets the caller, since a
// comment an admin imported in someone's name is not theirs to delete. A sensitive trace keeps none.
// Score and comment text comes from people and apps: it is only ever React text, never markup.
import { createContext, type FormEvent, type ReactElement, type ReactNode, useCallback, useContext, useEffect, useState } from 'react';
import { api, ApiError } from '../../api/client';
import type { components } from '../../api/schema';
import { ago, count, decimal } from '../../lib/format';
import { useApi } from '../../lib/useApi';
import { can, useSession } from '../../session/session';
import { Section } from '../../ui/form';
import { Button, Field, Icon, IconButton, Pill } from '../../ui/kit';
import { toast } from '../../ui/Toast';
import type { TraceDetail, TraceSpan } from './traces';

type S = components['schemas'];
// TraceScore is an evals score with the target task 50 gives it; the generated Score and
// TraceScoreList do not carry the target yet.
export type TraceScore = S['Score'] & { trace_id?: string; span_id?: string; session_id?: string };
type Comment = S['TraceComment'];

// COMMENT_MAX is the longest comment, in characters.
export const COMMENT_MAX = 4000;

interface Target { trace: TraceDetail['trace']; span: TraceSpan; root: boolean }
type Read<T> = ReturnType<typeof useApi<T>>;
type ScoreList = { scores: TraceScore[] };
type CommentList = S['CommentList'];

const scoresPath = (traceId: string) => `/admin/v1/traces/${encodeURIComponent(traceId)}/scores`;
const COMMENTS = '/admin/v1/comments';

// Kept is an open trace's two lists, and want, which a step calls when it comes on screen: the lists are read
// from then on, so a trace opened on a view with no step beside it reads neither.
const Kept = createContext<{ scores: Read<ScoreList>; comments: Read<CommentList>; want(): void } | null>(null);

// FeedbackLists keeps one trace's scores and comments for the steps drawn inside it. It reads each once a step
// asks, and again only after a score or a comment was added or deleted, or when the trace changes.
export function FeedbackLists({ traceId, children }: { traceId: string; children: ReactNode }): ReactElement {
  const [wanted, setWanted] = useState(false);
  const scores = useApi<ScoreList>(wanted ? scoresPath(traceId) : null);
  const comments = useApi<CommentList>(wanted ? COMMENTS : null, { trace: traceId });
  const want = useCallback(() => setWanted(true), []);
  return <Kept.Provider value={{ scores, comments, want }}>{children}</Kept.Provider>;
}

// useList is one of the two lists: the open trace's kept one, else this panel's own read.
function useList<T>(kept: Read<T> | undefined, want: (() => void) | undefined, path: string, query?: Parameters<typeof useApi>[1]): Read<T> {
  const own = useApi<T>(kept ? null : path, query);
  useEffect(() => want?.(), [want]);
  return kept ?? own;
}

const messageOf = (e: unknown) => (e instanceof ApiError ? e.message : 'bobr did not answer. Try again.');

function Unread({ what, onRetry }: { what: string; onRetry(): void }) {
  return <p className="tv-note">{`${what} could not be read.`} <button type="button" className="tv-fb-link" onClick={onRetry}>Try again</button></p>;
}

// onCount hears how many scores and comments the step has, once both lists are read: the count a step's
// Feedback tab shows.
export function Feedback({ trace, span, onCount }: { trace: TraceDetail['trace']; span: TraceSpan; onCount?(n: number): void }) {
  const t = { trace, span, root: span.span_id === trace.root_span_id };
  const [scores, setScores] = useState<number>();
  const [comments, setComments] = useState<number>();
  useEffect(() => {
    if (scores !== undefined && comments !== undefined) onCount?.(scores + comments);
  }, [scores, comments, onCount]);
  return <><Scores {...t} onCount={setScores} /><Comments {...t} onCount={setComments} /></>;
}

// useCount tells onCount how many of a read list are the step's: nothing while it loads, 0 when it failed.
function useCount(n: number | undefined, failed: boolean, onCount: (n: number) => void) {
  const told = failed ? 0 : n;
  useEffect(() => {
    if (told !== undefined) onCount(told);
  }, [told, onCount]);
}

// scoreValue is a score as it was sent, to four decimals at most: every whole digit stays (12345 is "12345", not
// a number rounded to four digits), a long fraction is cut ("0.8235"), and what rounds to nothing is "0". A score
// is a value a caller chose, an id as much as an amount, so it has no thousands separators and never an exponent.
export function scoreValue(v: number): string {
  return decimal(Number(v.toFixed(4)) || 0);
}

function Scores({ onCount, ...t }: Target & { onCount(n: number): void }) {
  const { trace, span, root } = t;
  const session = useSession();
  const kept = useContext(Kept);
  const list = useList<ScoreList>(kept?.scores, kept?.want, scoresPath(trace.trace_id));
  const mine = (list.data?.scores ?? []).filter((s) => (s.span_id ? s.span_id === span.span_id : s.call_id ? s.call_id === span.call_id : root));
  useCount(list.data && mine.length, !!list.error, onCount);
  const cmd = `bobr score add --trace ${trace.trace_id}${root ? '' : ` --span ${span.span_id}`} --name <name> --value <value>`;
  return (
    <Section className="tv-fb" title="Scores">
      {list.error ? <Unread what="Scores" onRetry={list.reload} /> : list.data && !mine.length && <p className="tv-note">No scores on this step.</p>}
      {mine.map((s) => (
        <div key={s.id} className="tv-fb-item">
          <div className="tv-fb-h">
            <b>{s.name}</b>
            {typeof s.value === 'number' && <span className="mono">{scoreValue(s.value)}</span>}
            {s.choice && <span>{s.choice}</span>}
            <Pill tone="neutral">{s.source}</Pill>
            <span className="muted">{ago(s.created_at)}</span>
          </div>
          {s.comment && <p className="tv-fb-text">{s.comment}</p>}
        </div>
      ))}
      {session.mode === 'key' ? <ScoreForm {...t} onDone={list.reload} /> : (
        <>
          <p className="tv-note">Scoring from the app needs an API key sign-in. From a terminal:</p>
          <code className="tv-fb-cmd mono">{cmd}</code>
        </>
      )}
    </Section>
  );
}

const EMPTY = { name: '', value: '', choice: '', comment: '' };

// ScoreForm sends one score with the app's own key, as the API client sends every request. Value
// wins over Choice. The comment is left out where bobr would drop it: on a sensitive span, and on
// the root, whose score is on the trace, when the trace is sensitive.
function ScoreForm({ trace, span, root, onDone }: Target & { onDone(): void }) {
  const [f, setF] = useState(EMPTY);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');
  const comment = !span.sensitive && !(root && trace.sensitive);
  const ready = f.name.trim() !== '' && (f.value !== '' || f.choice.trim() !== '');
  const set = (k: keyof typeof EMPTY) => (e: { target: { value: string } }) => setF((x) => ({ ...x, [k]: e.target.value }));
  const submit = async (e: FormEvent) => {
    e.preventDefault();
    if (!ready || busy) return;
    const score: Record<string, unknown> = { trace_id: trace.trace_id, name: f.name.trim() };
    if (!root) score.span_id = span.span_id;
    if (f.value !== '') score.value = Number(f.value);
    else score.choice = f.choice.trim();
    if (comment && f.comment.trim()) score.comment = f.comment.trim();
    setBusy(true);
    setError('');
    try {
      await api.send('POST', '/v1/scores', { scores: [score] });
      setF(EMPTY);
      onDone();
      toast('Added the score.');
    } catch (err) {
      setError(messageOf(err));
    } finally {
      setBusy(false);
    }
  };
  return (
    <form className="tv-fb-form" aria-label="Add a score" onSubmit={submit}>
      <div className="tv-fb-fields">
        <Field label="Name"><input className="input" value={f.name} onChange={set('name')} required /></Field>
        <Field label="Value"><input className="input" type="number" step="any" value={f.value} onChange={set('value')} /></Field>
        <Field label="Choice"><input className="input" value={f.choice} onChange={set('choice')} disabled={f.value !== ''} /></Field>
      </div>
      {comment && <Field label="Comment"><input className="input" value={f.comment} onChange={set('comment')} /></Field>}
      {error && <p className="tv-fb-err" role="alert">{error}</p>}
      <Button type="submit" size="sm" variant="primary" disabled={!ready || busy}>Add</Button>
    </form>
  );
}

function Comments({ onCount, ...t }: Target & { onCount(n: number): void }) {
  const { trace, span, root } = t;
  const session = useSession();
  const kept = useContext(Kept);
  const list = useList<CommentList>(kept?.comments, kept?.want, COMMENTS, { trace: trace.trace_id });
  const mine = (list.data?.comments ?? []).filter((c) => (c.span_id ? c.span_id === span.span_id : root));
  useCount(list.data && mine.length, !!list.error, onCount);
  return (
    <Section className="tv-fb" title="Comments">
      {list.error ? <Unread what="Comments" onRetry={list.reload} /> : list.data && !mine.length && <p className="tv-note">No comments on this step.</p>}
      {mine.map((c) => <CommentRow key={c.id} c={c} deletable={c.can_delete} onDone={list.reload} />)}
      {trace.sensitive
        ? <p className="note tv-fb-kept"><Icon name="shield" size={14} /><span>Comments are not kept on a sensitive trace</span></p>
        : can(session, 'change') && <CommentForm {...t} onDone={list.reload} />}
    </Section>
  );
}

// CommentRow asks inside the panel before it deletes; a refusal shows its message and keeps the comment.
// After a delete the buttons stay disabled until the reload drops the comment, so a second press
// cannot send a second DELETE.
function CommentRow({ c, deletable, onDone }: { c: Comment; deletable: boolean; onDone(): void }) {
  const [asking, setAsking] = useState(false);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');
  const remove = async () => {
    setBusy(true);
    setError('');
    try {
      await api.send('DELETE', `/admin/v1/comments/${encodeURIComponent(c.id)}`);
      onDone();
      toast('Deleted the comment.');
    } catch (err) {
      setError(messageOf(err));
      setAsking(false);
      setBusy(false);
    }
  };
  return (
    <div className="tv-fb-item">
      <div className="tv-fb-h">
        <b>{c.author}</b>
        <span className="muted">{ago(c.created_at)}</span>
        {deletable && !asking && <IconButton icon="trash" label="Delete comment" className="tv-fb-del" onClick={() => setAsking(true)} />}
      </div>
      <p className="tv-fb-text">{c.text}</p>
      {asking && (
        <div className="tv-fb-ask">
          <span>Delete this comment?</span>
          <Button size="sm" variant="danger" disabled={busy} onClick={remove}>Delete</Button>
          <Button size="sm" variant="ghost" disabled={busy} onClick={() => setAsking(false)}>Cancel</Button>
        </div>
      )}
      {error && <p className="tv-fb-err" role="alert">{error}</p>}
    </div>
  );
}

// CommentForm takes 1 to COMMENT_MAX characters, counted in code points, as the server counts them, not in UTF-16 units.
function CommentForm({ trace, span, root, onDone }: Target & { onDone(): void }) {
  const [text, setText] = useState('');
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');
  const n = [...text].length;
  const ok = text.trim() !== '' && n <= COMMENT_MAX;
  const submit = async (e: FormEvent) => {
    e.preventDefault();
    if (!ok || busy) return;
    setBusy(true);
    setError('');
    try {
      await api.send('POST', '/admin/v1/comments', root ? { trace_id: trace.trace_id, text } : { trace_id: trace.trace_id, span_id: span.span_id, text });
      setText('');
      onDone();
      toast('Added the comment.');
    } catch (err) {
      setError(messageOf(err));
    } finally {
      setBusy(false);
    }
  };
  return (
    <form className="tv-fb-form" aria-label="Add a comment" onSubmit={submit}>
      <textarea className="input" aria-label="New comment" rows={3} value={text} onChange={(e) => setText(e.target.value)} />
      {error && <p className="tv-fb-err" role="alert">{error}</p>}
      <div className="tv-fb-foot">
        <span className={n > COMMENT_MAX ? 'tv-fb-count over' : 'tv-fb-count'}>{`${count(n)} / ${count(COMMENT_MAX)}`}</span>
        <Button type="submit" size="sm" variant="primary" disabled={!ok || busy}>Comment</Button>
      </div>
    </form>
  );
}
