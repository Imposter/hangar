// SPDX-License-Identifier: MIT
import { useState } from 'react'
import { Link, useNavigate, useParams } from 'react-router-dom'
import { ArrowLeftRight, ArrowUp, Layers, Plus, Radar } from 'lucide-react'
import { useChannels, useProduct, useReleases } from '../api/queries'
import type { Channel, InstallStats, Release, ReleaseState } from '../api/types'
import { useMe } from '../auth/session'
import { can } from '../auth/roles'
import { ChannelChips, StateBadge } from '../components/Badges'
import { ChannelReleaseDialog } from '../components/ChannelReleaseDialog'
import { DataTable, Row, Td, Th } from '../components/DataTable'
import { ErrorState, LoadingRows } from '../components/States'
import { useToast } from '../components/Toasts'
import { Badge, Button, ButtonLink, EmptyState, Mono, Muted, PageHeader, Panel } from '../components/kit'
import { Adoption, channelState, RolloutControl } from '../components/Rollout'
import { Skeleton } from '@/components/ui/skeleton'
import { Tabs, TabsList, TabsTrigger } from '@/components/ui/tabs'
import { bytes, dateTime, relative } from '../lib/format'

/** Where "Promote" sends a channel's release by default: beta → stable, else the first other. */
export function promoteTarget(from: string, channels: Channel[]): string | undefined {
  const others = channels.filter((c) => c.slug !== from)
  if (from !== 'stable' && others.some((c) => c.slug === 'stable')) return 'stable'
  return others[0]?.slug
}

type Action = { kind: 'promote'; from: Channel } | { kind: 'change'; channel: Channel }

