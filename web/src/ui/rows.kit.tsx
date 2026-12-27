// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The kit page's group "rows": the page header, the id chip, the empty state, the status icon, the chips, linked
// names and the icons the refreshed kit added. Each entry shows every state once.
import type { ReactNode } from 'react';
import { Chip, CostChip, DurationChip, TokensChip } from './Chip';
import { EntityLink } from './EntityLink';
import { Button, EmptyState, HeaderRoot, Icon, type IconName, IdChip, PageHeader, Tabs } from './kit';
import { StatusIcon } from './StatusIcon';

const ADDED: IconName[] = ['home', 'clock', 'coin', 'columns', 'filter', 'expand', 'terminal', 'grid', 'search', 'check-circle', 'x-circle', 'dash-circle', 'spinner'];
const TONES = [['ok', 'Success'], ['fail', 'Error'], ['warn', 'Warning'], ['running', 'Running'], ['none', 'No status']] as const;
const ROOT = { root: { label: 'demo', href: '#/kit/rows' } };

function It({ note, grow, children }: { note: string; grow?: boolean; children: ReactNode }) {
  return (
    <div className={grow ? 'kit-it grow' : 'kit-it'}>
      {children}
      <small>{note}</small>
    </div>
  );
}

const tabs = (
  <Tabs value="runs" tabs={[
    { value: 'runs', label: 'Runs', href: '#/kit/rows' },
    { value: 'settings', label: 'Settings', href: '#/kit/rows' },
  ]} />
);

