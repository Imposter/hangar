// SPDX-License-Identifier: MIT
import { Link } from 'react-router-dom'
import { useQueries } from '@tanstack/react-query'
import { ChevronRight, Package, Plus, Settings } from 'lucide-react'
import { api } from '../api/client'
import { keys, useProducts } from '../api/queries'
import type { Channel, Product } from '../api/types'
import { useMe } from '../auth/session'
import { can } from '../auth/roles'
import { ErrorState } from '../components/States'
import { Badge, ButtonLink, EmptyState, Mono, Muted, PageHeader } from '../components/kit'
import { channelState } from '../components/Rollout'
import { Skeleton } from '@/components/ui/skeleton'

export function Products() {
  const me = useMe()
  const q = useProducts()
  // The products list may already carry channels (spec §9: "each channel's current
  // version"); if it doesn't, fetch them per product.
  const missing = (q.data ?? []).filter((p) => !p.channels)
  const chans = useQueries({
    queries: missing.map((p) => ({ queryKey: keys.channels(p.slug), queryFn: () => api.channels(p.slug) })),
  })
  const channelsOf = (p: Product): Channel[] | undefined =>
    p.channels ?? chans[missing.findIndex((m) => m.slug === p.slug)]?.data

  return (
    <>
      <PageHeader
        title="Products"
        subtitle="Everything that takes updates from this server."
        actions={
          can.admin(me) && (
            <ButtonLink to="/admin/settings" icon={Settings}>
              Manage products
            </ButtonLink>
          )
        }
      />

      {q.isPending ? (
        <div className="grid grid-cols-[repeat(auto-fill,minmax(18rem,1fr))] gap-4" aria-busy="true" aria-label="Loading products">
          {[0, 1, 2].map((i) => (
            <div key={i} className="flex flex-col gap-3 rounded-xl border bg-card p-5 shadow-panel">
              <Skeleton className="h-5 w-1/2" />
              <Skeleton className="h-3.5 w-1/3" />
              <Skeleton className="h-3.5 w-full" />
              <Skeleton className="h-3.5 w-full" />
            </div>
          ))}
        </div>
      ) : q.error ? (
        <ErrorState error={q.error} onRetry={() => void q.refetch()} />
      ) : q.data.length === 0 ? (
        <EmptyState
          icon={Package}
          title="No products yet"
          actions={
            can.admin(me) && (
              <ButtonLink variant="primary" to="/admin/settings?new=1" icon={Plus}>
                Create a product
              </ButtonLink>
            )
          }
        >
          {can.admin(me)
            ? 'A product is anything that takes updates: an app, a service, a board. Create one to start publishing releases.'
            : 'An administrator needs to create a product before releases can be published.'}
        </EmptyState>
      ) : (
        <div className="grid grid-cols-[repeat(auto-fill,minmax(18rem,1fr))] gap-4">
          {q.data.map((p) => {
            const cs = channelsOf(p)
            return (
              <Link
                key={p.slug}
                to={`/p/${encodeURIComponent(p.slug)}`}
                className="group flex flex-col gap-4 rounded-xl border bg-card p-5 text-card-foreground no-underline shadow-panel transition-[border-color,box-shadow] outline-none hover:border-border-strong hover:no-underline hover:shadow-card focus-visible:ring-[3px] focus-visible:ring-ring/50"
              >
                <div className="flex items-start gap-3">
                  <span className="inline-flex size-9 shrink-0 items-center justify-center rounded-lg bg-bg-accent text-primary">
                    <Package className="size-[18px]" aria-hidden="true" />
                  </span>
                  <div className="flex min-w-0 flex-1 flex-col">
                    <h2 className="m-0 truncate font-heading text-[0.9375rem] font-semibold text-foreground">{p.name}</h2>
                    <Mono className="truncate text-xs text-muted-foreground">{p.slug}</Mono>
                  </div>
                  <ChevronRight className="mt-1 size-4 shrink-0 text-muted-foreground transition-transform group-hover:translate-x-0.5" aria-hidden="true" />
                </div>
                {p.description && <p className="m-0 text-sm font-normal text-soft-foreground">{p.description}</p>}
                <dl className="m-0 mt-auto flex flex-col gap-1.5 border-t border-border-subtle pt-3 font-normal">
                  {cs === undefined ? (
                    <Skeleton className="h-3.5 w-full" />
                  ) : cs.length === 0 ? (
                    <Muted>No channels</Muted>
                  ) : (
                    cs.map((c) => {
                      const st = channelState(c)
                      return (
                        <div className="flex items-center justify-between gap-3" key={c.slug}>
                          <dt className="text-muted-foreground">{c.name || c.slug}</dt>
                          <dd className="m-0 flex min-w-0 items-center gap-1.5 text-foreground">
                            {st.rolling && (
                              <Badge tone="info" title={`${st.rolling} is rolling out to ${st.percent} %`}>
                                {st.percent}%
                              </Badge>
                            )}
                            {c.current ? <Mono className="truncate">{c.current.version}</Mono> : <Muted>empty</Muted>}
                          </dd>
                        </div>
                      )
                    })
                  )}
                </dl>
              </Link>
            )
          })}
        </div>
      )}
    </>
  )
}
