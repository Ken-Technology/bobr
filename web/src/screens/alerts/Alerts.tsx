// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The alerts screen, Monitoring > Alerts: #/alerts lists the project's alerts and #/alerts/<name> opens one
// beside the list. It is built the way a list page is built (screens/traces/TraceList.tsx), from the kit's parts:
//   PeekLayout     holds the toolbar, the list and the open alert.
//   Toolbar        the search, Add filter, then the columns and the row height.
//   useListTools   filters the rows in the browser, as the page loads every alert, and keeps the filter in the
//                  address: #/alerts?state=firing&q=cost.
//   ListBody       the skeleton, the error, the empty and filtered-empty states and the count.
//   DataTable      the rows: the status mark first, the name, then the rule, the scope, the value and the channels.
// A person who may change alerts ticks rows to edit, rename or delete them together, and creates one with
// New alert, which opens the template page (the list's address with ?new) and then the alert's sheet
// (?new=<key>); a saved alert opens beside the list, and its Edit sheet is in the address too
// (#/alerts/<name>?edit), so a reload keeps it.
import { type ReactNode, useMemo } from 'react';
import type { ApiObject } from '../../api/types';
import { ago, count } from '../../lib/format';
import { editRole } from '../../lib/objects';
import { useSelection } from '../../lib/selection';
import { useApi } from '../../lib/useApi';
import { usePhone } from '../../lib/usePhone';
import { can, useSession } from '../../session/session';
import { closeSheet, href, navigate, parseHash, replaceHash, useRoute } from '../../shell/route';
import { SectionHeader } from '../../shell/SectionHeader';
import { useBulk } from '../../ui/BulkBar';
import { Chip } from '../../ui/Chip';
import { useColumns, useDensity } from '../../ui/columns';
import { ColumnsMenu, LayoutMenu } from '../../ui/ColumnsMenu';
import { type Column, DataTable } from '../../ui/DataTable';
import { EntityLink } from '../../ui/EntityLink';
import { filterHref, filtersFrom } from '../../ui/filter';
import { FilterBuilder } from '../../ui/FilterBuilder';
import { Button } from '../../ui/kit';
import { ListBody } from '../../ui/ListBody';
import { useListTools } from '../../ui/listTools';
import { PeekLayout } from '../../ui/Peek';
import { SEARCH_FORMS, SearchField } from '../../ui/SearchField';
import { StatusMark } from '../../ui/StatusIcon';
import { Toolbar } from '../../ui/Toolbar';
import { AlertEditor } from './AlertForm';
import { AlertPanel } from './AlertPanel';
import { AlertTemplates } from './AlertTemplates';
import {
  type AlertList, type AlertStatus, alertFields, alertText, isMuted, lastChange, scopeOne, sentence, sortAlerts, stateOf, stateTally,
  valueText, worstSeries,
} from './alerts';
import { alertActions } from './AlertsBulk';
import { CUSTOM, newHref, templateOf } from './templates';
import './alerts.css';

// Where the empty list sends a person to read how alerts work. The chapter is outside the app, so it opens in a
// new tab (EmptyState's newTab, which ListBody hands on with the link).
const DOCS: { label: string; href: string; newTab?: boolean } = {
  label: 'How alerts work', href: 'https://github.com/Ken-Technology/bobr/blob/main/docs/observability.md#alerts', newTab: true,
};

// pathOf is the list's address without "#/", and with name the alert open beside it.
const pathOf = (name?: string) => (name ? `alerts/${encodeURIComponent(name)}` : 'alerts');

// scopeCell is what the alert watches: the whole project, the one record its filter names, or the filter as written.
function scopeCell(a: AlertStatus): ReactNode {
  const where = a.spec.where?.trim();
  if (!where) return 'Whole project';
  const one = scopeOne(where);
  if (one) return <EntityLink kind={one.kind} name={one.name} variant="tag" />;
  return <Chip mono title={where}><span className="al-where">{where}</span></Chip>;
}

