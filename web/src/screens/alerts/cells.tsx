// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// What the alerts list and the opened alert both show, drawn once so the two read the same: an alert's scope, its
// value now and the channels it tells.
//   Scope     "Whole project", "Operation support.reply" (the record a link, with its hover card), "Operations
//             legacy.*" for a pattern, and "Filter <as written>" for any other filter, the one part in the code font.
//   Value     the worst series' value in the text color, and "<n> series" after it when there are more.
//   Channels  each channel as a chip with its type's icon, a link to Settings > Notifications (a channel has no
//             page of its own), or "Inbox only".
import type { ReactElement } from 'react';
import type { ApiObject } from '../../api/types';
import { count } from '../../lib/format';
import { useObjects } from '../../lib/objects';
import { href } from '../../shell/route';
import { Chip } from '../../ui/Chip';
import { EntityLink } from '../../ui/EntityLink';
import type { IconName } from '../../ui/Icon';
import { type AlertStatus, scopeOf, valueText, worstSeries } from './alerts';

export function Scope({ where }: { where?: string }): ReactElement {
  const s = scopeOf(where);
  if (!s) return <>Whole project</>;
  return (
    <span className="al-scope">
      <span className="al-scope-k">{s.noun}</span>{' '}
      {'name' in s ? <EntityLink kind={s.kind} name={s.name} />
        : 'pattern' in s ? s.pattern
          : <span className="mono al-scope-f" title={s.filter}>{s.filter}</span>}
    </span>
  );
}

// Value is nothing for an alert with no series: a table draws its dash there, and the opened alert leaves the row out.
export function Value({ a }: { a: AlertStatus }): ReactElement | null {
  const states = a.states ?? [];
  const worst = worstSeries(states);
  if (!worst) return null;
  return (
    <span className="al-value">
      {valueText(worst.value, a.spec)}
      {states.length > 1 && <small className="al-sub">{count(states.length)} series</small>}
    </span>
  );
}

// ChannelTypes is each channel's type by its name, as the project's settings hold them ("slack", "webhook").
export type ChannelTypes = Record<string, string>;

// TYPE_ICON is the icon of a channel's type, as the mock draws them: a Slack channel's hash, a webhook's globe.
const TYPE_ICON: Record<string, IconName> = { slack: 'hash', webhook: 'globe' };
const TYPE_WORD: Record<string, string> = { slack: 'Slack channel', webhook: 'Webhook' };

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

// Channels with wrap lets the chips take more than one line (a phone's row, the opened alert); without it they
// stay on a row's one line, the kit's chips that do not wrap. A channel the settings do not hold has no icon.
// A row's line has room for every chip only in a wide window. So a row that tells more than one channel also
// draws a last chip, "+1", that counts the ones after the first and names them in its tooltip: the screen's sheet
// shows it in place of those chips where the table would otherwise be wider than its page (alerts.css), and
// nowhere else. With wrap there is no such chip: every channel is drawn.
export function Channels({ names, types, wrap }: { names: string[]; types: ChannelTypes; wrap?: boolean }): ReactElement {
  const rest = names.slice(1);
  return (
    <span className={wrap ? 'chips' : 'chips one al-chans'}>
      {names.length ? names.map((c) => {
        const type = Object.hasOwn(types, c) ? types[c] : undefined;
        const word = type && Object.hasOwn(TYPE_WORD, type) ? `${TYPE_WORD[type]}. ` : '';
        return (
          <Chip key={c} icon={type && Object.hasOwn(TYPE_ICON, type) ? TYPE_ICON[type] : undefined} outline href={href('channels')} title={`${word}Open Notifications`}>{c}</Chip>
        );
      }) : <Chip icon="inbox">Inbox only</Chip>}
      {!wrap && rest.length > 0 && (
        <Chip className="al-rest" outline href={href('channels')} title={`Also ${rest.join(', ')}. Open Notifications`} aria-label={`and ${count(rest.length)} more: ${rest.join(', ')}`}>
          +{count(rest.length)}
        </Chip>
      )}
    </span>
  );
}
