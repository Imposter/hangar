// SPDX-License-Identifier: MIT
import { useState } from 'react'
import { Navigate, useParams } from 'react-router-dom'
import { Ban, FileText, History as HistoryIcon, PencilLine, Send } from 'lucide-react'
import { useChannels, useRelease } from '../api/queries'
import type { Publication } from '../api/types'
import { useMe } from '../auth/session'
import { can } from '../auth/roles'
import { ArtifactList } from '../components/ArtifactList'
import { ChannelChips, StateBadge } from '../components/Badges'
import { ChannelReleaseDialog } from '../components/ChannelReleaseDialog'
import { Markdown } from '../components/Markdown'
import { RequiresView } from '../components/Requires'
import { ErrorState } from '../components/States'
import { useToast } from '../components/Toasts'
import { YankDialog } from '../components/YankDialog'
import { Badge, Button, ButtonLink, EmptyState, Facts, Muted, Notice, PageHeader, Panel } from '../components/kit'
import { Skeleton } from '@/components/ui/skeleton'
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
      <div className="flex flex-col gap-6" aria-busy="true" aria-label="Loading release">
        <Skeleton className="h-8 w-1/3" />
        <div className="flex flex-col gap-3 rounded-xl border bg-card p-5 shadow-panel">
          <Skeleton className="h-3.5 w-4/5" />
          <Skeleton className="h-3.5 w-3/5" />
          <Skeleton className="h-3.5 w-2/3" />
        </div>
      </div>
    )
  }
  if (q.error) return <ErrorState error={q.error} onRetry={() => void q.refetch()} />
  const r = q.data
  if (r.state === 'draft' && publisher) return <Navigate to={`${base}/releases/${encodeURIComponent(version)}/edit`} replace />

  return (
    <>
      <PageHeader
        title={<span className="font-mono">{r.version}</span>}
        badges={<StateBadge state={r.state} />}
        subtitle={
          r.published_at
            ? `Published ${relative(r.published_at)}${r.published_by ? ` by ${r.published_by.name}` : ''}`
            : `Created ${relative(r.created_at)}${r.created_by ? ` by ${r.created_by.name}` : ''}`
        }
        actions={
          publisher && (
            <>
              <ButtonLink to={`${base}/releases/${encodeURIComponent(version)}/edit`} icon={PencilLine}>
                Edit notes
              </ButtonLink>
              {r.state === 'published' && (
                <>
                  <Button variant="danger" icon={Ban} onClick={() => setDialog('yank')}>
                    Yank
                  </Button>
                  <Button variant="primary" icon={Send} onClick={() => setDialog('channel')} disabled={!channels.data?.length}>
                    Put on channel…
                  </Button>
                </>
              )}
            </>
          )
        }
      />

      {r.state === 'yanked' && (
        <Notice tone="danger" role="status">
          <p className="m-0">
            <strong className="font-semibold">Yanked {r.yanked_at ? relative(r.yanked_at) : ''}.</strong> It is never offered as an update and its
            downloads answer 410 Gone.
          </p>
          {r.yank_reason && <p className="m-0">Reason: {r.yank_reason}</p>}
        </Notice>
      )}
      {r.state === 'draft' && (
        <Notice tone="warning">
          <p className="m-0">This is a draft. Clients can’t see it until it is published.</p>
        </Notice>
      )}

      <div className="grid items-start gap-6 lg:grid-cols-[minmax(0,1fr)_20rem]">
        <div className="flex min-w-0 flex-col gap-6">
          <Panel title="Release notes">
            <Markdown source={r.notes} />
          </Panel>

          <Panel
            title="Files"
            flush
            note={r.state !== 'published' ? 'Clients can’t download these; you can, while signed in.' : `${r.artifacts.length} ${r.artifacts.length === 1 ? 'file' : 'files'}`}
          >
            {r.artifacts.length ? (
              <ArtifactList artifacts={r.artifacts} published={r.state === 'published'} />
            ) : (
              <EmptyState icon={FileText} dashed={false} title="No files">
                This release has no files.
              </EmptyState>
            )}
          </Panel>

          <Panel title="History" flush>
            <History items={r.history} />
          </Panel>
        </div>

        <aside className="flex flex-col gap-6 lg:sticky lg:top-20">
          <Panel title="Details" label="Details">
            <Facts
              items={[
                { label: 'Channels', value: <ChannelChips channels={r.channels} /> },
                { label: 'Requires', value: <RequiresView requires={r.requires} /> },
                {
                  label: 'Created',
                  value: (
                    <span title={dateTime(r.created_at)}>
                      {relative(r.created_at)}
                      {r.created_by ? ` by ${r.created_by.name}` : ''}
                    </span>
                  ),
                },
                {
                  label: 'Published',
                  hidden: !r.published_at,
                  value: r.published_at && (
                    <span title={dateTime(r.published_at)}>
                      {relative(r.published_at)}
                      {r.published_by ? ` by ${r.published_by.name}` : ''}
                    </span>
                  ),
                },
              ]}
            />
          </Panel>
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
      <EmptyState icon={HistoryIcon} dashed={false} title="No history yet">
        It hasn’t been put on a channel.
      </EmptyState>
    )
  }
  return (
    <ol className="m-0 flex list-none flex-col p-0">
      {items.map((h, i) => (
        <li
          key={`${h.channel}-${h.at}-${i}`}
          className="relative flex flex-wrap items-baseline justify-between gap-x-4 gap-y-1 border-t border-border-subtle py-3 ps-9 pe-4 first:border-t-0"
        >
          <span
            className="absolute start-4 top-[1.15rem] size-2 rounded-full bg-primary ring-4 ring-bg-accent data-[kind=out]:bg-muted-foreground data-[kind=out]:ring-neutral"
            data-kind={h.action === 'removed' || h.action === 'cleared' ? 'out' : 'in'}
            aria-hidden="true"
          />
          <span className="flex flex-wrap items-center gap-1.5">
            {h.action === 'fallback' ? 'Fell back on ' : h.action === 'removed' || h.action === 'cleared' ? 'Removed from ' : 'Made current on '}
            <Badge tone="primary">{h.channel}</Badge>
            {h.previous_version && (
              <Muted>
                (was <code className="font-mono">{h.previous_version}</code>)
              </Muted>
            )}
          </span>
          <span className="text-[0.8125rem] text-muted-foreground" title={dateTime(h.at)}>
            {relative(h.at)}
            {h.by ? ` by ${h.by.name}` : ''}
          </span>
        </li>
      ))}
    </ol>
  )
}
