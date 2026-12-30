// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The component kit every screen uses, styled by the classes in styles/kit.css. Extra props go to
// the underlying element.
import {
  type AnchorHTMLAttributes,
  type ButtonHTMLAttributes,
  cloneElement,
  createContext,
  type CSSProperties,
  Fragment,
  type HTMLAttributes,
  type KeyboardEvent as ReactKeyboardEvent,
  isValidElement,
  type ReactElement,
  type ReactNode,
  useContext,
  useEffect,
  useId,
  useLayoutEffect,
  useMemo,
  useRef,
  useState,
} from 'react';
import { ApiError } from '../api/client';
import { count as n } from '../lib/format';
import { usePhone } from '../lib/usePhone';
import { copyByField } from './copyByField';
import { Flag } from './Flag';
import { Icon, type IconName } from './Icon';
import { HeaderFolds, type MoreItem, MoreMenu } from './MoreMenu';
import { Popover } from './Popover';
import { useSideScroll } from './sideScroll';
import '../styles/kit-more.css';

export { Icon, Mark, type IconName } from './Icon';

function cx(...names: (string | false | undefined)[]): string {
  return names.filter(Boolean).join(' ');
}

type ButtonProps = ButtonHTMLAttributes<HTMLButtonElement>;

// danger is a ghost button in the failing red, for an action that takes something away for good (Revoke). A dialog's
// filled red button is ConfirmDialog's own.
const VARIANT = { primary: 'pri', outline: 'out', ghost: 'gh', danger: 'gh dng' } as const;

// Button is the app's button. held holds it while another button of its form waits for the server
// (Cancel while Save runs): it is aria-disabled, not disabled, so it keeps the focus, and a press, a
// click or Enter in a field of its form, does nothing. It does not lift disabled.
// With href it is a link that looks like the button: an <a> with the same classes, the icon and the children,
// for an action that is an address ("Send a call" opens #/quickstart). newTab opens it in a new tab. A link
// cannot be disabled, so one that is disabled or held has no address, says aria-disabled and takes no press; a
// held one keeps the focus, as a held button does.
export function Button({ variant = 'outline', size = 'md', icon, className, type = 'button', held, onClick, children, href, newTab, ...rest }:
  { variant?: 'primary' | 'outline' | 'ghost' | 'danger'; size?: 'md' | 'sm' | 'xs'; icon?: IconName; held?: boolean; href?: string; newTab?: boolean } & ButtonProps) {
  const cls = cx('btn', VARIANT[variant], size !== 'md' && size, className);
  const inside = (
    <>
      {icon && <Icon name={icon} size={size === 'xs' ? 12 : 14} />}
      {children}
    </>
  );
  if (href !== undefined) {
    const { disabled, ...link } = rest as ButtonProps & AnchorHTMLAttributes<HTMLAnchorElement>;
    const off = !!(held || disabled || link['aria-disabled'] === true || link['aria-disabled'] === 'true');
    const press = (off ? (e) => e.preventDefault() : onClick) as AnchorHTMLAttributes<HTMLAnchorElement>['onClick'];
    return (
      <a {...(link as AnchorHTMLAttributes<HTMLAnchorElement>)} className={cls} href={off ? undefined : href} role={off ? 'link' : undefined}
        aria-disabled={off || undefined} tabIndex={held ? 0 : link.tabIndex} target={newTab ? '_blank' : link.target} rel={newTab ? 'noreferrer' : link.rel} onClick={press}>
        {inside}
      </a>
    );
  }
  return (
    <button {...rest} type={type} className={cls}
      aria-disabled={held || rest['aria-disabled']} onClick={held ? (e) => e.preventDefault() : onClick}>
      {inside}
    </button>
  );
}

// IconButton is a square button with one icon; label is its aria-label and title.
export function IconButton({ icon, label, className, type = 'button', ...rest }: { icon: IconName; label: string } & ButtonProps) {
  return (
    <button {...rest} type={type} className={cx('ibtn', className)} aria-label={label} title={label}>
      <Icon name={icon} />
    </button>
  );
}

// A pill's tones: red is for what is failing only, amber for a warning, green for what runs or passes, and violet
// for what is selected.
const PILL = { outline: 'ol', violet: 'vi', amber: 'am', green: 'gr', neutral: 'nt', red: 'rd' } as const;

export function Pill({ tone = 'outline', className, ...rest }: { tone?: keyof typeof PILL } & HTMLAttributes<HTMLSpanElement>) {
  return <span {...rest} className={cx('pill', PILL[tone], className)} />;
}

// Status is a dot and its text.
export function Status({ tone, className, ...rest }: { tone: 'ok' | 'fail' | 'warn' | 'none' } & HTMLAttributes<HTMLSpanElement>) {
  return <span {...rest} className={cx('st', tone !== 'none' && tone, className)} />;
}

export function Card({ className, ...rest }: HTMLAttributes<HTMLDivElement>) {
  return <div {...rest} className={cx('card', className)} />;
}

// CardHeader is a card's title, with children on the right. icon is drawn before the title, muted and outside the
// heading, so the heading's name is the title alone. beside is what follows the title on its side of the header, a
// note on what the card shows ("Pass and fail on the code checks"): after the heading, before the spacer that sends
// the children right.
export function CardHeader({ title, icon, beside, children, className, ...rest }: { title: ReactNode; icon?: IconName; beside?: ReactNode } & Omit<HTMLAttributes<HTMLDivElement>, 'title'>) {
  return (
    <div {...rest} className={cx('card-h', className)}>
      {icon && <Icon name={icon} size={16} />}
      <h2>{title}</h2>
      {beside}
      <span className="sp" />
      {children}
    </div>
  );
}

// Segmented is a pill of buttons, one of them on. An option's count (how many rows it shows) is drawn after its
// label, faint, and read with it: "All 14". iconOnly makes each a square, named by its title. A row of chips wider than the screen scrolls sideways, shows the one that is on and fades at an edge with more past it (useSideScroll).
// size sm is the small switch of a card's or a section's head (Rendered / JSON, a tree's views): 26px high where
// the default is 28px. On a phone every switch is 36px high, as high as a button there, whatever its size and
// wherever it stands (styles/kit-more.css, by the class seg-md or seg-sm every Segmented carries).
// It is one tab stop, the option that is on (the first when none is): the left and right arrows, Home and End
// move the focus between options and pick nothing, and Enter or Space picks. A switch of six options is then
// one Tab on the way through a toolbar, not six.
// Under SegmentedAsSelect it is a compact select instead, for a place with no room for its options side by side:
// the option that is on with its count and a chevron, as wide as its words, over the browser's own select, which
// holds every option ("Firing (2)") and is named by label. An option whose label is no text is its title there.
// It keeps the caller's class, and never hides with the parts a peek folds away (class pk-hide).
export const SegmentedAsSelect = createContext(false);

