// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// CallRoute draws the route of the model a call ran, as the registry holds it now, with what the call's tries
// at each vendor came to. It reads the model itself and draws nothing while that loads, when the model is gone
// or when the reader may not read it: the attempts below say what happened either way. When the tries do not fit that
// route (a vendor order sent the call, one vendor per tier), it draws the vendors the call went to, in its order
// (takenOrder).
import type { ApiObject, CallRow, ModelSpec } from '../../api/types';
import { code } from '../../lib/describeChange';
import { useApi } from '../../lib/useApi';
import { ChangeLine } from '../../ui/ChangeLine';
import { RouteView, takenOrder } from '../../ui/RouteView';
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
  const route = spec.route ?? [];
  const order = takenOrder(route, lane, tries);
  const now = order
    ? `This call went to ${order.map(code).join(', then ')}. That is not the route of ${code(name)} as it is now: a vendor order sent it there, `
      + `or the route has changed since. Those vendors are drawn as ${code(name)} has them now.`
    : `The route of ${code(name)} as it is now: it may have changed since this call ran.`;
  return (
    <>
      <h3 className="ps-h">Route</h3>
      <p className="muted cr-now"><ChangeLine text={now} /></p>
      <RouteView route={route} model={name} lane={lane} vendors={order} attempts={tries} modelPrice={spec.price} />
    </>
  );
}