// valueCell is the worst series' value, red while the alert fires, with "<n> series" after it on the same line
// when there are more. An alert with no series has none: the table draws its dash. A null states is no series.
function valueCell(a: AlertStatus, now: Date): ReactNode {
  const states = a.states ?? [];
  const worst = worstSeries(states);
  if (!worst) return null;
  const text = valueText(worst.value, a.spec);
  return (
    <span className="al-value">
      {stateOf(a, now).status === 'firing' ? <span className="dtbl-bad">{text}</span> : text}
      {states.length > 1 && <small className="al-sub">{count(states.length)} series</small>}
    </span>
  );
}

// channelsCell is who hears of the alert: Muted first while it is muted, then each channel as a link to
// Settings > Notifications (a channel has no page of its own), or the Inbox alone. On a wide screen the chips
// stay on the row's one line (the kit's chips one); on a phone they wrap inside the row's second line.
function channelsCell(a: AlertStatus, now: Date, phone: boolean): ReactNode {
  const channels = a.spec.notify ?? [];
  return (
    <span className={phone ? 'chips' : 'chips one'}>
      {isMuted(a.spec, now) && <Chip tone="warn">Muted</Chip>}
      {channels.length
        ? channels.map((c) => <Chip key={c} href={href('channels')} title="Open Notifications">{c}</Chip>)
        : <Chip icon="inbox">Inbox only</Chip>}
    </span>
  );
}

