// SPDX-License-Identifier: MIT
//
// Tables in Gatehouse's list style, on shadcn's Table: a sunken header row of small muted
// labels, roomy rows on subtle borders, and at phone width each row as a card of
// label–value lines (each cell's `label` shows before it).
import type { ComponentProps, ReactNode } from 'react'
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table'
import { cn } from '@/lib/cn'

const phoneCell =
  'max-md:flex max-md:w-auto max-md:max-w-none max-md:items-center max-md:justify-between max-md:gap-3 max-md:border-0 max-md:px-0 max-md:py-1 max-md:text-end'
const phoneLabel =
  'max-md:before:shrink-0 max-md:before:text-start max-md:before:text-[0.8125rem] max-md:before:font-normal max-md:before:text-muted-foreground max-md:before:content-[attr(data-label)]'

export function DataTable({ head, children, caption }: { head: ReactNode; children: ReactNode; caption?: string }) {
  return (
    <div className="min-w-0 [&>[data-slot=table-container]]:overflow-x-auto">
      <Table className="max-md:block">
        {caption && <caption className="sr-only">{caption}</caption>}
        <TableHeader className="bg-surface-sunken max-md:sr-only">
          <TableRow className="border-border-subtle hover:bg-transparent">{head}</TableRow>
        </TableHeader>
        <TableBody className="max-md:block">{children}</TableBody>
      </Table>
    </div>
  )
}

export function Th({ className, numeric, ...props }: ComponentProps<'th'> & { numeric?: boolean }) {
  return (
    <TableHead
      scope="col"
      className={cn('h-10 px-4 text-xs font-medium whitespace-nowrap text-muted-foreground', numeric && 'text-end', className)}
      {...props}
    />
  )
}

export function Row({ className, selected, ...props }: ComponentProps<'tr'> & { selected?: boolean }) {
  return (
    <TableRow
      data-state={selected ? 'selected' : undefined}
      className={cn(
        'border-border-subtle data-[state=selected]:bg-bg-accent max-md:block max-md:px-4 max-md:py-2.5 max-md:hover:bg-transparent',
        className,
      )}
      {...props}
    />
  )
}

export function Td({
  className,
  label,
  numeric,
  wrap,
  ...props
}: ComponentProps<'td'> & { label?: string; numeric?: boolean; wrap?: boolean }) {
  return (
    <TableCell
      data-label={label}
      className={cn(
        'px-4 py-3',
        wrap ? 'whitespace-normal break-words' : 'whitespace-nowrap',
        numeric && 'text-end tabular-nums',
        phoneCell,
        label && phoneLabel,
        'max-md:whitespace-normal',
        className,
      )}
      {...props}
    />
  )
}
