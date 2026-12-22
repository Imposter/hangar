// SPDX-License-Identifier: MIT
import { useMemo, useState } from 'react'
import { useAudit } from '../api/queries'
import type { AuditEntry } from '../api/types'
import { useMe } from '../auth/session'
import { can } from '../auth/roles'
import { Empty, ErrorState, LoadingRows } from '../components/States'
import { IconClock, IconLock } from '../components/Icons'
import { dateTime, relative } from '../lib/format'

export function AdminOnly() {
  return (
    <div className="panel">
      <Empty icon={<IconLock />} title="Administrators only">
        This page needs the admin role.
      </Empty>
    </div>
  )
}

const json = (v: unknown) => (v === undefined || v === null ? '' : JSON.stringify(v, null, 2))

export function Audit() {
  const me = useMe()
  if (!can.admin(me)) return <AdminOnly />
  return <AuditInner />
}

function AuditInner() {
  const q = useAudit()
  const [text, setText] = useState('')
  const [action, setAction] = useState('')
  const all = useMemo(() => q.data?.pages.flatMap((p) => p.items) ?? [], [q.data])
  const actions = useMemo(() => [...new Set(all.map((e) => e.action))].sort(), [all])
  const needle = text.trim().toLowerCase()
  const rows = all.filter(
    (e) =>
      (!action || e.action === action) &&
      (!needle || `${e.actor.name} ${e.actor.sub} ${e.action} ${e.target}`.toLowerCase().includes(needle)),
  )

  return (
    <>
      <div className="page-head">
        <div>
          <h1>Audit log</h1>
          <p className="muted">Every change: who, what, when, and the state before and after.</p>
        </div>
      </div>
      <section className="panel">
        <div className="panel-head">
          <div className="toolbar grow">
            <label className="sr-only" htmlFor="audit-q">
              Filter
            </label>
            <input
              id="audit-q"
              className="input"
              type="search"
              placeholder="Filter by person, action or target"
              value={text}
              onChange={(e) => setText(e.target.value)}
            />
            <label className="sr-only" htmlFor="audit-action">
              Action
            </label>
            <select id="audit-action" className="select" value={action} onChange={(e) => setAction(e.target.value)}>
              <option value="">All actions</option>
              {actions.map((a) => (
                <option key={a} value={a}>
                  {a}
                </option>
              ))}
            </select>
          </div>
          {q.hasNextPage && <span className="muted small">Filtering the {all.length} entries loaded so far</span>}
        </div>
        {q.isPending ? (
          <LoadingRows cols={4} rows={6} />
        ) : q.error ? (
          <ErrorState error={q.error} onRetry={() => void q.refetch()} />
        ) : rows.length === 0 ? (
          <Empty icon={<IconClock />} title={all.length ? 'No matching entries' : 'Nothing has happened yet'}>
            {all.length ? 'Try a different filter.' : 'Changes to products, releases and channels show up here.'}
          </Empty>
        ) : (
          <div className="table-wrap">
            <table className="table stackable">
              <thead>
                <tr>
                  <th>When</th>
                  <th>Who</th>
                  <th>Action</th>
                  <th>Target</th>
                  <th>Change</th>
                </tr>
              </thead>
              <tbody>
                {rows.map((e, i) => (
                  <Row key={e.id || i} e={e} />
                ))}
              </tbody>
            </table>
          </div>
        )}
        {q.hasNextPage && (
          <div className="panel-body" style={{ textAlign: 'center' }}>
            <button className="btn" onClick={() => void q.fetchNextPage()} disabled={q.isFetchingNextPage}>
              {q.isFetchingNextPage ? 'Loading…' : 'Load older entries'}
            </button>
          </div>
        )}
      </section>
    </>
  )
}

function Row({ e }: { e: AuditEntry }) {
  const before = json(e.before)
  const after = json(e.after)
  return (
    <tr>
      <td data-label="When" className="nowrap" title={dateTime(e.at)}>
        {relative(e.at)}
      </td>
      <td data-label="Who">
        <span title={e.actor.sub}>{e.actor.name || e.actor.sub}</span>
      </td>
      <td data-label="Action">
        <span className="badge">{e.action}</span>
      </td>
      <td data-label="Target" className="mono small">
        {e.target}
      </td>
      <td data-label="Change">
        {before || after ? (
          <details>
            <summary>Details</summary>
            {before && (
              <>
                <div className="small muted">Before</div>
                <pre className="json">{before}</pre>
              </>
            )}
            {after && (
              <>
                <div className="small muted">After</div>
                <pre className="json">{after}</pre>
              </>
            )}
          </details>
        ) : (
          <span className="muted">—</span>
        )}
      </td>
    </tr>
  )
}
