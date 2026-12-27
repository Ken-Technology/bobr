// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The quickstart, "Send your first call": pick how you call, make a key in place, copy a snippet that is already
// filled in, and watch the call arrive. QuickstartSheet is the sheet its address opens. It is a sheet a person
// reads and copies from, not an editor: its one filled button copies the snippet, then opens the call. The key
// lives in this component's state only, so closing the sheet forgets it.
import { type ReactElement, useState } from 'react';
import type { CallList } from '../../api/types';
import { useObjects } from '../../lib/objects';
import { useApi } from '../../lib/useApi';
import { href, navigate } from '../../shell/route';
import { Section } from '../../ui/form';
import { Button, Icon } from '../../ui/kit';
import { RadioCards } from '../../ui/RadioCards';
import { Sheet } from '../../ui/Sheet';
import { fillSnippet, Snippet } from '../../ui/Snippet';
import { toast } from '../../ui/Toast';
import { FirstCall } from './FirstCall';
import { KeyStep, type MadeKey } from './KeyStep';
import { type How, HOWS, snippetTabs, snippetValues, targetOf } from './snippets';
import { type FirstCallWait, useFirstCall } from './useFirstCall';
import './quickstart.css';

// QUICKSTART is the sheet's address.
export const QUICKSTART = '#/quickstart';

// Connect an agent, the flow for a coding agent: its grid of clients.
const CONNECT = '#/agents?connect=';

// Quick is one open quickstart: what was picked, the key made here, the snippet as it shows, and the wait.
interface Quick {
  how: How;
  setHow(how: How): void;
  lang: string;
  setLang(lang: string): void;
  made?: MadeKey;
  setMade(key: MadeKey): void;
  tabs: ReturnType<typeof snippetTabs>;
  values: Record<string, string>;
  code: string; // the filled code of the tab that shows
  noModel: boolean; // both lists were read and the project has no chat model
  wait: FirstCallWait;
}

function useQuick(): Quick {
  const [how, setHow] = useState<How>('curl');
  const [picked, setLang] = useState('');
  const [made, setMade] = useState<MadeKey>();
  const operations = useObjects('operation');
  const models = useObjects('model');
  const target = targetOf(operations.data, models.data);
  const tabs = snippetTabs(how, target, { envKey: !made });
  // A way with one language shows that one, whichever tab the last way was on.
  const tab = tabs.find((t) => t.value === picked) ?? tabs[0];
  const values = snippetValues(target, location.origin, made?.secret);
  // With a key made here the wait asks for that key's calls; without one, for the project's next call.
  const wait = useFirstCall({ caller: made?.name });
  return {
    how, setHow, lang: tab.value, setLang, made, setMade, tabs, values, code: fillSnippet(tab.code, values),
    // A list that is loading, or that could not be read, says nothing about the project's models.
    noModel: Boolean(operations.data && models.data) && !target.model, wait,
  };
}

function Steps({ q, first }: { q: Quick; first: boolean }): ReactElement {
  return (
    <div className="qs-steps">
      <Section title="How you call" hint="Pick what you have at hand. Each one sends the same call.">
        <div className="qs-picks">
          <RadioCards<How> label="How you call" value={q.how} onChange={q.setHow} options={HOWS} />
          <Button className="qs-agent" href={CONNECT} icon="bot" title="Opens Connect an agent">
            An agent<Icon name="arrow" size={14} />
          </Button>
        </div>
      </Section>
      <Section title="Key" hint="Made here, for this snippet, and filled in below.">
        <KeyStep made={q.made} onMade={q.setMade} />
      </Section>
      <Section title="Snippet" hint="The server's address, a model this project has and the key are filled in.">
        <Snippet label="Snippet" tabs={q.tabs} value={q.lang} onChange={q.setLang} values={q.values} />
        {q.noModel && (
          <p className="qs-hint">
            This project has no chat model yet. <a href="#/models">Add a model</a> first, then the snippet names it.
          </p>
        )}
      </Section>
      <Section title={first ? 'First call' : 'The call'} hint="Stay on this sheet. The call shows here when it lands.">
        <FirstCall wait={q.wait} first={first} />
      </Section>
    </div>
  );
}

// copySnippet copies the code and says how it went, each in a sentence. The snippet's own copy button has a way
// without a clipboard, which the failing toast points to.
async function copySnippet(code: string): Promise<void> {
  try {
    await navigator.clipboard.writeText(code);
  } catch {
    toast({ message: 'Could not copy the snippet. Use the copy button on it.', tone: 'fail' });
    return;
  }
  toast('Copied the snippet.');
}

// QuickstartSheet is the sheet. Its one filled button copies the snippet until a call arrived, then opens the call.
// The outline button reads "Close", as on every sheet that saves nothing; the sheet's chevron is named Close too.
// Its title fits the project: "Send your first call" where the ledger is known to hold no call, and "Send a
// call", the words of the button that opens it, in a project that has calls. The ledger is read once, when the
// sheet opens, so the call this sheet waits for does not rename it.
export function QuickstartSheet({ onClose }: { onClose(): void }): ReactElement {
  const q = useQuick();
  const ledger = useApi<CallList>('/admin/v1/calls', { limit: 1 });
  const first = !!ledger.data && !(ledger.data.calls ?? []).length;
  const call = q.wait.call;
  const id = call ? call.call_id || call.id : undefined;
  const primary = id
    ? <Button variant="primary" onClick={() => navigate(href('calls', id))}>Open the call</Button>
    : <Button variant="primary" icon="copy" onClick={() => void copySnippet(q.code)}>Copy snippet</Button>;
  return (
    <Sheet title={first ? 'Send your first call' : 'Send a call'} onClose={onClose} cancelLabel="Close" primary={primary}>
      <Steps q={q} first={first} />
    </Sheet>
  );
}
