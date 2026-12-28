// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The alerts screen, Monitoring > Alerts: #/alerts lists the project's alerts and #/alerts/<name> opens one
// beside the list. It is built the way a list page is built (screens/traces/TraceList.tsx), from the kit's parts:
//   PeekLayout     holds the toolbar, the list and the open alert.
//   Toolbar        the status switch (All, Firing, Pending, OK, Off, as the Budgets list has one), the search, Add
//                  filter, then the columns and the row height.
//   useListTools   filters the rows in the browser, as the page loads every alert, and keeps the filter in the
//                  address: #/alerts?state=firing&q=cost. The switch is status in the address (status=firing):
//                  it reads the row's mark, and stays through a change of the filter.
//   ListBody       the skeleton, the error, the empty and filtered-empty states and the count.
//   DataTable      the rows: the status mark first, the name, then the rule, the scope, the value and the channels.
// A row says its state once, with its mark. "Muted" is a plain word after the name: the mark stays the state's own,
// so a muted alert that fires still reads as firing. The scope, the value and the channels are drawn by cells.tsx,
// as the opened alert draws them.
// A person who may change alerts ticks rows to edit, rename or delete them together, and creates one with
// New alert, which opens the template page (the list's address with ?new) and then the alert's sheet
// (?new=<key>); a saved alert opens beside the list, and its Edit sheet is in the address too
// (#/alerts/<name>?edit), so a reload keeps it.
import { useMemo } from 'react';
import type { ApiObject } from '../../api/types';
import { ago, count, dateTime } from '../../lib/format';
import { editRole } from '../../lib/objects';
import { useSelection } from '../../lib/selection';
import { useApi } from '../../lib/useApi';
import { usePhone } from '../../lib/usePhone';
import { can, useSession } from '../../session/session';
import { closeSheet, href, navigate, parseHash, replaceHash, useRoute } from '../../shell/route';
import { SectionHeader } from '../../shell/SectionHeader';
import { useBulk } from '../../ui/BulkBar';
import { useColumns, useDensity } from '../../ui/columns';
import { ColumnsMenu, LayoutMenu } from '../../ui/ColumnsMenu';
import { type Column, DataTable } from '../../ui/DataTable';
import { filterHref, filtersFrom } from '../../ui/filter';
import { FilterBuilder } from '../../ui/FilterBuilder';
import { Button, Segmented } from '../../ui/kit';
import { ListBody } from '../../ui/ListBody';
import { useListTools } from '../../ui/listTools';
import { PeekLayout } from '../../ui/Peek';
import { SEARCH_FORMS, SearchField } from '../../ui/SearchField';
import { StatusMark } from '../../ui/StatusIcon';
import { Toolbar } from '../../ui/Toolbar';
import { useMedia } from '../registry/useMedia';
import { AlertEditor } from './AlertForm';
import { AlertPanel } from './AlertPanel';
import { AlertTemplates } from './AlertTemplates';
import {
  type AlertList, type AlertStatus, alertFields, alertText, inStatus, isMuted, lastChange, sentence, sortAlerts, stateOf, stateTally, STATUS_FILTERS,
  STATUS_SENTENCE, type StatusFilter, statusFilter, stateWord,
} from './alerts';
import { alertActions } from './AlertsBulk';
import { Channels, Scope, useChannelTypes, Value } from './cells';
import { CUSTOM, newHref, templateOf } from './templates';
import './alerts.css';

// Where the empty list sends a person to read how alerts work. The chapter is outside the app, so it opens in a
// new tab (EmptyState's newTab, which ListBody hands on with the link).
const DOCS: { label: string; href: string; newTab?: boolean } = {
  label: 'How alerts work', href: 'https://github.com/Ken-Technology/bobr/blob/main/docs/observability.md#alerts', newTab: true,
};

// pathOf is the list's address without "#/", and with name the alert open beside it.
const pathOf = (name?: string) => (name ? `alerts/${encodeURIComponent(name)}` : 'alerts');
// The switch's parameter in the address. It is no part of the filter, and stays through a change of it.
const STATUS = 'status';
const KEEP = [STATUS];
// withParam adds one parameter to an address that may hold others.
const withParam = (at: string, param: string) => `${at}${at.includes('?') ? '&' : '?'}${param}`;

// The widths under which the list leaves a column out, so it never scrolls sideways: Channels under 1240px, Last
// change under 1100px and Scope under 940px. The open alert says all three. In between the rule gives way (alerts.css).
const NO_CHANNELS = '(max-width: 1239px)';
const NO_LAST = '(max-width: 1099px)';
const NO_SCOPE = '(max-width: 939px)';

