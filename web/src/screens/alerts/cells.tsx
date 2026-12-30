// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// What the alerts list and the opened alert both show, drawn once so the two read the same: an alert's scope, its
// value now and the channels it tells.
//   Scope     "Whole project", "operation support.reply" (the kind lower case, the record a link with its hover
//             card), "operations legacy.*" for a pattern, and "filter <as written>" for any other filter, the one
//             part in the code font.
//   Value     the worst series' value as the kit's measure chip, last in its cell so a column of them has one right
//             edge: red while the alert fires, amber while it is pending, plain otherwise, with the clock for a
//             time. "<n> series" is a quiet note before it when there are more.
//   Channels  each channel as the kit's tag of a record (EntityLink, outlined, with its type's icon: a Slack
//             channel's hash, a webhook's globe), which opens the channel in Settings > Notifications, or "Inbox
//             only": plain words in the secondary tone, as it is no record and links nowhere. Only a link to a
//             record is outlined.
import type { ReactElement } from 'react';
import type { ApiObject } from '../../api/types';
import { count } from '../../lib/format';
import { useObjects } from '../../lib/objects';
import { href } from '../../shell/route';
import { Chip } from '../../ui/Chip';
import { EntityLink } from '../../ui/EntityLink';
import type { IconName } from '../../ui/icons';
import { type AlertSpec, type AlertStatus, scopeOf, unitOf, valueText, valueTone, worstSeries } from './alerts';

export function Scope({ where }: { where?: string }): ReactElement {
  const s = scopeOf(where);
  if (!s) return <span className="al-scope">Whole project</span>;
  return (
    <span className="al-scope">
      <span className="al-scope-k">{s.noun}</span>{' '}
      {'name' in s ? <EntityLink kind={s.kind} name={s.name} />
        : 'pattern' in s ? s.pattern
          : <span className="mono al-scope-f" title={s.filter}>{s.filter}</span>}
    </span>
  );
}

// ValueChip is one value of an alert in its measure's unit, as the kit's measure chip: a time has the clock, and
// tone says the state the value was read in. A percent change (compare) is no time, whatever the measure.
export function ValueChip({ value, spec, tone = 'neutral' }: { value: number; spec: AlertSpec; tone?: 'fail' | 'warn' | 'neutral' }): ReactElement {
  return <Chip tone={tone} icon={!spec.compare && unitOf(spec.measure) === 'ms' ? 'clock' : undefined}>{valueText(value, spec)}</Chip>;
}

// Value is nothing for an alert with no series: a table draws its dash there, and the opened alert leaves the row out.
// The chip is last, so the values of a column end on one edge; the count of series is the note before it.
// With named, where there is room (the opened alert), the note also says whose value the chip is: the series it was
// read from, as the rule's by names it ("fake-a, the worst of 2 series"). An alert with one series and no by has no
// name to say.
export function Value({ a, named }: { a: AlertStatus; named?: boolean }): ReactElement | null {
  const states = a.states ?? [];
  const worst = worstSeries(states);
  if (!worst) return null;
  const whose = named && worst.series ? worst.series : '';
  const many = states.length > 1 ? `${count(states.length)} series` : '';
  const note = whose && many ? `${whose}, the worst of ${many}` : whose || many;
  return (
    <span className="al-value">
      {note && <small className="al-sub">{note}</small>}
      <ValueChip value={worst.value} spec={a.spec} tone={valueTone(a)} />
    </span>
  );
}

// ChannelTypes is each channel's type by its name, as the project's settings hold them ("slack", "webhook").
export type ChannelTypes = Record<string, string>;

// TYPE_WORD is a channel's type in words, for its tag's tooltip.
const TYPE_WORD: Record<string, string> = { slack: 'Slack channel', webhook: 'Webhook' };
// TYPE_ICON is the icon of a channel's type in its tag; a type the settings do not hold keeps the kind's own.
const TYPE_ICON: Record<string, IconName> = { slack: 'hash', webhook: 'globe' };

// channelTypes reads the types from the settings objects; none while they are not read, or for a project with no
// channel.
export function channelTypes(settings?: ApiObject[]): ChannelTypes {
  const spec = settings?.find((o) => o.name === 'project')?.spec as { observability?: { channels?: Record<string, { type?: string } | null> } } | undefined;
  return Object.fromEntries(Object.entries(spec?.observability?.channels ?? {}).flatMap(([name, c]) => (c?.type ? [[name, c.type]] : [])));
}

// useChannelTypes reads them once for the page: the list's rows and the opened alert share the answer.
export function useChannelTypes(): ChannelTypes {
  return channelTypes(useObjects('settings').data);
}

// Channels with wrap lets the tags take more than one line (a phone's row, the opened alert); without it they
// stay on a row's one line, the kit's chips that do not wrap. A tag is the one shape a chip that links to a record
// has on every screen: outlined, with an icon, here its type's. Its tooltip says the type too, when the settings hold it.
// A row's line has room for every tag only in a wide window. So a row that tells more than one channel also
// draws a last chip, "+1", that counts the ones after the first and names them in its tooltip: the screen's sheet
// shows it in place of those tags where the table would otherwise be wider than its page (alerts.css), and
// nowhere else. With wrap there is no such chip: every channel is drawn.
export function Channels({ names, types, wrap }: { names: string[]; types: ChannelTypes; wrap?: boolean }): ReactElement {
  const rest = names.slice(1);
  return (
    <span className={wrap ? 'chips al-tells' : 'chips one al-chans'}>
      {names.length ? names.map((c) => {
        const type = Object.hasOwn(types, c) ? types[c] : undefined;
        const word = type && Object.hasOwn(TYPE_WORD, type) ? `${TYPE_WORD[type]}. ` : '';
        return <EntityLink key={c} kind="channel" name={c} variant="tag" icon={type && Object.hasOwn(TYPE_ICON, type) ? TYPE_ICON[type] : undefined} title={`${word}Open the channel`} />;
      }) : <span className="al-inbox">Inbox only</span>}
      {!wrap && rest.length > 0 && (
        <Chip outline className="al-rest" href={href('channels')} title={`Also ${rest.join(', ')}. Open Notifications`} aria-label={`and ${count(rest.length)} more: ${rest.join(', ')}`}>
          +{count(rest.length)}
        </Chip>
      )}
    </span>
  );
}
