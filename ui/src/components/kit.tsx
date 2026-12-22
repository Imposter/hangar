// SPDX-License-Identifier: MIT
//
// Hangar's building blocks on shadcn/ui, after Gatehouse's admin console: Button,
// IconButton, ButtonLink, PageHeader, Panel, Facts, EmptyState, Loading, Muted, Badge,
// Avatar, BrandMark, Field, Notice and Mono. Colours come from the --hg-* tokens.
import { forwardRef, useId, type ButtonHTMLAttributes, type ReactNode } from 'react'
import { Link } from 'react-router-dom'
import type { LucideIcon } from 'lucide-react'
import { CircleAlert, CircleCheck, Info, TriangleAlert } from 'lucide-react'
import { Avatar as AvatarRoot, AvatarFallback } from '@/components/ui/avatar'
import { Badge as BadgePill } from '@/components/ui/badge'
import { buttonVariants } from '@/components/ui/button'
import { Empty, EmptyContent, EmptyDescription, EmptyHeader, EmptyMedia, EmptyTitle } from '@/components/ui/empty'
import { Spinner } from '@/components/ui/spinner'
import { cn } from '@/lib/cn'

/** The badge tones: text on its tint. Text says the state; colour repeats it. */
export type Tone = 'success' | 'danger' | 'warning' | 'neutral' | 'info' | 'primary'

export function Badge({
  tone = 'neutral',
  children,
  title,
  mono,
  className,
  testId,
}: {
  tone?: Tone
  children: ReactNode
  title?: string
  mono?: boolean
  className?: string
  testId?: string
}) {
  return (
    <BadgePill variant={tone} title={title} className={cn(mono && 'font-mono', className)} data-testid={testId}>
      {children}
    </BadgePill>
  )
}

/** Muted secondary text (a "—" for an empty cell, a note). */
export function Muted({ children, className }: { children: ReactNode; className?: string }) {
  return <span className={cn('text-muted-foreground', className)}>{children}</span>
}

/** Machine text: versions, IDs, hashes. */
export function Mono({ children, className, title }: { children: ReactNode; className?: string; title?: string }) {
  return (
    <span className={cn('font-mono text-[0.8125rem]', className)} title={title}>
      {children}
    </span>
  )
}

export function initials(name: string): string {
  const base = name.includes('@') && !name.includes(' ') ? name.split('@')[0]! : name
  const words = base.split(/[\s._-]+/).filter(Boolean)
  const letters = words.length > 1 ? [words[0]!, words[words.length - 1]!] : [base]
  return letters
    .map((w) => Array.from(w)[0] ?? '')
    .join('')
    .slice(0, 2)
    .toUpperCase()
}

/** A round badge with a person's initials. Decorative: the name is always written beside it. */
export function Avatar({ name, size = 'm' }: { name: string; size?: 's' | 'm' }) {
  return (
    <AvatarRoot className={size === 's' ? 'size-8 text-xs' : 'size-9 text-xs'} aria-hidden="true">
      <AvatarFallback className="bg-bg-accent font-semibold tracking-wide text-primary">{initials(name) || '?'}</AvatarFallback>
    </AvatarRoot>
  )
}

/** Hangar's mark: a steel-blue tile with an arched hangar and its doors cut out. */
export function BrandMark({ className }: { className?: string }) {
  return (
    <svg viewBox="0 0 40 40" className={cn('size-8 shrink-0', className)} aria-hidden="true" focusable="false">
      <rect width="40" height="40" rx="9" className="fill-primary" />
      <path
        d="M8 30V19.5C8 13.7 13.4 9 20 9s12 4.7 12 10.5V30h-3.2V20.2c0-4.1-3.9-7.6-8.8-7.6s-8.8 3.5-8.8 7.6V30zm6.6 0v-9h4.6v9zm6.2 0v-9h4.6v9z"
        fillRule="evenodd"
        className="fill-primary-foreground"
      />
    </svg>
  )
}

export type ButtonVariant = 'primary' | 'secondary' | 'danger' | 'danger-solid' | 'ghost'

