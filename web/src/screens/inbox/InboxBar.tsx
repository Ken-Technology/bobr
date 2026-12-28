// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// InboxBar is the inbox's toolbar: the switch of the groups and Add filter, which picks a kind. Both are the page's:
// it writes the address.
//
// On a phone the row is one button, Filters, as every list's is beside its search: six groups with their counts are
// wider than the screen, which cut the last one's name. The button counts what is set and opens the kit's sheet with
// both parts, each applied as it changes; there the switch wraps (inbox.css), so each group's name is whole. (The
// kit's toolbar folds itself only around a search, and the inbox has none.)
import { type ReactElement, type ReactNode, useState } from 'react';
import { count } from '../../lib/format';
import { usePhone } from '../../lib/usePhone';
import { Button } from '../../ui/kit';
import { Sheet } from '../../ui/Sheet';
import { InFilters, Toolbar } from '../../ui/Toolbar';

export function InboxBar({ groups, kinds, set, onClear }: {
  groups: ReactNode;
  kinds: ReactNode;
  set: number; // how many of the two are not their default
  onClear(): void;
}): ReactElement {
  const phone = usePhone();
  const [open, setOpen] = useState(false);
  if (!phone) return <Toolbar label="Inbox">{groups}{kinds}</Toolbar>;
  return (
    <>
      <Toolbar label="Inbox">
        <Button icon="filter" aria-haspopup="dialog" aria-expanded={open} aria-label={set ? `Filters, ${count(set)} set` : 'Filters'} onClick={() => setOpen(true)}>
          Filters
          {set > 0 && <span className="tb-fn">{count(set)}</span>}
        </Button>
      </Toolbar>
      {open && (
        <Sheet title="Filters" className="tbs ib-fs" done="Done" initialFocus="title" onClose={() => setOpen(false)}
          more={<Button disabled={set === 0} onClick={onClear}>Clear filters</Button>}>
          <InFilters.Provider value>
            <div className="tbs-in" role="group" aria-label="Inbox">
              <div className="tbs-row">
                <div className="tbs-l">Show</div>
                <div className="tb-p">{groups}</div>
              </div>
              <div className="tbs-row">
                <div className="tbs-l">Filters</div>
                <div className="tb-p">{kinds}</div>
              </div>
            </div>
          </InFilters.Provider>
        </Sheet>
      )}
    </>
  );
}
