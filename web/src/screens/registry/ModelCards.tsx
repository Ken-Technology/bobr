// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The model page's cards that read beyond the model itself: the thinking levels and who uses each,
// the catalog's facts, and every place that names the model.
import type { ReactElement, ReactNode } from 'react';
import { ApiError } from '../../api/client';
import type { ModelThinking, ThinkingLevel } from '../../api/types';
import { count } from '../../lib/format';
import { levelLabels, sentLine } from '../../lib/thinking';
import { useApi } from '../../lib/useApi';
import { filterHref } from '../../ui/filter';
import { Button, Card, CardHeader } from '../../ui/kit';
import { WhereUsed } from '../../ui/WhereUsed';
import { identityHref } from '../catalog/catalog';
import { Facts } from '../catalog/Identity';
import type { CatalogModelDetail } from '../catalog/types';
import { effectiveSettings, modelsRun, type OpView, opView, type Registry, THINKING_LADDER } from './registry';

const LEVEL_WORD: Record<string, string> = { none: 'None', minimal: 'Minimal', low: 'Low', medium: 'Medium', high: 'High', max: 'Max' };
const ops = (n: number) => (n === 0 ? 'None' : n === 1 ? '1 operation' : `${count(n)} operations`);

// useCatalogIdentity reads the catalog identity a model's spec names, such as acme/swift-3; no identity, or one
// that is not <lab>/<model>, asks nothing.
export function useCatalogIdentity(id: string | undefined) {
  const slash = id ? id.indexOf('/') : -1;
  const path = id && slash > 0 && slash < id.length - 1
    ? `/admin/v1/catalog/models/${encodeURIComponent(id.slice(0, slash))}/${encodeURIComponent(id.slice(slash + 1))}`
    : null;
  return useApi<CatalogModelDetail>(path);
}

// users are the operations that run the model, in its own setting or in an A/B variant.
function users(r: Registry, name: string): OpView[] {
  return r.operations.map((op) => opView(r, op)).filter((v) => modelsRun(v).has(name));
}

// arms are the settings each of an operation's calls runs with: its own, or with more than one A/B variant,
// each variant's.
function arms(v: OpView) {
  const variants = v.spec.variants ?? [];
  return variants.length > 1 ? variants.map((x) => effectiveSettings(v.spec, v.group, v.project, x)) : [v.settings];
}

// sentLevel is the level the server sends for the level asked, by the levels a model has (its MapThinking rule):
// a level it has as it is, any other rounded up to the nearest it has, or down to the highest when none is above.
// None is sent only when it was asked and the model has it. Undefined when nothing is sent.
function sentLevel(has: ThinkingLevel[], asked: unknown): ThinkingLevel | undefined {
  const want = THINKING_LADDER.indexOf(asked as ThinkingLevel);
  if (want < 0) return undefined;
  const ranks = has.map((l) => THINKING_LADDER.indexOf(l)).filter((i) => i > 0 || (i === 0 && asked === 'none'));
  const up = ranks.filter((i) => i >= want);
  if (up.length) return THINKING_LADDER[Math.min(...up)];
  return ranks.length ? THINKING_LADDER[Math.max(...ranks)] : undefined;
}

const UNSET = 'unset';

// ThinkingCard lists the levels the model's route takes, lowest first, each under the word the vendor of its
// first entry is sent and, where the vendors are sent different words, what each gets. Until the server says
// (and when it cannot), it lists the levels the model declares, in bobr's words. Each level has how many of the
// operations that run the model use it: the level each call on the model is sent at, from the operation, its
// group or the project, in every A/B arm that runs the model, mapped onto the levels the card lists as the server
// rounds a level the model lacks. An operation counts under each level one of its arms uses, and as unset when one
// sets no level at all. words is what GET /admin/v1/thinking/levels says of the model, which the page reads.
export function ThinkingCard({ r, name, levels, words }: {
  r: Registry; name: string; levels: ThinkingLevel[] | undefined; words: ModelThinking | undefined;
}) {
  const shown = words?.levels ?? levels ?? [];
  const uses = users(r, name).map((v) => {
    const out = new Set<string>();
    for (const s of arms(v)) {
      if (s.model?.value !== name) continue;
      const sent = s.thinking === undefined ? UNSET : sentLevel(shown, s.thinking.value);
      if (sent) out.add(sent);
    }
    return out;
  });
  const at = (l: string) => uses.filter((u) => u.has(l)).length;
  const unset = at(UNSET);
  const ordered = [...shown].sort((a, b) => THINKING_LADDER.indexOf(a) - THINKING_LADDER.indexOf(b));
  const labels = words ? levelLabels(words) : {};
  const label = (l: string) => labels[l] ?? LEVEL_WORD[l] ?? l;
  // apart is what each vendor gets for l, only when they are sent different words.
  const apart = (l: string) => {
    const line = words ? sentLine(words, l) : '';
    return line.includes(' gets ') ? line : '';
  };
  const first = words?.vendors[0]?.vendor;
  const own = first !== undefined && ordered.some((l) => label(l) !== (LEVEL_WORD[l] ?? l));
  const them = filterHref('operations', { model: name });
  const counted = (n: number, text: string) => (n > 0 ? <a href={them}>{text}</a> : text);
  return (
    <Card>
      <CardHeader title="Thinking">
        {own && <span className="muted rg-hint">in <span className="mono">{first}</span>'s words</span>}
      </CardHeader>
      <div className="cb">
        {ordered.length ? (
          <ul className="rg-levels">
            {ordered.map((l) => (
              <li key={l}>
                <div>
                  {label(l)}
                  {apart(l) && <div className="muted rg-hint">{apart(l)}</div>}
                </div>
                <span className="muted">{counted(at(l), ops(at(l)))}</span>
              </li>
            ))}
            {unset > 0 && (
              <li className="muted">{counted(unset, unset === 1 ? '1 operation leaves it unset' : `${count(unset)} operations leave it unset`)}</li>
            )}
          </ul>
        ) : (
          <p className="rg-plain">No thinking control</p>
        )}
      </div>
    </Card>
  );
}

// CatalogFactsCard is the catalog's facts for the identity the model's spec names, with a link to its page.
export function CatalogFactsCard({ id, detail }: { id: string | undefined; detail: ReturnType<typeof useCatalogIdentity> }) {
  const frame = (body: ReactNode) => (
    <Card>
      <CardHeader title="Catalog facts" />
      {body && <div className="cb">{body}</div>}
    </Card>
  );
  if (!id) return frame(<p className="rg-plain">Not linked to the catalog.</p>);
  if (detail.error instanceof ApiError && detail.error.status === 404) return frame(<p className="rg-plain">The catalog has no <span className="mono">{id}</span>.</p>);
  if (detail.error) {
    return frame(
      <p className="rg-plain rg-retry" role="alert">
        Could not read the catalog.
        <Button size="xs" onClick={detail.reload}>Try again</Button>
      </p>,
    );
  }
  if (!detail.data) return frame(null);
  return (
    <Facts m={detail.data.model} title="Catalog facts">
      <p className="rg-facts-foot"><a className="qlink" href={identityHref(id)}>Open in the catalog</a></p>
    </Facts>
  );
}

// ModelUsedBy is the model page's Used by card: every place that names the model, from the server. action goes
// on the card's right.
export function ModelUsedBy({ name, action }: { name: string; action?: ReactNode }): ReactElement {
  return (
    <div className="rg-gap">
      <WhereUsed kind="model" name={name} action={action} />
    </div>
  );
}
