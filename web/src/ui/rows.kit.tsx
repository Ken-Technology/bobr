// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The kit page's group "rows": the page header, the id chip, the empty state, the status icon and every status
// word, the chips, linked names and tags, the hover card and the icons the refreshed kit added. Each
// entry shows every state once. It also holds a link in a sentence and the tabs of a section with their counts.
import type { ReactNode } from 'react';
import { costDecimals } from '../lib/format';
import { SubTabs } from '../shell/SectionHeader';
import { Chip, CostChip, DurationChip, TokensChip } from './Chip';
import { ChangeLine } from './ChangeLine';
import { AgentCard, ENTITY_KINDS, type EntityKind, EntityLink } from './EntityLink';
import { HoverCard } from './HoverCard';
import { Button, EmptyState, HeaderRoot, Icon, type IconName, IdChip, PageHeader, Tabs } from './kit';
import { RouteTags } from './RouteView';
import { STATUS_TONES, statusOf } from './status';
import { StatusIcon, StatusMark } from './StatusIcon';

const ADDED: IconName[] = ['home', 'clock', 'coin', 'columns', 'filter', 'expand', 'terminal', 'grid', 'search', 'check-circle', 'x-circle', 'dash-circle', 'spinner'];
// The icons of a trace's page, then a link out, a row that opens, a warning, a tool call, tokens, rows and the inbox.
const WISHED: IconName[] = ['tree', 'timeline', 'graph', 'link', 'chevl', 'trace', 'ext', 'arrow', 'warn', 'tool', 'tokens', 'rows', 'inbox'];
// The icons of the pages: a connection, code, JSON, a pointer, a key's rights, the way back, a channel, the web.
const PAGES: IconName[] = ['plug', 'code', 'braces', 'cursor', 'shield', 'arrowl', 'send', 'hash', 'globe', 'pause', 'play'];
// A pencil, for what a person changed.
const ASKED: IconName[] = ['pencil'];
// A suite (a list of checks, not the passed mark's check in a circle) and an experiment (a split, not the Evals
// flask).
const EVALS: IconName[] = ['suite', 'experiment'];
// Every status string a screen gets from the API, grouped as status.ts reads them.
const STATUSES: [string, string[]][] = [
  ['a call, an attempt, a trace, a span', ['ok', 'error', 'refused']],
  ['a run', ['running', 'paused', 'done', 'stopped', 'failed']],
  ['a batch job', ['validating', 'in_progress', 'finalizing', 'completed', 'expired', 'cancelling', 'cancelled']],
  ['an alert', ['firing', 'pending', 'resolved', 'bad_filter']],
  ['switched off', ['off', 'muted', 'revoked']],
  ["a model's upstream state", ['up_to_date', 'newer_version', 'price_changed', 'retiring']],
  ['a key or an agent', ['active', 'idle', 'stale', 'blocked', 'unused', 'revoked']],
  ['a catalog model', ['ga', 'preview', 'deprecated', 'retired']],
  ['an id a vendor lists', ['new', 'in_use', 'available', 'gone']],
  ['an experiment', ['draft', 'running', 'stopped', 'concluded']],
  ["a family's move, a review item", ['moved', 'reverted', 'open', 'accepted', 'rejected', 'closed']],
  ['a budget', ['within', 'near', 'over', 'blocking', 'paused']],
];
// Two cards a screen writes itself: it has the facts, the card only draws them.
const TRACE_CARD = (
  <HoverCard title="invoke_agent support-bot" icon="trace" label="Trace invoke_agent support-bot" aside={<IdChip value="tr_8f3a61c2" label="trace id" />}
    chips={<><DurationChip ms={3700} /><CostChip usd={0.03} /><Chip size="sm">6 steps</Chip></>}
    note="Recovered: refund_order timed out once and was retried. Started Dec 27, 00:40."
    links={[{ label: 'Open trace', href: '#/kit/rows' }]} />
);
const ALERT_CARD = (
  <HoverCard title="Support errors" icon="bell" label="Alert Support errors" aside={<StatusMark value="firing" word />}
    chips={<><Chip>Firing since 00:39</Chip><Chip>Fired 3 times, 7 d</Chip></>}
    note="Error rate is over 20% in the last 5 minutes, for the vendor fake-a."
    links={[{ label: 'Open alert', href: '#/kit/rows' }]} />
);
const ROOT = { root: { label: 'demo', href: '#/kit/rows' } };
// What the shell gives a page of a section: the project, then the section.
const SHELL = { project: { label: 'demo', href: '#/kit/rows' }, root: { label: 'Evals', href: '#/kit/rows' } };

