// SPDX-License-Identifier: MIT
import { useState } from 'react'
import { Link, useNavigate, useParams } from 'react-router-dom'
import { useChannels, useProduct, useReleases } from '../api/queries'
import type { Channel, Release, ReleaseState } from '../api/types'
import { useMe } from '../auth/session'
import { can } from '../auth/roles'
import { ChannelChips, StateBadge } from '../components/Badges'
import { ChannelReleaseDialog } from '../components/ChannelReleaseDialog'
import { Empty, ErrorState, LoadingRows, Skeleton } from '../components/States'
import { IconArrowUp, IconBox, IconPlus, IconSwap } from '../components/Icons'
import { useToast } from '../components/Toasts'
import { bytes, dateTime, relative } from '../lib/format'
import { Adoption, channelState, RolloutControl } from '../components/Rollout'
import type { InstallStats } from '../api/types'

/** Where "Promote" sends a channel's release by default: beta → stable, else the first other. */
export function promoteTarget(from: string, channels: Channel[]): string | undefined {
  const others = channels.filter((c) => c.slug !== from)
  if (from !== 'stable' && others.some((c) => c.slug === 'stable')) return 'stable'
  return others[0]?.slug
}

type Action = { kind: 'promote'; from: Channel } | { kind: 'change'; channel: Channel }

export function ProductPage() {
  const { product = '' } = useParams()
  const me = useMe()
  const toast = useToast()
  const productQ = useProduct(product)
  const channels = useChannels(product)
  const [state, setState] = useState<ReleaseState | ''>('')
  const releases = useReleases(product, state)
  const [action, setAction] = useState<Action | null>(null)
  const info = productQ.data
  const publisher = can.publish(me)

  if (channels.error) {
    return (
      <div className="panel">
        <ErrorState error={channels.error} onRetry={() => void channels.refetch()} />
      </div>
    )
  }

  const list = releases.data?.pages.flatMap((p) => p.items) ?? []

  return (
    <>
      <div className="page-head">
        <div>
          <div className="crumbs">
            <Link to="/">Products</Link>
            <span>/</span>
          </div>
          <h1>{info?.name ?? product}</h1>
          <p className="muted">
            <span className="mono">{product}</span>
            {info?.description ? ` · ${info.description}` : ''}
          </p>
        </div>
        <div className="row">
          <Link className="btn" to={`/p/${encodeURIComponent(product)}/installs`}>
            Installs
          </Link>
          {publisher && (
            <Link className="btn btn-primary" to={`/p/${encodeURIComponent(product)}/releases/new`}>
              <IconPlus /> New release
            </Link>
          )}
        </div>
      </div>

      {info?.stats && <Stats product={product} stats={info.stats} />}

      <section aria-label="Channels" className="channels">
        {channels.isPending
          ? [0, 1].map((i) => (
              <div className="panel channel" key={i}>
                <Skeleton width="30%" />
                <Skeleton width="55%" height="1.6rem" />
                <Skeleton width="70%" />
              </div>
            ))
          : channels.data.map((c) => (
              <ChannelCard
                key={c.slug}
                product={product}
                channel={c}
                canAct={publisher}
                canPromote={!!c.current && channels.data.length > 1}
                onPromote={() => setAction({ kind: 'promote', from: c })}
                onChange={() => setAction({ kind: 'change', channel: c })}
              />
            ))}
        {channels.isSuccess && channels.data.length === 0 && (
          <div className="panel channel">
            <span className="muted">This product has no channels. An administrator can add them in Settings.</span>
          </div>
        )}
      </section>

      <section className="panel" aria-labelledby="releases-h">
        <div className="panel-head">
          <h2 id="releases-h">Releases</h2>
          <div className="tabs" role="tablist" aria-label="Filter by state">
            {(
              [
                ['', 'All'],
                ['draft', 'Drafts'],
                ['published', 'Published'],
                ['yanked', 'Yanked'],
              ] as const
            ).map(([s, l]) => (
              <button key={s} role="tab" aria-selected={state === s} onClick={() => setState(s)}>
                {l}
              </button>
            ))}
          </div>
        </div>
        {releases.isPending ? (
          <LoadingRows cols={5} />
        ) : releases.error ? (
          <ErrorState error={releases.error} onRetry={() => void releases.refetch()} />
        ) : list.length === 0 ? (
          <Empty
            icon={<IconBox />}
            title={state ? `No ${state} releases` : 'No releases yet'}
            actions={
              publisher &&
              !state && (
                <Link className="btn btn-primary" to={`/p/${encodeURIComponent(product)}/releases/new`}>
                  <IconPlus /> New release
                </Link>
              )
            }
          >
            {state
              ? 'Nothing matches this filter.'
              : 'Create a release, upload its files, then publish it and put it on a channel.'}
          </Empty>
        ) : (
          <ReleasesTable product={product} releases={list} />
        )}
        {releases.hasNextPage && (
          <div className="panel-body" style={{ textAlign: 'center' }}>
            <button className="btn" onClick={() => void releases.fetchNextPage()} disabled={releases.isFetchingNextPage}>
              {releases.isFetchingNextPage ? 'Loading…' : 'Load more'}
            </button>
          </div>
        )}
      </section>

      {action?.kind === 'promote' && channels.data && (
        <ChannelReleaseDialog
          product={product}
          channels={channels.data.filter((c) => c.slug !== action.from.slug)}
          title={`Promote ${action.from.current?.version}`}
          description={`Put the release that ${action.from.name || action.from.slug} serves on another channel.`}
          version={action.from.current?.version}
          lockVersion
          channel={promoteTarget(action.from.slug, channels.data)}
          onClose={() => setAction(null)}
          onDone={(c, v) => toast(`${v} is now current on ${c}.`)}
        />
      )}
      {action?.kind === 'change' && channels.data && (
        <ChannelReleaseDialog
          product={product}
          channels={channels.data}
          title={`Change ${action.channel.name || action.channel.slug}`}
          description="Choose which published release this channel serves."
          channel={action.channel.slug}
          version={action.channel.current?.version}
          lockChannel
          onClose={() => setAction(null)}
          onDone={(c, v) => toast(`${c} now serves ${v}.`)}
        />
      )}
    </>
  )
}

