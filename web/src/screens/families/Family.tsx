// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// One family: its header with its state, its version and its facts as chips, where it stands now, the timeline
// of its moves with the messages each sent, and Move, the page's one filled button, with Revert in the More menu.
import { useEffect, useRef, useState } from 'react';
import { api, ApiError } from '../../api/client';
import { ago, NONE } from '../../lib/format';
import { useApi } from '../../lib/useApi';
import { can, useSession } from '../../session/session';
import { href, navigate } from '../../shell/route';
import { Chip } from '../../ui/Chip';
import { EntityLink } from '../../ui/EntityLink';
import { Button, Card, CardHeader, EmptyState, ErrorState, Icon, PageHeader } from '../../ui/kit';
import { MoreMenu } from '../../ui/MoreMenu';
import { StatusIcon, StatusMark } from '../../ui/StatusIcon';
import { KeyValues } from '../../ui/ValueRows';
import { DeleteObjectDialog } from '../registry/DeleteObject';
import {
  byMove, catalogFamilyHref, catalogHref, changeText, editRole, evalText, familyNotices, familyPath, familySpec, familyState, objectPath,
} from './families';
import { FollowPanel, FollowSwitch, MovePanel, RevertPanel } from './Forms';
import type { ApiObject, FamilyStatus, Follow, Move, MoveList, Notice, NoticeList } from './types';

const PAGE = 100;

const messageOf = (e: unknown) => (e instanceof ApiError ? e.message : 'Something went wrong.');

interface Pages { notices: Notice[]; next: string; error?: unknown; more?: unknown }

// useNotices reads the project's notices a page at a time; more appends the next page while the
// server gives a next_cursor. reload starts again from the newest, and drops the answer of a more
// it started before.
function useNotices(): { pages: Pages | null; busy: boolean; more(): void; reload(): void } {
  const [pages, setPages] = useState<Pages | null>(null);
  const [tick, setTick] = useState(0);
  const [busy, setBusy] = useState(false);
  const generation = useRef(0);
  useEffect(() => {
    let live = true;
    api.get<NoticeList>('/admin/v1/notices', { limit: PAGE }).then(
      (l) => live && setPages({ notices: l.notices ?? [], next: l.next_cursor ?? '' }),
      (error: unknown) => live && setPages({ notices: [], next: '', error }),
    );
    return () => {
      live = false;
    };
  }, [tick]);
  const more = async () => {
    if (!pages?.next) return;
    const asked = generation.current;
    setBusy(true);
    try {
      const l = await api.get<NoticeList>('/admin/v1/notices', { limit: PAGE, cursor: pages.next });
      if (asked !== generation.current) return;
      setPages((p) => p && { ...p, notices: [...p.notices, ...(l.notices ?? [])], next: l.next_cursor ?? '', more: undefined });
    } catch (e) {
      if (asked === generation.current) setPages((p) => p && { ...p, more: e });
    } finally {
      setBusy(false);
    }
  };
  const reload = () => {
    generation.current++;
    setTick((t) => t + 1);
  };
  return { pages, busy, more: () => void more(), reload };
}

// FAMILY_EVENTS names each notice type the server sends of a family (internal/modelcat, addText("family.")) in words.
const FAMILY_EVENTS: Record<string, string> = {
  'family.moved': 'Moved to another model',
  'family.measured': 'Measured after the move',
  'family.reverted': 'Moved back',
  'family.waiting': 'Waiting to move',
  'family.held': 'Held back by a check',
  'family.eval_reported': 'Eval finished',
};

// Message is one notice: what it is, when, and its plain text as it was sent. A type this build does not know
// shows as written, in mono.
function Message({ n }: { n: Notice }) {
  const known = Object.hasOwn(FAMILY_EVENTS, n.type);
  return (
    <div className="fm-m">
      <div className="fm-meta">
        {known ? <span title={n.type}>{FAMILY_EVENTS[n.type]}</span> : <span className="mono">{n.type}</span>}
        <span>{ago(n.created_at)}</span>
      </div>
      <pre className="fm-msg">{n.text}</pre>
    </div>
  );
}

