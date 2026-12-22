// SPDX-License-Identifier: MIT
//
// The centred card for signing in and for errors before the shell, as Gatehouse's sign-in
// pages: the mark and name, a heading and a line under it, then the content. On a phone the
// card is the page.
import type { ReactNode } from 'react'
import { cn } from '@/lib/cn'
import { BrandMark } from './kit'

export function AuthCard({ title, description, children }: { title?: ReactNode; description?: ReactNode; children?: ReactNode }) {
  return (
    <main
      className={cn(
        'flex min-h-svh flex-col items-center justify-center bg-background px-4 py-12 text-base',
        'bg-[radial-gradient(70rem_36rem_at_50%_-12rem,var(--bg-accent),transparent_70%)] bg-fixed',
        'max-[30rem]:items-stretch max-[30rem]:p-0',
      )}
    >
      <div
        className={cn(
          'flex w-full max-w-[25rem] flex-col gap-5 rounded-2xl border bg-card p-8 text-card-foreground shadow-card',
          'max-[30rem]:min-h-svh max-[30rem]:rounded-none max-[30rem]:border-0 max-[30rem]:px-5 max-[30rem]:shadow-none',
        )}
      >
        <header className="flex flex-col items-center gap-3.5 text-center">
          <BrandMark className="size-12" />
          {title && (
            <div>
              <h1 className="m-0 font-heading text-[1.375rem] leading-tight font-semibold tracking-[-0.01em] text-balance">{title}</h1>
              {description && <div className="mt-1 text-sm text-muted-foreground">{description}</div>}
            </div>
          )}
        </header>
        {children}
      </div>
    </main>
  )
}