function ChannelCard({
  product,
  channel: c,
  canAct,
  canPromote,
  onPromote,
  onChange,
}: {
  product: string
  channel: Channel
  canAct: boolean
  canPromote: boolean
  onPromote: () => void
  onChange: () => void
}) {
  const st = channelState(c)
  const rel = (v: string) => `/p/${encodeURIComponent(product)}/releases/${encodeURIComponent(v)}`
  return (
    <div className="panel channel" data-testid={`channel-${c.slug}`}>
      <div className="channel-name">
        <span>{c.name || c.slug}</span>
        {c.name && c.name.toLowerCase() !== c.slug && <span className="mono small muted">{c.slug}</span>}
      </div>
      {c.current ? (
        <>
          <div className="channel-version">
            {st.base ? (
              <Link to={rel(st.base)}>{st.base}</Link>
            ) : (
              <span className="channel-empty">No base</span>
            )}
          </div>
          {st.rolling && (
            <span className="small channel-rolling" data-testid={`channel-summary-${c.slug}`}>
              {st.base ? (
                <>
                  base <Link className="mono" to={rel(st.base)}>{st.base}</Link>,{' '}
                </>
              ) : (
                'no base, '
              )}
              rolling <Link className="mono" to={rel(st.rolling)}>{st.rolling}</Link> at {st.percent} %
            </span>
          )}
          <span className="muted small" title={dateTime(c.current.published_at)}>
            {st.rolling ? 'Rolling since ' : ''}
            {c.current.published_at ? relative(c.current.published_at) : 'Current'}
            {c.current.published_by ? ` by ${c.current.published_by.name}` : ''}
          </span>
        </>
      ) : (
        <>
          <div className="channel-empty">Empty</div>
          <span className="muted small">Nothing is offered on this channel.</span>
        </>
      )}
      <Adoption channel={c} />
      <RolloutControl product={product} channel={c} canEdit={canAct} />
      {canAct && (
        <div className="channel-actions">
          {canPromote && (
            <button className="btn btn-sm" onClick={onPromote}>
              <IconArrowUp /> Promote
            </button>
          )}
          <button className="btn btn-sm" onClick={onChange}>
            <IconSwap /> Change
          </button>
        </div>
      )}
    </div>
  )
}

function ReleasesTable({ product, releases }: { product: string; releases: Release[] }) {
  const nav = useNavigate()
  const href = (r: Release) =>
    `/p/${encodeURIComponent(product)}/releases/${encodeURIComponent(r.version)}${r.state === 'draft' ? '/edit' : ''}`
  return (
    <div className="table-wrap">
      <table className="table stackable">
        <thead>
          <tr>
            <th>Version</th>
            <th>State</th>
            <th>Date</th>
            <th>Channels</th>
            <th className="num">Size</th>
          </tr>
        </thead>
        <tbody>
          {releases.map((r) => {
            const inst = r.artifacts.filter((a) => a.role === 'installable')
            const size = inst.length === 1 ? bytes(inst[0]!.size) : inst.length ? `${inst.length} platforms` : null
            return (
              <tr key={r.version} className="clickable" onClick={() => nav(href(r))}>
                <td className="primary-cell" data-label="Version">
                  <Link className="mono" to={href(r)} onClick={(e) => e.stopPropagation()}>
                    {r.version}
                  </Link>
                </td>
                <td data-label="State">
                  <StateBadge state={r.state} />
                </td>
                <td data-label="Date" className="nowrap" title={dateTime(r.published_at ?? r.created_at)}>
                  {relative(r.published_at ?? r.created_at)}
                </td>
                <td data-label="Channels">
                  <ChannelChips channels={r.channels} />
                </td>
                <td data-label="Size" className="num">
                  {size ?? <span className="muted">—</span>}
                </td>
              </tr>
            )
          })}
        </tbody>
      </table>
    </div>
  )
}

function Stats({ product, stats }: { product: string; stats: InstallStats }) {
  const platforms = Object.entries(stats.by_platform).sort((a, b) => b[1] - a[1])
  const base = `/p/${encodeURIComponent(product)}/installs`
  return (
    <section className="stat-row" aria-label="Installs">
      <Link className="stat" to={base}>
        <strong>{stats.total}</strong>
        <span>installs</span>
      </Link>
      <Link className="stat" to={`${base}?seen_within=24h`}>
        <strong>{stats.seen_24h}</strong>
        <span>seen in 24 h</span>
      </Link>
      {platforms.map(([p, n]) => (
        <Link key={p} className="stat" to={`${base}?platform=${encodeURIComponent(p)}`} data-testid={`platform-count-${p}`}>
          <strong>{n}</strong>
          <span className="mono">{p}</span>
        </Link>
      ))}
    </section>
  )
}
