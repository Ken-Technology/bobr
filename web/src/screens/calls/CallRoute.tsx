// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// CallRoute draws the route of the model a call ran, as the registry holds it now, with what the call's tries
// at each vendor came to. It reads the model itself and draws nothing while that loads, when the model is gone
// or when the reader may not read it: the attempts below say what happened either way.
import type { ApiObject, CallRow, ModelSpec } from '../../api/types';
import { code } from '../../lib/describeChange';
import { useApi } from '../../lib/useApi';
import { ChangeLine } from '../../ui/ChangeLine';
import { RouteView } from '../../ui/RouteView';
import { errorWords } from './calls';

export function CallRoute({ attempts }: { attempts: CallRow[] }) {
  const last = attempts[attempts.length - 1];
  const name = last?.model;
  const { data } = useApi<ApiObject>(name ? `/admin/v1/objects/model/${encodeURIComponent(name)}` : null);
  const spec = data?.spec as ModelSpec | undefined;
  if (!name || !spec) return null;
  const lane = last.lane === 'flex' || last.lane === 'batch' ? last.lane : 'sync';
  const tries = attempts.map((a) => ({
    vendor: a.vendor ?? '',
    vendor_model: a.vendor_model,
    tier: a.tier,
    ok: a.status === 'ok',
    refused: a.status === 'refused',
    error: a.status === 'ok' || !a.error_kind ? undefined : errorWords(a.error_kind),
  }));
  return (
    <>
      <h3 className="ps-h">Route</h3>
      <p className="muted cr-now"><ChangeLine text={`The route of ${code(name)} as it is now: it may have changed since this call ran.`} /></p>
      <RouteView route={spec.route ?? []} model={name} lane={lane} attempts={tries} modelPrice={spec.price} />
    </>
  );
}
