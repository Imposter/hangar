// SPDX-License-Identifier: MIT
// Designed empty, loading and error states.
import type { ReactNode } from 'react'
import { ApiError } from '../api/client'
import { IconAlert, IconLock, IconSearch, IconWifiOff } from './Icons'

export function Empty({
  icon,
  title,
  children,
  actions,
}: {
  icon?: ReactNode
  title: ReactNode
  children?: ReactNode
  actions?: ReactNode
}) {
  return (
    <div className="empty">
      {icon && <div className="empty-icon">{icon}</div>}
      <h3>{title}</h3>
      {children && <p>{children}</p>}
      {actions && <div className="row">{actions}</div>}
    </div>
  )
}

/** A full-panel error, chosen by status: offline, forbidden, not found, or generic. */
export function ErrorState({ error, onRetry }: { error: unknown; onRetry?: () => void }) {
  const e = error instanceof ApiError ? error : null
  const status = e?.status ?? -1
  const title =
    status === 0
      ? 'Can’t reach Hangar'
      : e?.code === 'dev_mode_host'
        ? 'Development mode answers only on localhost'
        : status === 403
        ? 'You don’t have access'
        : status === 404
          ? 'Not found'
          : 'Something went wrong'
  const icon = status === 0 ? <IconWifiOff /> : status === 403 ? <IconLock /> : status === 404 ? <IconSearch /> : <IconAlert />
  const message = e?.message ?? (error instanceof Error ? error.message : 'An unexpected error occurred.')
  return (
    <div className="empty" role="alert">
      <div className="empty-icon danger">{icon}</div>
      <h3>{title}</h3>
      <p>{message}</p>
      {e && e.code && !e.code.startsWith('http_') && e.code !== 'network' && <p className="mono small">{e.code}</p>}
      {onRetry && status !== 403 && status !== 404 && (
        <div className="row">
          <button className="btn" onClick={onRetry}>
            Try again
          </button>
        </div>
      )}
    </div>
  )
}

/** An inline API error, showing the spec's `{error, message}`. */
export function ErrorAlert({ error }: { error: unknown }) {
  if (!error) return null
  const e = error instanceof ApiError ? error : null
  const message = e?.message ?? (error instanceof Error ? error.message : String(error))
  return (
    <div className="alert alert-error" role="alert">
      <IconAlert />
      <div>
        <p>{message}</p>
        {e && !e.code.startsWith('http_') && e.code !== 'network' && <p className="code">{e.code}</p>}
      </div>
    </div>
  )
}

export function Skeleton({ width = '100%', height }: { width?: string | number; height?: string | number }) {
  return <span className="skeleton" style={{ width, height }} aria-hidden="true" />
}

export function LoadingRows({ rows = 4, cols = 4 }: { rows?: number; cols?: number }) {
  return (
    <div className="table-wrap" aria-busy="true" aria-label="Loading">
      <table className="table">
        <tbody>
          {Array.from({ length: rows }, (_, i) => (
            <tr key={i}>
              {Array.from({ length: cols }, (_, j) => (
                <td key={j}>
                  <Skeleton width={j === 0 ? '60%' : '40%'} />
                </td>
              ))}
            </tr>
          ))}
        </tbody>
      </table>
    </div>
  )
}

export function Spinner({ label }: { label?: string }) {
  return (
    <span className="row" role="status">
      <span className="spinner" aria-hidden="true" />
      {label && <span>{label}</span>}
    </span>
  )
}
