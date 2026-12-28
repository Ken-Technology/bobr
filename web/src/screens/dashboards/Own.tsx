// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// One of the project's own dashboards, drawn and changed: Add chart in the header, a menu on each card to
// edit, move or remove it, and the dashboard's own menu to delete it. NewDashboard is the last item of the
// strip, which names a new one.
import { type ReactElement, type ReactNode, useEffect, useRef, useState } from 'react';
import { closeSheet, navigate, parseHash, replaceHash } from '../../shell/route';
import { ConfirmDialog, Dialog, Switch } from '../../ui/form';
import { Button, EmptyState, Field } from '../../ui/kit';
import { type MoreItem, MoreMenu } from '../../ui/MoreMenu';
import { toast } from '../../ui/Toast';
import { viewSlug, viewWords } from '../../ui/ViewPicker';
import type { SavedView } from '../analytics/analytics';
import { AddChart } from './AddChart';
import { type DashAddress, dashHref } from './address';
import { type AdHoc, Board } from './Board';
import { type ChartDef, type DashboardChart, keyed } from './presets';
import {
  added, type Change, changeDashboard, createDashboard, dashboardOf, deleteDashboard, Gone, MAX_CHARTS, nameProblem, Outdated, placeOf, putBack, removed,
  replaced, shifted, type Stored, Taken,
} from './store';

const said = (e: unknown, fallback: string): string => (e instanceof Error ? e.message : fallback);

// New dashboard asks for a name, and who sees it, on a small dialog: one field is no sheet's worth. A new one is
// the person's own until they say otherwise: the switch starts off each time the dialog opens, whoever opens it,
// as "Shared" does when a view is saved (ui/ViewPicker.tsx). A person types plain words; the store keeps viewSlug
// of them and every page shows viewWords of that. The name is checked against the list the page read, and the
// server stores the dashboard only when the name is still free: when someone took it since, the dialog says so
// and the list is read again, so the page shows what has it.
export function NewDashboard({ views, me, canShare, onMade, onChanged }: {
  views: SavedView[];
  me: string;
  canShare: boolean; // the person may change the project, so may make a dashboard everyone sees
  onMade(name: string): void;
  onChanged?(): void; // the list is not what the page read: read it again
}): ReactElement {
  const [open, setOpen] = useState(false);
  const [typed, setTyped] = useState('');
  const [shared, setShared] = useState(false);
  const [error, setError] = useState('');
  const [busy, setBusy] = useState(false);
  const name = viewSlug(typed);
  const label = viewWords(name);
  // A name that cannot be kept as typed (a comma, a capital inside it) says how it will read, as a view's does.
  const reads = name !== '' && label.toLowerCase() !== typed.trim().toLowerCase() ? `It will read "${label}".` : undefined;
  const close = () => {
    setOpen(false);
    setTyped('');
    setShared(false);
    setError('');
  };
  const make = () => {
    if (busy) return;
    const problem = nameProblem(name, shared && canShare, views, me);
    if (problem) return setError(problem);
    setBusy(true);
    createDashboard({ name, shared: shared && canShare, charts: [] }).then(() => {
      setBusy(false);
      close();
      // The address first, then the word: the toast is read on the page it leads to.
      onMade(name);
      toast(`Created the dashboard ${label}.`);
    }, (e: unknown) => {
      setBusy(false);
      setError(said(e, 'The dashboard was not created.'));
      if (e instanceof Taken) onChanged?.();
    });
  };
  return (
    <>
      <Button variant="ghost" size="sm" icon="plus" className="dash-new" onClick={() => setOpen(true)}>New dashboard</Button>
      {open && (
        <Dialog title="New dashboard" onClose={close}
          actions={<><Button onClick={close}>Cancel</Button><Button variant="primary" disabled={!name} held={busy} onClick={make}>Create dashboard</Button></>}>
          <form className="dash-form" onSubmit={(e) => { e.preventDefault(); make(); }}>
            <Field label="Name" error={error || undefined} hint={reads}>
              <input className="input" value={typed} maxLength={128} placeholder="Support team" autoComplete="off"
                onChange={(e) => { setTyped(e.target.value); setError(''); }} />
            </Field>
            {canShare && (
              <Switch label="Everyone in the project sees it" hint="On, everyone in the project sees it." checked={shared}
                onChange={(v) => { setShared(v); setError(''); }} />
            )}
          </form>
        </Dialog>
      )}
    </>
  );
}

