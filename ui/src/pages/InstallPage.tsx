// SPDX-License-Identifier: MIT
//
// §13.6 Install page: its fields, the editable channel override and pin, its reported
// facts, and its check-in and report history.
import { useMutation } from '@tanstack/react-query'
import { useState } from 'react'
import { Link, useNavigate, useParams } from 'react-router-dom'
import { api } from '../api/client'
import { useChannels, useInstall, useInvalidateProduct, useReleases } from '../api/queries'
import type { Install } from '../api/types'
import { useMe } from '../auth/session'
import { can } from '../auth/roles'
import { Dialog } from '../components/Dialog'
import { Empty, ErrorAlert, ErrorState, Skeleton } from '../components/States'
import { IconClock } from '../components/Icons'
import { useToast } from '../components/Toasts'
import { dateTime, relative } from '../lib/format'
import { ChannelCell, ResultBadge, updatePending } from './Installs'

export function InstallPage() {
  const { product = '', id = '' } = useParams()
  const q = useInstall(product, id)
  if (q.isPending) {
    return (
      <div className="stack" aria-busy="true" aria-label="Loading install">
        <Skeleton width="30%" height="1.8rem" />
        <div className="panel panel-body stack-sm">
          <Skeleton width="80%" />
          <Skeleton width="60%" />
        </div>
      </div>
    )
  }
  if (q.error) {
    return (
      <div className="panel">
        <ErrorState error={q.error} onRetry={() => void q.refetch()} />
      </div>
    )
  }
  return <InstallView key={q.data.install_id} product={product} install={q.data} />
}