export function Segmented<T extends string>({ value, options, onChange, iconOnly, label, size = 'md', className, ...rest }: {
  value: T;
  options: { value: T; label: ReactNode; title?: string; count?: number }[];
  onChange(v: T): void;
  iconOnly?: boolean;
  label: string;
  size?: 'md' | 'sm';
} & Omit<HTMLAttributes<HTMLDivElement>, 'onChange'>) {
  const asSelect = useContext(SegmentedAsSelect);
  const row = useRef<HTMLDivElement>(null);
  const more = useSideScroll(row, 'button.on', value);
  // The stop is the option with the focus while the focus is in the switch (an arrow moved it there), so Tab
  // leaves the switch from any option; else the option that is on, or the first.
  const [held, setHeld] = useState<T>();
  const stop = held !== undefined && options.some((o) => o.value === held) ? held : options.some((o) => o.value === value) ? value : options[0]?.value;
  const { onKeyDown, onBlur, ...box } = rest;
  // The arrows, Home and End move the focus from the option that has it. With a modifier the key is the browser's.
  function keys(e: ReactKeyboardEvent<HTMLDivElement>) {
    onKeyDown?.(e);
    if (e.defaultPrevented || e.ctrlKey || e.metaKey || e.altKey || e.shiftKey) return;
    const all = [...(row.current?.querySelectorAll<HTMLButtonElement>(':scope > button') ?? [])];
    const at = all.indexOf(e.target as HTMLButtonElement);
    const to = e.key === 'ArrowRight' ? at + 1 : e.key === 'ArrowLeft' ? at - 1 : e.key === 'Home' ? 0 : e.key === 'End' ? all.length - 1 : -1;
    if (at < 0 || to < 0 || !['ArrowRight', 'ArrowLeft', 'Home', 'End'].includes(e.key)) return;
    e.preventDefault();
    all[Math.min(to, all.length - 1)].focus();
  }
  if (asSelect) {
    const words = (o: { value: T; label: ReactNode; title?: string }) => (typeof o.label === 'string' || typeof o.label === 'number' ? String(o.label) : o.title ?? o.value);
    const on = options.find((o) => o.value === value);
    return (
      <span className={cx('seg-sel', className)} title={on?.title}>
        <span className="seg-sel-v">{on && words(on)}{on?.count !== undefined && <>{' '}<span className="seg-n">{n(on.count)}</span></>}</span>
        <Icon name="chev" size={14} />
        <select aria-label={label} value={value} onChange={(e) => onChange(e.target.value as T)}>
          {options.map((o) => <option key={o.value} value={o.value}>{o.count === undefined ? words(o) : `${words(o)} (${n(o.count)})`}</option>)}
        </select>
      </span>
    );
  }
  return (
    <div {...box} ref={row} className={cx('seg', iconOnly && 'ic', size === 'sm' ? 'seg-sm' : 'seg-md', className)} role="group" aria-label={label} data-more={more} onKeyDown={keys}
      onBlur={(e) => {
        onBlur?.(e);
        if (!e.currentTarget.contains(e.relatedTarget)) setHeld(undefined);
      }}>
      {options.map((o) => (
        <button
          key={o.value}
          type="button"
          className={o.value === value ? 'on' : undefined}
          aria-pressed={o.value === value}
          tabIndex={o.value === stop ? 0 : -1}
          onFocus={() => setHeld(o.value)}
          title={o.title}
          aria-label={iconOnly ? o.title : undefined}
          onClick={() => onChange(o.value)}
        >
          {o.label}
          {o.count !== undefined && <>{' '}<span className="seg-n">{n(o.count)}</span></>}
        </button>
      ))}
    </div>
  );
}

// Tabs are underline tabs; each is a link. A label is text, or text with a count beside it. A row narrower than its tabs scrolls sideways (on a phone), shows the tab that is on and fades at an edge with more past it (useSideScroll).
// In a page header on a phone the row runs from one edge of the header to the other, so a tab cut there fades out at the header's own edge (styles/kit.css).
// A tab's count is how many things its page lists, written after the label ("Alerts 7"); none and 0 write nothing.
// atLeast says the count is a lower bound, the rows of a list read so far with more to read: it is written "50+"
// and read "50 or more", so it is not taken for the whole number.
export function Tabs<T extends string>({ value, tabs, className, ...rest }:
  { value: T; tabs: { value: T; label: ReactNode; href: string; count?: number; atLeast?: boolean }[] } & HTMLAttributes<HTMLDivElement>) {
  const row = useRef<HTMLDivElement>(null);
  const more = useSideScroll(row, '.tab.on', value);
  return (
    <div {...rest} ref={row} className={cx('tabs', className)} data-more={more}>
      {tabs.map((t) => (
        <a key={t.value} href={t.href} className={cx('tab', t.value === value && 'on')} aria-current={t.value === value ? 'page' : undefined}>
          {t.label}
          {!!t.count && (
            <>
              {' '}
              {t.atLeast
                ? <span className="n"><span aria-hidden="true">{`${n(t.count)}+`}</span><span className="sr">{`${n(t.count)} or more`}</span></span>
                : <span className="n">{n(t.count)}</span>}
            </>
          )}
        </a>
      ))}
    </div>
  );
}

// ID_END is how much of an id's end stays when its middle gives way, and ID_MIN the shortest id that has a middle.
const ID_END = 4;
const ID_MIN = 9;

// IdChip shows an id in the code font and copies it on a click. label says what the id is ("key id"). For 1.5
// seconds after a click its name, its tooltip and its icon say how the copy went: "Copied", or "Copy failed" when
// neither the clipboard nor a hidden field took the text. An id too long for its place is cut with an ellipsis.
// maxWidth holds the chip to a width (a number is pixels) and cuts a longer id in its middle: its start gives
// way to the ellipsis and its last four characters stay, so two ids that end differently read apart. A press
// still copies all of it, its name holds all of it, and its text shows all of it on hover.
// short is a short form of the id that its screen writes ("batch_…0042"): the chip draws it in the id's place,
// whole, and a press still copies the whole id, which its name and its tooltip say.
export function IdChip({ value, label = 'id', maxWidth, short, className, onClick, style, ...rest }:
  { value: string; label?: string; maxWidth?: number | string; short?: string } & HTMLAttributes<HTMLButtonElement>) {
  const [said, setSaid] = useState<'copied' | 'failed' | null>(null);
  const timer = useRef<number | undefined>(undefined);
  useEffect(() => () => window.clearTimeout(timer.current), []);
  const say = (ok: boolean) => {
    setSaid(ok ? 'copied' : 'failed');
    window.clearTimeout(timer.current);
    timer.current = window.setTimeout(() => setSaid(null), 1500);
  };
  const word = said === 'copied' ? 'Copied' : said === 'failed' ? 'Copy failed' : undefined;
  const held = maxWidth !== undefined;
  const width = held ? ({ '--id-max': typeof maxWidth === 'number' ? `${maxWidth}px` : maxWidth } as CSSProperties) : undefined;
  return (
    <button
      type="button" title={word ?? (short === undefined ? `Copy the ${label}` : `Copy the ${label} ${value}`)} {...rest} className={cx('idchip', held && 'mid', className)}
      style={width ? { ...width, ...style } : style}
      aria-label={word ? `${word} ${value}` : `Copy the ${label} ${value}`}
      onClick={(e) => {
        onClick?.(e);
        const clipboard = typeof navigator === 'undefined' ? undefined : navigator.clipboard;
        // With no clipboard the field copies now, inside the click, which is when a browser allows it.
        if (!clipboard?.writeText) say(copyByField(value));
        else clipboard.writeText(value).then(() => say(true), () => say(copyByField(value)));
      }}
    >
      <span className="idchip-v" title={held || short !== undefined ? value : undefined}>
        {short !== undefined ? short : held && value.length >= ID_MIN
          ? <><span className="idchip-a">{value.slice(0, -ID_END)}</span><span className="idchip-z">{value.slice(-ID_END)}</span></>
          : value}
      </span>
      <Icon name={said === 'copied' ? 'check' : said === 'failed' ? 'x' : 'copy'} size={12} />
    </button>
  );
}