// Each header stands under its own HeaderRoot, so the shell's root and its list of viewed pages stay out of the demo.
export const kit: { title: string; render(): ReactNode }[] = [
  {
    title: 'PageHeader',
    render: () => (
      <>
        <div className="kit-row">
          <It grow note="crumbs under the shell's root, an id chip, a status, tabs, actions with the one filled button last">
            <div className="kit-frame">
              <HeaderRoot.Provider value={ROOT}>
                <PageHeader icon="eval" title="Nightly answers" idChip="run_8f3a61c2"
                  crumbs={[{ label: 'Evals', href: '#/kit/rows' }, { label: 'Runs', href: '#/kit/rows' }]}
                  status={<StatusIcon tone="ok" label="Passed" />} tabs={tabs}
                  actions={<><Button variant="ghost" size="sm">Compare</Button><Button variant="primary" size="sm">Run again</Button></>} />
              </HeaderRoot.Provider>
            </div>
          </It>
        </div>
        <div className="kit-row">
          <It grow note="a page of a section under the root: the root, then the page's name">
            <div className="kit-frame">
              <HeaderRoot.Provider value={ROOT}>
                <PageHeader icon="ops" title="Operations" actions={<Button variant="primary" size="sm" icon="plus">New operation</Button>} />
              </HeaderRoot.Provider>
            </div>
          </It>
          <It grow note="no root and no crumbs: the bar alone">
            <div className="kit-frame">
              <HeaderRoot.Provider value={null}>
                <PageHeader icon="spend" title="Spend" />
              </HeaderRoot.Provider>
            </div>
          </It>
        </div>
        <div className="kit-row">
          <It grow note="a long name cuts with an ellipsis in the line and in the title">
            <div className="kit-frame" style={{ maxWidth: 420 }}>
              <HeaderRoot.Provider value={null}>
                <PageHeader icon="prompt" title="support.reply.with-a-very-long-name-that-does-not-fit" idChip="pr_41c0"
                  crumbs={[{ label: 'Prompts', href: '#/kit/rows' }]} />
              </HeaderRoot.Provider>
            </div>
          </It>
        </div>
        <div className="kit-row">
          <It grow note="label names the page when the title holds more than the name; on a phone a long id is cut, its copy icon stays">
            <div className="kit-frame">
              <HeaderRoot.Provider value={null}>
                <PageHeader icon="eval" label="run-q3" idChip="tr_8f3a61c2d94e4b07a1c5e2f6b3d8a9c0e7f1a2b3c4d5e6f708192a3b4c5d6e7f"
                  title={<><span className="mono">support-quality</span> <Chip>dev</Chip> <span className="mono">run-q3</span></>}
                  crumbs={[{ label: 'Evals', href: '#/kit/rows' }]} />
              </HeaderRoot.Provider>
            </div>
          </It>
        </div>
        <div className="kit-row">
          <It grow note="crumbs too long for the line are cut, and the page keeps a few letters of its name">
            <div className="kit-frame" style={{ maxWidth: 300 }}>
              <HeaderRoot.Provider value={null}>
                <PageHeader icon="model" title="large-1"
                  crumbs={[{ label: 'A registry with a long name', href: '#/kit/rows' }, { label: 'Models of the vendor fake-a', href: '#/kit/rows' }]} />
              </HeaderRoot.Provider>
            </div>
          </It>
          <It grow note="a page with no name yet: the line ends at its last link">
            <div className="kit-frame" style={{ maxWidth: 300 }}>
              <HeaderRoot.Provider value={null}>
                <PageHeader icon="model" title="" crumbs={[{ label: 'Models', href: '#/kit/rows' }]} />
              </HeaderRoot.Provider>
            </div>
          </It>
        </div>
      </>
    ),
  },
  {
    title: 'IdChip',
    render: () => (
      <div className="kit-row">
        <It note="copies on a click, then shows a check for a moment"><span className="chips"><IdChip value="tr_8f3a61c2" /></span></It>
        <It note="label names the id for the tooltip"><span className="chips"><IdChip value="key_4c1e9a02" label="key id" /></span></It>
        <It note="a long id is cut with an ellipsis; the copy icon stays">
          <span className="chips" style={{ maxWidth: 220 }}><IdChip value="tr_8f3a61c2d94e4b07a1c5e2f6b3d8a9c0e7f1" label="trace id" /></span>
        </It>
      </div>
    ),
  },
  {
    title: 'EmptyState',
    render: () => (
      <div className="kit-row">
        <It grow note="icon, title, one sentence, the one filled button, one quiet link">
          <div className="kit-frame">
            <EmptyState icon="pulse" title="No traces yet" action={<Button variant="primary">Set up tracing</Button>}
              link={{ label: 'Read the guide', href: '#/kit/rows' }}>
              Traces appear here when an agent sends its first span.
            </EmptyState>
          </div>
        </It>
        <It grow note="a title alone, and the small form for a card (className sm)">
          <div className="kit-frame"><EmptyState title="No operations match" /></div>
          <div className="kit-frame"><EmptyState className="sm" icon="bell" title="No alerts fired">Nothing crossed a threshold this week.</EmptyState></div>
        </It>
      </div>
    ),
  },
  {
    title: 'StatusIcon',
    render: () => (
      <div className="kit-row">
        {TONES.map(([tone, label]) => (
          <It key={tone} note={`${tone}: 16 and 14`}>
            <span className="chips">
              <StatusIcon tone={tone} label={label} />
              <StatusIcon tone={tone} label={label} size={14} />
            </span>
          </It>
        ))}
        <It note="first in a row, before the name">
          <span><StatusIcon tone="fail" label="Error" /> support.reply</span>
        </It>
      </div>
    ),
  },
  {
    title: 'Chip',
    render: () => (
      <>
        <div className="kit-row">
          <It note="neutral, with an icon, mono">
            <span className="chips"><Chip>3 steps</Chip><Chip icon="clock">820 ms</Chip><Chip mono>large-1</Chip></span>
          </It>
          <It note="ok, warn, fail">
            <span className="chips"><Chip tone="ok">helpful 0.92</Chip><Chip tone="warn">stale</Chip><Chip tone="fail" icon="clock">5.5 s</Chip></span>
          </It>
        </div>
        <div className="kit-row">
          <It note="a row's measures: duration, tokens, cost">
            <span className="chips"><DurationChip ms={820} /><TokensChip n={1204} /><TokensChip n={1} /><CostChip usd={0.0042} /></span>
          </It>
          <It note="red only when it is the row's problem: slow, or over its cost">
            <span className="chips"><DurationChip ms={5500} slowMs={5000} /><TokensChip n={3400000} /><CostChip usd={18.5} fail /></span>
          </It>
        </div>
      </>
    ),
  },
  {
    title: 'Linked names',
    render: () => (
      <div className="kit-row">
        <It note="a name is plain and underlines on hover and focus">
          <span className="chips" style={{ gap: 14 }}>
            <EntityLink kind="operation" name="support.reply" preview={false} />
            <EntityLink kind="vendor" name="fake-a" preview={false} />
            <EntityLink kind="prompt" name="support.reply" preview={false} />
          </span>
        </It>
        <It note="an id keeps the code font: a model, a run, a trace, a batch">
          <span className="chips" style={{ gap: 14 }}>
            <EntityLink kind="model" name="large-1" preview={false} />
            <EntityLink kind="run" name="run_8f3a61c2" preview={false} />
            <EntityLink kind="trace" name="tr_41c09d77" preview={false} />
          </span>
        </It>
      </div>
    ),
  },
  {
    title: 'Icons',
    render: () => (
      <div className="kit-row">
        {ADDED.map((name) => (
          <It key={name} note={name}><Icon name={name} size={20} /></It>
        ))}
      </div>
    ),
  },
];
