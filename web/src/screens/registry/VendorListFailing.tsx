// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// VendorListFailing is the line above a vendor's list card when bobr's checks of its model list fail, so the list
// below reads as old as it is. It reads the vendors source's own state of each vendor from GET
// /admin/v1/catalog/sources, as Settings > Upstream changes does, and draws nothing while that reads, when it
// fails, or when the vendor's last check worked. It is the kit's amber note: a warning, with its icon.
import { ago, count } from '../../lib/format';
import { useApi } from '../../lib/useApi';
import { href } from '../../shell/route';
import { Icon } from '../../ui/kit';
import { errorWords, SOURCES, type Source, type VendorList } from '../upstream/sources';

// failingText is the line for a vendor list whose last check failed, else undefined.
export function failingText(v: VendorList | undefined, now = new Date()): string | undefined {
  if (!v || v.failures === 0) return undefined;
  const why = (errorWords(v.last_error, true) || 'no reason given').replace(/\.$/, '');
  const head = v.failures === 1
    ? "The last check of this vendor's model list failed"
    : `The last ${count(v.failures)} checks of this vendor's model list failed`;
  const since = v.last_ok_at ? ` The last good one was ${ago(v.last_ok_at, now)}, and the list below is from then.` : ' None has worked yet.';
  return `${head}: ${why}.${since}`;
}

export function VendorListFailing({ vendor }: { vendor: string }) {
  const sources = useApi<{ sources: Source[] }>(SOURCES);
  const lists = sources.data?.sources.find((s) => s.kind === 'vendors')?.vendors;
  const text = failingText(lists?.find((v) => v.vendor === vendor));
  if (!text) return null;
  return (
    <p className="note warn vb-listfail">
      <Icon name="warn" size={14} />
      <span>{text} <a className="link" href={href('upstream')}>Where bobr looks</a></span>
    </p>
  );
}
