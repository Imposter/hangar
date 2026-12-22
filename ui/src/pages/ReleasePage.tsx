// SPDX-License-Identifier: MIT
import { useState } from 'react'
import { Link, Navigate, useParams } from 'react-router-dom'
import { useChannels, useRelease } from '../api/queries'
import type { Publication } from '../api/types'
import { useMe } from '../auth/session'
import { can } from '../auth/roles'
import { ArtifactList } from '../components/ArtifactList'
import { ChannelChips, StateBadge } from '../components/Badges'
import { ChannelReleaseDialog } from '../components/ChannelReleaseDialog'
import { Markdown } from '../components/Markdown'
import { RequiresView } from '../components/Requires'
import { Empty, ErrorState, Skeleton } from '../components/States'
import { IconAlert, IconClock } from '../components/Icons'
import { useToast } from '../components/Toasts'
import { YankDialog } from '../components/YankDialog'
import { dateTime, relative } from '../lib/format'

export function ReleasePage() {
  const { product = '', version = '' } = useParams()
  const me = useMe()
  const toast = useToast()
  const q = useRelease(product, version)
  const channels = useChannels(product)
  const [dialog, setDialog] = useState<'yank' | 'channel' | null>(null)
  const publisher = can.publish(me)
  const base = `/p/${encodeURIComponent(product)}`

  if (q.isPending) {
    return (
      <div className="stack" aria-busy="true" aria-label="Loading release">
        <Skeleton width="30%" height="1.8rem" />
        <div className="panel panel-body stack-sm">
          <Skeleton width="80%" />
          <Skeleton width="60%" />
          <Skeleton width="70%" />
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
  const r = q.data
  if (r.state === 'draft' && publisher) return <Navigate to={`${base}/releases/${encodeURIComponent(version)}/edit`} replace />

  return (
    <>
      <div className="page-head">
        <div>
          <div className="crumbs">
            <Link to="/">Products</Link>
            <span>/</span>
            <Link to={base}>{product}</Link>
            <span>/</span>
          </div>
          <div className="row">
            <h1 className="mono">{r.version}</h1>
            <StateBadge state={r.state} />
          </div>
        </div>
        {publisher && (
          <div className="row">
            <Link className="btn" to={`${base}/releases/${encodeURIComponent(version)}/edit`}>
              Edit notes
            </Link>
            {r.state === 'published' && (
              <>
                <button className="btn btn-primary" onClick={() => setDialog('channel')} disabled={!channels.data?.length}>
                  Put on channel…
                </button>
                <button className="btn btn-danger-outline" onClick={() => setDialog('yank')}>
                  Yank
                </button>
              </>
            )}
          </div>
        )}
      </div>

      {r.state === 'yanked' && (
        <div className="alert alert-error" style={{ marginBottom: '1.25rem' }} role="status">
          <IconAlert />
          <div>
            <p>
              <strong>Yanked {r.yanked_at ? relative(r.yanked_at) : ''}.</strong> It is never offered as an update and its
              downloads answer 410 Gone.
            </p>
            {r.yank_reason && <p>Reason: {r.yank_reason}</p>}
          </div>
        </div>
      )}
      {r.state === 'draft' && (
        <div className="alert alert-warning" style={{ marginBottom: '1.25rem' }}>
          <IconAlert />
          <p>This is a draft. Clients can’t see it until it is published.</p>
        </div>
      )}

      <div className="grid-2">
        <div className="stack">
          <section className="panel" aria-labelledby="notes-h">
            <div className="panel-head">
              <h2 id="notes-h">Release notes</h2>
            </div>
            <div className="panel-body">
              <Markdown source={r.notes} />
            </div>
          </section>

          <section className="panel" aria-labelledby="art-h">
            <div className="panel-head">
              <h2 id="art-h">Files</h2>
              {r.state !== 'published' && <span className="muted small">Clients can’t download these; you can, while signed in.</span>}
            </div>
            {r.artifacts.length ? (
              <ArtifactList artifacts={r.artifacts} published={r.state === 'published'} />
            ) : (
              <Empty title="No files">This release has no files.</Empty>
            )}
          </section>

          <section className="panel" aria-labelledby="hist-h">
            <div className="panel-head">
              <h2 id="hist-h">History</h2>
            </div>
            <History items={r.history} />
          </section>
        </div>

        <aside className="stack">
          <section className="panel panel-body stack-sm" aria-label="Details">
            <dl className="meta">
              <dt>Channels</dt>
              <dd>
                <ChannelChips channels={r.channels} />
              </dd>
              <dt>Requires</dt>
              <dd>
                <RequiresView requires={r.requires} />
              </dd>
              <dt>Created</dt>
              <dd title={dateTime(r.created_at)}>
                {relative(r.created_at)}
                {r.created_by ? ` by ${r.created_by.name}` : ''}
              </dd>
              {r.published_at && (
                <>
                  <dt>Published</dt>
                  <dd title={dateTime(r.published_at)}>
                    {relative(r.published_at)}
                    {r.published_by ? ` by ${r.published_by.name}` : ''}
                  </dd>
                </>
              )}
            </dl>
          </section>
        </aside>
      </div>

      {dialog === 'yank' && <YankDialog product={product} release={r} onClose={() => setDialog(null)} />}
      {dialog === 'channel' && channels.data && (
        <ChannelReleaseDialog
          product={product}
          channels={channels.data}
          title={`Put ${r.version} on a channel`}
          description="Make this release the one a channel serves."
          version={r.version}
          lockVersion
          channel={channels.data.find((c) => !r.channels.includes(c.slug))?.slug ?? channels.data[0]?.slug}
          onClose={() => setDialog(null)}
          onDone={(c, v) => toast(`${v} is now current on ${c}.`)}
        />
      )}
    </>
  )
}

function History({ items }: { items: Publication[] }) {
  if (!items.length) {
    return (
      <Empty icon={<IconClock />} title="No history yet">
        It hasn’t been put on a channel.
      </Empty>
    )
  }
  return (
    <ul className="timeline">
      {items.map((h, i) => (
        <li key={`${h.channel}-${h.at}-${i}`}>
          <span>
            {h.action === 'fallback' ? 'Fell back on ' : h.action === 'removed' || h.action === 'cleared' ? 'Removed from ' : 'Made current on '}
            <span className="badge badge-primary">{h.channel}</span>
            {h.previous_version && (
              <span className="muted">
                {' '}
                (was <code>{h.previous_version}</code>)
              </span>
            )}
          </span>
          <span className="muted small" title={dateTime(h.at)}>
            {relative(h.at)}
            {h.by ? ` by ${h.by.name}` : ''}
          </span>
        </li>
      ))}
    </ul>
  )
}