export function Alerts({ openName }: { openName?: string }) {
  const list = useApi<AlertList>('/admin/v1/alerts');
  const may = can(useSession(), editRole('alert'));
  const phone = usePhone();
  // new on the list's address is the template page, and new=<key> the sheet from that template ("custom" from
  // the starting rule), for the role that may edit alerts. A key with no rule behind it is the template page: the
  // budget card's as it is, and one no template has (a mistyped one) with a line that says so.
  const route = useRoute();
  const fresh = may ? route.query.get('new') : null;
  const template = fresh ? templateOf(fresh) : undefined;
  const writing = fresh !== null && (fresh === CUSTOM || template?.spec !== undefined);
  const picking = fresh !== null && !writing;
  const unknown = picking && fresh !== '' && !template ? fresh : undefined;
  // edit on an open alert's address is its Edit sheet, over the peek.
  const editing = may && openName !== undefined && route.query.has('edit');
  const now = new Date();
  const alerts = useMemo(() => sortAlerts(list.data?.alerts ?? [], new Date()), [list.data]);
  const [density, setDensity] = useDensity('alerts');

  // The filter is the address's. Its path follows the open alert, so a new filter keeps the peek open.
  const fields = useMemo(() => alertFields(list.data?.alerts ?? []), [list.data]);
  const tools = useListTools<AlertStatus>({
    path: pathOf(openName), rows: list.data ? alerts : undefined, fields, text: alertText, noun: ['alert', 'alerts'],
  });
  const shown = tools.rows;
  // hrefOf is the list's address under the filter the address holds when it is asked, and with name that alert
  // open beside it. It reads the address itself, not the last draw's: the press that opens a row also settles a
  // search still being typed.
  const hrefOf = (name?: string) => {
    const query = parseHash(window.location.hash).query;
    return filterHref(pathOf(name), { ...filtersFrom(query, fields), q: query.get('q') ?? '' });
  };
  // editHref is the open alert's address with its Edit sheet: the peek's address and edit.
  const editHref = (name: string) => {
    const at = hrefOf(name);
    return `${at}${at.includes('?') ? '&' : '?'}edit`;
  };
  // New alert opens the template page on the list's own address, so the filter is still there on the way back.
  const newButton = may && <Button variant="primary" icon="plus" onClick={() => navigate(newHref(hrefOf()))}>New alert</Button>;

  // A new filter starts the selection from nothing.
  const sel = useSelection(tools.scope, shown.map((a) => a.name));
  const picked = shown.filter((a) => sel.selected.has(a.name));
  // Rename takes one ticked alert. The bar keeps the actions made at the click, so picked here is that
  // alert: when it is the open one, the peek follows it to its new name.
  const actions = alertActions({ onRenamed: (to) => picked[0]?.name === openName && navigate(hrefOf(to)) });
  const bulk = useBulk({ noun: 'alerts', actions, picked, onClear: sel.clear, reload: list.reload });

  // No column sorts: the order is sortAlerts', and the peek's Previous and Next follow the rows as drawn.
  const columns: Column<AlertStatus>[] = [
    {
      // The icon column is as narrow as its icon, so its header is for a screen reader and the columns menu.
      key: 'status', header: <span className="sr">Status</span>, label: 'Status', icon: true, keep: true, hideable: false,
      cell: (a) => {
        const s = stateOf(a, now);
        return <StatusMark value={s.status} label={s.muted ? `${s.text}, muted` : s.text} />;
      },
    },
    { key: 'name', header: 'Name', keep: true, hideable: false, cell: (a) => a.name },
    // The rule is one line: the table cuts a long one and keeps all of it in the cell's tooltip.
    { key: 'rule', header: 'Rule', phone: 'line', phoneLabel: false, cut: true, maxWidth: '340px', cell: (a) => sentence(a.spec) },
    { key: 'scope', header: 'Scope', phone: 'line', phoneLabel: false, cell: scopeCell },
    { key: 'value', header: 'Value', align: 'right', phone: 'line', phoneLabel: true, cell: (a) => valueCell(a, now) },
    { key: 'notify', header: 'Channels', phone: 'line', phoneLabel: false, cell: (a) => channelsCell(a, now, phone) },
    {
      key: 'last', header: 'Last change', align: 'right', keep: true, phone: 'end', phoneLabel: false,
      cell: (a) => {
        const last = lastChange(a.states ?? []);
        return last ? <span className="al-when">{ago(last, now)}</span> : null;
      },
    },
  ];
  const cols = useColumns('alerts', columns);

  // A project with no alert has no toolbar and no button in its header: the empty state holds the one button.
  // Until the list has answered the page cannot tell which, so the header waits: a button drawn there and then
  // moved into the empty state would leave under the press.
  const none = list.data !== undefined && alerts.length === 0;
  const headerButton = (list.data !== undefined || list.error !== undefined) && !none && newButton;
  const toolbar = none ? undefined : (
    <>
      <Toolbar label="Alerts"
        end={<><ColumnsMenu {...cols.menu} /><LayoutMenu density={density} onDensity={setDensity} /></>}
        summary={tools.counts} onSummary={() => navigate(hrefOf())}>
        {/* The help names the forms these fields take: a value, and a value left out. None takes a prefix. */}
        <SearchField {...tools.search} placeholder="Search alerts" help={[SEARCH_FORMS.exact, SEARCH_FORMS.not]} />
        <FilterBuilder {...tools.builder} />
      </Toolbar>
      {may && bulk.bar}
    </>
  );

  // The footer counts the states after the count of the rows, as the rows' marks show them: "7 alerts" and "2
  // firing, 1 of them muted, 1 off". Under a filter it is the count alone, "2 of 7 alerts".
  const tally = tools.filtered ? '' : stateTally(alerts, now);

  // The open alert's place among the shown rows gives the peek its position and its neighbours. An alert the
  // filter leaves out still opens, with neither. Opening is a step of the history; Previous and Next replace
  // the address, so one Back leaves the peek.
  const at = openName ? shown.findIndex((a) => a.name === openName) : -1;
  const peek = openName && !writing ? (
    <AlertPanel
      key={openName}
      name={openName}
      alert={alerts.find((a) => a.name === openName)}
      loaded={list.data !== undefined && !list.loading}
      position={at < 0 ? undefined : `${count(at + 1)} of ${count(shown.length)}`}
      onPrev={at > 0 ? () => replaceHash(hrefOf(shown[at - 1].name)) : undefined}
      onNext={at >= 0 && at < shown.length - 1 ? () => replaceHash(hrefOf(shown[at + 1].name)) : undefined}
      onClose={() => navigate(hrefOf())}
      onChanged={list.reload}
      editing={editing}
      // Edit is a step of the history, as New alert is. Leaving the sheet, by Cancel, Close or Escape, by a save, or
      // for an alert that could not be read, is the router's closeSheet: back to the alert when Edit opened the sheet
      // from it, in place of the sheet's entry when the address alone did. Back never opens the sheet again.
      onEditing={(open) => {
        if (open) navigate(editHref(openName));
        else if (parseHash(window.location.hash).query.has('edit')) closeSheet(hrefOf(openName));
      }}
    />
  ) : undefined;

  // The template page stands in place of the list. A pick goes to the sheet's address, or where the card leaves for.
  // Cancel goes back to the list New alert opened the page from, or puts the list's address in the place of the
  // page's entry when the address alone opened it: Back does not return to it.
  if (picking) {
    return (
      <div className="al">
        <AlertTemplates unknown={unknown} onPick={(key) => navigate(templateOf(key)?.to ?? newHref(hrefOf(), key))} onCancel={() => closeSheet(hrefOf())} />
      </div>
    );
  }

  return (
    <div className="al">
      {/* One filled button on the page, last in the header: the empty state's when the project has no alert. */}
      <SectionHeader tab="alerts" actions={headerButton} counts={{ alerts: list.data ? alerts.length : undefined }} />
      <PeekLayout toolbar={toolbar} peek={peek}>
        <ListBody label="Alerts" density={density} loading={!list.data && !list.error} error={list.error} onRetry={list.reload}
          {...tools.body} footer={tally}
          // With no alert at all the first-alert state shows, whatever filter the address holds.
          filtered={tools.filtered && !none}
          empty={{
            icon: 'bell', title: 'Create your first alert',
            body: (
              <>
                Hear about an error spike, a slow vendor or a budget near its limit before your users do.
                {!may && ' A person with the change role adds one with New alert.'}
              </>
            ),
            action: newButton || undefined,
            link: DOCS,
          }}>
          <DataTable rows={shown} columns={cols.columns} rowKey={(a) => a.name} label="Alerts" stickyHeader density={density}
            activeKey={openName} rowHref={(a) => hrefOf(a.name)} onRowClick={(a) => navigate(hrefOf(a.name))}
            // An alert that is off is the kit's dimmed row: its mark, the slash, keeps its color.
            rowClass={(a) => (a.spec.disabled ? 'dtbl-dim' : undefined)}
            {...(may ? { selected: sel.selected, onSelect: sel.onSelect } : {})} />
        </ListBody>
      </PeekLayout>
      {/* Cancel, Close and Escape leave new: back to the list as its filter has it (the router's closeSheet). Opened
          from the templates, the list takes the place of the sheet's entry, so Back goes to the templates and never to
          the sheet again; opened from the list itself, the close goes back to it. After a save the address is
          already the new alert's (the editor calls onSaved first), so onClose has nothing left to leave. */}
      {writing && (
        <AlertEditor key={fresh} template={template}
          onClose={() => {
            if (parseHash(window.location.hash).query.has('new')) closeSheet(hrefOf());
          }}
          onSaved={(saved: ApiObject) => {
            list.reload();
            // Without the filter: the new alert may not match it. The new alert takes the sheet's place in the
            // history, so Back goes to the templates and not to the sheet, filled, one press from a second alert.
            replaceHash(href('alerts', saved.name));
          }} />
      )}
      {/* The banner draws nothing here: it is the toast that says what a bulk action did. */}
      {bulk.banner}
      {bulk.drawer}
    </div>
  );
}