function InstallView({ product, install: i }: { product: string; install: Install }) {
  const me = useMe()
  const toast = useToast()
  const nav = useNavigate()
  const invalidate = useInvalidateProduct()
  const channels = useChannels(product)
  const releases = useReleases(product, 'published')
  const published = (releases.data?.pages.flatMap((p) => p.items) ?? []).filter((r) => r.state === 'published')
  const publisher = can.publish(me)
  const admin = can.admin(me)
  const base = `/p/${encodeURIComponent(product)}`

  const [name, setName] = useState(i.name)
  const [tags, setTags] = useState(i.tags.join(', '))
  const [assigned, setAssigned] = useState(i.assigned_channel ?? '')
  const [pinned, setPinned] = useState(i.pinned_version ?? '')
  const [forget, setForget] = useState(false)
  const tagList = tags.split(/[\s,]+/).map((t) => t.trim()).filter(Boolean)
  const dirty =
    name !== i.name ||
    tagList.join(',') !== i.tags.join(',') ||
    assigned !== (i.assigned_channel ?? '') ||
    pinned !== (i.pinned_version ?? '')

  const save = useMutation({
    mutationFn: () =>
      api.updateInstall(product, i.install_id, {
        name: name.trim(),
        tags: tagList,
        assigned_channel: assigned || null,
        pinned_version: pinned || null,
      }),
    onSuccess: () => {
      void invalidate(product)
      toast('Saved.')
    },
  })
  const del = useMutation({
    mutationFn: () => api.deleteInstall(product, i.install_id),
    onSuccess: () => {
      void invalidate(product)
      toast('Install forgotten. It registers again on its next check.')
      nav(`${base}/installs`)
    },
  })
  const facts = Object.entries(i.facts)

  return (
    <>
      <div className="page-head">
        <div>
          <div className="crumbs">
            <Link to="/">Products</Link>
            <span>/</span>
            <Link to={base}>{product}</Link>
            <span>/</span>
            <Link to={`${base}/installs`}>Installs</Link>
            <span>/</span>
          </div>
          <h1>{i.name || <span className="mono">{i.install_id}</span>}</h1>
          {i.name && <p className="mono muted">{i.install_id}</p>}
        </div>
        {admin && (
          <button className="btn btn-danger-outline" onClick={() => setForget(true)}>
            Forget install
          </button>
        )}
      </div>

      <div className="grid-2">
        <div className="stack">
          <section className="panel" aria-labelledby="state-h">
            <div className="panel-head">
              <h2 id="state-h">Update state</h2>
            </div>
            <div className="panel-body">
              <dl className="meta">
                <dt>Runs</dt>
                <dd>
                  <span className="chips">
                    <code>{i.version ?? 'unknown'}</code>
                    {updatePending(i) && <span className="badge badge-warning">update pending</span>}
                  </span>
                </dd>
                <dt>Should run</dt>
                <dd>
                  {i.effective_version ? <code>{i.effective_version}</code> : <span className="muted">nothing offered</span>}
                  {i.in_rollout === false && <span className="muted small"> (outside the current rollout)</span>}
                </dd>
                <dt>Channel</dt>
                <dd>
                  <ChannelCell i={i} />
                </dd>
                <dt>Asked for</dt>
                <dd>{i.requested_channel ?? <span className="muted">no channel (gets the default)</span>}</dd>
                <dt>Last result</dt>
                <dd>
                  <ResultBadge result={i.last_result} />
                  {i.last_result_version && <span className="muted small"> on {i.last_result_version}</span>}
                  {i.last_result_at && <span className="muted small"> · {relative(i.last_result_at)}</span>}
                </dd>
              </dl>
              {i.pin_invalid && (
                <div className="alert alert-error" style={{ marginTop: '1rem' }}>
                  <p>
                    The pin <code>{i.pinned_version}</code> is not a published release, so it is ignored and the channel
                    decides.
                  </p>
                </div>
              )}
            </div>
          </section>

          <section className="panel" aria-labelledby="manage-h">
            <div className="panel-head">
              <h2 id="manage-h">Override and pin</h2>
              {!publisher && <span className="muted small">Publishers can change these.</span>}
            </div>
            <form
              className="panel-body stack"
              onSubmit={(e) => {
                e.preventDefault()
                save.mutate()
              }}
            >
              <div className="form-grid">
                <div className="field">
                  <label htmlFor="i-assigned">Channel override</label>
                  <select id="i-assigned" className="select" value={assigned} disabled={!publisher} onChange={(e) => setAssigned(e.target.value)}>
                    <option value="">None: use the channel it asks for</option>
                    {(channels.data ?? []).map((c) => (
                      <option key={c.slug} value={c.slug}>
                        {c.name || c.slug}
                      </option>
                    ))}
                  </select>
                </div>
                <div className="field">
                  <label htmlFor="i-pinned">Pin to version</label>
                  <select id="i-pinned" className="select" value={pinned} disabled={!publisher} onChange={(e) => setPinned(e.target.value)}>
                    <option value="">Not pinned</option>
                    {[...new Set([...(i.pinned_version ? [i.pinned_version] : []), ...published.map((r) => r.version)])].map((v) => (
                      <option key={v} value={v}>
                        {v}
                      </option>
                    ))}
                  </select>
                  <span className="hint">Held at this release, even an older one, until cleared.</span>
                </div>
                <div className="field">
                  <label htmlFor="i-name">Name</label>
                  <input id="i-name" className="input" value={name} readOnly={!publisher} onChange={(e) => setName(e.target.value)} />
                </div>
                <div className="field">
                  <label htmlFor="i-tags">Tags</label>
                  <input id="i-tags" className="input" value={tags} readOnly={!publisher} placeholder="lab, early-access" onChange={(e) => setTags(e.target.value)} />
                </div>
              </div>
              <ErrorAlert error={save.error} />
              {publisher && (
                <div className="row" style={{ justifyContent: 'flex-end' }}>
                  {dirty && <span className="muted small">Unsaved changes</span>}
                  <button className="btn btn-primary" type="submit" disabled={!dirty || save.isPending}>
                    {save.isPending ? 'Saving…' : 'Save'}
                  </button>
                </div>
              )}
            </form>
          </section>

          <section className="panel" aria-labelledby="ih-h">
            <div className="panel-head">
              <h2 id="ih-h">History</h2>
            </div>
            {i.history.length ? (
              <ul className="timeline">
                {i.history.map((h, n) => (
                  <li key={`${h.at}-${n}`}>
                    <span className="row">
                      {h.kind === 'report' ? (
                        <>
                          Reported <ResultBadge result={(h.result as never) ?? 'none'} />
                          {h.version && <code>{h.version}</code>}
                        </>
                      ) : (
                        <>
                          Checked for updates
                          {h.version && (
                            <span className="muted">
                              {' '}
                              running <code>{h.version}</code>
                            </span>
                          )}
                          {h.channel && <span className="badge badge-primary">{h.channel}</span>}
                        </>
                      )}
                    </span>
                    {h.detail && <span className="soft small">{h.detail}</span>}
                    <span className="muted small" title={dateTime(h.at)}>
                      {relative(h.at)}
                    </span>
                  </li>
                ))}
              </ul>
            ) : (
              <Empty icon={<IconClock />} title="No history yet" />
            )}
          </section>
        </div>

        <aside className="stack">
          <section className="panel panel-body" aria-label="Details">
            <dl className="meta">
              <dt>Platform</dt>
              <dd className="mono">{i.platform ?? '—'}</dd>
              <dt>First seen</dt>
              <dd title={dateTime(i.first_seen)}>{relative(i.first_seen)}</dd>
              <dt>Last seen</dt>
              <dd title={dateTime(i.last_seen)}>{relative(i.last_seen)}</dd>
              <dt>Last address</dt>
              <dd className="mono small">{i.last_ip ?? '—'}</dd>
            </dl>
          </section>
          <section className="panel" aria-labelledby="facts-h">
            <div className="panel-head">
              <h2 id="facts-h">Facts</h2>
            </div>
            <div className="panel-body">
              {facts.length ? (
                <dl className="meta" data-testid="facts">
                  {facts.map(([k, v]) => (
                    <div key={k} style={{ display: 'contents' }}>
                      <dt className="mono">{k}</dt>
                      <dd className="mono">{v}</dd>
                    </div>
                  ))}
                </dl>
              ) : (
                <p className="muted small">
                  It hasn’t reported any. Clients send facts as <code>req.&lt;key&gt;=&lt;value&gt;</code>.
                </p>
              )}
            </div>
          </section>
        </aside>
      </div>

      {forget && (
        <Dialog
          title="Forget this install?"
          description="Its record and history are deleted. If it checks again, it registers as new."
          onClose={() => setForget(false)}
          busy={del.isPending}
          footer={
            <>
              <button className="btn" onClick={() => setForget(false)} disabled={del.isPending}>
                Cancel
              </button>
              <button className="btn btn-danger" onClick={() => del.mutate()} disabled={del.isPending}>
                {del.isPending ? 'Forgetting…' : 'Forget install'}
              </button>
            </>
          }
        >
          <ErrorAlert error={del.error} />
        </Dialog>
      )}
    </>
  )
}