// HEADER_ID is the widest a page header's id chip is under 1440px: an id of 20 characters is whole in it, and a
// trace's 32 or a UUID's 36 are cut in the middle. From 1440px the bar has the room (styles/kit.css).
const HEADER_ID = 168;

// HeaderRoot is what the shell tells every PageHeader under it. project is the first link of every page's line,
// before the root. root is the next crumb of each page, drawn unless the page's own first crumb, or the name of a
// page with no crumbs, already has its label. viewed hears each page that has crumbs, for the list of recently
// viewed pages; it must be a stable function. end is drawn at the end of the line (the shell's Search button on a
// phone). With no provider a header draws only its own crumbs.
export const HeaderRoot = createContext<{
  root?: { label: string; href: string };
  viewed?(v: { href: string; label: string }): void;
  project?: { label: string; href: string };
  end?: ReactNode;
} | null>(null);

// PageHeader opens every page. A line of crumbs comes first: the shell's root, the page's crumbs, each a link, then
// the page's own name. Under it is the bar: icon, title, id chip, status, tabs, and the actions at the right. The id
// chip is at most 168px wide under 1440px, a long id cut in its middle, so it does not push the bar to wrap. A page
// with no crumbs under no root draws the bar alone. The page's name ends the crumb line as real text, marked
// aria-current="page": a screen reader hears the whole path, and the name can be found and copied there. So the
// document holds the name twice, in the line and in the h1: a test asks for the heading, not for the text. label is
// that name, for the crumb line and for viewed, when the title holds more than it (a suite before a run's id, pills
// after a prompt's name); without it the name is the title's text. A page with no name yet ends its line at the
// last link. facts is one line of chips under the bar, for what the page is in numbers (a trace's time, tokens,
// cost and steps): it is no part of the page's name, and a header without facts has no such line.
// On a phone the bar is the same line: the icon, the title and the actions. The h1 carries its text's length
// (--title-ch) for the sheet, which gives the title its own width or half the bar, whichever is less
// (styles/kit.css). The actions stay as the page wrote them while they fit on that line beside the whole title.
// When they would take a line of their own, or cut the title, the bar folds them, a step at a time, and stops
// at the first step that fits (data-acts on the bar says which):
//   more   the plain buttons (FOLDS: an outline or ghost Button the page put straight in actions) go into one
//          More button, drawn first, before the filled one. A row of its menu presses the button it stands for,
//          and is off, with the button's reason, when the button is.
//   icons  the filled button is drawn as its icon, when it has one; its words stay in the page as its name.
// A button that opens a layer of its own (aria-haspopup), one the page wrapped, and anything that is no Button
// are never folded: they are drawn as they are. A bar that already has a More menu folds nothing into a second
// one. That menu is one the page put straight in actions, as the buttons are: the More of a sheet, a panel or a
// popover opened from the bar is drawn inside the actions too, and is never the bar's. When the title is cut at
// every step, the last step leaves it the most room, and the ellipsis is what is left. When no step brings the
// actions to the title's line, the bar takes the first step that puts them on a line with the id chip or the
// status: whole, when they share one as the page wrote them, and folded when only that brings them up from a
// line of their own. The bar measures itself after each draw, and again when its width or the title's box
// changes. A wide screen measures nothing and draws the actions as given.
// A bar with a menu of its own and a plain button beside it has no icons step either: a folded bar hides the
// plain buttons, and no menu would hold that one.
// The status keeps its word on a phone while it fits on the title's line, and loses it in a step of its own,
// after More and before the filled button is drawn as its icon (data-word="off" on the bar): the page's main
// button keeps its words longer than a state does, whose icon still says how things are. The status is what the
// page gave, straight in the bar with no box around it, as a screen's sheet and tests find it there. Its word
// is one of three shapes: a StatusMark with its word (.si-w), a Status (.st, a dot and its text), or a
// StatusIcon that carries the name with the word after it in a span hidden from a screen reader. The first two
// are then named by the word (role img, aria-label) and say it in their tooltip, before the page's own tooltip
// when that does not hold the word; the third's icon has both already. A pill or a chip has no icon to be drawn
// as, and stays whole.
// A long title never leaves one button alone on a line under it. When the last step still leaves the actions
// alone there and they are one control (one button, or More with every button in it), the title gives up its
// half of the bar and takes what the line has left (data-title="tight"): it is cut, and the crumb line above
// still holds the whole name. That comes before a step that only shares a second line. The title keeps 4em at
// least; a button that does not fit beside that, and a row of several controls, keep a line of their own, whole.
// A title still cut on its one line at the step the bar took wraps to a second line before it is cut
// (data-lines="2" on the bar): "quota.tenant.tenant-a" is read whole in the room "quota.tenant.tena…" had, and
// only a name longer than two lines ends in an ellipsis. The steps are always read with the title on one line.
// On a phone the crumb line keeps its last two parts, the last link and the page's name, and folds the ones
// before them (the project, the root, earlier crumbs) into one control at its start, named "Earlier pages",
// which opens them as a menu of links in their order. A line of three parts or fewer folds nothing, and neither
// does a wide screen. viewedAs is the name the list of recently viewed pages hears, when it is not the one that
// ends the crumb line (an editor's line ends in "Edit", and the list says of what); without it the list hears
// the label.

// FOLDS is what a phone's bar may fold into More, among the children of its actions: styles/kit.css hides the
// same buttons in a folded bar.
const FOLDS = ':scope > :is(button,a).btn:not(.pri):not([aria-haspopup])';
// iconPri says a bar's actions hold a filled button that starts with an icon, which it can be drawn as.
function iconPri(acts: Element): boolean {
  return [...acts.querySelectorAll(':scope > .btn.pri')].some((b) => b.firstChild !== null && b.firstChild === b.firstElementChild && b.firstElementChild.matches('svg'));
}

type Acts = 'full' | 'more' | 'icons';
interface Fold { label: string; off: boolean; why?: string }
// Look is how a phone's bar is drawn: how its actions fold, whether its status is bare of its word, and whether
// the title gave up its half of the bar.
interface Look { acts: Acts; bare: boolean; tight: boolean; wrap?: boolean }
const WHOLE: Look = { acts: 'full', bare: false, tight: false };
// LINES is the bar's mark for a title that takes a second line (Look.wrap), for styles/kit.css.
const LINES = 'data-lines';
// MARKS are the bar's attributes that say its look, for styles/kit.css and styles/kit-more.css.
const MARKS = ['data-acts', 'data-word', 'data-title'] as const;
// mark writes a look on a bar, for a reading.
function mark(bar: Element, look: Look) {
  const to = [look.acts === 'full' ? null : look.acts, look.bare ? 'off' : null, look.tight ? 'tight' : null];
  MARKS.forEach((m, i) => (to[i] === null ? bar.removeAttribute(m) : bar.setAttribute(m, to[i])));
}