// MoveEntry is one move, its status mark first; current marks the move the family runs now. The mark and its
// words are the kit's for the move's status: green for a move that stands, the grey slash for one taken back.
function MoveEntry({ m, current, notices }: { m: Move; current: boolean; notices: Notice[] }) {
  const evals = m.evals ?? [];
  return (
    <div className="fm-move">
      <StatusMark className="fm-mark" size={14} value={m.status} />
      <div className="fm-move-b">
        <div className="fm-move-h">
          {/* The two models, each the kit's link to its page; a model the project no longer has still opens its address. */}
          <span className="fm-move-t">
            <EntityLink kind="model" name={m.from_model} />
            {/* The kit's arrow, said "to": no arrow is a character of the text. */}
            <span className="fm-to" role="img" aria-label="to"><Icon name="arrow" size={12} /></span>
            <EntityLink kind="model" name={m.to_model} />
          </span>
          <a className="ent mono" href={catalogHref(m.to_catalog)}>{m.to_catalog}</a>
          {current && <Chip size="sm">Current</Chip>}
        </div>
        <div className="fm-meta">
          <span>{m.trigger === 'catalog' ? 'Moved by the catalog' : 'Moved by a person'}</span>
          <span>{ago(m.created_at)}</span>
        </div>
        <ul className="fm-facts">
          <li>{`Predicted: ${changeText(m.predicted)}`}</li>
          <li>{m.measured_at ? `Measured: ${changeText(m.measured)}` : 'Measured: 7 days after the move'}</li>
          {evals.length ? (
            <li>
              Evals:
              <ul className="fm-evals">{evals.map((e, i) => <li key={i}>{evalText(e)}</li>)}</ul>
            </li>
          ) : (
            <li>Evals: none started</li>
          )}
        </ul>
        {notices.map((n) => <Message key={n.id} n={n} />)}
      </div>
    </div>
  );
}

type Open = { what: 'follow'; to: Follow } | { what: 'move' } | { what: 'revert'; last: Move } | { what: 'delete' };

