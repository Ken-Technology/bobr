// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The quickstart, "Send your first call": pick how you call, make a key in place, copy a snippet that is already
// filled in, and watch the call arrive. QuickstartSheet is the sheet its address opens. It is a sheet a person
// reads and copies from, not an editor: its one filled button is the next thing to do (Fill). In a project with
// no chat model the snippet cannot run yet: a warning over the snippet says so, with "Add a model". The key lives
// in this component's state only, so closing the sheet forgets it.
import { type ReactElement, useEffect, useRef, useState } from 'react';
import type { CallList } from '../../api/types';
import { NAME, useObjects } from '../../lib/objects';
import { useApi } from '../../lib/useApi';
import { can, useSession } from '../../session/session';
import { href, navigate } from '../../shell/route';
import { Section } from '../../ui/form';
import { Button, Icon } from '../../ui/kit';
import { RadioCards } from '../../ui/RadioCards';
import { Sheet, SheetExtra } from '../../ui/Sheet';
import { fillSnippet, Snippet } from '../../ui/Snippet';
import { dismissToast, toast } from '../../ui/Toast';
import { FirstCall } from './FirstCall';
import { KeyStep, type MadeKey, toastKeyCreated } from './KeyStep';
import { type How, HOWS, NO_MODEL, snippetTabs, snippetValues, targetOf } from './snippets';
import { type FirstCallWait, useFirstCall } from './useFirstCall';
import './quickstart.css';

// QUICKSTART is the sheet's address.
export const QUICKSTART = '#/quickstart';

// Connect an agent, the flow for a coding agent: its grid of clients.
const CONNECT = '#/agents?connect=';
// Where a project gets its first model: the Models list, whose own first step it is.
const ADD_MODEL = '#/models';
// The ledger's newest call that went through. One object for every draw, so the read is made once.
const PASSED = { status: 'ok', limit: 1 };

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
  code: string; // the filled code of the tab that shows, each value written for the tab's language
  noModel: boolean; // both lists were read and the project has no chat model
  known: boolean; // both lists have answered, or could not be read: whether a model is missing is settled
  wait: FirstCallWait;
}

// Fill is the step whose button is the sheet's one filled button, the first thing still to do: add a model while
// the project has none, then make the key, then copy the snippet, and open the call once one arrived. The button of
// every other step is an outline: "Copy snippet" too, while a call with the snippet as it stands would fail or
// has no key in it. A person who cannot make a key has no key button, so the snippet is their next step. Nothing is
// filled until the lists say whether a model is missing, so the fill never moves from one button to another.
type Fill = 'model' | 'key' | 'copy' | 'call';
function fillOf(q: Quick, admin: boolean): Fill | undefined {
  if (q.wait.call) return 'call';
  if (!q.known) return undefined;
  if (q.noModel) return 'model';
  return admin && !q.made ? 'key' : 'copy';
}

// picked is the way its caller holds (the address); without one the sheet keeps the pick itself.
function useQuick(picked?: How, onHow?: (how: How) => void): Quick {
  const [own, setOwn] = useState<How>('curl');
  const how = picked ?? own;
  const setHow = (next: How) => {
    setOwn(next);
    onHow?.(next);
  };
  const [lang, setLang] = useState('');
  const [made, keep] = useState<MadeKey>();
  // The write ends with the toast of a made key (KeyStep's, the one Connect says), as every write says what it
  // did. It is said here, where the sheet takes the key: a create that outlives the sheet is said by the step.
  const said = useRef<string>(undefined);
  const setMade = (key: MadeKey) => {
    keep(key);
    said.current = toastKeyCreated(key.name);
  };
  const operations = useObjects('operation');
  const models = useObjects('model');
  // With a key made here the wait asks for that key's calls; without one, for the project's next call.
  const wait = useFirstCall({ caller: made?.name });
  // That toast lies over the foot of the sheet, where the call shows: it goes when the call arrives.
  const arrived = wait.call !== undefined;
  useEffect(() => {
    if (arrived && said.current) dismissToast(said.current);
  }, [arrived]);
  const listed = targetOf(operations.data, models.data);
  // The model the snippet names is one the project has: the one its lists give, else the one the call that
  // arrived ran on. The stand-in shows only while neither names one. A call names a model only when it went
  // through: a refused or failed one holds whatever its caller asked for, and without a key made here the wait
  // takes the next call by anyone. And only a name the registry could hold (NAME) is taken from it.
  const ran = wait.call?.status === 'ok' && wait.call.model && NAME.test(wait.call.model) ? wait.call.model : undefined;
  const target = listed.model || !ran ? listed : { ...listed, model: ran };
  const tabs = snippetTabs(how, target, { envKey: !made });
  // A way with one language shows that one, whichever tab the last way was on.
  const tab = tabs.find((t) => t.value === lang) ?? tabs[0];
  const values = snippetValues(target, location.origin, made?.secret);
  return {
    how, setHow, lang: tab.value, setLang, made, setMade, tabs, values, code: fillSnippet(tab.code, values, tab.lang),
    // A list that is loading, or that could not be read, says nothing about the project's models.
    noModel: Boolean(operations.data && models.data) && !target.model,
    known: [operations, models].every((r) => r.data !== undefined || r.error !== undefined), wait,
  };
}