// NAMED are the statuses that hold their word as text: a StatusMark with its word and a Status. WORDS are every
// word a bar can drop: those, and the word after a StatusIcon that carries the name. styles/kit-more.css hides
// the same.
const NAMED = '.si-w, .st';
const WORDS = `${NAMED}, .si[role="img"] + span[aria-hidden="true"]`;
// statusOf is the page's status among a bar's children: what is not the icon, the title, the id chip, the tabs,
// the spacer or the actions.
function statusOf(bar: Element): Element[] {
  return [...bar.children].filter((c) => !c.matches('svg, .title, .idchip, .tabs, .sp, .acts'));
}
// wordsOf are the elements of a status that match sel, the status's own parts among them.
function wordsOf(bar: Element, sel: string): HTMLElement[] {
  return statusOf(bar).flatMap((c) => [...(c.matches(sel) ? [c as HTMLElement] : []), ...c.querySelectorAll<HTMLElement>(sel)]);
}

// menusOf are the menus the page put straight in a bar's actions, as FOLDS are the buttons it put there. The
// bar's own More is in a box of its own (.hdr-more), and a menu deeper in is some other thing's: a sheet or a
// panel opened from the bar is drawn in the actions (neither has a portal) with a More of its own, and so is a
// popover's. Such a menu is no menu of the bar: it never takes the bar's rows and never stops the bar folding.
function menusOf(acts: Element): Element[] {
  return [...acts.querySelectorAll(':scope > .more')];
}
// hostOf is the page's menu that takes the rows of a bar's folded buttons: the first that is the kit's MoreMenu,
// which marks itself under a header (data-hdr) and lists the rows the header hands it.
function hostOf(acts: Element): Element | null {
  return menusOf(acts).find((m) => m.matches('[data-hdr]')) ?? null;
}
// foldsOf are the buttons of a bar's actions that a menu takes, in the order drawn: the bar's More, or the
// page's own menu when the bar has one (two More buttons side by side would read as one thing twice). A menu
// the page drew by hand cannot take their rows, and a bar with only such a menu folds nothing: a button is
// never hidden unless a menu holds it.
function foldsOf(acts: Element): HTMLElement[] {
  if (menusOf(acts).length > 0 && !hostOf(acts)) return [];
  return [...acts.querySelectorAll<HTMLElement>(FOLDS)];
}