const variantOf = {
  primary: 'default',
  secondary: 'outline',
  danger: 'outline',
  'danger-solid': 'destructive',
  ghost: 'ghost',
} as const

/** The classes of a button (for a link or a menu trigger that looks like one). */
export function buttonClass(variant: ButtonVariant = 'secondary', small?: boolean, className?: string) {
  return cn(
    buttonVariants({ variant: variantOf[variant], size: small ? 'sm' : 'default' }),
    'no-underline hover:no-underline',
    variant === 'primary' && 'hover:bg-primary-hover',
    variant === 'secondary' && 'bg-card text-foreground',
    variant === 'danger' &&
      'border-destructive/60 bg-card text-destructive hover:bg-danger hover:text-danger-foreground dark:border-destructive/60',
    variant === 'danger-solid' && 'text-destructive-foreground hover:bg-destructive/90 dark:bg-destructive',
    variant === 'ghost' && 'text-primary hover:text-primary',
    className,
  )
}

/**
 * A button. variant: primary (one per header or dialog), secondary (default, outline),
 * danger (outline: opens a confirm), danger-solid (only inside a confirm), ghost. small:
 * 32px, for rows and cards. busy: disabled with a spinner. icon: before the text.
 */
export const Button = forwardRef<
  HTMLButtonElement,
  ButtonHTMLAttributes<HTMLButtonElement> & { variant?: ButtonVariant; small?: boolean; busy?: boolean; icon?: LucideIcon }
>(function Button({ variant = 'secondary', small, busy, icon: I, className, children, type, disabled, ...rest }, ref) {
  return (
    <button
      ref={ref}
      type={type ?? 'button'}
      className={buttonClass(variant, small, className)}
      disabled={disabled || busy}
      aria-busy={busy || undefined}
      {...rest}
    >
      {busy ? <Spinner aria-hidden="true" role="presentation" aria-label={undefined} /> : I && <I aria-hidden="true" />}
      {children}
    </button>
  )
})

/** A square button with only an icon; label names it (aria-label and title). */
export const IconButton = forwardRef<
  HTMLButtonElement,
  Omit<ButtonHTMLAttributes<HTMLButtonElement>, 'children'> & { label: string; icon: LucideIcon; outline?: boolean; small?: boolean }
>(function IconButton({ label, icon: I, outline, small, className, type, ...rest }, ref) {
  return (
    <button
      ref={ref}
      type={type ?? 'button'}
      aria-label={label}
      title={label}
      className={cn(
        buttonVariants({ variant: outline ? 'outline' : 'ghost', size: small ? 'icon-sm' : 'icon' }),
        !outline && 'text-muted-foreground hover:text-foreground',
        className,
      )}
      {...rest}
    >
      <I aria-hidden="true" />
    </button>
  )
})

/** A router link styled as a button. */
export function ButtonLink({
  to,
  variant = 'secondary',
  small,
  icon: I,
  children,
  className,
}: {
  to: string
  variant?: ButtonVariant
  small?: boolean
  icon?: LucideIcon
  children: ReactNode
  className?: string
}) {
  return (
    <Link className={buttonClass(variant, small, className)} to={to}>
      {I && <I aria-hidden="true" />}
      {children}
    </Link>
  )
}

/** The top of every view: the title (the page's only h1), badges, a subtitle, and actions. */
export function PageHeader({
  title,
  subtitle,
  badges,
  actions,
}: {
  title: ReactNode
  subtitle?: ReactNode
  badges?: ReactNode
  actions?: ReactNode
}) {
  return (
    <header className="flex flex-wrap items-center gap-x-4 gap-y-3">
      <div className="flex min-w-0 flex-[1_1_16rem] flex-col gap-0.5">
        <div className="flex flex-wrap items-center gap-x-3 gap-y-2">
          <h1 className="m-0 font-heading text-2xl leading-tight font-semibold tracking-tight break-words text-foreground">{title}</h1>
          {badges}
        </div>
        {subtitle && <p className="m-0 text-sm text-muted-foreground">{subtitle}</p>}
      </div>
      {actions && <div className="flex flex-wrap items-center gap-2">{actions}</div>}
    </header>
  )
}

