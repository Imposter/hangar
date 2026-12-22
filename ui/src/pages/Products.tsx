// SPDX-License-Identifier: MIT
import { Link } from 'react-router-dom'
import { useQueries } from '@tanstack/react-query'
import { api } from '../api/client'
import { keys, useProducts } from '../api/queries'
import type { Channel, Product } from '../api/types'
import { useMe } from '../auth/session'
import { can } from '../auth/roles'
import { Empty, ErrorState, Skeleton } from '../components/States'
import { IconBox } from '../components/Icons'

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
      <div className="page-head">
        <div>
          <h1>Products</h1>
          <p className="muted">Everything that takes updates from this server.</p>
        </div>
        {can.admin(me) && (
          <Link className="btn" to="/admin/settings">
            Manage products
          </Link>
        )}
      </div>

      {q.isPending ? (
        <div className="cards" aria-busy="true" aria-label="Loading products">
          {[0, 1, 2].map((i) => (
            <div key={i} className="panel card-link">
              <Skeleton width="50%" height="1.1rem" />
              <Skeleton width="30%" />
              <Skeleton width="100%" />
              <Skeleton width="100%" />
            </div>
          ))}
        </div>
      ) : q.error ? (
        <div className="panel">
          <ErrorState error={q.error} onRetry={() => void q.refetch()} />
        </div>
      ) : q.data.length === 0 ? (
        <div className="panel">
          <Empty
            icon={<IconBox />}
            title="No products yet"
            actions={
              can.admin(me) && (
                <Link className="btn btn-primary" to="/admin/settings?new=1">
                  Create a product
                </Link>
              )
            }
          >
            {can.admin(me)
              ? 'A product is anything that takes updates: an app, a service, a board. Create one to start publishing releases.'
              : 'An administrator needs to create a product before releases can be published.'}
          </Empty>
        </div>
      ) : (
        <div className="cards">
          {q.data.map((p) => {
            const cs = channelsOf(p)
            return (
              <Link key={p.slug} to={`/p/${encodeURIComponent(p.slug)}`} className="panel card-link">
                <div>
                  <h2>{p.name}</h2>
                  <span className="slug">{p.slug}</span>
                </div>
                {p.description && <p className="soft small">{p.description}</p>}
                <div>
                  {cs === undefined ? (
                    <Skeleton width="100%" />
                  ) : cs.length === 0 ? (
                    <div className="kv muted">No channels</div>
                  ) : (
                    cs.map((c) => (
                      <div className="kv" key={c.slug}>
                        <span className="muted">{c.name || c.slug}</span>
                        {c.current ? <span className="mono">{c.current.version}</span> : <span className="muted">empty</span>}
                      </div>
                    ))
                  )}
                </div>
              </Link>
            )
          })}
        </div>
      )}
    </>
  )
}