function It({ note, grow, children }: { note: string; grow?: boolean; children: ReactNode }) {
  return (
    <div className={grow ? 'kit-it grow' : 'kit-it'}>
      {children}
      <small>{note}</small>
    </div>
  );
}

// A step of a trace's tree, as the mock draws it: the status mark first (a passing step has one too), the kind's
// tile and the name, then its small chips on one line that never wraps.
function Step({ status, icon, name, depth = 0, children }: { status: string; icon: IconName; name: ReactNode; depth?: number; children: ReactNode }) {
  return (
    <div style={{ display: 'flex', alignItems: 'flex-start', gap: 6, padding: `7px 8px 7px ${8 + depth * 18}px` }}>
      <StatusMark value={status} ended style={{ marginTop: 2 }} />
      <span style={{ display: 'inline-flex', alignItems: 'center', justifyContent: 'center', width: 20, height: 20, borderRadius: 6, background: 'var(--hover)', flex: 'none' }}>
        <Icon name={icon} size={12} />
      </span>
      <span style={{ display: 'flex', flexDirection: 'column', gap: 5, flex: 1, minWidth: 0 }}>
        <b style={{ fontSize: 13, fontWeight: 500, lineHeight: '20px', overflow: 'hidden', textOverflow: 'ellipsis', whiteSpace: 'nowrap' }}>{name}</b>
        <span className="chips one">{children}</span>
      </span>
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
// TAG_NAME is the name each kind's tag shows in the row of every kind: the fixtures' invented names. A kind
// with none here shows its own word.
const TAG_NAME: Partial<Record<EntityKind, string>> = {
  operation: 'support.reply', group: 'support', model: 'large-1', vendor: 'fake-a', tenant: 'tenant-a', prompt: 'support/reply-system',
  budget: 'monthly-cap', experiment: 'reply-model', dataset: 'support-cases', run: 'run_8f3a61c2', judge: 'tone-judge', label: 'helpfulness',
  trace: 'tr_41c09d77', batch: 'job_20c4', alert: 'support-errors', agent: 'key_4c1e9a02', user: 'u-17', session: 's-9',
  suite: 'support-quality', family: 'large', catalog: 'fake/large-1', key: 'support-bot', caller: 'ana@example.com', channel: 'ops-hook',
  dashboard: 'cost-by-operation',
};

// COSTS are the costs of one column: some are under a dollar, so every one has four decimals and none has more. The
// embedding call's $0.000051 reads as under the least four decimals say, with the amount in its tooltip, and the
// free call's zero has the four decimals too.
const COSTS = [0.03, 0.0042, 0.000051, 0, 1.2];

export const kit: { title: string; render(): ReactNode }[] = [
  {
    title: 'PageHeader',
    render: () => (
      <>
        <div className="kit-row">
          <It grow note="crumbs under the shell's root, an id chip (outlined, as a version chip beside a title is), a status, tabs, actions with the one filled button last">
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
          <It grow note="facts: one line of chips under the bar, for what the page is in numbers">
            <div className="kit-frame">
              <HeaderRoot.Provider value={ROOT}>
                <PageHeader icon="trace" title="invoke_agent support-bot" idChip="tr_8f3a61c2"
                  crumbs={[{ label: 'Traces', href: '#/kit/rows' }]} status={<StatusMark value="recovered" word />}
                  facts={<><DurationChip ms={3700} /><TokensChip n={4100} dir="in" /><TokensChip n={1600} dir="out" /><CostChip usd={0.03} /><Chip>6 steps</Chip><EntityLink kind="agent" name="key_4c1e9a02" variant="tag">support-bot</EntityLink></>}
                  actions={<Button variant="outline" size="sm" icon="link">Copy link</Button>} />
              </HeaderRoot.Provider>
            </div>
          </It>
        </div>
        <div className="kit-row">
          <It grow note="tabs over the facts: the line of facts starts 8px under the underline of the tab that is on; the version chip and the id chip are both outlined">
            <div className="kit-frame">
              <HeaderRoot.Provider value={ROOT}>
                <PageHeader icon="prompt" title="support.reply" idChip="pr_41c0" crumbs={[{ label: 'Prompts', href: '#/kit/rows' }]}
                  status={<Chip mono outline>v3</Chip>} tabs={tabs}
                  facts={<><Chip icon="clock">Updated 2 h ago</Chip><Chip>2 labels</Chip><EntityLink kind="model" name="large-1" variant="tag" /></>}
                  actions={<Button variant="primary" size="sm">Edit</Button>} />
              </HeaderRoot.Provider>
            </div>
          </It>
        </div>
        <div className="kit-row">
          <It grow note="on a phone a status keeps its word while it fits on the title's line">
            <div className="kit-frame">
              <HeaderRoot.Provider value={null}>
                <PageHeader icon="graph" title="large" status={<><Chip mono outline>v4</Chip><StatusMark tone="ok" word="Following" /></>}
                  actions={<Button variant="primary">Move</Button>} />
              </HeaderRoot.Provider>
            </div>
          </It>
          <It grow note="on a phone a status that does not fit there is its icon, with the word in its tooltip and its name; a long title then gives way, so one button is never alone on a line under it">
            <div className="kit-frame">
              <HeaderRoot.Provider value={null}>
                <PageHeader icon="budget" title="fake-a-monthly-spend-of-the-support-team"
                  status={<><StatusMark value="blocking" of="budget" word /><Chip size="sm" outline>Hard limit</Chip></>}
                  actions={<Button variant="primary">Edit</Button>} />
              </HeaderRoot.Provider>
            </div>
          </It>
        </div>
        <div className="kit-row">
          <It grow note="on a phone a line of more than three parts keeps its last two whole and folds the earlier ones into Earlier pages, a menu of links; a wide screen draws them all">
            {/* The frame clips what it holds: this one lets the menu of earlier pages out. */}
            <div className="kit-frame" style={{ overflow: 'visible' }}>
              <HeaderRoot.Provider value={SHELL}>
                <PageHeader icon="eval" title="run-q3" idChip="run_8f3a61c2" status={<StatusMark value="done" word />}
                  crumbs={[{ label: 'Suites', href: '#/kit/rows' }, { label: 'support-quality', href: '#/kit/rows' }]} />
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
                  title={<>support-quality <Chip>dev</Chip> <span className="mono">run-q3</span></>}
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
        <div className="kit-row">
          <It grow note="a 32-character id: under 1440px the header holds its chip to 168px and cuts the id in its middle, so the bar does not wrap; a press copies all of it">
            <div className="kit-frame">
              <HeaderRoot.Provider value={ROOT}>
                <PageHeader icon="trace" title="invoke_agent support-bot" idChip="0af7651916cd43dd8448eb211c80319c"
                  crumbs={[{ label: 'Traces', href: '#/kit/rows' }]} status={<StatusIcon tone="ok" label="Success" />}
                  actions={<><Button variant="ghost" size="sm">Copy link</Button><Button size="sm">Add to dataset</Button></>} />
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
        <It note="maxWidth: a 32-character id and a 36-character one in 168px, cut in the middle, the start and the last four kept; all of it is copied, named and shown on hover">
          <span className="chips" style={{ gap: 8 }}>
            <IdChip value="0af7651916cd43dd8448eb211c80319c" label="trace id" maxWidth={168} />
            <IdChip value="3f2b8c1e-9a47-4d0b-b6e2-51c7a0d9e4f8" label="run id" maxWidth={168} />
          </span>
        </It>
        <It note="maxWidth on an id that fits: whole"><span className="chips"><IdChip value="tr_8f3a61c2" maxWidth={168} /></span></It>
        <It note="short: the screen's short form of a long id; a press copies the whole id, and the tooltip says it">
          <span className="chips"><IdChip value="batch_0194a3c05e1d7a008000000000000042" label="job id" short="batch_…0042" /></span>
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
        <It grow note="a link that leaves the app (newTab) opens in a new tab and ends in the arrow">
          <div className="kit-frame">
            <EmptyState icon="calls" title="No calls yet" action={<Button variant="primary" href="#/kit/rows">Send a call</Button>}
              link={{ label: 'Read the quickstart', href: 'https://example.com/docs/quickstart', newTab: true }}>
              Calls appear here as soon as one goes through the gateway.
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
      <>
        <p className="muted" style={{ margin: '0 0 12px', fontSize: 12.5, maxWidth: 760 }}>
          Every tone with its word. statusOf (ui/status.ts) reads a status string as the tone and the word, and StatusMark draws it; no
          screen maps a status itself.
        </p>
        <div className="kit-row">
          {STATUS_TONES.map(({ tone, word }) => (
            <It key={tone} note={`${tone}: 16, 14 and 20`}>
              <span className="chips" style={{ gap: 8 }}>
                <span className="si-w"><StatusIcon tone={tone} label={word} />{word}</span>
                <StatusIcon tone={tone} label={word} size={14} />
                <StatusIcon tone={tone} label={word} size={20} />
              </span>
            </It>
          ))}
        </div>
        <div className="kit-row">
          <It note="first in a row, before the name">
            <span><StatusIcon {...statusOf('error')} /> support.reply</span>
          </It>
          <It note="a step that set no status: ended is Success, still going is Running, not known is No status">
            <span className="chips" style={{ gap: 14 }}>
              <StatusMark value="unset" ended word /><StatusMark value="unset" ended={false} word /><StatusMark value="unset" word />
            </span>
          </It>
          <It note="a label that says more keeps the status's tone">
            <StatusMark value="recovered" label="Recovered: 1 step failed, retried" word />
          </It>
          <It note="a tone and a word the screen worked out (tone, word): the status is not read">
            <span className="chips" style={{ gap: 14 }}>
              <StatusMark tone="ok" word="Active: called 2 min ago" /><StatusMark tone="warn" word="Stale: no calls in 7 days" />
              <StatusMark tone="fail" word="Blocked: quota used up" /><StatusMark tone="off" word="Revoked Dec 9" />
            </span>
          </It>
          <It note="muted: a mark of its own, grey, for an alert that tells nobody whatever its state is; 16, 14 and 20">
            <span className="chips" style={{ gap: 8 }}>
              <StatusMark tone="muted" word="Firing, muted" /><StatusIcon tone="muted" /><StatusIcon tone="muted" size={14} /><StatusIcon tone="muted" size={20} />
            </span>
          </It>
          <It note="read where it belongs (of): an alert's and a budget's ok, a review item bobr closed">
            <span className="chips" style={{ gap: 14 }}>
              <StatusMark value="ok" of="alert" word /><StatusMark value="none" of="alert" word /><StatusMark value="closed" of="review" word />
            </span>
          </It>
        </div>
        {STATUSES.map(([what, values]) => (
          <div className="kit-row" key={what}>
            <It note={what}>
              <span className="chips" style={{ gap: 14 }}>{values.map((v) => <StatusMark key={v} value={v} word />)}</span>
            </It>
          </div>
        ))}
      </>
    ),
  },
  {
    title: 'Chip',
    render: () => (
      <>
        <div className="kit-row">
          <It note="neutral, with an icon, mono">
            <span className="chips"><Chip>3 steps</Chip><Chip icon="clock">820 ms</Chip><Chip mono>key_91b7d3e4</Chip></span>
          </It>
          <It note="ok, run (the same green: bobr at work), warn, fail">
            <span className="chips"><Chip tone="ok">helpful 0.92</Chip><Chip tone="run">Catching up</Chip><Chip tone="warn">stale</Chip><Chip tone="fail" icon="clock">5.5 s</Chip></span>
          </It>
          <It note="a tag is outlined; small is 20px, for a tree row">
            <span className="chips"><Chip outline>beta</Chip><Chip size="sm" icon="clock">210 ms</Chip><Chip size="sm" outline>retry</Chip></span>
          </It>
        </div>
        <div className="kit-row">
          <It note="a row's measures: duration, tokens, cost">
            <span className="chips"><DurationChip ms={820} /><TokensChip n={1204} /><TokensChip n={1} /><CostChip usd={0.0042} /></span>
          </It>
          <It note="tokens that say which way they went (dir)">
            <span className="chips"><TokensChip n={4100} dir="in" /><TokensChip n={1600} dir="out" /><TokensChip n={920} dir="in" size="sm" /></span>
          </It>
          <It note="red only when it is the row's problem: slow, failed, or over its cost">
            <span className="chips"><DurationChip ms={5500} slowMs={5000} /><DurationChip ms={402} fail /><TokensChip n={3400000} /><CostChip usd={18.5} fail /></span>
          </It>
          <It note="amber when it only warns (warn): an alert on the time is pending, a budget is near its limit; red wins">
            <span className="chips"><DurationChip ms={4200} warn /><CostChip usd={9.2} warn /><CostChip usd={18.5} warn fail /></span>
          </It>
          <It note="a reason: red when the step failed, amber when it only warns">
            <span className="chips"><Chip size="sm" tone="fail">timeout</Chip><Chip size="sm" tone="warn">retried</Chip></span>
          </It>
          <It note="in a line of text a status mark with its word, a chip and a chip with an icon sit on the text's baseline">
            <p className="kit-line" style={{ margin: 0, fontSize: 13 }}>The run is <StatusMark value="ok" word /> and took <DurationChip ms={820} /> for <Chip>3 steps</Chip>, the last <StatusMark value="error" word /> after <Chip size="sm" icon="clock">210 ms</Chip>.</p>
          </It>
          <It note="a column of costs: the cost icon as a duration has its clock, one precision down the column (digits, from costDecimals over its amounts: two decimals, or four with an amount under a dollar, never more), an amount under $0.0001 as under it with the whole amount in its tooltip, each chip at the column's right edge">
            <span style={{ display: 'inline-flex', flexDirection: 'column', alignItems: 'flex-end', gap: 6 }}>
              {COSTS.map((usd) => <CostChip key={usd} usd={usd} digits={costDecimals(COSTS)} />)}
            </span>
          </It>
        </div>
        <div className="kit-row">
          <It grow note="a step's row: the status mark first on every step, small chips on one line, a failed step's time and reason in red">
            <div className="kit-frame" style={{ maxWidth: 292, padding: 6 }}>
              <Step status="recovered" icon="bot" name="invoke_agent support-bot"><DurationChip ms={3700} size="sm" /><TokensChip n={5700} size="sm" /><CostChip usd={0.03} size="sm" /></Step>
              <Step status="unset" icon="model" depth={1} name={<>chat large-1</>}><DurationChip ms={1200} size="sm" /><TokensChip n={2410} size="sm" /><CostChip usd={0.012} size="sm" /></Step>
              <Step status="error" icon="tool" depth={1} name={<>execute_tool <span className="mono">refund_order</span></>}><DurationChip ms={402} fail size="sm" /><Chip size="sm" tone="fail">timeout</Chip></Step>
              <Step status="ok" icon="tool" depth={1} name={<>execute_tool <span className="mono">refund_order</span></>}><DurationChip ms={288} size="sm" /><Chip size="sm" outline>retry</Chip></Step>
            </div>
          </It>
        </div>
      </>
    ),
  },
  {
    title: 'Linked names',
    render: () => (
      <>
        <div className="kit-row">
          <It note="a name is in the text face and underlines on hover and focus: an operation, a vendor, a prompt, a model">
            <span className="chips" style={{ gap: 14 }}>
              <EntityLink kind="operation" name="support.reply" preview={false} />
              <EntityLink kind="vendor" name="fake-a" preview={false} />
              <EntityLink kind="prompt" name="support.reply" preview={false} />
              <EntityLink kind="model" name="large-1" preview={false} />
            </span>
          </It>
          <It note="a raw id keeps the code font: a run, a trace, a batch, a catalog identity">
            <span className="chips" style={{ gap: 14 }}>
              <EntityLink kind="run" name="run_8f3a61c2" preview={false} />
              <EntityLink kind="trace" name="tr_41c09d77" preview={false} />
              <EntityLink kind="catalog" name="fake/large-1" preview={false} />
            </span>
          </It>
          <It note="a prompt's version after its name, grey and in the code font: one link, to that version; version 0 is a draft">
            <span className="chips" style={{ gap: 14 }}>
              <EntityLink kind="prompt" name="support/reply-system" version={3} preview={false} />
              <EntityLink kind="prompt" name="support/reply-system" version={3} variant="tag" preview={false} />
              <EntityLink kind="prompt" name="support/triage" version={0} variant="tag" preview={false} />
            </span>
          </It>
        </div>
        <div className="kit-row">
          <It note="a route as tags (RouteTags): each vendor its tag, tier by tier, an arrow before each tier after the first; a route with no vendor says so">
            <span className="chips" style={{ gap: 18 }}>
              <RouteTags tiers={[{ vendors: [{ vendor: 'fake-a' }, { vendor: 'fake-b' }] }, { vendors: [{ vendor: 'fake-c' }] }]} />
              <RouteTags tiers={[{ vendors: [{ vendor: 'fake-a' }] }]} />
              <RouteTags tiers={[]} />
            </span>
          </It>
          <It grow note="a sentence with names (ChangeLine): a name the line is told of is a link in the text face, or the name alone where the line links nothing; an id stays in the code font. A sentence a screen writes itself tells it of none: every part in backticks is then a name">
            <p style={{ margin: 0, fontSize: 13, color: 'var(--text-2)', maxWidth: '64ch' }}>
              <ChangeLine text="Added `fake-b` to the second tier, as `b-large`." names={new Map([['fake-b', 'vendor' as const]])} />{' '}
              <ChangeLine links={false} text="Calls go to `fake-a`. If it fails or is at its limit, they go to `fake-b`." names={new Map([['fake-a', 'vendor' as const], ['fake-b', 'vendor' as const]])} />{' '}
              <ChangeLine text="Deleted the model `large-1`." />
            </p>
          </It>
        </div>
        <div className="kit-row">
          <It note={'a tag (variant "tag"): one outlined chip with the icon of its kind, the whole chip the link'}>
            <span className="chips" style={{ gap: 6 }}>
              <Chip href="#/kit/rows" outline icon="bot">support-bot</Chip>
              <EntityLink kind="operation" name="support.reply" variant="tag" preview={false} />
              <EntityLink kind="model" name="large-1" variant="tag" preview={false} />
              <EntityLink kind="vendor" name="fake-a" variant="tag" preview={false} />
            </span>
          </It>
          <It note="a tag with an icon of the caller's (icon): a channel shows its type, a Slack channel's hash or a webhook's globe; with none it is the kind's">
            <span className="chips" style={{ gap: 6 }}>
              <EntityLink kind="channel" name="ops-slack" variant="tag" icon="hash" title="Slack channel. Open the channel" />
              <EntityLink kind="channel" name="ops-hook" variant="tag" icon="globe" title="Webhook. Open the channel" />
              <EntityLink kind="channel" name="ops-mail" variant="tag" />
            </span>
          </It>
          <It note="the kinds the rebuilt pages name: an agent by its key id, a user, a session, a suite, a family, a catalog model, a budget, a dataset, an experiment">
            <span className="chips" style={{ gap: 6 }}>
              <EntityLink kind="agent" name="key_4c1e9a02" variant="tag">support-bot</EntityLink>
              <EntityLink kind="user" name="u-17" variant="tag" />
              <EntityLink kind="session" name="s-9" variant="tag" />
              <EntityLink kind="suite" name="support-quality" variant="tag" />
              <EntityLink kind="family" name="large" variant="tag" />
              <EntityLink kind="catalog" name="fake/large-1" variant="tag" />
              <EntityLink kind="budget" name="quota.caller.support-bot" variant="tag" />
              <EntityLink kind="dataset" name="support-cases" variant="tag" />
              <EntityLink kind="experiment" name="reply-model" variant="tag" />
            </span>
          </It>
          <It note="a key by its name, a caller with no key (a person, bobr's own work: its calls), a channel (its sheet), a dashboard by its words">
            <span className="chips" style={{ gap: 6 }}>
              <EntityLink kind="key" name="support-bot" variant="tag" />
              <EntityLink kind="caller" name="ana@example.com" variant="tag" />
              <EntityLink kind="caller" name="evals" />
              <EntityLink kind="channel" name="ops-slack" variant="tag" />
              <EntityLink kind="dashboard" name="cost-by-operation" variant="tag" />
              <EntityLink kind="dashboard" name="cost-by-operation" />
            </span>
          </It>
        </div>
        <div className="kit-row">
          <It grow note={'every kind as a tag, in EntityLink\'s own order: the one chip for a linked record. Each is the same outlined chip, told by its icon. The last is a Chip with an address and outline, for a record with no kind: it is drawn the same'}>
            <span className="chips" data-kit="every-tag" style={{ gap: 6 }}>
              {ENTITY_KINDS.map((kind) => (
                <span key={kind} data-kind={kind} style={{ display: 'contents' }}>
                  <EntityLink kind={kind} name={TAG_NAME[kind] ?? kind} variant="tag" preview={false} />
                </span>
              ))}
              <span data-kit="chip-link" style={{ display: 'contents' }}><Chip href="#/kit/rows" outline title="Also pager. Open Notifications">+1</Chip></span>
            </span>
          </It>
        </div>
        <div className="kit-row">
          <It note="a name or a tag with a card of the screen's own: rest on it, or reach it with Tab">
            <span className="chips" style={{ gap: 14 }}>
              <EntityLink kind="trace" name="tr_8f3a61c2" card={TRACE_CARD} />
              <EntityLink kind="alert" name="Support errors" variant="tag" card={ALERT_CARD} />
            </span>
          </It>
        </div>
        <p className="muted" style={{ margin: '22px 0 12px', fontSize: 12.5, maxWidth: 760 }}>
          HoverCard: what a record's name shows when a pointer rests on it or the keyboard reaches it, never on a touch screen. The
          seven kinds, each drawn in place.
        </p>
        <div className="kit-row">
        <It note="an agent, the card EntityLink draws: what a list's row does not say of it. Its quota as what it spent of its limit with the bar under the words (amber from the quota's alert on), and its last failure, a link to that call, with its time">
          <AgentCard name="pr-reviewer" />
        </It>
        <It note="an agent past its quota: the bar is amber, and red only when the quota blocks its calls; the words say what the quota does now">
          <AgentCard name="ide-assist" />
        </It>
        <It note="an operation">
          <HoverCard title="support.reply" icon="ops"
            chips={<><Chip>6,766 calls, 7 d</Chip><CostChip usd={1554.63} /><Chip>2.9% errors</Chip><Chip icon="clock">4.2 s p95</Chip></>}
            note="Runs on large-1 at fake-a, falls back to small-1. Served by its fallback since 00:39."
            links={[{ label: 'Open operation', href: '#/kit/rows' }, { label: 'View calls', href: '#/kit/rows' }]} />
        </It>
        <It note="a model">
          <HoverCard title="large-1" icon="model"
            chips={<><Chip>11,159 calls, 7 d</Chip><CostChip usd={2200.38} /><Chip>1.9% errors</Chip></>}
            note="Served by fake-a, fake-b and fake-c. $3.00 in and $15.00 out per 1M tokens."
            links={[{ label: 'Open model', href: '#/kit/rows' }, { label: 'View calls', href: '#/kit/rows' }]} />
        </It>
        <It note="a vendor">
          <HoverCard title="fake-a" icon="vendor"
            chips={<><Chip>12,480 calls, 7 d</Chip><CostChip usd={2320.5} /><Chip tone="fail">36% errors, 5 min</Chip></>}
            note="Serves 5 models. Failing since 00:39: its calls fall back to fake-b."
            links={[{ label: 'Open vendor', href: '#/kit/rows' }, { label: 'View calls', href: '#/kit/rows' }]} />
        </It>
        <It note="an alert, with its state at the right">{ALERT_CARD}</It>
        <It note="a trace">{TRACE_CARD}</It>
        <It note="a budget, with facts as rows">
          <HoverCard title="quota.caller.support-bot" icon="budget"
            rows={[['Spent', '81% of $5,000.00'], ['Resets', 'Jan 1'], ['At 100%', 'Blocks']]}
            note="Caps what the agent support-bot may spend in a month."
            links={[{ label: 'Open budget', href: '#/kit/rows' }]} />
        </It>
        <It note="a long name wraps to a second line before it is cut, beside what stands at its right; its tooltip holds all of it">
          <HoverCard title="quota.caller.claude-code-ana-example-com-workstation-monthly-with-a-long-name" icon="budget" aside={<StatusMark value="warning" of="budget" word />}
            rows={[['Spent', '81% of $5,000.00'], ['Resets', 'Jan 1']]}
            links={[{ label: 'Open budget', href: '#/kit/rows' }]} />
        </It>
        </div>
      </>
    ),
  },
  {
    title: 'A link in a sentence, and hidden text',
    render: () => (
      <div className="kit-row">
        <It grow note="link: the color and weight of the text, with a thin grey underline at rest that takes the text color under the pointer and on keyboard focus; never violet">
          <p style={{ margin: 0, fontSize: 13, color: 'var(--text-2)', maxWidth: '60ch' }}>
            API keys and connected agents are under <a className="link" href="#/kit/rows">Agents &gt; API keys</a>. Revoke a key there when its agent is done,
            or <button type="button" className="link" style={{ padding: 0, border: 0, background: 'none' }}>edit its quota</button>.
          </p>
        </It>
        <It note="a link alone, as an action under a card or in a cell: the same line says it opens something">
          <a className="link" href="#/kit/rows">See its calls</a>
        </It>
        <It note="sr: text only a screen reader gets, here the name of a column of marks">
          <span className="chips"><StatusIcon tone="ok" label="Success" /><span className="sr">Status</span><span className="muted" style={{ fontSize: 12.5 }}>"Status" is in the page, and not drawn</span></span>
        </It>
      </div>
    ),
  },
  {
    title: 'Tabs with counts',
    render: () => (
      <div className="kit-row">
        <It grow note="a section's tabs take counts by tab (SectionHeader counts), the row under a header a count per tab: muted after the label, in the tab's color on the tab that is on; a count of 0 (People) draws no number">
          <div className="kit-frame">
            <SubTabs label="Agents, with counts" value="agents" tabs={[
              { value: 'agents', label: 'Agents', href: '#/kit/rows', count: 6 },
              { value: 'keys', label: 'API keys', href: '#/kit/rows', count: 2927 },
              { value: 'people', label: 'People', href: '#/kit/rows', count: 0 },
              { value: 'roles', label: 'Roles', href: '#/kit/rows' },
            ]} />
          </div>
        </It>
      </div>
    ),
  },
  {
    title: 'Icons',
    render: () => (
      <div className="kit-row">
        {[...ADDED, ...WISHED, ...PAGES, ...ASKED, ...EVALS].map((name) => (
          <It key={name} note={name}><Icon name={name} size={20} /></It>
        ))}
      </div>
    ),
  },
];