// What the last step says beside its fields: while it waits, where to look; once the call arrived, what it is.
// Where the call went is the card's to say: its operation is a tag there, a link, never a name in this sentence.
const WAITING = 'Stay on this sheet. The call shows here when it lands.';
const ARRIVED = 'The call that ran your snippet.';

// home says the sheet stands over Home, which reads again when the sheet closes (home/Home.tsx). fill is the step
// whose button is filled (Fill).
function Steps({ q, first, home, fill }: { q: Quick; first: boolean; home?: boolean; fill?: Fill }): ReactElement {
  const call = q.wait.call;
  return (
    <div className="qs-steps">
      <Section number title="How you call" hint="Pick what you have at hand. Each one sends the same call.">
        <div className="qs-picks">
          <RadioCards<How> label="How you call" layout="row" pill value={q.how} onChange={q.setHow} options={HOWS} />
          {/* The arrow stays with its word: a non-breaking space joins them, and the label is one piece that
              never breaks (quickstart.css), so it moves to a new line whole. */}
          <Button className="qs-agent" href={CONNECT} icon="bot" title="Opens Connect an agent">
            <span className="qs-agent-l">An agent{'\u00a0'}<Icon name="arrow" size={14} /></span>
          </Button>
        </div>
      </Section>
      <Section number title="Key" hint="Made here, for this snippet, and filled in below.">
        <KeyStep made={q.made} onMade={q.setMade} primary={fill === 'key'} />
      </Section>
      <Section number title="Snippet" hint="The server's address, a model this project has and the key are filled in.">
        {/* The snippet of a project with no chat model holds a placeholder, and a call with it fails: the warning
            stands over the code, with the way to a model, the sheet's filled button until a call arrives: adding
            one is the first thing to do. A call that went through all the same ends it; a refused or failed one
            does not. */}
        {q.noModel && call?.status !== 'ok' && (
          <div className="note warn qs-nomodel">
            <Icon name="warn" size={14} />
            <span>This project has no chat model yet, so the snippet names <span className="mono">{NO_MODEL}</span> and a call with it fails. Add a model, then the snippet names it.</span>
            <Button size="sm" variant={fill === 'model' ? 'primary' : 'outline'} href={ADD_MODEL}>Add a model</Button>
          </div>
        )}
        {/* A key made here is in the code, and bobr shows it only now: the snippet says so, as Connect's does. */}
        <Snippet label="Snippet" tabs={q.tabs} value={q.lang} onChange={q.setLang} values={q.values} once={q.made ? 'key' : undefined} />
      </Section>
      <Section number title={first ? 'First call' : 'The call'}
        hint={call ? ARRIVED : WAITING}>
        {/* The bar's filled button opens the call, so the card has no link of its own to it. */}
        <FirstCall wait={q.wait} first={first} link={false} after={home ? 'Home updates when you close this sheet.' : undefined} />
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

// QuickstartSheet is the sheet. Its bar's button copies the snippet until a call arrived, then opens the call. It
// is the sheet's filled button once the steps before it are done (Fill): until then it is an outline that copies
// all the same, and the filled button is "Add a model" or "Create a key", the step still missing.
// home says the sheet was opened from Home, for the line that says Home updates when it closes.
// The outline button reads "Close", as on every sheet that saves nothing; the sheet's chevron is named Close too.
// On a phone the title stays on the bar's one line: "Copy snippet" gives its second word for the room (SheetExtra)
// and still says what it does; "Open the call" fits beside the title as it is. how is the way picked, held by the caller (the address), and onHow
// hears a pick; without them the sheet keeps the pick itself.
// Its title is the name Home gives the way here: "Send your first call" until a call went through, so also after
// a first call that was refused or failed, and "Send another call" after. Until the ledger has said which, and
// when it cannot be read, it is "Send a call". The ledger is asked once, when the sheet opens, for its newest call
// that went through, so the call this sheet waits for does not rename it.
export function QuickstartSheet({ onClose, how, onHow, home }: { onClose(): void; how?: How; onHow?(how: How): void; home?: boolean }): ReactElement {
  const q = useQuick(how, onHow);
  const fill = fillOf(q, can(useSession(), 'admin'));
  const ledger = useApi<CallList>('/admin/v1/calls', PASSED);
  const first = !!ledger.data && !(ledger.data.calls ?? []).length;
  const call = q.wait.call;
  const id = call ? call.call_id || call.id : undefined;
  const primary = id
    ? <Button variant="primary" onClick={() => navigate(href('calls', id))}>Open the call</Button>
    : <Button variant={fill === 'copy' ? 'primary' : 'outline'} icon="copy" onClick={() => void copySnippet(q.code)}>Copy <SheetExtra>snippet</SheetExtra></Button>;
  return (
    <Sheet title={!ledger.data ? 'Send a call' : first ? 'Send your first call' : 'Send another call'} onClose={onClose} cancelLabel="Close" primary={primary}>
      <Steps q={q} first={first} home={home} fill={fill} />
    </Sheet>
  );
}