/**
 * A titled card. actions sit at the end of the heading row; note is muted text there.
 * flush: no padding around the body, for a table that runs edge to edge.
 */
export function Panel({
  title,
  children,
  actions,
  note,
  flush,
  id,
  className,
  label,
  testId,
}: {
  title?: ReactNode
  children: ReactNode
  actions?: ReactNode
  note?: ReactNode
  flush?: boolean
  id?: string
  className?: string
  /** An accessible name when there is no title (a region). */
  label?: string
  testId?: string
}) {
  const auto = useId()
  const headId = title ? `${id ?? auto}-h` : undefined
  const head = !!(title || actions || note)
  return (
    <section
      className={cn('min-w-0 scroll-mt-20 rounded-xl border bg-card text-card-foreground shadow-panel', className)}
      id={id}
      aria-labelledby={headId}
      aria-label={headId ? undefined : label}
      data-testid={testId}
    >
      {head && (
        <div className={cn('flex min-h-13 flex-wrap items-center gap-x-3 gap-y-2 px-4 py-3', flush && 'border-b border-border-subtle')}>
          {title && (
            <h2 id={headId} className="m-0 font-heading text-[0.9375rem] leading-snug font-semibold text-foreground">
              {title}
            </h2>
          )}
          <span className="min-w-0 flex-1" />
          {note && <span className="text-[0.8125rem] text-muted-foreground">{note}</span>}
          {actions}
        </div>
      )}
      <div className={cn('flex min-w-0 flex-col', flush ? 'gap-0' : cn('gap-3.5 px-4 pb-4', !head && 'pt-4'))}>{children}</div>
    </section>
  )
}

export interface Fact {
  label: ReactNode
  value: ReactNode
  mono?: boolean
  hidden?: boolean
}

/** Key–value rows (a <dl>). An empty value is a muted "—". */
export function Facts({ items, columns = 1, testId }: { items: Fact[]; columns?: 1 | 2; testId?: string }) {
  const shown = items.filter((f) => !f.hidden)
  return (
    <dl className={cn('m-0 grid grid-cols-1 gap-x-6 gap-y-2.5', columns === 2 && 'md:grid-cols-2')} data-testid={testId}>
      {shown.map((f, i) => {
        const none = f.value === undefined || f.value === null || f.value === ''
        return (
          <div key={i} className="grid grid-cols-[minmax(6.5rem,max-content)_minmax(0,1fr)] items-baseline gap-4">
            <dt className="text-muted-foreground">{f.label}</dt>
            <dd className={cn('m-0 min-w-0 break-words', f.mono && !none && 'font-mono text-[0.8125rem] break-all')}>
              {none ? <Muted>—</Muted> : f.value}
            </dd>
          </div>
        )
      })}
    </dl>
  )
}

/** What a list or panel says when it has nothing: an icon, a title, a line of help, an action. */
export function EmptyState({
  icon: I,
  title,
  children,
  actions,
  tone,
  role,
  dashed = true,
}: {
  icon?: LucideIcon
  title: ReactNode
  children?: ReactNode
  actions?: ReactNode
  tone?: 'danger'
  role?: string
  dashed?: boolean
}) {
  return (
    <Empty className={cn('gap-3 rounded-xl p-7 md:p-9', dashed && 'border border-dashed border-border-strong')} role={role}>
      <EmptyHeader className="gap-1.5">
        {I && (
          <EmptyMedia
            variant="icon"
            className={cn('mb-1 size-10 rounded-full', tone === 'danger' ? 'bg-danger text-danger-foreground' : 'bg-bg-accent text-primary')}
          >
            <I aria-hidden="true" />
          </EmptyMedia>
        )}
        <EmptyTitle className="font-heading text-[0.9375rem] font-semibold">{title}</EmptyTitle>
        {children && <EmptyDescription className="text-sm">{children}</EmptyDescription>}
      </EmptyHeader>
      {actions && <EmptyContent className="flex-row flex-wrap justify-center gap-2">{actions}</EmptyContent>}
    </Empty>
  )
}

