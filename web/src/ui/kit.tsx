// Copyright 2026 The bobr Authors
// SPDX-License-Identifier: Apache-2.0

// The component kit every screen uses, styled by the classes in styles/kit.css. Extra props go to
// the underlying element.
import {
  type ButtonHTMLAttributes,
  cloneElement,
  Fragment,
  type HTMLAttributes,
  isValidElement,
  type ReactElement,
  type ReactNode,
  useEffect,
  useId,
  useRef,
} from 'react';
import { ApiError } from '../api/client';
import { Icon, type IconName, Mark } from './Icon';

export { Icon, Mark, type IconName } from './Icon';

function cx(...names: (string | false | undefined)[]): string {
  return names.filter(Boolean).join(' ');
}

type ButtonProps = ButtonHTMLAttributes<HTMLButtonElement>;

const VARIANT = { primary: 'pri', outline: 'out', ghost: 'gh' } as const;

export function Button({ variant = 'outline', size = 'md', icon, className, type = 'button', children, ...rest }:
  { variant?: 'primary' | 'outline' | 'ghost'; size?: 'md' | 'sm' | 'xs'; icon?: IconName } & ButtonProps) {
  return (
    <button {...rest} type={type} className={cx('btn', VARIANT[variant], size !== 'md' && size, className)}>
      {icon && <Icon name={icon} size={size === 'xs' ? 12 : 14} />}
      {children}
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

const PILL = { outline: 'ol', violet: 'vi', amber: 'am', green: 'gr', neutral: 'nt' } as const;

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

// CardHeader is a card's title, with children on the right.
export function CardHeader({ title, children, className, ...rest }: { title: ReactNode } & Omit<HTMLAttributes<HTMLDivElement>, 'title'>) {
  return (
    <div {...rest} className={cx('card-h', className)}>
      <h2>{title}</h2>
      <span className="sp" />
      {children}
    </div>
  );
}

// Segmented is a pill of buttons, one of them on. iconOnly makes each a square, named by its title.
export function Segmented<T extends string>({ value, options, onChange, iconOnly, label, className, ...rest }: {
  value: T;
  options: { value: T; label: ReactNode; title?: string }[];
  onChange(v: T): void;
  iconOnly?: boolean;
  label: string;
} & Omit<HTMLAttributes<HTMLDivElement>, 'onChange'>) {
  return (
    <div {...rest} className={cx('seg', iconOnly && 'ic', className)} role="group" aria-label={label}>
      {options.map((o) => (
        <button
          key={o.value}
          type="button"
          className={o.value === value ? 'on' : undefined}
          aria-pressed={o.value === value}
          title={o.title}
          aria-label={iconOnly ? o.title : undefined}
          onClick={() => onChange(o.value)}
        >
          {o.label}
        </button>
      ))}
    </div>
  );
}

// Tabs are underline tabs; each is a link.
export function Tabs<T extends string>({ value, tabs, className, ...rest }:
  { value: T; tabs: { value: T; label: string; href: string }[] } & HTMLAttributes<HTMLDivElement>) {
  return (
    <div {...rest} className={cx('tabs', className)}>
      {tabs.map((t) => (
        <a key={t.value} href={t.href} className={cx('tab', t.value === value && 'on')} aria-current={t.value === value ? 'page' : undefined}>
          {t.label}
        </a>
      ))}
    </div>
  );
}

// PageHeader is the 48px bar every page opens with. On a phone the icon, the separators and all but
// the last crumb are hidden: the last crumb is a back link in the icon's place, and a page with no
// crumbs shows the mark there.
export function PageHeader({ icon, title, crumbs, tabs, actions, className, ...rest }: {
  icon?: IconName;
  title: ReactNode;
  crumbs?: { label: string; href: string }[];
  tabs?: ReactNode;
  actions?: ReactNode;
} & Omit<HTMLAttributes<HTMLElement>, 'title'>) {
  return (
    <header {...rest} className={cx('hdr', className)}>
      {!crumbs?.length && (
        <span className="only-phone hdr-mark">
          <Mark size={18} />
        </span>
      )}
      {icon && <Icon name={icon} className="hide-phone" />}
      {crumbs?.map((c, i) => {
        const last = i === crumbs.length - 1;
        return (
          <Fragment key={c.href}>
            <a className={last ? 'crumb back' : 'crumb hide-phone'} href={c.href}>
              {last && <Icon name="chevr" size={14} className="only-phone" />}
              {c.label}
            </a>
            <Icon name="chevr" size={12} className="sep hide-phone" />
          </Fragment>
        );
      })}
      <h1 className="title">{title}</h1>
      {tabs}
      <span className="sp" />
      {actions && <div className="acts">{actions}</div>}
    </header>
  );
}

// Panel floats over the page; Escape and its close button call onClose. Full screen on a phone.
export function Panel({ title, onClose, actions, children, className, ...rest }: {
  title: ReactNode;
  onClose(): void;
  actions?: ReactNode;
  children: ReactNode;
} & Omit<HTMLAttributes<HTMLElement>, 'title'>) {
  const close = useRef(onClose);
  close.current = onClose;
  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if (e.key === 'Escape') close.current();
    };
    document.addEventListener('keydown', onKey);
    return () => document.removeEventListener('keydown', onKey);
  }, []);
  return (
    <aside {...rest} className={cx('panel', className)} aria-label={typeof title === 'string' ? title : undefined}>
      <div className="ph">
        <div className="ph-t">{title}</div>
        {actions}
        <IconButton icon="x" label="Close" onClick={() => close.current()} />
      </div>
      <div className="pbody">{children}</div>
    </aside>
  );
}

export function EmptyState({ title, children, action, className, ...rest }:
  { title: string; children?: ReactNode; action?: ReactNode } & Omit<HTMLAttributes<HTMLDivElement>, 'title'>) {
  return (
    <div {...rest} className={cx('empty', className)}>
      <p className="empty-t">{title}</p>
      {children && <div className="empty-b">{children}</div>}
      {action}
    </div>
  );
}

// ErrorState says what went wrong with a request, with a retry button when onRetry is set.
export function ErrorState({ error, onRetry, ...rest }: { error: unknown; onRetry?: () => void } & Omit<HTMLAttributes<HTMLDivElement>, 'title'>) {
  const title = error instanceof ApiError ? error.message : 'Something went wrong.';
  return <EmptyState {...rest} title={title} action={onRetry && <Button size="sm" onClick={onRetry}>Try again</Button>} />;
}

type Labelled = ReactElement<{ id?: string; 'aria-describedby'?: string; 'aria-invalid'?: boolean }>;

// Field is a label over its input (children), with a hint or an error under it. The class "input"
// styles inputs, selects and textareas.
export function Field({ label, hint, error, children, className, ...rest }:
  { label: string; hint?: string; error?: string; children: ReactNode } & HTMLAttributes<HTMLDivElement>) {
  const auto = useId();
  const input = isValidElement(children) ? (children as Labelled) : undefined;
  const id = input?.props.id ?? auto;
  const note = error || hint ? `${id}-note` : undefined;
  return (
    <div {...rest} className={cx('field', className)}>
      <label htmlFor={id}>{label}</label>
      {input ? cloneElement(input, { id, 'aria-describedby': note, 'aria-invalid': error ? true : undefined }) : children}
      {error ? <div id={note} className="field-err">{error}</div> : hint && <div id={note} className="field-hint">{hint}</div>}
    </div>
  );
}

export function Kbd({ className, ...rest }: HTMLAttributes<HTMLElement>) {
  return <kbd {...rest} className={cx('kbd', className)} />;
}
