// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// SourcesCard is "Where bobr looks": each vendor's own model list and the public catalogs, with their last check,
// and a sync of one source, of every vendor, or of everything. An admin of the catalog admin project turns a source
// on or off with its switch.
import { type ReactElement, useState } from 'react';
import { api } from '../../api/client';
import { count } from '../../lib/format';
import { editRole, headerProblem } from '../../lib/objects';
import { useApi } from '../../lib/useApi';
import { can, useSession } from '../../session/session';
import { href } from '../../shell/route';
import { type Column, DataTable } from '../../ui/DataTable';
import { EntityLink, entityHref } from '../../ui/EntityLink';
import { ConfirmDialog, Switch } from '../../ui/form';
import { Button, Card, CardHeader, EmptyState, ErrorState } from '../../ui/kit';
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

  // turning is the source whose switch was clicked and the state it would go to; the dialog asks before the write.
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
      // The card's line is for what a check found: a switch is a write, and says so in a toast as every write does.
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
  // onOff is a source's switch: only where the server says the caller may change it, never for the snapshot, which
  // loads once into an empty catalog. Beside it its state reads On or Off, so it reads as a switch and not as the
  // label of a button near it; its name for a screen reader names the source.
  const onOff = (s: Source) => s.editable && s.kind !== 'seed' && (
    <Switch className="up-swt" aria-label={`${sourceLabel(s)} on`} label={s.enabled ? 'On' : 'Off'} checked={s.enabled}
      onChange={(on) => setTurning({ source: s, on })} />
  );

  const all = list.data?.sources ?? [];
  const vendors = all.find((s) => s.kind === 'vendors');
  const catalogs = all.filter((s) => s.kind !== 'vendors');

  // GRID is the columns both tables share, so Last check, the switches and Check now line up across the card: name
  // 180px, details the rest, how often 120px, last check 240px, then the switch and the button 96px each. A column
  // that does not apply to a table is blank, and a phone leaves it out.
  const hasSwitch = catalogs.some((s) => s.editable);
  const blank = <T,>(key: string, width: string): Column<T> => ({ key, header: '', width, hidePhone: true, cell: () => false });
  const ends = <T,>(): Column<T>[] => [...(hasSwitch ? [blank<T>('on', '96px')] : []), ...(canCheck ? [blank<T>('check', '96px')] : [])];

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
    ...ends<VendorList>(),
  ];
  const sourceCols: Column<Source>[] = [
    {
      key: 'source', header: 'Source', width: '180px',
      // A file source's name is its catalog_source object's, so it is mono; a built-in source shows its label.
      cell: (s) => s.kind === 'file'
        ? <><span className="mono">{s.name}</span>{s.location && <div className="mono muted up-note">{s.location}</div>}</>
        : sourceLabel(s),
    },
    { key: 'gives', header: 'What it gives', hidePhone: true, cell: (s) => sourceGives(s) },
    { key: 'every', header: 'How often', width: '120px', hidePhone: true, cell: (s) => <span className="up-nw">{s.kind === 'seed' ? 'Once' : every(s.every_seconds)}</span> },
    { key: 'last', header: 'Last check', width: '240px', phoneLabel: false, cell: (s) => lastCheck(sourceState(s)) },
  ];
  // The switch comes before Check now, under its own head, so neither reads as the other's label.
  // The snapshot has no switch: it loads once, and its cell says so.
  if (hasSwitch) {
    sourceCols.push({ key: 'on', header: 'Checks', width: '96px', cell: (s) => (s.kind === 'seed' ? <span className="muted up-nw">Runs once</span> : onOff(s)) });
  }
  if (canCheck) {
    sourceCols.push({
      key: 'check', header: '', align: 'right', width: '96px', phoneAside: true,
      cell: (s) => checkable(s) && (
        <Button size="sm" variant="ghost" held={held} aria-label={`Check ${sourceLabel(s)} now`} onClick={() => check(s.name)}>
          {label(s.name, 'Check now')}
        </Button>
      ),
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
            {/* Over the tables' Checks and button columns, so the switch and Check now line up with each source's. */}
            <div className="up-ends">
              {vendors && onOff(vendors)}
              {canCheck && vendors && checkable(vendors) && (
                <Button size="sm" variant="ghost" held={held} aria-label="Check every vendor now" onClick={() => check('vendors')}>{label('vendors', 'Check now')}</Button>
              )}
            </div>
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
