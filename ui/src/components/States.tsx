// SPDX-License-Identifier: MIT
// Designed empty, loading and error states.
import { CircleAlert, Lock, MonitorX, SearchX, WifiOff } from 'lucide-react'
import { ApiError } from '../api/client'
import { Skeleton } from '@/components/ui/skeleton'
import { Table, TableBody, TableCell, TableRow } from '@/components/ui/table'
import { Button, EmptyState } from './kit'

export { EmptyState as Empty } from './kit'

const showCode = (e: ApiError | null) => !!e && !!e.code && !e.code.startsWith('http_') && e.code !== 'network'

/** A full-panel error, chosen by status: offline, forbidden, not found, or generic. */
export function ErrorState({ error, onRetry }: { error: unknown; onRetry?: () => void }) {
  const e = error instanceof ApiError ? error : null
  const status = e?.status ?? -1
  const devHost = e?.code === 'dev_mode_host'
  const title =
    status === 0
      ? 'Can’t reach Hangar'
      : devHost
        ? 'Development mode answers only on localhost'
        : status === 403
          ? 'You don’t have access'
          : status === 404
            ? 'Not found'
            : 'Something went wrong'
  const icon = status === 0 ? WifiOff : devHost ? MonitorX : status === 403 ? Lock : status === 404 ? SearchX : CircleAlert
  const message = e?.message ?? (error instanceof Error ? error.message : 'An unexpected error occurred.')
  return (
    <EmptyState
      icon={icon}
      tone="danger"
      title={title}
      role="alert"
      actions={
        onRetry && status !== 403 && status !== 404 ? (
          <Button small onClick={onRetry}>
            Try again
          </Button>
        ) : undefined
      }
    >
      <span className="block">{message}</span>
      {showCode(e) && <span className="mt-1 block font-mono text-xs">{e!.code}</span>}
    </EmptyState>
  )
}

/** An inline API error, showing the spec's `{error, message}`. */
export function ErrorAlert({ error }: { error: unknown }) {
  if (!error) return null
  const e = error instanceof ApiError ? error : null
  const message = e?.message ?? (error instanceof Error ? error.message : String(error))
  return (
    <div className="flex items-start gap-2.5 rounded-xl border border-destructive/25 bg-danger px-3.5 py-3 text-danger-foreground" role="alert">
      <CircleAlert className="mt-0.5 size-4 shrink-0" aria-hidden="true" />
      <div className="flex min-w-0 flex-1 flex-col gap-1">
        <p className="m-0 font-medium">{message}</p>
        {showCode(e) && <p className="m-0 font-mono text-xs opacity-90">{e!.code}</p>}
      </div>
    </div>
  )
}

export function LoadingRows({ rows = 4, cols = 4 }: { rows?: number; cols?: number }) {
  return (
    <div aria-busy="true" aria-label="Loading">
      <Table>
        <TableBody>
          {Array.from({ length: rows }, (_, i) => (
            <TableRow key={i} className="hover:bg-transparent">
              {Array.from({ length: cols }, (_, j) => (
                <TableCell key={j} className="px-4 py-3.5">
                  <Skeleton className={j === 0 ? 'h-4 w-3/5' : 'h-4 w-2/5'} />
                </TableCell>
              ))}
            </TableRow>
          ))}
        </TableBody>
      </Table>
    </div>
  )
}
