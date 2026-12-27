// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The kit page's group "views": the saved views picker, closed and open. Only one popover is open at a time, so
// the address names the one to open: #/kit/views?open=views.
import { type ReactNode, useEffect, useRef, useState } from 'react';
import { ViewPicker } from './ViewPicker';

// Auto opens the popover inside it when the address ends in ?open=<id>, and then presses the button named by
// `then`, for a screenshot of the open state.
function Auto({ id, then, note, children }: { id: string; then?: string; note: string; children: ReactNode }) {
  const box = useRef<HTMLDivElement>(null);
  // The demo runs in StrictMode, which runs an effect twice on mount: a second click would close it again.
  const done = useRef(false);
  useEffect(() => {
    if (done.current) return;
    done.current = true;
    const open = new URLSearchParams(window.location.hash.split('?')[1] ?? '').get('open');
    if (open !== id) return;
    box.current?.querySelector<HTMLElement>('[aria-haspopup]')?.click();
    if (then) {
      window.setTimeout(() => {
        const all = [...(box.current?.querySelectorAll<HTMLElement>('button') ?? [])];
        all.find((b) => b.textContent === then || b.getAttribute('aria-label') === then)?.click();
      }, 50);
    }
  }, [id, then]);
  return (
    <div className="kit-it" ref={box} style={{ minHeight: 44, alignItems: 'flex-start' }}>
      {children}
      <small>{note} (open: ?open={id})</small>
    </div>
  );
}

const VIEWS = [
  { name: 'cost-by-operation', owner: '', preset: true },
  { name: 'errors-by-vendor', owner: '', preset: true },
  { name: 'weekly-errors', owner: '' },
  { name: 'my-costs', owner: 'ana' },
  { name: 'slow-support-replies-over-two-seconds', owner: 'ana' },
];

// Picker keeps the open view and the list as a page does; saving adds a view, deleting drops it. The page's
// default view is "All traces", and a dashboard has the name cost-by-vendor.
function Picker({ canChange, dirty: changed, start = 'weekly-errors' }: { canChange: boolean; dirty?: boolean; start?: string | null }) {
  const [views, setViews] = useState(VIEWS);
  const [current, setCurrent] = useState<string | undefined>(start ?? undefined);
  const [dirty, setDirty] = useState(changed);
  return (
    <ViewPicker views={views} me="ana" canChange={canChange} current={current} dirty={dirty} defaultLabel="All traces"
      onDefault={() => { setCurrent(undefined); setDirty(false); }}
      taken={(name) => (name === 'cost-by-vendor' ? 'Cost by vendor is a dashboard. Pick another name.' : undefined)}
      onPick={(name) => { setCurrent(name); setDirty(false); }}
      onSave={async (name, shared) => {
        setViews((all) => [...all.filter((v) => !(v.name === name && v.owner === (shared ? '' : 'ana'))), { name, owner: shared ? '' : 'ana' }]);
        setCurrent(name);
        setDirty(false);
      }}
      onDelete={async (name, shared) => setViews((all) => all.filter((v) => !(v.name === name && v.owner === (shared ? '' : 'ana'))))} />
  );
}

export const kit: { title: string; render(): ReactNode }[] = [
  {
    title: 'ViewPicker',
    render: () => (
      <>
        <div className="kit-row">
          <Auto id="views-default" note="no view open: the default view's name on the button, and first in the menu with the tick">
            <Picker canChange start={null} />
          </Auto>
          <Auto id="views" note="the open view on the button; two groups, a tick on the open view, delete beside what this role may delete">
            <Picker canChange />
          </Auto>
          <Auto id="views-dirty" note="the page was changed since the view was opened: it stays lit with the word changed, and the menu offers Save changes and Save as new">
            <Picker canChange dirty start="my-costs" />
          </Auto>
          <Auto id="views-read" note="a role that cannot change: no delete on shared views, no Shared box when saving">
            <Picker canChange={false} start="my-costs" />
          </Auto>
          <Auto id="views-long" note="a long name is cut with an ellipsis; the button's tooltip, the row's and its delete button say the same words whole">
            <Picker canChange start="slow-support-replies-over-two-seconds" />
          </Auto>
        </div>
        <div className="kit-row">
          <Auto id="views-delete" then="Delete Weekly errors" note="delete asks in the row first, in the words the row shows">
            <Picker canChange />
          </Auto>
          <Auto id="views-save" then="Save current as a view" note="the save form: a plain name (try Failed traces, or Cost by vendor, which a dashboard has), Shared, Cancel and Save">
            <Picker canChange />
          </Auto>
          <Auto id="views-none" note="no view open, none saved, and the list did not load">
            <ViewPicker views={[]} me="ana" canChange={false} defaultLabel="All traces" error={new Error('offline')} onPick={() => undefined} onSave={async () => undefined} />
          </Auto>
          <Auto id="views-bare" note="a screen that names no default view keeps the word Views, and still says the page was changed">
            <ViewPicker views={VIEWS} me="ana" canChange={false} dirty onPick={() => undefined} onSave={async () => undefined} />
          </Auto>
        </div>
      </>
    ),
  },
];