export function PageHeader({ icon, title, label: named, viewedAs, crumbs, tabs, actions, idChip, idShort, status, facts, className, ...rest }: {
  icon?: IconName;
  title: ReactNode;
  label?: string;
  viewedAs?: string;
  crumbs?: { label: string; href: string }[];
  tabs?: ReactNode;
  actions?: ReactNode;
  idChip?: string;
  // idShort is the short form of the id that the screen writes elsewhere (a breadcrumb, a list's column): the chip
  // shows it and still copies the whole id.
  idShort?: string;
  status?: ReactNode;
  facts?: ReactNode;
} & Omit<HTMLAttributes<HTMLElement>, 'title'>) {
  const ctx = useContext(HeaderRoot);
  const h1 = useRef<HTMLHeadingElement>(null);
  const [read, setRead] = useState('');
  const given = named ?? (typeof title === 'string' ? title : undefined);
  // A title that is not text (a name in the code font, a name with a pill) is read from the h1 once it is drawn.
  useLayoutEffect(() => {
    if (given === undefined) setRead(h1.current?.textContent ?? '');
    // How long the title's text is, for the phone's bar (kit.css): CSS cannot ask, and the bar must know roughly
    // how wide the title is before it decides what shares its line.
    h1.current?.style.setProperty('--title-ch', String(h1.current.textContent?.length ?? 0));
  });
  const label = given ?? read;
  // How a phone's bar is drawn, and what its More holds.
  const phone = usePhone();
  const bar = useRef<HTMLDivElement>(null);
  const [look, setLook] = useState<Look>(WHOLE);
  const [folds, setFolds] = useState<Fold[]>([]);
  // host is the page's own menu in the actions, when it has one that takes the folded rows.
  const [host, setHost] = useState<Element | null>(null);
  // measured is the bar's width, its text and its folds at the last reading: a draw that changes none of them
  // measures nothing.
  const measured = useRef('');
  // said is what the bar last set, so a reading that finds the same sets nothing: a state set after a draw,
  // even to what it was, can make React draw the page again and run its effects early.
  const said = useRef({ look: JSON.stringify(WHOLE), folds: '[]' });
  const sayLook = (to: Look) => {
    const text = JSON.stringify(to);
    if (said.current.look === text) return;
    said.current.look = text;
    setLook(to);
  };
  const sayFolds = (to: Fold[]) => {
    const text = JSON.stringify(to);
    if (said.current.folds === text) return;
    said.current.folds = text;
    setFolds(to);
  };
  // fit reads which step fits. It sets each step's marks on the bar for the reading and puts the bar's own back:
  // nothing is painted in between.
  const fit = useRef((again?: boolean) => {
    const el = bar.current;
    const box = el?.querySelector<HTMLElement>(':scope > .acts') ?? null;
    const t = h1.current;
    const worded = !!el && wordsOf(el, WORDS).length > 0;
    // A bar with neither actions nor a status that has a word, or one that is not laid out (not drawn yet,
    // hidden), folds nothing and has no More. A title alone that its one line cuts takes a second.
    if (!el || !t || (!box && !worded) || !t.getBoundingClientRect().height) {
      measured.current = '';
      const lines = el?.getAttribute(LINES) ?? null;
      el?.removeAttribute(LINES);
      const wrap = !!el && !!t && t.getBoundingClientRect().height > 0 && t.scrollWidth > t.clientWidth + 1;
      if (lines !== null) el?.setAttribute(LINES, lines);
      sayLook(wrap ? { ...WHOLE, wrap } : WHOLE);
      sayFolds([]);
      setHost(null);
      return;
    }
    const plain = box ? foldsOf(box) : [];
    const own = box ? hostOf(box) : null;
    setHost(own);
    const next: Fold[] = plain.map((b) => ({
      label: b.textContent?.trim() || b.getAttribute('aria-label') || b.title,
      off: b.matches(':disabled,[aria-disabled="true"]'),
      why: b.title || undefined,
    }));
    const listed = JSON.stringify(next);
    sayFolds(next);
    // More is measured with the bar: it is drawn after this draw, which measures again. The page's own menu is
    // in the bar already.
    if (plain.length > 0 && !own && !box?.querySelector(':scope > .hdr-more')) return;
    const now = `${el.clientWidth} ${el.textContent} ${listed}`;
    if (!again && now === measured.current) return;
    measured.current = now;
    const under = (x: Element) => x.getBoundingClientRect().top >= t.getBoundingClientRect().bottom;
    // alone says nothing shares the actions' line: neither the id chip nor a part of the status.
    const alone = (b: DOMRect) => ![...el.querySelectorAll(':scope > .idchip'), ...statusOf(el)].some((x) => {
      const r = x.getBoundingClientRect();
      return r.height > 0 && r.top < b.bottom && r.bottom > b.top;
    });
    // reads says how the bar is as marked now: everything beside the whole title, or beside a title that is
    // cut; or, under the title's line, the actions alone on a line, or sharing one (as a status with no actions
    // after it does).
    const reads = (): 'fits' | 'cut' | 'shared' | 'alone' => {
      if (box && under(box)) return alone(box.getBoundingClientRect()) ? 'alone' : 'shared';
      if (statusOf(el).some(under)) return 'shared';
      return t.scrollWidth > t.clientWidth + 1 ? 'cut' : 'fits';
    };
    // Each step folds one thing more than the step before it.
    const steps: Look[] = [WHOLE];
    const step = (more: Partial<Look>) => steps.push({ ...steps[steps.length - 1], ...more });
    if (plain.length) step({ acts: 'more' });
    if (worded) step({ bare: true });
    // A folded bar hides its plain buttons (styles/kit.css), so the icons step is offered only when a menu holds
    // them or there are none: never beside a menu the page drew by hand, where a plain button would only vanish.
    const loose = !!box && plain.length === 0 && box.querySelector(FOLDS) !== null;
    if (box && iconPri(box) && !loose) step({ acts: 'icons' });
    const was = MARKS.map((m) => el.getAttribute(m));
    // Every step is read with the title on one line: a title that wraps is never wider than its box.
    const lines = el.getAttribute(LINES);
    el.removeAttribute(LINES);
    // The first step that fits is the bar's look; else the last one that cuts the title, which leaves it the
    // most room.
    let pick: Look | undefined;
    let cut: Look | undefined;
    let shared: Look | undefined;
    let read: ReturnType<typeof reads> | undefined;
    for (const look of steps) {
      mark(el, look);
      read = reads();
      if (read === 'cut') cut = look;
      if (read === 'shared') shared ??= look;
      if (read !== 'fits') continue;
      pick = look;
      break;
    }
    pick ??= cut;
    // The last step still leaves the actions alone under the title. When they are one control there (one
    // button, or More with every button in it), the title gives way to it.
    const last = steps[steps.length - 1];
    const drawn = box ? [...box.children].filter((c) => (c.matches('.hdr-more') ? last.acts !== 'full' : last.acts === 'full' || !plain.includes(c as HTMLElement))).length : 0;
    if (!pick && read === 'alone' && drawn === 1) {
      const tight = { ...last, tight: true };
      mark(el, tight);
      read = reads();
      if (read === 'fits' || read === 'cut') pick = tight;
    }
    // Else the first step that puts the actions on a line with the id chip or the status; else the bar is whole.
    const took = pick ?? shared ?? WHOLE;
    // A title the step it took still cuts gets a second line before it is cut.
    mark(el, took);
    const wrap = t.scrollWidth > t.clientWidth + 1;
    MARKS.forEach((m, i) => (was[i] === null ? el.removeAttribute(m) : el.setAttribute(m, was[i])));
    if (lines !== null) el.setAttribute(LINES, lines);
    sayLook(wrap ? { ...took, wrap } : took);
  });
  // After a draw: the title and the buttons change with the page and with what the person may do.
  useLayoutEffect(() => {
    if (phone) fit.current();
    else {
      measured.current = '';
      sayLook(WHOLE);
      sayFolds([]);
      setHost(null);
    }
  });
  // A status drawn without its word is named by it and says it in its tooltip; with its word back it is as the
  // page wrote it. kept holds what each such status had before, and what this header set, so a tooltip the page
  // changes meanwhile is told from the header's own.
  const bare = phone && look.bare;
  const kept = useRef(new WeakMap<Element, { title: string | null; role: string | null; name: string | null; set: string }>());
  useLayoutEffect(() => {
    const put = (el: Element, name: string, value: string | null) => (value === null ? el.removeAttribute(name) : el.setAttribute(name, value));
    for (const el of bar.current ? wordsOf(bar.current, NAMED) : []) {
      const was = kept.current.get(el);
      const word = el.textContent?.trim();
      if (!bare || !word) {
        if (!was) continue;
        if (el.getAttribute('title') === was.set) put(el, 'title', was.title);
        put(el, 'role', was.role);
        put(el, 'aria-label', was.name);
        kept.current.delete(el);
        continue;
      }
      const own = was && el.getAttribute('title') === was.set ? was.title : el.getAttribute('title');
      const set = !own ? word : own.toLowerCase().includes(word.toLowerCase()) ? own : `${word}: ${own}`;
      kept.current.set(el, { title: own, role: was ? was.role : el.getAttribute('role'), name: was ? was.name : el.getAttribute('aria-label'), set });
      el.setAttribute('title', set);
      el.setAttribute('role', 'img');
      el.setAttribute('aria-label', word);
    }
  });
  // And when the screen turns, or the title's own box changes (its font arrives).
  useLayoutEffect(() => {
    const el = bar.current;
    if (!phone || !el || typeof ResizeObserver !== 'function') return;
    const watch = new ResizeObserver(() => fit.current(true));
    watch.observe(el);
    if (h1.current) watch.observe(h1.current);
    return () => watch.disconnect();
  }, [phone]);
  // press presses the folded button a row of More stands for, found again when the row is pressed.
  const press = (i: number) => {
    const box = bar.current?.querySelector(':scope > .acts');
    if (box) foldsOf(box)[i]?.click();
  };
  // rows are the folded buttons as a menu's rows: the bar's own More lists them, or the page's menu does.
  const rows: MoreItem[] = folds.map((f, i) => ({ key: String(i), label: f.label, disabled: f.off, reason: f.why, run: () => press(i) }));
  // The page's menu holds them only while the bar does not draw the buttons: in a folded bar on a phone.
  const inMenu = phone && look.acts !== 'full' && host !== null;
  // The same rows are the same value, so a menu draws again only when they change: rows is new at every draw.
  const listed = JSON.stringify(folds);
  const handed = useMemo(() => ({ items: inMenu ? rows : [], host }), [inMenu, host, listed]);
  const deep = !!crumbs?.length;
  const root = ctx?.root && ctx.root.label !== (deep ? crumbs![0].label : label) ? ctx.root : undefined;
  const project = ctx?.project;
  const viewed = ctx?.viewed;
  const heard = viewedAs ?? label;
  useEffect(() => {
    if (deep && heard && viewed) viewed({ href: window.location.hash, label: heard });
  }, [deep, heard, viewed]);
  const sep = <span className="sep" aria-hidden="true">/</span>;
  // The line's links in their order. On a phone a line of more than three parts, its links and the page's name,
  // keeps the last two and folds the links before them.
  const links = [
    ...(project ? [{ ...project, cls: 'crumb-root' }] : []),
    ...(root ? [{ ...root, cls: 'crumb-root' }] : []),
    ...(crumbs ?? []).map((c) => ({ ...c, cls: 'crumb' })),
  ];
  const early = phone && links.length + (label ? 1 : 0) > 3 ? links.slice(0, links.length - (label ? 1 : 2)) : [];
  return (
    <header {...rest} className={cx('hdr', className)}>
      {(project || root || deep) && (
        <nav className="hdr-crumbs" aria-label="Breadcrumb">
          {early.length > 0 && (
            <Popover label="Earlier pages" className="crumb-fold"
              button={(b) => <button type="button" className="crumb-more" aria-label="Earlier pages" title="Earlier pages" {...b}><Icon name="more" size={14} /></button>}>
              {(close) => early.map((c, i) => (
                <a key={`${i} ${c.href}`} role="menuitem" className="menu-row" href={c.href} onClick={close}><span className="pop-t">{c.label}</span></a>
              ))}
            </Popover>
          )}
          {links.slice(early.length).map((c, i) => (
            // Two crumbs may open one address, so the place is part of the key.
            <Fragment key={`${i} ${c.href}`}>
              {(early.length > 0 || i > 0) && sep}
              <a className={c.cls} href={c.href}>{c.label}</a>
            </Fragment>
          ))}
          {label && (
            <>
              {sep}
              <span className="crumb-here" aria-current="page" data-label={label}>{label}</span>
            </>
          )}
          {ctx?.end}
        </nav>
      )}
      <div className="hdr-bar" ref={bar} data-acts={phone && look.acts !== 'full' ? look.acts : undefined}
        data-word={bare ? 'off' : undefined} data-title={phone && look.tight ? 'tight' : undefined} data-lines={phone && look.wrap ? '2' : undefined}>
        {icon && <Icon name={icon} size={18} />}
        <h1 className="title" ref={h1}>{title}</h1>
        {idChip && <IdChip value={idChip} short={idShort} maxWidth={HEADER_ID} />}
        {status}
        {tabs}
        <span className="sp" />
        {actions && (
          <div className="acts">
            {phone && folds.length > 0 && host === null && (
              <span className="hdr-more">
                <MoreMenu items={rows} />
              </span>
            )}
            <HeaderFolds.Provider value={handed}>{actions}</HeaderFolds.Provider>
          </div>
        )}
      </div>
      {facts !== undefined && facts !== null && facts !== false && <div className="hdr-facts">{facts}</div>}
    </header>
  );
}