export function OwnBoard({ stored: read, address, tabs, views, canEdit, onChanged, adhoc }: {
  stored: Stored; // the dashboard as the list of views last read it
  address: DashAddress;
  tabs: ReactNode;
  views: SavedView[];
  canEdit: boolean; // a shared dashboard is changed by who may change the project; one's own always
  onChanged(): void; // the dashboard was stored again: read the list again
  adhoc?: AdHoc; // a chart the address describes itself, open large over this dashboard
}): ReactElement {
  const [deleting, setDeleting] = useState(false);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');
  // held is the dashboard as last stored here or read: its charts and the updated_at a save names. Every change is
  // made on it, so an Undo pressed later takes nothing away that was added, moved or removed since, and a second
  // press before the list is read again names what the first one stored. stored is the same dashboard as the page
  // draws it: a save here is drawn at once, from what the server answered, so the next change to a card is made
  // on the chart as it now is and not on the one the list still holds. Both follow the list when what is read
  // changes.
  const held = useRef(read);
  const [saved, setSaved] = useState(read);
  const readKey = JSON.stringify([read.updatedAt, read.charts]);
  const seen = useRef(readKey);
  let stored = saved;
  if (seen.current !== readKey) {
    seen.current = readKey;
    held.current = read;
    stored = read;
    setSaved(read);
  }
  const label = viewWords(stored.name);
  const full = stored.charts.length >= MAX_CHARTS;
  const last = stored.charts.length - 1;
  // The sheet is in the address, so a reload keeps it: ?add adds a chart and ?edit=<key> changes the chart of
  // that key (c1, c2, ... by place, as chart= names one). No sheet opens for who may not change the dashboard,
  // for a new chart on a full one, or for a key no chart has.
  const editAt = address.edit === undefined ? -1 : keyed(stored.charts).findIndex((c) => c.key === address.edit);
  const wanted = !canEdit ? undefined : address.add ? 'add' : address.edit !== undefined ? `edit ${address.edit}` : undefined;
  // sheet is the open sheet: the chart it changes and its place, as they were when it opened, or place -1 and no
  // chart for a new one. It is kept while the address asks for the same sheet, so the list read again under an
  // open sheet (someone else stored the dashboard) neither closes the form nor hands it another chart: a key
  // names a place, and another chart may stand there now.
  const sheet = useRef<{ wanted: string; chart?: DashboardChart; at: number } | undefined>(undefined);
  if (wanted === undefined) sheet.current = undefined;
  else if (sheet.current?.wanted !== wanted) {
    sheet.current = address.add ? (full ? undefined : { wanted, at: -1 }) : editAt >= 0 ? { wanted, chart: stored.charts[editAt], at: editAt } : undefined;
  }
  const adding = sheet.current;
  const asked = address.add === true || address.edit !== undefined;
  // The dashboard with no sheet open.
  const closed = dashHref({ ...address, add: undefined, edit: undefined });
  // An address that asks for a sheet this page cannot open is put right, in place: Back does not return to it.
  useEffect(() => {
    if (asked && adding === undefined) replaceHash(closed);
  }, [asked, adding, closed]);
  // setAdding opens the sheet on a place, or closes it. Opening is a new entry of the history, so Back closes the
  // sheet; closing is the router's closeSheet: back to the dashboard when it opened the sheet, in place of the sheet's
  // entry when the address alone did, so Back never opens the form again.
  // A close after the address has already left the sheet (a save puts the dashboard's own in its place) changes nothing.
  const setAdding = (at: number | undefined) => {
    if (at !== undefined) navigate(dashHref({ ...address, chart: undefined, add: at < 0 ? true : undefined, edit: at < 0 ? undefined : keyed(stored.charts)[at]?.key }));
    else if (['add', 'edit'].some((k) => parseHash(location.hash).query.has(k))) closeSheet(closed);
  };
  // Saved, the sheet leaves as a close does: Back does not open the form again.
  const leave = () => closeSheet(closed);
  // After a move the focus goes to the moved chart's menu at its new place, so the next move by keyboard starts
  // there. follow is that chart, the place it was moved to and the change that moves it. The focus goes when that
  // change's own save is drawn (landed counts those), not when the charts are next drawn: that may be the answer
  // to an earlier move, or the list read again, with the chart still at its old place. A move pressed after it
  // takes follow over, so the focus goes once, with the last one.
  const follow = useRef<{ chart: DashboardChart; to: number; change: Change } | undefined>(undefined);
  const [landed, setLanded] = useState(0);
  useEffect(() => {
    if (landed === 0 || follow.current === undefined) return;
    const place = placeOf(stored.charts, follow.current.chart, follow.current.to);
    document.querySelector<HTMLElement>(`.dash-menu[data-place="${place}"] [aria-haspopup]`)?.focus();
    follow.current = undefined;
    // Only a move's own save moves the focus: the charts are read as that save drew them.
  }, [landed]);

  // put makes one change to the charts, draws what was stored, reads the list again and says what happened. When
  // someone else stored the dashboard first, changeDashboard makes the change on what it holds now, and the person
  // hears of it only when that cannot be done: the page then reads the list again too, so it draws what is stored.
  // undo, when given, is what the toast's Undo changes and says.
  async function put(change: Change, done: string, undo?: { change: Change; done: string }): Promise<void> {
    try {
      held.current = await changeDashboard(held.current, change);
    } catch (e) {
      if (e instanceof Outdated) onChanged();
      throw e;
    }
    setSaved(held.current);
    if (follow.current?.change === change) setLanded((n) => n + 1);
    onChanged();
    toast(undo ? { message: done, action: { label: 'Undo', run: () => press(undo.change, undo.done) } } : done);
  }
  // press is put for a press with no form to show a refusal in: a toast says what did not happen.
  function press(change: Change, done: string, undo?: { change: Change; done: string }): void {
    void put(change, done, undo).catch((e: unknown) => {
      if (follow.current?.change === change) follow.current = undefined;
      toast({ message: said(e, 'The dashboard was not saved.'), tone: 'fail' });
    });
  }
  const move = (chart: DashboardChart, from: number, by: -1 | 1) => {
    const change = shifted(chart, from, by);
    follow.current = { chart, to: from + by, change };
    press(change, `Moved the chart ${chart.title} ${by < 0 ? 'earlier' : 'later'}.`);
  };
  // keyed() names a chart c1, c2, ... by its place.
  const at = (c: ChartDef) => Number(c.key.slice(1)) - 1;
  const menuOf = (c: ChartDef): ReactNode => {
    const i = at(c);
    const chart = stored.charts[i];
    // A move that cannot be made stays in its place, off: the first chart has no earlier place, the last no later one.
    const only = last === 0 ? 'It is the only chart.' : undefined;
    const items: MoreItem[] = [
      { key: 'edit', label: 'Edit chart', run: () => setAdding(i) },
      { key: 'earlier', label: 'Move earlier', disabled: i === 0, reason: only ?? 'It is the first chart.', run: () => move(chart, i, -1) },
      { key: 'later', label: 'Move later', disabled: i === last, reason: only ?? 'It is the last chart.', run: () => move(chart, i, 1) },
      {
        key: 'remove', label: 'Remove chart',
        // Undo puts it back at its place, or at the end of a list that has grown shorter since.
        run: () => press(removed(chart, i), `Removed the chart ${c.title}.`, { change: putBack(chart, i), done: `Put back the chart ${c.title}.` }),
      },
    ];
    return <div className="dash-menu" data-place={i}><MoreMenu label={`More for ${c.title}`} items={items} /></div>;
  };
  // The page's one filled button: the header's while the dashboard has charts, the empty state's when it has none.
  const add = (
    <Button variant="primary" icon="plus" disabled={full} title={full ? `A dashboard holds at most ${MAX_CHARTS} charts.` : undefined} onClick={() => setAdding(-1)}>Add chart</Button>
  );
  // remove deletes the dashboard as the page last stored or read it: the delete names that updated_at, so when a
  // colleague stored it again since, nothing is deleted, the dialog says so and the list is read again, and the
  // person decides on what the dashboard holds now. A dashboard that was deleted already (a colleague, another tab)
  // is done as a delete here is, without an Undo: nothing was deleted here to put back.
  const remove = () => {
    setBusy(true);
    setError('');
    const was = held.current;
    // Overview keeps the range and the filter.
    const overview = dashHref({ ...address, name: 'overview', group: undefined, chart: undefined, add: undefined, edit: undefined });
    deleteDashboard(was).then((gone) => {
      // The address first, then the word: the toast is read on the page it leads to.
      navigate(overview);
      onChanged();
      // What the server deleted, as it was stored: Undo puts back that, not the list this page held.
      const charts = gone.view ? gone.view.charts ?? [] : was.charts;
      toast({
        message: `Deleted the dashboard ${label}.`,
        action: {
          label: 'Undo',
          // Put back as a new dashboard: when someone made one under the name since, theirs stays and the page shows it.
          run: () => void createDashboard({ name: was.name, shared: was.shared, charts }).then(() => {
            onChanged();
            toast(`Put back the dashboard ${label}.`);
          }, (e: unknown) => {
            if (e instanceof Taken) onChanged();
            toast({ message: e instanceof Taken ? `${e.message} The deleted one was not put back.` : said(e, 'The dashboard was not put back.'), tone: 'fail' });
          }),
        },
      });
    }, (e: unknown) => {
      setBusy(false);
      if (e instanceof Gone) {
        // The question is closed before the list is read again: it never stays open over another dashboard.
        setDeleting(false);
        navigate(overview);
        onChanged();
        toast(e.message);
        return;
      }
      setError(said(e, 'The dashboard was not deleted.'));
      if (e instanceof Outdated) onChanged();
    });
  };

  return (
    <>
      <Board dashboard={dashboardOf(stored)} address={address} tabs={tabs} adhoc={adhoc}
        actions={canEdit && (
          <>
            <MoreMenu label={`More for ${label}`} items={[{ key: 'delete', label: 'Delete dashboard', icon: 'trash', danger: true, run: () => setDeleting(true) }]} />
            {stored.charts.length > 0 && add}
          </>
        )}
        cardActions={canEdit ? menuOf : undefined}
        empty={(
          <EmptyState icon="chart" title="No charts yet" action={canEdit ? add : undefined}>
            {canEdit ? 'Add the first chart: pick a metric, a grouping and a chart type.' : 'Whoever owns this dashboard has not added a chart yet.'}
          </EmptyState>
        )} />
      {adding !== undefined && (
        <AddChart editing={adding.chart} dashboard={label} shared={stored.shared} address={address} views={views} onClose={() => setAdding(undefined)}
          onSave={(chart) => (adding.chart
            ? put(replaced(adding.chart, adding.at, chart), `Saved the chart ${chart.title}.`)
            : put(added(chart), `Added the chart ${chart.title}.`)).then(leave)} />
      )}
      {deleting && (
        <ConfirmDialog title={`Delete ${label}?`} confirmLabel="Delete dashboard" danger busy={busy} error={error || undefined}
          onClose={() => { setDeleting(false); setError(''); }} onConfirm={remove}>
          {stored.charts.length === 0
            ? `It has no charts yet${stored.shared ? ', and it goes for everyone in the project' : ''}.`
            : `Its ${stored.charts.length === 1 ? 'chart goes' : `${stored.charts.length} charts go`} with it${stored.shared ? ', for everyone in the project' : ''}. The calls they count stay.`}
        </ConfirmDialog>
      )}
    </>
  );
}