export function FamilyPage({ name }: { name: string }) {
  const session = useSession();
  const object = useApi<ApiObject>(objectPath(name));
  const status = useApi<FamilyStatus>(familyPath(name, 'status'));
  const moves = useApi<MoveList>(familyPath(name, 'moves'));
  const notices = useNotices();
  const [open, setOpen] = useState<Open | null>(null);

  const o = object.data;
  const spec = o && familySpec(o);
  const list = moves.data?.moves ?? [];
  const last = list[0];
  const editor = spec !== undefined && can(session, editRole(spec));
  const reloadAll = () => {
    object.reload();
    status.reload();
    moves.reload();
    notices.reload();
  };
  const failed = object.error ?? status.error;

  // The family's state, as the list's mark and its words. The mark carries the name, so a screen reader says the
  // state once, and a phone keeps the mark and leaves the words out.
  const state = spec && status.data ? familyState(spec, status.data) : undefined;
  // Revert is in the More menu at all times, off with its reason while the family has no move that stands. Delete
  // ends the menu, in red. Until the moves are read the page does not know whether one stands, and the reason
  // says that: a family that has a move is not said to have none.
  const revertable = last?.status === 'moved' ? last : undefined;
  const noRevert = moves.error !== undefined ? `The moves were not read: ${messageOf(moves.error)}`
    : moves.data === undefined ? 'Reading the moves.' : 'The family has no move to revert.';
  // While the page shows an error it draws no dialog, so it offers no button that opens one.
  const header = (
    <PageHeader
      icon="graph"
      className="fm-page-hdr"
      crumbs={[{ label: 'Families', href: href('families') }]}
      title={name}
      status={(o || state) && (
        <>
          {o && <Chip outline mono aria-label={`Version ${o.version}`} title={`Version ${o.version}`}>v{o.version}</Chip>}
          {state && (
            <span className="fm-state">
              <StatusIcon tone={state.tone} label={state.label} />
              <span className="fm-state-w" aria-hidden="true">{state.label}</span>
            </span>
          )}
        </>
      )}
      // The facts: the model it runs, the catalog family it follows, whether only an admin changes it, and its
      // last change. Each chip says what it is by its icon or its words.
      facts={!failed && o && spec && (
        <>
          <EntityLink kind="model" name={spec.current} variant="tag" />
          <Chip outline mono icon="book" href={catalogFamilyHref(spec.catalog_family)} aria-label={`Catalog family ${spec.catalog_family}`}>
            {spec.catalog_family}
          </Chip>
          {spec.locked && <Chip icon="lock">Locked</Chip>}
          <Chip icon="clock">{`Updated ${ago(o.updated_at)} by ${o.updated_by}`}</Chip>
        </>
      )}
      actions={!failed && editor && (
        <>
          <MoreMenu label={`More for family ${name}`} items={[{
            key: 'revert', label: 'Revert the last move', icon: 'undo',
            hint: revertable ? `Back to ${revertable.from_model}` : undefined,
            disabled: !revertable, reason: noRevert,
            run: () => revertable && setOpen({ what: 'revert', last: revertable }),
          }, { key: 'delete', label: 'Delete', icon: 'trash', danger: true, run: () => setOpen({ what: 'delete' }) }]} />
          <Button size="sm" variant="primary" onClick={() => setOpen({ what: 'move' })}>Move</Button>
        </>
      )}
    />
  );
  if (failed instanceof ApiError && failed.status === 404) {
    return (
      <>
        {header}
        <EmptyState gone icon="graph" title={`No family named ${name}`} action={<Button href={href('families')}>All families</Button>}>
          No family of this project has this name.
        </EmptyState>
      </>
    );
  }
  if (failed) return <>{header}<ErrorState error={failed} onRetry={reloadAll} /></>;
  const s = status.data;
  if (!o || !spec || !s) return header;

  const mine = familyNotices(notices.pages?.notices ?? [], name);
  const grouped = byMove(list, mine);
  let timeline;
  if (moves.error) timeline = <p className="fm-note field-err" role="alert">{messageOf(moves.error)}</p>;
  else if (!moves.data) timeline = null;
  else if (!list.length) {
    timeline = (
      <EmptyState className="sm" icon="hist" title="No moves yet"
        action={editor && <Button size="sm" onClick={() => setOpen({ what: 'move' })}>Move</Button>}>
        A move shows here when the family follows a new release or someone moves it.
      </EmptyState>
    );
  } else timeline = list.map((m, i) => <MoveEntry key={m.id} m={m} current={i === 0 && m.status === 'moved'} notices={grouped.of.get(m.id) ?? []} />);

  return (
    <>
      {header}
      <div className="scroll">
        <div className="content">
          <Card>
            <CardHeader title="Now" />
            <KeyValues plain className="fm-now" rows={[
              ['Current model', <EntityLink kind="model" name={spec.current} variant="tag" />],
              // A catalog family is an id, lab/line: the code font, as the catalog's own pages write it.
              ['Catalog family', <a className="ent mono" href={catalogFamilyHref(spec.catalog_family)}>{spec.catalog_family}</a>],
              ['Follow', (
                <>
                  <FollowSwitch name={name} spec={spec} onPick={(to) => setOpen({ what: 'follow', to })} />
                  {spec.locked && <p className="fm-sub">Locked: only an admin changes, moves or reverts it.</p>}
                </>
              )],
              ['Newest served', s.newest_served
                ? <a className="ent mono" href={catalogHref(s.newest_served)}>{s.newest_served}</a>
                : <span className="none">{NONE}</span>],
              ['Waiting', s.waiting ? (
                <>
                  <span className="fm-wait">
                    <StatusMark value="waiting" size={14} />
                    <a className="ent mono" href={catalogHref(s.waiting.model)}>{s.waiting.model}</a>
                  </span>
                  <p className="fm-sub">{s.waiting.reason}</p>
                </>
              ) : <span className="muted">Nothing waits</span>],
              ['Skipped', s.skipped?.length ? (
                <>
                  <span className="fm-ids">
                    {s.skipped.map((id) => <a key={id} className="ent mono" href={catalogHref(id)}>{id}</a>)}
                  </span>
                  <p className="fm-sub">The catalog never moves back to these by itself.</p>
                </>
              ) : <span className="none">{NONE}</span>],
            ]} />
          </Card>
          <Card className="fm-gap">
            <CardHeader title="Moves" />
            <div className="fm-line">{timeline}</div>
            {notices.pages?.error !== undefined && <p className="fm-note field-err" role="alert">{messageOf(notices.pages.error)}</p>}
            {notices.pages?.next && (
              <div className="fm-more">
                <Button size="sm" variant="ghost" disabled={notices.busy} onClick={notices.more}>Load more messages</Button>
                {notices.pages.more !== undefined && <span className="field-err" role="alert">{messageOf(notices.pages.more)}</span>}
              </div>
            )}
          </Card>
          {grouped.before.length > 0 && (
            <Card className="fm-gap">
              <CardHeader title="Before any move" />
              <div className="fm-before">{grouped.before.map((n) => <Message key={n.id} n={n} />)}</div>
            </Card>
          )}
        </div>
      </div>
      {open?.what === 'follow' && (
        <FollowPanel
          object={o}
          follow={open.to}
          onClose={() => setOpen(null)}
          onDone={() => {
            object.reload();
            status.reload();
          }}
        />
      )}
      {open?.what === 'move' && <MovePanel name={name} onClose={() => setOpen(null)} onDone={reloadAll} />}
      {open?.what === 'revert' && <RevertPanel name={name} last={open.last} onClose={() => setOpen(null)} onDone={reloadAll} />}
      {/* A deleted family has no page: the list opens, and the toast says what was deleted. */}
      {open?.what === 'delete' && (
        <DeleteObjectDialog kind="family" noun="family" object={o} onClose={() => setOpen(null)} onDeleted={() => navigate(href('families'))}
          onChanged={reloadAll} />
      )}
    </>
  );
}