// inertOutside makes everything outside el inert (no focus, no clicks, hidden from screen readers):
// each sibling of el and of every element above it, and what the page adds next to them while el is
// open (a list that loads behind the drawer). It returns the undo, which touches only what it set. A
// dialog opened later is drawn after it in the body, which is not watched, so it stays usable. A modal
// panel the page draws next to them later (a drawer opened from this one, drawn beside it) is not
// marked either: it makes its own outside inert, this panel included, and gives it back when it closes.
// An element that carries data-stays-live is never marked, so it stays pressable and in what a screen
// reader reads: the toasts, which say "could not save" over an open drawer. Around one that sits inside
// a part of the page, what is beside it there is marked in that part's place.
function inertOutside(el: HTMLElement): () => void {
  const set: Element[] = [];
  const path = new Set<Element>();
  const mark = (x: Element) => {
    if (path.has(x) || x.hasAttribute('inert') || x.hasAttribute('data-stays-live')) return;
    if (x.querySelector('[data-stays-live]')) {
      Array.from(x.children).forEach(mark);
      return;
    }
    x.setAttribute('inert', '');
    set.push(x);
  };
  const added = new MutationObserver((records) => {
    for (const r of records) {
      for (const n of r.addedNodes) {
        if (n instanceof Element && !n.matches('.panel-modal') && !n.querySelector('.panel-modal')) mark(n);
      }
    }
  });
  for (let node: HTMLElement | null = el; node && node !== document.body; node = node.parentElement) {
    path.add(node);
    const parent: HTMLElement | null = node.parentElement;
    for (const sib of Array.from(parent?.children ?? [])) if (sib !== node) mark(sib);
    if (parent && parent !== document.body) added.observe(parent, { childList: true });
  }
  return () => {
    added.disconnect();
    set.forEach((x) => x.removeAttribute('inert'));
  };
}

const FIELD = 'input:not(:disabled):not([type="hidden"]), select:not(:disabled), textarea:not(:disabled), [role="switch"]:not(:disabled)';

// seen says a person can see el: it is drawn, and nothing above it is hidden. A section that folds keeps
// the fields of a closed fold in the page, hidden, and a field that cannot be seen cannot take the focus.
function seen(el: HTMLElement): boolean {
  if (el.closest('[hidden], [inert]')) return false;
  // A browser without checkVisibility, and jsdom, read the display of el and of each element above it.
  const check = (el as { checkVisibility?: Element['checkVisibility'] }).checkVisibility;
  if (check) return check.call(el, { visibilityProperty: true });
  for (let n: HTMLElement | null = el; n; n = n.parentElement) if (getComputedStyle(n).display === 'none') return false;
  return true;
}

// picked is where the focus goes for a first field that is a radio: the group's checked radio, as Tab lands on it
// and the arrow keys move from it. The group is the radios of one name in one form; a checked one nobody can see is
// passed over, and a group with nothing checked keeps its first radio.
function picked(field: HTMLElement | undefined, panel: HTMLElement): HTMLElement | undefined {
  if (!(field instanceof HTMLInputElement) || field.type !== 'radio' || !field.name || field.checked) return field;
  const on = Array.from(panel.querySelectorAll<HTMLInputElement>('.pbody input[type="radio"]:checked:not(:disabled)'))
    .find((r) => r.name === field.name && r.form === field.form && seen(r));
  return on ?? field;
}

// closedPanel is the modal panel that closed last, what had opened it and where that sat (above). A modal
// panel drawn in its place in the same update (a "Loading" panel that becomes the form) was opened from
// inside it, so it takes over that opener: closing the form gives the focus back to the Edit button, not to
// a title gone.
let closedPanel: { root: HTMLElement; opener: Element | null; path: Element[] } | null = null;

// above is what el sits in now, nearest first: the note of where an opener was, read when it has left the page.
function above(el: Element | null): Element[] {
  const out: Element[] = [];
  for (let n = el?.parentElement; n && n !== document.body; n = n.parentElement) out.push(n);
  return out;
}

// openPanels holds the panels drawn now, modal or not, by the order they were first drawn in (panelSeq).
// Escape closes only the newest, the one on top: a panel opened from another (a drawer from a drawer such
// as the model form's New vendor, "Add trace to dataset" beside a span's panel) closes alone. A panel
// drawn inside another in the same update is drawn after it, so it is the newer one.
let panelSeq = 0;
const openPanels: number[] = [];

// landing is where a lost focus lands: the one place a closing panel (here) and a toast or a bulk drawer (Toast's
// landFocus) put a focus that nothing else can take back, so the two never disagree about a page. With a sheet
// or a drawer open (a modal panel: the page behind it is inert and takes no focus) it is the title of the one on
// top. Else it is the first row of page's list (the row itself when it takes the focus, else its link or
// button): a kit table's first row, or a plain table's first row that is a stop for Tab. Else page's heading,
// which takes the focus from a script only. A row or a panel that is inert or hidden is passed over. page is
// the app's main when none is named.
export function landing(page: ParentNode = document.querySelector('main') ?? document): HTMLElement | null {
  const live = (el: Element) => !el.closest('[inert], [hidden]');
  const first = (selector: string) => Array.from(page.querySelectorAll<HTMLElement>(selector)).find(live);
  const open = Array.from(document.querySelectorAll<HTMLElement>('.panel.modal')).filter(live).pop();
  const row = open ? undefined : first('.dtbl-row') ?? first('tbody tr[tabindex="0"]');
  const inRow = row?.matches('[tabindex]:not([tabindex="-1"])') ? row : row?.querySelector<HTMLElement>('a[href], button:not(:disabled)');
  if (inRow) return inRow;
  const to = open ? open.querySelector<HTMLElement>('.ph-t') : page.querySelector<HTMLElement>('.hdr .title, h1');
  if (to && !to.hasAttribute('tabindex')) to.tabIndex = -1;
  return to;
}

