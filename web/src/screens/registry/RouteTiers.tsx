// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// A route as a ladder of tiers: what is configured, not which circuits are open. Tiers count from 0,
// as the ledger, the call filter, the CLI and the API count them. Each vendor's row says the price
// its calls bill at: its own, else the model's.
import { Fragment } from 'react';
import type { ModelSpec, RouteVendor } from '../../api/types';
import { count, duration, percent } from '../../lib/format';
import { Icon, Pill } from '../../ui/kit';
import { billedPrice, priced, ratesText } from './price';
import { effectiveRoute, type Source } from './registry';
import { PrivacyBadges } from './Vendors';

type Capabilities = NonNullable<RouteVendor['capabilities']>;
type Limits = NonNullable<RouteVendor['limits']>;

const FROM: Record<Source, string> = { variant: 'the variant', operation: 'the operation', group: 'group', project: 'project' };

// The bounds on an entry's attempts: timeout_ms, and the stream bounds first_token_ms, first_answer_ms and idle_ms.
type Timeouts = Pick<RouteVendor, 'timeout_ms' | 'first_token_ms' | 'first_answer_ms' | 'idle_ms'>;

// limitsText is "10 at once, 600 per minute, 90,000 tokens per minute, 30 s per attempt, first token within 3.0 s,
// answer within 6.0 s, 10 s idle".
export function limitsText(limits: Limits | undefined, timeouts: Timeouts = {}): string {
  const parts: string[] = [];
  if (limits?.concurrency) parts.push(`${count(limits.concurrency)} at once`);
  if (limits?.rpm) parts.push(`${count(limits.rpm)} per minute`);
  if (limits?.tpm) parts.push(`${count(limits.tpm)} tokens per minute`);
  if (!parts.length) parts.push('No limits');
  if (timeouts.timeout_ms) parts.push(`${duration(timeouts.timeout_ms)} per attempt`);
  if (timeouts.first_token_ms) parts.push(`first token within ${duration(timeouts.first_token_ms)}`);
  if (timeouts.first_answer_ms) parts.push(`answer within ${duration(timeouts.first_answer_ms)}`);
  if (timeouts.idle_ms) parts.push(`${duration(timeouts.idle_ms)} idle`);
  return parts.join(', ');
}

const sentence = (words: string[]) => (words.length ? words.join(', ').replace(/^./, (c) => c.toUpperCase()) + '.' : '');

// capabilitiesText is "Thinking: low, high. Tools, streaming."
export function capabilitiesText(c: Capabilities): string {
  const levels = c.thinking_levels ?? [];
  const parts = [levels.length ? `Thinking: ${levels.join(', ')}.` : 'No thinking control.'];
  const features: string[] = [];
  if (c.tools) features.push('tools');
  if (c.json_schema) features.push('JSON schema');
  if (c.streaming) features.push('streaming');
  if (c.prompt_cache) features.push('prompt cache');
  if (features.length) parts.push(sentence(features));
  if (c.max_output_tokens) parts.push(`Up to ${count(c.max_output_tokens)} output tokens.`);
  return parts.join(' ');
}

const weight = (v: RouteVendor) => v.weight || 1;

// RouteTiers draws a model's route, or with vendors the order an operation sets (from names the
// level it came from). name is the model's name, for the messages.
export function RouteTiers({ model, name, vendors, from }: { model?: ModelSpec; name?: string; vendors?: string[]; from?: Source }) {
  if (!model) {
    return (
      <p className="rg-note">
        {name ? <>No model named <span className="mono">{name}</span> is in the registry.</> : 'No model is set for this operation.'}
      </p>
    );
  }
  const { tiers, missing } = effectiveRoute(model, vendors);
  return (
    <div className="rg-route">
      {vendors?.length ? <p className="rg-order">Vendor order from {FROM[from ?? 'operation']}: {vendors.join(', ')}</p> : null}
      {missing ? (
        <p className="rg-note rg-warn">Vendor {missing} is not in the route of model {name}.</p>
      ) : tiers.length === 0 ? (
        <p className="rg-note">This model has no route.</p>
      ) : (
        tiers.map((t, i) => {
          const vs = t.vendors ?? [];
          const total = vs.reduce((n, v) => n + weight(v), 0);
          return (
            <Fragment key={i}>
              {i > 0 && (
                <div className="hop">
                  <Icon name="fallback" size={14} />
                  <span>If every vendor in tier {i - 1} fails, tier {i}</span>
                </div>
              )}
              <div className="tier">
                <div className="tl">
                  <b>Tier {i}</b>
                  <small>{i === 0 ? 'First choice' : `If tier ${i - 1} fails`}</small>
                </div>
                <div>
                  <div className="rbar">
                    {vs.map((v, j) => (
                      <div key={j} className={i === 0 ? 'rseg live' : 'rseg fb'} style={{ flex: weight(v) }} title={`${v.vendor} ${percent(weight(v) / total)}`}>
                        <span>{v.vendor}</span>
                        <span className="w">{percent(weight(v) / total)}</span>
                      </div>
                    ))}
                  </div>
                  <div className="vrows">
                    {vs.map((v, j) => {
                      const billed = billedPrice(model, v);
                      return (
                        <div key={j} className="vrow">
                          <span className="n">{v.vendor}</span>
                          <span className="vm">
                            <span className="mono">{v.vendor_model}</span>
                            {v.capabilities && <Pill tone="neutral" title={capabilitiesText(v.capabilities)}>Own capabilities</Pill>}
                            {billed.own && <Pill tone="neutral" title="This vendor's price replaces the model's">Own price</Pill>}
                            <PrivacyBadges p={v.privacy} />
                          </span>
                          <span className="lim" title={v.first_token_ms || v.first_answer_ms || v.idle_ms ? 'First token, answer and idle bound streamed calls only' : undefined}>
                            {limitsText(v.limits, v)}
                          </span>
                          <span className="w">{percent(weight(v) / total)}</span>
                          <span className={priced(billed.price) ? 'pr' : 'pr faint'} title={!billed.own && priced(billed.price) ? "The model's price" : undefined}>
                            {ratesText(billed.price)}
                          </span>
                        </div>
                      );
                    })}
                  </div>
                </div>
              </div>
            </Fragment>
          );
        })
      )}
    </div>
  );
}
