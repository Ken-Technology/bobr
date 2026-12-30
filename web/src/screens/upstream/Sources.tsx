// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// SourcesCard is "Where bobr looks": each vendor's own model list and the public catalogs, with their last check,
// and a sync of one source, of every vendor, or of everything. An admin of the catalog admin project turns a source
// on or off from its row's menu.
import { type ReactElement, useState } from 'react';
import { api } from '../../api/client';
import { count } from '../../lib/format';
import { editRole, headerProblem } from '../../lib/objects';
import { useApi } from '../../lib/useApi';
import { can, useSession } from '../../session/session';
import { href } from '../../shell/route';
import { type Column, DataTable } from '../../ui/DataTable';
import { EntityLink, entityHref } from '../../ui/EntityLink';
import { ConfirmDialog } from '../../ui/form';
import { Button, Card, CardHeader, EmptyState, ErrorState } from '../../ui/kit';
import { MoreMenu } from '../../ui/MoreMenu';
import { StatusMark } from '../../ui/StatusIcon';
import { toast } from '../../ui/Toast';
import { useReloadInbox } from '../inbox/count';
import {
  checkable, every, type Shown, type Source, SOURCES, sourceGives, sourceLabel, sourceState, switchedText, switchName, switchSentence,
  SYNC, type SyncResult, syncText, type VendorList, vendorState,
} from './sources';

// The status mark first, then the words: the mark is decoration here, the words say it.
const lastCheck = (st: Shown) => <StatusMark className="up-check" tone={st.tone} word={st.text} />;

// ALL is busy's value while every source that is on syncs; no source name holds a *.
const ALL = '*';

// Where the table of catalogs sends a person to read what a source is and how to add a file of their own. The
// chapter is outside the app, so it opens in a new tab.
const SOURCE_DOCS = 'https://github.com/Ken-Technology/bobr/blob/main/docs/upstream.md#sources-and-their-status';