// STOP is what takes the focus by itself: a link, a button, a row that is a stop for Tab.
const STOP = 'a[href], button:not(:disabled), [tabindex]:not([tabindex="-1"])';

// stand is where the focus goes when a modal panel closes and what opened it cannot take it back: it left
// the page (a row deleted from the panel, a button the page no longer draws), or there was none (a panel
// opened from its address). The nearest thing still in the page that the opener sat in and that takes the
// focus is first: the row whose button left (path is above(opener) from when the panel opened). Then where
// every lost focus lands (landing): the title of a modal panel still open, else the page's first row, or its
// heading.
function stand(path: Element[], page: ParentNode): HTMLElement | null {
  for (let n = path.find((x) => x.isConnected) ?? null; n && n !== document.body; n = n.parentElement) {
    if (n instanceof HTMLElement && n.matches(STOP) && !n.closest('[inert]')) return n;
  }
  return landing(page);
}

// Panel floats over the page; Escape and its close button call onClose. Full screen on a phone.
// size wide (about 760px) fits a table or a step-by-step flow; md (default) fits a plain form. With
// panels open over each other, Escape closes only the one opened last. An Escape something else already
// used (preventDefault) leaves it open: a control inside that closes its list, and whatever is open over
// the panel and hears the key on the document (a hover card, a popover, a menu). Panel hears it last.
// modal makes it the drawer a create or edit form opens in (ObjectEditor's always is): a dialog over a
// scrim, with the page behind it inert, so Tab and clicks stay inside; on a phone it covers the tab bar
// too. Focus moves in on open, to the first field a person can see (one in a closed fold, hidden or
// turned off is passed over; of a radio group it is the checked radio) or, with initialFocus "title" or
// no such field, to the title, and goes back to what opened it on close; a modal panel drawn in place of
// one that just closed (a loading panel that becomes the form) gives it back to what opened that one. When
// what opened it has left the page by then (the row it deleted), or nothing opened it (its address did),
// the focus goes to what is left of the opener's row, else to the page's first row or its heading, never to
// the body (stand). A press on the scrim calls onClose.
// Without modal it is a side panel beside a page that stays usable, such as a call's or a span's details. It
// starts under the page header (kit.css) and takes no focus on open. When it closes with the focus inside it, or
// on nothing, the focus goes back to what opened it; a panel opened from its address has no opener, and the
// focus goes to the page's first row, or to its heading on a page with no rows, never to the body. A focus
// elsewhere on the page stays where it is.
// Three props are for the kit's own panels. onKey hears every other key pressed while this panel is the
// one on top, the one Escape would close: Peek moves with J and K through it. actionsLast is Sheet's:
// the actions (in .ph-acts) and Close (.ph-x) come after the body in the page, so Tab goes through the
// fields, then the buttons, then Close; the sheet's own CSS draws them in the title bar, Close as a chevron on a
// wide screen and as a word on a phone. closeNamed is Sheet's
// too: one of the actions is already a button named Close that does the same, so the panel's own close button
// is for the pointer only. It is still drawn and still closes, out of the tab order and unnamed for a screen
// reader, which then gets one Close and not two. closeWord is Sheet's as well: the word the close button says
// and is named by where its word is drawn (a phone's sheet says Cancel beside a submit button); Close without it.
export function Panel({ title, onClose, actions, size = 'md', modal, initialFocus = 'field', onKey, actionsLast, closeNamed, closeWord = 'Close', children, className, ...rest }: {
  title: ReactNode;
  onClose(): void;
  actions?: ReactNode;
  size?: 'md' | 'wide';
  modal?: boolean;
  initialFocus?: 'field' | 'title';
  onKey?(e: KeyboardEvent): void;
  actionsLast?: boolean;
  closeNamed?: boolean;
  closeWord?: string;
  children: ReactNode;
} & Omit<HTMLAttributes<HTMLElement>, 'title'>) {
  const close = useRef(onClose);
  close.current = onClose;
  const key = useRef(onKey);
  key.current = onKey;
  const root = useRef<HTMLDivElement>(null);
  const side = useRef<HTMLElement>(null);
  const [opener] = useState(() => document.activeElement);
  const [openerPath] = useState(() => above(opener));
  const openedBy = useRef<Element | null | undefined>(undefined);
  const openedPath = useRef<Element[]>(openerPath);
  const [seq] = useState(() => ++panelSeq);
  useEffect(() => {
    openPanels.push(seq);
    const onKeyDown = (e: KeyboardEvent) => {
      if (Math.max(...openPanels) !== seq) return;
      if (e.key !== 'Escape') key.current?.(e);
      else if (!e.defaultPrevented) close.current();
    };
    // On the window, which hears a key after the page and the document have: whatever is open over this
    // panel and listens there (a hover card, a chart's reading, a menu) has used its Escape by now, whichever
    // of the two started to listen first.
    window.addEventListener('keydown', onKeyDown);
    return () => {
      window.removeEventListener('keydown', onKeyDown);
      openPanels.splice(openPanels.indexOf(seq), 1);
    };
  }, [seq]);
  useEffect(() => {
    const el = root.current;
    if (!modal || !el) return;
    if (openedBy.current === undefined) {
      const replaced = closedPanel && opener && closedPanel.root.contains(opener) ? closedPanel : null;
      openedBy.current = replaced ? replaced.opener : opener;
      openedPath.current = replaced ? replaced.path : openerPath;
    }
    const page = el.closest('.view');
    const undo = inertOutside(el);
    const panel = el.querySelector<HTMLElement>('.panel')!;
    if (!panel.contains(document.activeElement)) {
      const t = panel.querySelector<HTMLElement>('.ph-t')!;
      const field = initialFocus === 'field' ? picked(Array.from(panel.querySelectorAll<HTMLElement>(`.pbody :is(${FIELD})`)).find(seen), panel) : null;
      (field ?? t).focus();
    }
    return () => {
      const by = openedBy.current ?? null;
      const path = openedPath.current;
      closedPanel = { root: el, opener: by, path };
      undo();
      if (by instanceof HTMLElement && by !== document.body && by.isConnected) return by.focus();
      // After the page is drawn without the panel, and after whatever it draws in its place (another panel,
      // a dialog) has taken the focus: only a focus still on nothing is placed. A panel still drawn did not
      // close (an effect run twice in development), and a page that left with it places its own.
      queueMicrotask(() => {
        const now = document.activeElement;
        if (el.isConnected || (now && now !== document.body) || (page && !page.isConnected)) return;
        stand(path, page ?? document)?.focus({ preventScroll: true });
      });
    };
    // initialFocus counts on open only.
  }, [modal, opener, openerPath]);
  // A layout effect, so its undo runs while the panel is still in the page and can tell where the focus is.
  useLayoutEffect(() => {
    const el = side.current;
    if (modal || !el) return;
    return () => {
      const at = document.activeElement;
      if (at && at !== document.body && !el.contains(at)) return;
      const page = el.closest('.view');
      // After the page is drawn without the panel, and after a peek has given the focus to its row: only a
      // focus still on nothing is placed. A panel still drawn did not close (an effect run twice in development).
      queueMicrotask(() => {
        const now = document.activeElement;
        if (el.isConnected || (now && now !== document.body) || (page && !page.isConnected)) return;
        if (opener instanceof HTMLElement && opener !== document.body && opener.isConnected) opener.focus();
        else landing(page ?? document)?.focus({ preventScroll: true });
      });
    };
  }, [modal, opener]);
  const label = typeof title === 'string' ? title : undefined;
  const heading = <div className="ph-t" tabIndex={modal ? -1 : undefined}>{title}</div>;
  const body = actionsLast ? (
    <>
      <div className="ph">{heading}</div>
      <div className="pbody">{children}</div>
      <div className="ph-acts">{actions}</div>
      {closeNamed
        ? <button type="button" className="ibtn ph-x" title="Close" aria-hidden="true" tabIndex={-1} onClick={() => close.current()}><Icon name="x" /></button>
        : (
          // Close with its word in it: a phone draws the word, where a chevron alone does not say it closes (sheet.css).
          <button type="button" className="ibtn ph-x" aria-label={closeWord} title={closeWord} onClick={() => close.current()}>
            <Icon name="x" />
            <span className="ph-xw">{closeWord}</span>
          </button>
        )}
    </>
  ) : (
    <>
      <div className="ph">
        {heading}
        {actions}
        <IconButton icon="x" label="Close" onClick={() => close.current()} />
      </div>
      <div className="pbody">{children}</div>
    </>
  );
  if (!modal) {
    return <aside {...rest} ref={side} className={cx('panel', size === 'wide' && 'wide', className)} aria-label={label}>{body}</aside>;
  }
  return (
    <div ref={root} className="panel-modal">
      <div className="panel-scrim" onMouseDown={(e) => {
        e.preventDefault();
        close.current();
      }} />
      <div {...rest} role="dialog" aria-modal="true" aria-label={rest['aria-labelledby'] ? undefined : label}
        className={cx('panel', 'modal', size === 'wide' && 'wide', className)}>
        {body}
      </div>
    </div>
  );
}