/** A polite "Loading…" line. */
export function Loading({ label = 'Loading…' }: { label?: string }) {
  return (
    <p className="m-0 flex items-center gap-2 py-4 text-muted-foreground" role="status" aria-live="polite">
      <Spinner aria-hidden="true" role="presentation" aria-label={undefined} />
      {label}
    </p>
  )
}

const noticeTone = {
  info: { cls: 'border-info-foreground/20 bg-info text-info-foreground', icon: Info },
  warning: { cls: 'border-warning-foreground/25 bg-warning text-warning-foreground', icon: TriangleAlert },
  danger: { cls: 'border-destructive/25 bg-danger text-danger-foreground', icon: CircleAlert },
  success: { cls: 'border-success-foreground/25 bg-success text-success-foreground', icon: CircleCheck },
} as const

/** An inline message on its tint, with an icon: info, warning, danger or success. */
export function Notice({
  tone = 'info',
  children,
  role,
  testId,
  className,
}: {
  tone?: keyof typeof noticeTone
  children: ReactNode
  role?: 'alert' | 'status'
  testId?: string
  className?: string
}) {
  const t = noticeTone[tone]
  const I = t.icon
  return (
    <div className={cn('flex items-start gap-2.5 rounded-xl border px-3.5 py-3 text-sm', t.cls, className)} role={role} data-testid={testId}>
      <I className="mt-0.5 size-4 shrink-0" aria-hidden="true" />
      <div className="flex min-w-0 flex-1 flex-col gap-1.5 [&_code]:font-mono [&_code]:text-[0.8125rem]">{children}</div>
    </div>
  )
}

/** A field's muted help text. */
export function Hint({ id, children }: { id?: string; children: ReactNode }) {
  return (
    <span id={id} className="text-[0.8125rem] text-muted-foreground">
      {children}
    </span>
  )
}

/** A field's error, in the danger colour. */
export function FieldError({ id, children }: { id?: string; children: ReactNode }) {
  return (
    <span id={id} className="text-[0.8125rem] text-destructive">
      {children}
    </span>
  )
}

/** A label above its control, with an optional hint or error under it. */
export function Field({
  label,
  htmlFor,
  hint,
  hintId,
  error,
  errorId,
  children,
  className,
  aside,
}: {
  label: ReactNode
  htmlFor: string
  hint?: ReactNode
  hintId?: string
  error?: ReactNode
  errorId?: string
  children: ReactNode
  className?: string
  aside?: ReactNode
}) {
  return (
    <div className={cn('flex min-w-0 flex-col gap-1.5', className)}>
      <div className="flex items-center justify-between gap-2">
        <label htmlFor={htmlFor} className="text-sm leading-snug font-semibold">
          {label}
        </label>
        {aside}
      </div>
      {children}
      {error ? <FieldError id={errorId}>{error}</FieldError> : hint ? <Hint id={hintId}>{hint}</Hint> : null}
    </div>
  )
}

/** The input classes Hangar uses on top of shadcn's (a solid input background). */
export const controlClass = 'bg-input-background'

/** A sub-heading inside a panel: an h3, a line under it, and actions on the right. */
export function SectionHead({ title, description, actions }: { title: ReactNode; description?: ReactNode; actions?: ReactNode }) {
  return (
    <div className="flex flex-wrap items-start justify-between gap-x-4 gap-y-2 border-t border-border-subtle pt-5">
      <div className="flex min-w-0 flex-[1_1_16rem] flex-col gap-0.5">
        <h3 className="m-0 text-sm font-semibold">{title}</h3>
        {description && <p className="m-0 text-[0.8125rem] text-muted-foreground">{description}</p>}
      </div>
      {actions && <div className="flex flex-wrap items-center gap-2">{actions}</div>}
    </div>
  )
}