export function Alerts({ openName }: { openName?: string }) {
  const list = useApi<AlertList>('/admin/v1/alerts');
  const may = can(useSession(), editRole('alert'));
  const phone = usePhone();
  // A phone draws its own row from every column, so nothing is left out for it here.
  const noChannels = useMedia(NO_CHANNELS) && !phone;
  const noLast = useMedia(NO_LAST) && !phone;
  const noScope = useMedia(NO_SCOPE) && !phone;
  const types = useChannelTypes();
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
    path: pathOf(openName), rows: list.data ? alerts : undefined, fields, text: alertText, noun: ['alert', 'alerts'], keep: KEEP,
  });
  // The switch narrows what the search and the filters leave to the rows of one mark; each option counts its own.
  const status = statusFilter(route.query.get(STATUS));
  const narrowed = status !== 'all';
  const inState = (f: StatusFilter) => (f === 'all' ? tools.rows : tools.rows.filter((a) => inStatus(a, f, now)));
  const shown = inState(status);
  // hrefOf is the list's address under the filter and the switch the address holds when it is asked, and with name
  // that alert open beside it. It reads the address itself, not the last draw's: the press that opens a row also
  // settles a search still being typed.
  const hrefOf = (name?: string, to?: StatusFilter) => {
    const query = parseHash(window.location.hash).query;
    const f = to ?? statusFilter(query.get(STATUS));
    // The switch first, as the list's own writes of the address keep it.
    return filterHref(pathOf(name), { [STATUS]: f === 'all' ? '' : f, ...filtersFrom(query, fields), q: query.get('q') ?? '' });
  };
  // editHref is the open alert's address with its Edit sheet: the peek's address and edit.
  const editHref = (name: string) => withParam(hrefOf(name), 'edit');
  // clearAll takes the filter and the switch away together: what an empty filtered list's Clear filters does.
  const clearAll = () => navigate(`#/${pathOf(openName)}`);
  // New alert opens the template page on the list's own address, so the filter is still there on the way back.
  const newButton = may && <Button variant="primary" icon="plus" onClick={() => navigate(newHref(hrefOf()))}>New alert</Button>;

  // A new filter starts the selection from nothing.
  const sel = useSelection(`${status} ${tools.scope}`, shown.map((a) => a.name));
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
    {
      key: 'name', header: 'Name', keep: true, hideable: false, cell: (a) => a.name,
      // Muted is a plain word after the name, outside the row's link: no pill beside the mark.
      after: (a) => isMuted(a.spec, now) && <span className="al-muted" title={`Muted until ${dateTime(a.spec.muted_until!)}`}>Muted</span>,
    },
    // The rule is one line: the table cuts a long one and keeps all of it in the cell's tooltip.
    { key: 'rule', header: 'Rule', phone: 'line', phoneLabel: false, cut: true, maxWidth: '340px', cell: (a) => sentence(a.spec) },
    { key: 'scope', header: 'Scope', phone: 'line', phoneLabel: false, cell: (a) => <Scope where={a.spec.where} /> },
    // The value is the kit's measure chip, which says what it is by its unit: on a phone it ends the scope's line
    // with no word before it (alerts.css).
    { key: 'value', header: 'Value', align: 'right', phone: 'line', phoneLabel: false, cell: (a) => <Value a={a} /> },
    // On a wide screen the chips stay on the row's one line; on a phone they wrap inside the row's second line.
    { key: 'notify', header: 'Channels', phone: 'line', phoneLabel: false, cell: (a) => <Channels names={a.spec.notify ?? []} types={types} wrap={phone} /> },
    {
      key: 'last', header: 'Last change', align: 'right', keep: true, phone: 'end', phoneLabel: false,
      cell: (a) => {
        const last = lastChange(a.states ?? []);
        return last ? <span className="al-when">{ago(last, now)}</span> : null;
      },
    },
  ];
  const fits = columns.filter((c) => !(c.key === 'notify' && noChannels) && !(c.key === 'last' && noLast) && !(c.key === 'scope' && noScope));
  const cols = useColumns('alerts', fits);

  // A project with no alert has no toolbar and no button in its header: the empty state holds the one button.
  // Until the list has answered the page cannot tell which, so the header waits: a button drawn there and then
  // moved into the empty state would leave under the press.
  const none = list.data !== undefined && alerts.length === 0;
  const headerButton = (list.data !== undefined || list.error !== undefined) && !none && newButton;
  const toolbar = none ? undefined : (
    <>
      <Toolbar label="Alerts" filters={status === 'all' ? 0 : 1} onClear={clearAll}
        end={<><ColumnsMenu {...cols.menu} /><LayoutMenu density={density} onDensity={setDensity} /></>}>
        {/* Each option counts the rows the search and the filters leave it. Pending is the amber mark's word. */}
        <Segmented<StatusFilter> className="al-status pk-hide" label="Filter by status" value={status} onChange={(f) => navigate(hrefOf(openName, f))}
          options={STATUS_FILTERS.map((f) => ({
            value: f, label: f === 'all' ? 'All' : stateWord(f), title: f === 'all' ? undefined : STATUS_SENTENCE[f], count: inState(f).length,
          }))} />
        {/* The help names the forms these fields take: a value, and a value left out. None takes a prefix. */}
        <SearchField {...tools.search} placeholder="Search alerts" help={[SEARCH_FORMS.exact, SEARCH_FORMS.not]} />
        <FilterBuilder {...tools.builder} />
      </Toolbar>
      {may && bulk.bar}
    </>
  );

  // The footer counts the states after the count of the rows, as the rows' marks show them: "7 alerts" and "2
  // firing, 1 of them muted, 1 off". Under a filter it is the count alone, "2 of 7 alerts".
  const tally = tools.filtered || narrowed ? '' : stateTally(alerts, now);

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
      channelTypes={types}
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
          {...tools.body} count={shown.length} onClear={clearAll} footer={tally}
          // With no alert at all the first-alert state shows, whatever filter the address holds.
          filtered={(tools.filtered || narrowed) && !none}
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
