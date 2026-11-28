// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The Ingest tab: where apps that skip the gateway send their spans, today's funnel, and the
// operations ingest took in that the registry does not know.
import { Fragment, useState } from 'react';
import type { CallList } from '../../api/types';
import { ago, count } from '../../lib/format';
import { useApi } from '../../lib/useApi';
import { Button, Card, CardHeader, ErrorState } from '../../ui/kit';
import { funnel, messageOf, type Obs, unknownOperations } from './observability';

// The key is always this placeholder: the app never shows or copies a real key. The OTel spec
// wants the header's value percent-encoded, so the space after Bearer is %20.
const HEADERS = 'OTEL_EXPORTER_OTLP_HEADERS=Authorization=Bearer%20bobr_...';

// CopyLine is text to copy. A phone wraps it after each "=" first (a <wbr>), so a variable name
// stays whole and only a long value breaks.
function CopyLine({ text }: { text: string }) {
  const [copied, setCopied] = useState(false);
  const clipboard = typeof navigator === 'undefined' ? undefined : navigator.clipboard;
  const parts = text.split('=');
  return (
    <div className="obs-copy">
      <code className="mono">
        {parts.map((p, i) => <Fragment key={i}>{p}{i < parts.length - 1 && <>=<wbr /></>}</Fragment>)}
      </code>
      {clipboard?.writeText && (
        <Button
          size="xs" variant="ghost" icon={copied ? 'check' : 'copy'} aria-label={`Copy ${text}`}
          onClick={() => clipboard.writeText(text).then(() => setCopied(true), () => undefined)}
        >
          {copied ? 'Copied' : 'Copy'}
        </Button>
      )}
    </div>
  );
}

export function Ingest({ o }: { o: Obs }) {
  const endpoint = `${location.origin}/otlp/v1/traces`;
  const calls = useApi<CallList>('/admin/v1/calls', { source: 'otel', group: 'unsorted', limit: 100 });
  const outcomes = funnel(o.status?.ingest?.counts);
  const ops = unknownOperations(calls.data?.calls ?? []);
  const ingest = o.obs.ingest ?? {};
  return (
    <div className="scroll">
      <div className="content obs-stack">
        <Card>
          <CardHeader title="Send spans here" />
          <div className="obs-cb obs-fields">
            <CopyLine text={endpoint} />
            <p className="obs-plain muted">Or set these two variables where the app runs:</p>
            <CopyLine text={`OTEL_EXPORTER_OTLP_TRACES_ENDPOINT=${endpoint}`} />
            <CopyLine text={HEADERS} />
            <p className="obs-plain muted">Any key of this project works, a call key is enough.</p>
          </div>
        </Card>
        <div className="obs-two">
          <Card>
            <CardHeader title="Today">{o.status?.ingest?.day && <span className="muted obs-small">{o.status.ingest.day}, UTC</span>}</CardHeader>
            {o.statusError !== undefined ? (
              <p className="obs-note obs-err">The funnel did not load: {messageOf(o.statusError)}</p>
            ) : !o.status ? null : outcomes.length ? (
              <ol className="obs-funnel">
                {outcomes.map((f) => (
                  <li key={f.key} className={f.count ? undefined : 'zero'}>
                    <span className={f.key === f.label ? 'mono' : undefined}>{f.label}</span>
                    <span className="mono">{count(f.count)}</span>
                  </li>
                ))}
              </ol>
            ) : (
              <p className="obs-note">No spans today.</p>
            )}
          </Card>
          <Card>
            <CardHeader title="Unknown operations" />
            {calls.error !== undefined ? (
              <ErrorState error={calls.error} onRetry={calls.reload} />
            ) : calls.loading ? null : ops.length ? (
              <>
                <ul className="obs-ops">
                  {ops.map((op) => (
                    <li key={op.name}>
                      <a className="mono" href={`#/calls?q=${encodeURIComponent(`operation:${op.name} source:otel`)}`}>{op.name}</a>
                      <span className="muted">{ago(op.last)}</span>
                    </li>
                  ))}
                </ul>
                <p className="obs-note">Register one with <code className="mono">bobr op add NAME --group GROUP</code> to give it a group.</p>
              </>
            ) : (
              <p className="obs-note">No unknown operation in the newest ingested calls.</p>
            )}
          </Card>
        </div>
        <Card>
          <CardHeader title="Ingest settings" />
          <dl className="obs-kv obs-cb">
            <dt>Gateway hosts</dt>
            <dd className={ingest.gateway_hosts?.length ? 'mono' : 'muted'}>{ingest.gateway_hosts?.join(', ') || 'Only the host of BOBR_PUBLIC_URL'}</dd>
            <dt>Operation attributes</dt>
            <dd className={ingest.operation_attributes?.length ? 'mono' : 'muted'}>{ingest.operation_attributes?.join(', ') || 'The built-in list'}</dd>
            <dt>Spans per minute, per process</dt>
            <dd className="mono">{count(ingest.max_spans_per_minute || 60000)}</dd>
          </dl>
          <p className="obs-note">Change these with <code className="mono">bobr set settings project --patch</code>.</p>
        </Card>
      </div>
    </div>
  );
}
