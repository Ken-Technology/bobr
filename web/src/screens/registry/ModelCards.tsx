// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The model page's cards that read beyond the model itself: the thinking levels and who uses each,
// the catalog's facts, and the operations that run the model.
import type { ReactNode } from 'react';
import { ApiError } from '../../api/client';
import type { ThinkingLevel } from '../../api/types';
import { count } from '../../lib/format';
import { useApi } from '../../lib/useApi';
import { href } from '../../shell/route';
import { filterHref } from '../../ui/filter';
import { Button, Card, CardHeader } from '../../ui/kit';
import { identityHref } from '../catalog/catalog';
import { Facts } from '../catalog/Identity';
import type { CatalogModelDetail } from '../catalog/types';
import { modelsRun, type OpView, opView, type Registry, THINKING_LADDER } from './registry';
import { FROM_LABEL } from './Settings';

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

// ThinkingCard lists the levels the model declares, lowest first, each with how many of the operations that
// run it ask for that level. An operation with no level of its own runs its group's or the project's, so it
// counts there; only one with none at any level is unset.
export function ThinkingCard({ r, name, levels }: { r: Registry; name: string; levels: ThinkingLevel[] | undefined }) {
  const runs = users(r, name);
  const at = (l: string) => runs.filter((v) => v.settings.thinking?.value === l).length;
  const unset = runs.filter((v) => v.settings.thinking?.value === undefined).length;
  const ordered = [...(levels ?? [])].sort((a, b) => THINKING_LADDER.indexOf(a) - THINKING_LADDER.indexOf(b));
  const them = filterHref('operations', { model: name });
  const counted = (n: number, text: string) => (n > 0 ? <a href={them}>{text}</a> : text);
  return (
    <Card>
      <CardHeader title="Thinking" />
      <div className="cb">
        {ordered.length ? (
          <ul className="rg-levels">
            {ordered.map((l) => (
              <li key={l}><span>{LEVEL_WORD[l] ?? l}</span><span className="muted">{counted(at(l), ops(at(l)))}</span></li>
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
      <p className="rg-facts-foot"><a className="link" href={identityHref(id)}>Open in the catalog</a></p>
    </Facts>
  );
}

// ModelUsedBy lists the operations that run the model, and where each gets it from.
export function ModelUsedBy({ r, name }: { r: Registry; name: string }) {
  const runs = users(r, name);
  return (
    <Card className="rg-gap">
      <CardHeader title="Used by" />
      {runs.length ? (
        <div className="rg-rows">
          {runs.map((v) => (
            <div key={v.name} className="rg-tr rg-user">
              <a className="mono rg-name" href={href('operations', v.name)}>{v.name}</a>
              <span className="muted">
                {v.settings.model?.value === name ? (FROM_LABEL[v.settings.model.source] ?? '') : 'in an A/B variant'}
              </span>
            </div>
          ))}
        </div>
      ) : (
        <p className="rg-note">No operation runs this model.</p>
      )}
    </Card>
  );
}
