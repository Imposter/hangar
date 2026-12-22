// SPDX-License-Identifier: MIT
//
// In-page modal dialogs (never window.confirm), on shadcn's Dialog and AlertDialog (Radix)
// as in Gatehouse: focus is trapped and the rest of the page inert; focus starts on
// [data-autofocus], the first field, or the footer's first enabled button; Esc closes
// (unless busy) and focus goes back to the control that opened it. `alert` makes it an
// alert dialog, for confirmations: a click outside doesn't dismiss it.
import { useRef, type ReactNode } from 'react'
import { AlertDialog as AlertDialogPrimitive, Dialog as DialogPrimitive } from 'radix-ui'
import { CircleAlert, Info, TriangleAlert, X, type LucideIcon } from 'lucide-react'
import { cn } from '@/lib/cn'
import { IconButton } from './kit'

export type DialogTone = 'danger' | 'warning' | 'info'

const toneIcon: Record<DialogTone, LucideIcon> = { danger: CircleAlert, warning: TriangleAlert, info: Info }
const toneClass: Record<DialogTone, string> = {
  danger: 'bg-danger text-danger-foreground',
  warning: 'bg-warning text-warning-foreground',
  info: 'bg-bg-accent text-primary',
}

const overlayClass =
  'fixed inset-0 z-50 bg-black/45 data-[state=closed]:animate-out data-[state=closed]:fade-out-0 data-[state=open]:animate-in data-[state=open]:fade-in-0'
const contentClass =
  'fixed top-1/2 left-1/2 z-50 flex max-h-[calc(100svh-2rem)] w-[calc(100vw-2rem)] -translate-x-1/2 -translate-y-1/2 flex-col overflow-y-auto rounded-2xl border bg-card text-sm text-card-foreground shadow-dialog outline-none duration-200 data-[state=closed]:animate-out data-[state=closed]:fade-out-0 data-[state=closed]:zoom-out-95 data-[state=open]:animate-in data-[state=open]:fade-in-0 data-[state=open]:zoom-in-95'

export interface DialogProps {
  title: ReactNode
  description?: ReactNode
  children?: ReactNode
  footer?: ReactNode
  onClose: () => void
  busy?: boolean
  wide?: boolean
  /** An alert dialog: for confirmations of something that can't be undone. */
  alert?: boolean
  tone?: DialogTone
}

export function Dialog({ title, description, children, footer, onClose, busy, wide, alert, tone }: DialogProps) {
  const P = alert ? AlertDialogPrimitive : DialogPrimitive
  const content = useRef<HTMLDivElement>(null)
  const ToneIcon = tone ? toneIcon[tone] : null
  const close = () => {
    if (!busy) onClose()
  }
  return (
    <P.Root open onOpenChange={(o) => !o && close()}>
      <P.Portal>
        <P.Overlay className={overlayClass} />
        <P.Content
          ref={content}
          className={cn(contentClass, wide ? 'max-w-[40rem]' : 'max-w-[30rem]')}
          {...(description ? {} : { 'aria-describedby': undefined })}
          onOpenAutoFocus={(e) => {
            const el = content.current
            const first =
              el?.querySelector<HTMLElement>('[data-autofocus]') ??
              el?.querySelector<HTMLElement>('[data-dialog-body] :is(input, textarea, select):not([disabled]):not([readonly])') ??
              el?.querySelector<HTMLElement>('[data-dialog-foot] button:not(:disabled)')
            if (first) {
              e.preventDefault()
              first.focus()
            }
          }}
          onEscapeKeyDown={(e) => {
            if (busy) e.preventDefault()
          }}
          {...(alert
            ? {}
            : {
                onPointerDownOutside: (e: Event) => {
                  if (busy) e.preventDefault()
                },
              })}
        >
          <div className="flex items-start gap-3 px-5 pt-5">
            {ToneIcon && tone && (
              <span className={cn('inline-flex size-9 shrink-0 items-center justify-center rounded-full', toneClass[tone])}>
                <ToneIcon className="size-[18px]" aria-hidden="true" />
              </span>
            )}
            <div className="flex min-w-0 flex-1 flex-col gap-1 pt-1">
              <P.Title className="m-0 font-heading text-xl leading-snug font-semibold tracking-tight break-words text-foreground">
                {title}
              </P.Title>
              {description && <P.Description className="m-0 text-sm text-muted-foreground">{description}</P.Description>}
            </div>
            <IconButton icon={X} small label="Close" onClick={close} disabled={busy} className="-me-1.5" />
          </div>
          <div data-dialog-body className="flex flex-col gap-4 px-5 pt-4 pb-5 text-soft-foreground">
            {children}
            {footer && (
              <div
                data-dialog-foot
                className="-mx-5 mt-1 -mb-5 flex flex-wrap justify-end gap-2 border-t border-border-subtle bg-surface-sunken px-5 py-3.5"
              >
                {footer}
              </div>
            )}
          </div>
        </P.Content>
      </P.Portal>
    </P.Root>
  )
}