// EmptyState says a list or a page has nothing yet: an icon in a soft square, a title, one sentence (children), then
// the one button (action) and at most one quiet link beside it. className "sm" is the small form for a card. A link
// that leaves the app (the docs) says newTab: it opens in a new tab and ends in the arrow that says so. gone is for
// the page of an object that is not there (an id the server does not have, an address that names nothing): it looks
// the same, and the shell reads the mark and keeps the page out of Recently viewed. Only the state of the page's own
// object takes it: a part of a page that is there (a card, a step) says what is missing without it.
export function EmptyState({ icon, title, children, action, link, gone, className, ...rest }: {
  icon?: IconName;
  title: string;
  children?: ReactNode;
  action?: ReactNode;
  link?: { label: string; href: string; newTab?: boolean };
  gone?: boolean;
} & Omit<HTMLAttributes<HTMLDivElement>, 'title'>) {
  return (
    <div {...rest} className={cx('empty', className)} data-gone={gone ? '' : undefined}>
      {icon && <span className="empty-i"><Icon name={icon} size={20} /></span>}
      <p className="empty-t">{title}</p>
      {children && <div className="empty-b">{children}</div>}
      {(action || link) && (
        <div className="empty-a">
          {action}
          {link && (
            <a className="qlink" href={link.href} {...(link.newTab ? { target: '_blank', rel: 'noreferrer', title: 'Opens in a new tab' } : undefined)}>
              {link.label}
              {link.newTab && <Icon name="ext" size={14} />}
            </a>
          )}
        </div>
      )}
    </div>
  );
}

// ErrorState says what went wrong with a request, with a retry button when onRetry is set. own says the request was
// the read of the page's own object (the operation of an operation's page): the server's 404 to it says that object
// is not there, so that state is marked gone, as an empty state that says so is. No other answer to it is: a
// request that failed says nothing about the object. Without own no answer is, a 404 neither: a card of a page
// that is there may read something that is not.
export function ErrorState({ error, onRetry, own, ...rest }: { error: unknown; onRetry?: () => void; own?: boolean } & Omit<HTMLAttributes<HTMLDivElement>, 'title'>) {
  const title = error instanceof ApiError ? error.message : 'Something went wrong.';
  const gone = !!own && error instanceof ApiError && error.status === 404;
  return <EmptyState {...rest} gone={gone} title={title} action={onRetry && <Button size="sm" onClick={onRetry}>Try again</Button>} />;
}

type Labelled = ReactElement<{ id?: string; 'aria-describedby'?: string; 'aria-invalid'?: boolean }>;

// Field is a label over its input (children), with a hint or an error under it. The class "input"
// styles inputs, selects and textareas.
// help is what one line of hint cannot hold: a small mark after the label says it on hover, on keyboard focus and
// on a press (the kit's Flag), and is no part of the label's name. beside is drawn after the label and the mark (a
// count, a link).
// layout "left" is a row of a settings page: the label, with its mark, and the hint under it at the left, the
// control and its error at the right, 480px wide at most, from 1024px; narrower the two stack. There the hint and
// the error are both on the page, so the control is described by both.
// control and group are for a page that wires its controls itself. control is the id of the field's control:
// the label is "<control>-l" and the hint "<control>-what", and children are left as they are. group says the
// children are a group of controls, which no one label can point at: the label is text, and the group names itself
// by aria-labelledby.
export function Field({ label, hint, error, help, beside, layout = 'stack', control, group, children, className, ...rest }: {
  label: string; hint?: ReactNode; error?: string; help?: string; beside?: ReactNode; layout?: 'stack' | 'left'; control?: string; group?: boolean;
  children: ReactNode;
} & HTMLAttributes<HTMLDivElement>) {
  const auto = useId();
  const input = control === undefined && isValidElement(children) ? (children as Labelled) : undefined;
  const id = control ?? input?.props.id ?? auto;
  const left = layout === 'left';
  const said = hint !== undefined && hint !== null && hint !== false && hint !== '';
  // Stacked, one line stands under the control: the error, else the hint. In a row both are drawn.
  const hintId = said && (left || !error) ? (left || control !== undefined ? `${id}-what` : `${id}-note`) : undefined;
  const errId = error ? (left ? `${id}-err` : `${id}-note`) : undefined;
  const name = group ? <span className="field-n" id={`${id}-l`}>{label}</span> : <label htmlFor={id} id={control !== undefined ? `${id}-l` : undefined}>{label}</label>;
  const line = help || beside || left ? (
    <div className="field-l">
      {name}
      {help && <Flag compact icon="info" label={`About ${label}`} help={help} />}
      {beside}
    </div>
  ) : name;
  const body = input
    ? cloneElement(input, { id, 'aria-describedby': [hintId, errId].filter(Boolean).join(' ') || undefined, 'aria-invalid': error ? true : undefined })
    : children;
  const hintLine = hintId && <div id={hintId} className="field-hint">{hint}</div>;
  const errLine = errId && <div id={errId} className="field-err">{error}</div>;
  if (left) {
    return (
      <div {...rest} className={cx('field', 'field-row', className)}>
        <div className="field-t">
          {line}
          {hintLine}
        </div>
        <div className="field-c">
          {body}
          {errLine}
        </div>
      </div>
    );
  }
  return (
    <div {...rest} className={cx('field', className)}>
      {line}
      {body}
      {errLine || hintLine}
    </div>
  );
}

export function Kbd({ className, ...rest }: HTMLAttributes<HTMLElement>) {
  return <kbd {...rest} className={cx('kbd', className)} />;
}