const STATES = [
  ['', 'All'],
  ['draft', 'Drafts'],
  ['published', 'Published'],
  ['yanked', 'Yanked'],
] as const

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
  const base = `/p/${encodeURIComponent(product)}`

  if (channels.error) return <ErrorState error={channels.error} onRetry={() => void channels.refetch()} />

  const list = releases.data?.pages.flatMap((p) => p.items) ?? []

  return (
    <>
      <PageHeader
        title={info?.name ?? product}
        subtitle={
          <>
            <Mono>{product}</Mono>
            {info?.description ? ` · ${info.description}` : ''}
          </>
        }
        actions={
          <>
            <ButtonLink to={`${base}/installs`} icon={Radar}>
              Installs
            </ButtonLink>
            {publisher && (
              <ButtonLink variant="primary" to={`${base}/releases/new`} icon={Plus}>
                New release
              </ButtonLink>
            )}
          </>
        }
      />

      {info?.stats && <Stats product={product} stats={info.stats} />}

      <section aria-label="Channels" className="grid grid-cols-[repeat(auto-fit,minmax(17rem,1fr))] items-start gap-4">
        {channels.isPending
          ? [0, 1].map((i) => (
              <div className="flex flex-col gap-3 rounded-xl border bg-card p-5 shadow-panel" key={i}>
                <Skeleton className="h-3 w-1/4" />
                <Skeleton className="h-7 w-1/2" />
                <Skeleton className="h-3.5 w-3/4" />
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
          <div className="rounded-xl border border-dashed border-border-strong p-5 text-muted-foreground">
            This product has no channels. An administrator can add them in Settings.
          </div>
        )}
      </section>

      <Panel
        title="Releases"
        flush
        actions={
          <Tabs value={state} onValueChange={(v) => setState(v as ReleaseState | '')}>
            <TabsList aria-label="Filter by state">
              {STATES.map(([s, l]) => (
                <TabsTrigger key={s} value={s} className="px-3">
                  {l}
                </TabsTrigger>
              ))}
            </TabsList>
          </Tabs>
        }
      >
        {releases.isPending ? (
          <LoadingRows cols={5} />
        ) : releases.error ? (
          <ErrorState error={releases.error} onRetry={() => void releases.refetch()} />
        ) : list.length === 0 ? (
          <EmptyState
            icon={Layers}
            dashed={false}
            title={state ? `No ${state} releases` : 'No releases yet'}
            actions={
              publisher &&
              !state && (
                <ButtonLink variant="primary" to={`${base}/releases/new`} icon={Plus}>
                  New release
                </ButtonLink>
              )
            }
          >
            {state ? 'Nothing matches this filter.' : 'Create a release, upload its files, then publish it and put it on a channel.'}
          </EmptyState>
        ) : (
          <ReleasesTable product={product} releases={list} />
        )}
        {releases.hasNextPage && (
          <div className="flex justify-center border-t border-border-subtle p-3">
            <Button small onClick={() => void releases.fetchNextPage()} busy={releases.isFetchingNextPage}>
              Load more
            </Button>
          </div>
        )}
      </Panel>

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
    <div className="flex flex-col gap-3.5 rounded-xl border bg-card p-5 text-card-foreground shadow-panel" data-testid={`channel-${c.slug}`}>
      <div className="flex items-center gap-2">
        <span className="text-[0.6875rem] font-semibold tracking-[0.08em] text-muted-foreground uppercase">{c.name || c.slug}</span>
        {c.name && c.name.toLowerCase() !== c.slug && <Mono className="text-xs text-muted-foreground">{c.slug}</Mono>}
        <span className="flex-1" />
        {st.rolling && <Badge tone="info">Rolling out</Badge>}
      </div>
      {c.current ? (
        <div className="flex flex-col gap-1">
          <div className="font-mono text-2xl leading-tight font-semibold tracking-tight">
            {st.base ? (
              <Link to={rel(st.base)} className="text-foreground no-underline hover:text-primary hover:no-underline">
                {st.base}
              </Link>
            ) : (
              <span className="font-sans text-xl font-medium text-muted-foreground">No base</span>
            )}
          </div>
          {st.rolling && (
            <span className="text-[0.8125rem] text-soft-foreground" data-testid={`channel-summary-${c.slug}`}>
              {st.base ? (
                <>
                  base <Link className="font-mono" to={rel(st.base)}>{st.base}</Link>,{' '}
                </>
              ) : (
                'no base, '
              )}
              rolling <Link className="font-mono" to={rel(st.rolling)}>{st.rolling}</Link> at {st.percent} %
            </span>
          )}
          <span className="text-[0.8125rem] text-muted-foreground" title={dateTime(c.current.published_at)}>
            {st.rolling ? 'Rolling since ' : ''}
            {c.current.published_at ? relative(c.current.published_at) : 'Current'}
            {c.current.published_by ? ` by ${c.current.published_by.name}` : ''}
          </span>
        </div>
      ) : (
        <div className="flex flex-col gap-1">
          <div className="text-xl font-medium text-muted-foreground">Empty</div>
          <span className="text-[0.8125rem] text-muted-foreground">Nothing is offered on this channel.</span>
        </div>
      )}
      <Adoption channel={c} />
      <RolloutControl product={product} channel={c} canEdit={canAct} />
      {canAct && (
        <div className="flex flex-wrap gap-2 border-t border-border-subtle pt-3.5">
          {canPromote && (
            <Button small icon={ArrowUp} onClick={onPromote}>
              Promote
            </Button>
          )}
          <Button small icon={ArrowLeftRight} onClick={onChange}>
            Change
          </Button>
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
    <DataTable
      caption="Releases"
      head={
        <>
          <Th>Version</Th>
          <Th>State</Th>
          <Th>Date</Th>
          <Th>Channels</Th>
          <Th numeric>Size</Th>
        </>
      }
    >
      {releases.map((r) => {
        const inst = r.artifacts.filter((a) => a.role === 'installable')
        const size = inst.length === 1 ? bytes(inst[0]!.size) : inst.length ? `${inst.length} platforms` : null
        return (
          <Row key={r.version} className="cursor-pointer" onClick={() => nav(href(r))}>
            <Td className="font-medium max-md:text-[0.9375rem]">
              <Link className="font-mono font-semibold" to={href(r)} onClick={(e) => e.stopPropagation()}>
                {r.version}
              </Link>
            </Td>
            <Td label="State">
              <StateBadge state={r.state} />
            </Td>
            <Td label="Date" className="text-muted-foreground" title={dateTime(r.published_at ?? r.created_at)}>
              {relative(r.published_at ?? r.created_at)}
            </Td>
            <Td label="Channels">
              <ChannelChips channels={r.channels} />
            </Td>
            <Td label="Size" numeric className="text-muted-foreground">
              {size ?? <Muted>—</Muted>}
            </Td>
          </Row>
        )
      })}
    </DataTable>
  )
}

function Stat({ to, value, label, mono, testId }: { to: string; value: number; label: string; mono?: boolean; testId?: string }) {
  return (
    <Link
      to={to}
      data-testid={testId}
      className="flex min-w-32 flex-col gap-0.5 rounded-xl border bg-card px-4 py-3 text-foreground no-underline shadow-panel transition-colors outline-none hover:border-border-strong hover:no-underline focus-visible:ring-[3px] focus-visible:ring-ring/50"
    >
      <strong className="font-heading text-2xl leading-tight font-semibold tabular-nums">{value}</strong>
      <span className={mono ? 'font-mono text-xs text-muted-foreground' : 'text-[0.8125rem] font-normal text-muted-foreground'}>{label}</span>
    </Link>
  )
}

function Stats({ product, stats }: { product: string; stats: InstallStats }) {
  const platforms = Object.entries(stats.by_platform).sort((a, b) => b[1] - a[1])
  const base = `/p/${encodeURIComponent(product)}/installs`
  return (
    <section className="flex flex-wrap gap-3" aria-label="Installs">
      <Stat to={base} value={stats.total} label="installs" />
      <Stat to={`${base}?seen_within=24h`} value={stats.seen_24h} label="seen in 24 h" />
      {platforms.map(([p, n]) => (
        <Stat key={p} to={`${base}?platform=${encodeURIComponent(p)}`} value={n} label={p} mono testId={`platform-count-${p}`} />
      ))}
    </section>
  )
}