// noVendors says the project has no vendor at all: the table of vendor lists then leads to adding one, not to the
// vendors it has.
export function SourcesCard({ canCheck, noVendors }: { canCheck: boolean; noVendors?: boolean }): ReactElement {
  const mayAdd = can(useSession(), editRole('vendor'));
  const list = useApi<{ sources: Source[] }>(SOURCES);
  const reloadInbox = useReloadInbox();
  // busy is the source a sync runs now, ALL for everything: its button reads Checking..., and the others are held.
  const [busy, setBusy] = useState<string>();
  const held = busy !== undefined;
  const label = (key: string, idle: string) => (busy === key ? 'Checking...' : idle);
  const [said, setSaid] = useState<{ text: string; error?: boolean }>();

  // check syncs one source, or every source that is on when source is undefined. No note: a sync writes no
  // config, so it sends no X-Bobr-Reason.
  const check = async (source?: string) => {
    if (held) return;
    setBusy(source ?? ALL);
    setSaid(undefined);
    try {
      const res = await api.send<SyncResult>('POST', SYNC, undefined, source ? { query: { source } } : {});
      setSaid({ text: syncText(res) });
      list.reload();
      reloadInbox();
    } catch (e) {
      setSaid({ text: (e as Error).message, error: true });
    } finally {
      setBusy(undefined);
    }
  };

  // turning is the source whose Turn on or Turn off was picked and the state it would go to; the dialog asks before the write.
  const [turning, setTurning] = useState<{ source: Source; on: boolean }>();
  const [sending, setSending] = useState(false);
  const [turnError, setTurnError] = useState<string>();
  const closeTurn = () => {
    setTurning(undefined);
    setTurnError(undefined);
  };
  // turn writes the source's catalog_source object with enabled alone: an audited registry write, with the note.
  const turn = async (note: string) => {
    if (!turning || sending) return;
    const problem = note ? headerProblem(note) : undefined;
    if (problem) return setTurnError(problem);
    setSending(true);
    setTurnError(undefined);
    try {
      await api.send('PUT', `${SOURCES}/${encodeURIComponent(turning.source.name)}`, { enabled: turning.on }, { reason: note || undefined });
      // The card's line is for what a check found: turning a source is a write, and says so in a toast as every write does.
      setSaid(undefined);
      toast(switchedText(turning.source, turning.on));
      closeTurn();
      list.reload();
    } catch (e) {
      setTurnError((e as Error).message);
    } finally {
      setSending(false);
    }
  };
  // acts is what can be done with a source, at the end of its row or of the vendors' heading: Check now, then its menu,
  // which turns it on or off. The menu is only where the server says the caller may change the source, never for the
  // snapshot, which loads once into an empty catalog. Whether it is on is the row's status to say.
  const mayTurn = (s: Source) => s.editable && s.kind !== 'seed';
  const acts = (s: Source, checkLabel: string) => (
    <span className="up-acts">
      {canCheck && checkable(s) && (
        <Button size="sm" variant="ghost" held={held} aria-label={checkLabel} onClick={() => check(s.name)}>{label(s.name, 'Check now')}</Button>
      )}
      {mayTurn(s) && (
        <MoreMenu label={`More for ${switchName(s)}`}
          items={[{ key: 'turn', label: s.enabled ? 'Turn off' : 'Turn on', run: () => setTurning({ source: s, on: !s.enabled }) }]} />
      )}
    </span>
  );

  const all = list.data?.sources ?? [];
  const vendors = all.find((s) => s.kind === 'vendors');
  const catalogs = all.filter((s) => s.kind !== 'vendors');

  // GRID is the columns both tables share, so Last check and what a row does line up across the card: name 180px,
  // details the rest, how often 120px, last check 240px, then Check now and the menu in one column of 152px. A column
  // that does not apply to a table is blank, and a phone leaves it out.
  const ACTS = '152px';
  const hasActs = canCheck || catalogs.some(mayTurn);
  const blank = <T,>(key: string, width: string): Column<T> => ({ key, header: '', width, hidePhone: true, cell: () => false });

  const vendorCols: Column<VendorList>[] = [
    { key: 'vendor', header: 'Vendor', width: '180px', cell: (v) => <EntityLink kind="vendor" name={v.vendor} preview={false} /> },
    { key: 'listed', header: 'Models listed', cell: (v) => count(v.listed) },
    blank('every', '120px'),
    {
      // The cell says what it is, so a phone draws no label before it.
      key: 'last', header: 'Last check', width: '240px', phoneLabel: false,
      // A vendor whose list failed links its page, where its key and its address are set.
      cell: (v) => {
        const st = vendorState(v);
        if (st.tone !== 'fail') return lastCheck(st);
        return <>{lastCheck(st)}<a className="link up-fix" href={entityHref('vendor', v.vendor)}>Open the vendor page</a></>;
      },
    },
    ...(hasActs ? [blank<VendorList>('acts', ACTS)] : []),
  ];
  const sourceCols: Column<Source>[] = [
    {
      key: 'source', header: 'Source', width: '180px',
      // A file source's name is its catalog_source object's: a name, in the text face as a built-in source's label
      // is. The file it reads is a path, in the code font.
      cell: (s) => s.kind === 'file'
        ? <>{s.name}{s.location && <div className="mono muted up-note">{s.location}</div>}</>
        : sourceLabel(s),
    },
    { key: 'gives', header: 'What it gives', hidePhone: true, cell: (s) => sourceGives(s) },
    { key: 'every', header: 'How often', width: '120px', hidePhone: true, cell: (s) => <span className="up-nw">{s.kind === 'seed' ? 'Once' : every(s.every_seconds)}</span> },
    { key: 'last', header: 'Last check', width: '240px', phoneLabel: false, cell: (s) => lastCheck(sourceState(s)) },
  ];
  if (hasActs) {
    sourceCols.push({
      key: 'acts', header: '', label: 'Actions', align: 'right', width: ACTS, phoneAside: true,
      cell: (s) => (canCheck && checkable(s)) || mayTurn(s) ? acts(s, `Check ${sourceLabel(s)} now`) : false,
    });
  }

  return (
    <Card className="up-src">
      <CardHeader title="Where bobr looks">
        {canCheck && <Button size="sm" held={held} onClick={() => check()}>{label(ALL, 'Check everything now')}</Button>}
      </CardHeader>
      <p className="up-desc">
        A vendor's own list wins. The public catalogs fill in what a vendor does not publish, such as a retirement date.
      </p>
      {/* Always mounted, so a screen reader reads each new line. */}
      <div role="status" className={said?.error ? 'dlg-err up-said' : 'up-said'}>{said?.text}</div>
      {list.error ? <ErrorState error={list.error} onRetry={list.reload} /> : list.data && (
        <>
          <div className="up-h">
            <div className="up-hl">
              <h3>Your vendors' lists</h3>
              {vendors && <span className="muted">{every(vendors.every_seconds)}</span>}
              {/* The run as a whole: off, never run or failed says why every row below is stale. */}
              {vendors && sourceState(vendors).tone !== 'ok' && lastCheck(sourceState(vendors))}
            </div>
            {/* At the card's right edge, so its Check now and menu line up with each source's. */}
            {vendors && acts(vendors, 'Check every vendor now')}
          </div>
          <DataTable label="Vendor lists" rows={vendors?.vendors ?? []} rowKey={(v) => v.vendor} columns={vendorCols}
            empty={noVendors ? (
              <EmptyState className="sm" icon="vendor" title="No vendor lists yet"
                action={<Button size="sm" href={href('vendors')}>{mayAdd ? 'Add a vendor' : 'Open Vendors'}</Button>}>
                bobr reads the model list of each vendor that publishes one.
              </EmptyState>
            ) : (
              <EmptyState className="sm" icon="vendor" title="No vendor list to read" action={<Button size="sm" href={href('vendors')}>Open Vendors</Button>}>
                No vendor of this project has a list bobr can read.
              </EmptyState>
            )} />
          <div className="up-h"><h3>Public catalogs and files</h3></div>
          <DataTable label="Catalog sources" rows={catalogs} rowKey={(s) => s.name} columns={sourceCols}
            empty={(
              <EmptyState className="sm" icon="book" title="No catalog sources" action={<Button size="sm" href={SOURCE_DOCS} newTab icon="ext">How sources work</Button>}>
                A public catalog or a catalog file fills in what a vendor does not publish.
              </EmptyState>
            )} />
        </>
      )}
      {turning && (
        <ConfirmDialog
          title={`Turn ${turning.on ? 'on' : 'off'} ${switchName(turning.source)}?`}
          confirmLabel={turning.on ? 'Turn on' : 'Turn off'}
          note
          busy={sending}
          error={turnError}
          onConfirm={turn}
          onClose={closeTurn}
        >
          <p>{switchSentence(turning.source, turning.on)}</p>
        </ConfirmDialog>
      )}
    </Card>
  );
}
